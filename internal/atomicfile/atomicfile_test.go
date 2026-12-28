package atomicfile

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestWriteCreatesAndReplaces(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "a.txt")

	if err := Write(p, []byte("one\n")); err != nil {
		t.Fatal(err)
	}
	if got, _ := os.ReadFile(p); string(got) != "one\n" {
		t.Fatalf("content = %q, want one", got)
	}

	if err := Write(p, []byte("two\n")); err != nil {
		t.Fatal(err)
	}
	if got, _ := os.ReadFile(p); string(got) != "two\n" {
		t.Fatalf("content = %q, want two", got)
	}

	// No temporary left behind, and no other file invented in the directory.
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 || entries[0].Name() != "a.txt" {
		var names []string
		for _, e := range entries {
			names = append(names, e.Name())
		}
		t.Fatalf("directory after two writes = %v, want only a.txt", names)
	}
}

// TestWriteKeepsTheModeOfTheFileItReplaces is the bug this package exists for:
// CreateTemp makes 0600 and rename installs it, so a save stripped the bits
// off every script and document it touched.
func TestWriteKeepsTheModeOfTheFileItReplaces(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows has no Unix permission bits to preserve")
	}
	dir := t.TempDir()
	p := filepath.Join(dir, "run.sh")
	if err := os.WriteFile(p, []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(p, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := Write(p, []byte("#!/bin/sh\necho hi\n")); err != nil {
		t.Fatal(err)
	}
	st, err := os.Stat(p)
	if err != nil {
		t.Fatal(err)
	}
	if st.Mode().Perm() != 0o755 {
		t.Errorf("mode after write = %o, want 755", st.Mode().Perm())
	}
}

func TestWriteNewFileIsNotPrivate(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows has no Unix permission bits to check")
	}
	dir := t.TempDir()
	p := filepath.Join(dir, "new.txt")
	if err := Write(p, []byte("x\n")); err != nil {
		t.Fatal(err)
	}
	st, err := os.Stat(p)
	if err != nil {
		t.Fatal(err)
	}
	if st.Mode().Perm() != 0o644 {
		t.Errorf("new file mode = %o, want 644", st.Mode().Perm())
	}
}

func TestFailedWriteLeavesNoTemporary(t *testing.T) {
	dir := t.TempDir()
	missing := filepath.Join(dir, "no-such-dir", "a.txt")
	if err := Write(missing, []byte("x")); err == nil {
		t.Fatal("write into a missing directory succeeded")
	}
	entries, _ := os.ReadDir(dir)
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), ".dmcode-") {
			t.Fatalf("failed write left a temporary behind: %s", e.Name())
		}
	}
}
