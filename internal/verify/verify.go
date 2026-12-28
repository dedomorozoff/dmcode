// Package verify detects the checks a project already declares and turns a
// command's output into a result the agent can act on. It runs nothing itself:
// the caller owns the shell, the sandbox and the deadline.
package verify

import (
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

// Command is one check a project declares. Fast marks the checks worth running
// after every small edit.
type Command struct {
	Command string `json:"command"`
	Kind    string `json:"kind"`
	Fast    bool   `json:"fast,omitempty"`
}

// Detect reads the project's build files and returns its tests and linters in
// a stable order. A project with none returns nil rather than a guess: a
// verification command invented for a directory dmcode does not know is a
// command the user never asked for.
func Detect(root string) []Command {
	var out []Command
	seen := map[string]bool{}
	add := func(cmd, kind string, fast bool) {
		if cmd == "" || seen[cmd] {
			return
		}
		seen[cmd] = true
		out = append(out, Command{Command: cmd, Kind: kind, Fast: fast})
	}
	exists := func(name string) bool {
		_, err := os.Stat(filepath.Join(root, name))
		return err == nil
	}

	if exists("go.mod") {
		add("go test ./...", "go test", false)
		add("go vet ./...", "go vet", true)
	}
	if exists("package.json") {
		addJS(root, add)
	}
	if exists("Cargo.toml") {
		add("cargo test", "cargo test", false)
	}
	if pytestProject(root, exists) {
		add("pytest -q", "pytest", false)
	}
	if exists("Makefile") || exists("makefile") || exists("GNUmakefile") {
		if hasMakeTarget(root, "test") {
			add("make test", "make test", false)
		}
	}
	return out
}

func addJS(root string, add func(string, string, bool)) {
	data, err := os.ReadFile(filepath.Join(root, "package.json"))
	if err != nil {
		return
	}
	var pkg struct {
		Scripts map[string]string `json:"scripts"`
	}
	if json.Unmarshal(data, &pkg) != nil {
		return
	}
	if s := strings.TrimSpace(pkg.Scripts["test"]); s != "" && !strings.Contains(s, "Error: no test specified") {
		add("npm test", "npm test", false)
	}
	for _, name := range []string{"lint", "typecheck"} {
		if strings.TrimSpace(pkg.Scripts[name]) != "" {
			add("npm run "+name, "npm run "+name, true)
		}
	}
}

func pytestProject(root string, exists func(string) bool) bool {
	if exists("pytest.ini") || exists("conftest.py") {
		return true
	}
	for _, name := range []string{"pyproject.toml", "setup.cfg", "tox.ini"} {
		if data, err := os.ReadFile(filepath.Join(root, name)); err == nil {
			if strings.Contains(string(data), "[tool.pytest") || strings.Contains(string(data), "[pytest]") || strings.Contains(string(data), "[tool:pytest]") {
				return true
			}
		}
	}
	entries, err := os.ReadDir(root)
	if err != nil {
		return false
	}
	for _, e := range entries {
		if e.IsDir() && (e.Name() == "tests" || e.Name() == "test") {
			if hasPyTest(filepath.Join(root, e.Name())) {
				return true
			}
		}
	}
	// A lone test_*.py at the root is what a tiny project looks like.
	for _, e := range entries {
		if !e.IsDir() && strings.HasPrefix(e.Name(), "test_") && strings.HasSuffix(e.Name(), ".py") {
			return true
		}
	}
	return false
}

func hasPyTest(dir string) bool {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return false
	}
	for _, e := range entries {
		if !e.IsDir() && strings.HasPrefix(e.Name(), "test_") && strings.HasSuffix(e.Name(), ".py") {
			return true
		}
	}
	return false
}

var makeTarget = regexp.MustCompile(`(?m)^test\s*:`)

func hasMakeTarget(root, target string) bool {
	data, err := os.ReadFile(filepath.Join(root, "Makefile"))
	if err != nil {
		data, err = os.ReadFile(filepath.Join(root, "makefile"))
		if err != nil {
			data, err = os.ReadFile(filepath.Join(root, "GNUmakefile"))
			if err != nil {
				return false
			}
		}
	}
	if target == "test" {
		return makeTarget.Match(data)
	}
	return false
}

// Excerpt picks the part of a failing output that says what failed: the lines
// naming an error or failure with a little surrounding context, or the tail
// when nothing names one. It never returns the whole output.
func Excerpt(output string, limit int) string {
	if limit <= 0 {
		limit = 2000
	}
	lines := strings.Split(strings.TrimRight(output, "\r\n"), "\n")
	var hits []int
	for i, l := range lines {
		low := strings.ToLower(l)
		if strings.Contains(low, "fail") || strings.Contains(low, "error") || strings.Contains(low, "panic:") || strings.Contains(low, "assert") {
			hits = append(hits, i)
		}
	}
	var picked []string
	if len(hits) > 0 {
		seen := map[int]bool{}
		for _, h := range hits {
			for i := h - 1; i <= h+1 && i < len(lines); i++ {
				if i >= 0 && !seen[i] {
					seen[i] = true
					picked = append(picked, lines[i])
				}
			}
			if len(picked) >= 12 {
				break
			}
		}
	} else {
		start := len(lines) - 12
		if start < 0 {
			start = 0
		}
		picked = lines[start:]
	}
	out := strings.Join(picked, "\n")
	if rs := []rune(out); len(rs) > limit {
		out = string(rs[:limit]) + "…"
	}
	return out
}
