package tools

import (
	"os"
	"path/filepath"
	"testing"
)

// The `@` picker offers exactly what a tool may open. Two things follow from
// that, and both are the reason this walk is here rather than in the TUI:
// directories the tools skip are not offered, and a path outside the workspace
// has no spelling here at all.
func TestWorkspaceFilesListsWhatTheToolsMayOpen(t *testing.T) {
	dir := t.TempDir()
	for _, p := range []string{
		"src/main.go",
		"src/deep/nested/thing.go",
		"README.md",
		"node_modules/pkg/index.js",
		".git/config",
		"dist/app.exe",
	} {
		full := filepath.Join(dir, filepath.FromSlash(p))
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if err := SetRoot(dir); err != nil {
		t.Fatal(err)
	}

	files, err := WorkspaceFiles(100)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"README.md", "src/deep/nested/thing.go", "src/main.go"}
	if len(files) != len(want) {
		t.Fatalf("got %v, want %v", files, want)
	}
	for i := range want {
		if files[i] != want[i] {
			t.Fatalf("got %v, want %v", files, want)
		}
	}
	// Forward slashes even on Windows: the string goes into a prompt, where a
	// backslash is an escape character for everything downstream of it.
	for _, f := range files {
		if filepath.Separator != '/' && containsRune(f, '\\') {
			t.Errorf("%q is not slash-separated", f)
		}
	}
}

// The limit is a bound on a keystroke, not a paging contract: the next letter
// asks again, so a truncated list is allowed to be arbitrary — but it must not
// be longer than the caller asked for.
func TestWorkspaceFilesRespectsTheLimit(t *testing.T) {
	dir := t.TempDir()
	for i := 0; i < 12; i++ {
		name := filepath.Join(dir, "f"+string(rune('a'+i))+".txt")
		if err := os.WriteFile(name, []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if err := SetRoot(dir); err != nil {
		t.Fatal(err)
	}
	files, err := WorkspaceFiles(5)
	if err != nil {
		t.Fatal(err)
	}
	if len(files) != 5 {
		t.Fatalf("got %d files, want 5", len(files))
	}
}

func containsRune(s string, r rune) bool {
	for _, c := range s {
		if c == r {
			return true
		}
	}
	return false
}
