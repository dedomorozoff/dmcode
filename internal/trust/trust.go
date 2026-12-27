// Package trust is the gate in front of executable configuration that came
// with a workspace.
//
// A cloned repository can ship .dmcode/hooks.json, .mcp.json, or a slash
// command with !`…` / allowed-tools: run_command. All three run commands on
// the reader's machine. dmcode's own permission rules are a policy the user
// wrote; trusting a workspace is the earlier question of whether to load that
// repository's executable configuration at all.
//
// The decision is stored in ~/.dmcode/trust.json (override DMCODE_TRUST_FILE)
// keyed by workspace and by SHA-256 of every trust-relevant file. Adding or
// editing one of those files invalidates the decision, so a pull that drops a
// new hook into a previously trusted repository asks again rather than running
// it in silence. Global user configuration (~/.dmcode/hooks.json,
// ~/.dmcode/mcp.json) is the user's own and needs no workspace trust.
package trust

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"time"

	"github.com/dedomorozoff/dmcode/internal/commands"
	"github.com/dedomorozoff/dmcode/internal/hooks"
)

// StorePath is where trust decisions live. DMCODE_TRUST_FILE overrides it for
// tests and for a user who keeps their home config elsewhere.
func StorePath() string {
	if p := os.Getenv("DMCODE_TRUST_FILE"); p != "" {
		return p
	}
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return ""
	}
	return filepath.Join(home, ".dmcode", "trust.json")
}

// Finding is one executable thing a workspace configuration would run.
type Finding struct {
	// Kind is "hook", "mcp" or "command".
	Kind string
	// Path is relative to the workspace, with forward slashes.
	Path string
	// Detail names the command, URL or slash command that would execute.
	Detail string
}

// Snapshot is what the workspace offers plus the files whose hashes pin the
// decision. Files includes configs with no findings yet: an empty hooks file
// edited later to add one must re-ask for trust.
type Snapshot struct {
	Findings []Finding
	Files    []string
	Hashes   map[string]string
}

// Status is the state of a workspace's trust decision.
type Status string

const (
	Trusted   Status = "trusted"
	Untrusted Status = "untrusted"
	Changed   Status = "changed"
	Disabled  Status = "disabled"
)

// Decision is the answer Check gives, carrying the findings so the caller can
// tell the user exactly what they are trusting or skipping.
type Decision struct {
	Status   Status
	Root     string
	Findings []Finding
	// Hashes are the SHA-256 of every file in the scan, keyed by relative slash
	// path. Approve writes these; Check compares them with the stored entry.
	Hashes map[string]string
}

// AllowProject reports whether this workspace's non-executable configuration
// (plain prompt commands) may be loaded. An untouched repository needs no
// trust, and --no-project-config disables project config outright.
func (d Decision) AllowProject() bool {
	if d.Status == Disabled {
		return false
	}
	return d.Status == Trusted || len(d.Findings) == 0
}

// AllowExecutable reports whether this workspace's hooks, MCP servers and
// executable command substitutions may run.
func (d Decision) AllowExecutable() bool {
	return d.Status == Trusted
}

// NeedsPrompt reports whether the user should be shown the trust decision.
func (d Decision) NeedsPrompt() bool {
	return d.Status == Untrusted || d.Status == Changed
}

// Options overrides the environment defaults for one check.
type Options struct {
	// NoProjectConfig corresponds to --no-project-config.
	NoProjectConfig bool
	// Trust corresponds to --trust / DMCODE_TRUST=1.
	Trust bool
}

// FromEnv reads the environment flags that affect trust.
func FromEnv() Options {
	return Options{
		NoProjectConfig: envBool("DMCODE_NO_PROJECT_CONFIG"),
		Trust:           envBool("DMCODE_TRUST"),
	}
}

func envBool(name string) bool {
	v := strings.ToLower(strings.TrimSpace(os.Getenv(name)))
	return v == "1" || v == "true" || v == "yes"
}

// Check scans root and compares its executable files against the stored
// decision. No findings and no trust entry is harmless: there is nothing to
// load, so an untouched repository needs no prompt.
func Check(root string, opts Options) (Decision, error) {
	root = cleanRoot(root)
	d := Decision{Root: root, Status: Untrusted}
	if opts.NoProjectConfig {
		d.Status = Disabled
		return d, nil
	}
	if opts.Trust {
		d.Status = Trusted
	}
	scan, err := Scan(root)
	if err != nil {
		return d, err
	}
	d.Findings = scan.Findings
	d.Hashes = scan.Hashes
	if opts.Trust {
		return d, nil
	}
	entry, err := readEntry(StorePath(), root)
	if err != nil {
		return d, err
	}
	if entry != nil && sameHashes(entry.Hashes, d.Hashes) {
		d.Status = Trusted
	} else if entry != nil {
		d.Status = Changed
	}
	return d, nil
}

// Approve stores the trust decision and the current hashes for root.
func Approve(root string, d Decision) error {
	root = cleanRoot(root)
	return writeEntry(StorePath(), root, d.Hashes)
}

// Revoke removes the stored decision for root, so the next Check asks again.
func Revoke(root string) error {
	root = cleanRoot(root)
	return writeEntry(StorePath(), root, nil)
}

// Scan inspects the executable configurations under root and hashes every
// trust-relevant file.
func Scan(root string) (Snapshot, error) {
	var out Snapshot
	root = cleanRoot(root)
	addFile := func(name string) ([]byte, bool) {
		p := filepath.Join(root, filepath.FromSlash(name))
		info, err := os.Lstat(p)
		if err != nil || info.Mode().IsRegular() == false {
			return nil, false
		}
		data, err := os.ReadFile(p)
		if err != nil {
			return nil, false
		}
		out.Files = append(out.Files, name)
		return data, true
	}

	// Project hooks only: the global file is the user's own.
	const hookFile = ".dmcode/hooks.json"
	if data, ok := addFile(hookFile); ok {
		var c hooks.Config
		if err := json.Unmarshal(data, &c); err == nil {
			for _, e := range append(append([]hooks.Entry{}, c.PreToolUse...), c.PostToolUse...) {
				if cmd := strings.TrimSpace(e.Command); cmd != "" {
					out.Findings = append(out.Findings, Finding{"hook", hookFile, cmd})
				}
			}
		}
	}

	// MCP servers: a stdio command starts a process; a URL sends the session's
	// tool calls to an external endpoint. Both are the workspace's choice.
	const mcpFile = ".mcp.json"
	if data, ok := addFile(mcpFile); ok {
		var f struct {
			MCPServers map[string]struct {
				Command string   `json:"command"`
				Args    []string `json:"args"`
				URL     string   `json:"url"`
			} `json:"mcpServers"`
		}
		if err := json.Unmarshal(data, &f); err == nil {
			names := make([]string, 0, len(f.MCPServers))
			for name := range f.MCPServers {
				names = append(names, name)
			}
			sort.Strings(names)
			for _, name := range names {
				s := f.MCPServers[name]
				detail := strings.TrimSpace(s.URL)
				if s.Command != "" {
					detail = strings.Join(append([]string{s.Command}, s.Args...), " ")
				}
				if detail != "" {
					out.Findings = append(out.Findings, Finding{"mcp", mcpFile, fmt.Sprintf("%s: %s", name, detail)})
				}
			}
		}
	}

	// Executable slash commands in the project's command folders. Plain prompt
	// commands are inert; only !`…` and allowed-tools: run_command can execute.
	cat := commands.DiscoverProject(root)
	for _, cmd := range cat.Commands {
		rel, err := filepath.Rel(root, cmd.Path)
		if err != nil {
			continue
		}
		name := filepath.ToSlash(rel)
		if strings.HasPrefix(name, "../") {
			continue
		}
		if _, ok := addFile(name); !ok {
			continue
		}
		if cmd.Executable() {
			out.Findings = append(out.Findings, Finding{"command", name, "/" + cmd.ID})
		}
	}

	sort.Slice(out.Files, func(i, j int) bool { return out.Files[i] < out.Files[j] })
	out.Hashes = make(map[string]string, len(out.Files))
	for _, name := range out.Files {
		data, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(name)))
		if err == nil {
			sum := sha256.Sum256(data)
			out.Hashes[name] = hex.EncodeToString(sum[:])
		}
	}
	return out, nil
}

// sameHashes is exact equality of both keys and values: a deleted trusted file
// must invalidate the decision just as an edited one does.
func sameHashes(a, b map[string]string) bool {
	if len(a) != len(b) {
		return false
	}
	for k, v := range a {
		if b[k] != v {
			return false
		}
	}
	return true
}

// cleanRoot normalises the workspace key so the same folder always maps to one
// entry, including on a case-insensitive filesystem.
func cleanRoot(root string) string {
	if root == "" {
		return ""
	}
	abs, err := filepath.Abs(root)
	if err != nil {
		abs = filepath.Clean(root)
	}
	abs = filepath.Clean(abs)
	if runtime.GOOS == "windows" {
		abs = strings.ToLower(abs)
	}
	return filepath.ToSlash(abs)
}

type entry struct {
	TrustedAt string            `json:"trusted_at"`
	Hashes    map[string]string `json:"hashes"`
}

type store struct {
	Version    int              `json:"version"`
	Workspaces map[string]entry `json:"workspaces"`
}

func readEntry(path, root string) (*entry, error) {
	if path == "" {
		return nil, nil
	}
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var s store
	if err := json.Unmarshal(data, &s); err != nil {
		// A broken trust store is not a grant: report the error so the user can
		// fix it instead of silently re-asking on every start.
		return nil, fmt.Errorf("trust store %s: %w", path, err)
	}
	e, ok := s.Workspaces[root]
	if !ok {
		return nil, nil
	}
	return &e, nil
}

func writeEntry(path, root string, hashes map[string]string) error {
	if path == "" {
		return fmt.Errorf("no trust store available")
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	data, err := os.ReadFile(path)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	var s store
	if len(data) > 0 {
		if err := json.Unmarshal(data, &s); err != nil {
			return fmt.Errorf("trust store %s: %w", path, err)
		}
	}
	if s.Workspaces == nil {
		s.Workspaces = map[string]entry{}
	}
	if hashes == nil {
		delete(s.Workspaces, root)
	} else {
		s.Version = 1
		s.Workspaces[root] = entry{TrustedAt: time.Now().UTC().Format(time.RFC3339), Hashes: hashes}
	}
	out, err := json.MarshalIndent(s, "", "  ")
	if err != nil {
		return err
	}
	out = append(out, '\n')
	tmp, err := os.CreateTemp(filepath.Dir(path), ".trust-*.tmp")
	if err != nil {
		return err
	}
	name := tmp.Name()
	defer os.Remove(name)
	if _, err := tmp.Write(out); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(name, path)
}
