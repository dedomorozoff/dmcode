package tools

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

// TestWriteFileAtomicKeepsTheModeOfTheFileItReplaces: the writer is shared
// with the editor now, and the rename installs the temporary's permissions.
// Without copying the old mode onto the temporary, a write_file over an
// executable script turned it into a 0600 file — the script still ran only
// through `sh script`, and stopped being runnable directly.
func TestWriteFileAtomicKeepsTheModeOfTheFileItReplaces(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows has no Unix permission bits to preserve")
	}
	ResetChanges()
	defer ResetChanges()
	dir := t.TempDir()
	p := filepath.Join(dir, "run.sh")
	if err := os.WriteFile(p, []byte("#!/bin/sh\necho one\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(p, 0o755); err != nil {
		t.Fatal(err)
	}
	BeginTurn()
	if _, err := writeFileAtomic(p, []byte("#!/bin/sh\necho two\n")); err != nil {
		t.Fatal(err)
	}
	st, err := os.Stat(p)
	if err != nil {
		t.Fatal(err)
	}
	if st.Mode().Perm() != 0o755 {
		t.Errorf("mode after write_file = %o, want 755", st.Mode().Perm())
	}
	if got := readFileT(t, p); got != "#!/bin/sh\necho two\n" {
		t.Errorf("content = %q", got)
	}
}

// TestWriteFileAtomicCreatesReadableFiles: a new file from CreateTemp used to
// be 0600 and rename kept it that way; a shared project file the agent wrote
// was readable by its owner only.
func TestWriteFileAtomicCreatesReadableFiles(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows has no Unix permission bits to check")
	}
	ResetChanges()
	defer ResetChanges()
	dir := t.TempDir()
	p := filepath.Join(dir, "new.txt")
	BeginTurn()
	if _, err := writeFileAtomic(p, []byte("x\n")); err != nil {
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
