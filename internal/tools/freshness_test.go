package tools

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestEditRefusesAStaleHashAndAcceptsTheCurrentOne(t *testing.T) {
	root := t.TempDir()
	setTestRoot(t, root)
	p := filepath.Join(root, "a.txt")
	if err := os.WriteFile(p, []byte("before\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	read, err := readFile(nil, readFileArgs{Path: "a.txt"})
	if err != nil {
		t.Fatal(err)
	}
	if read.Hash == "" {
		t.Fatal("read_file returned no hash")
	}
	// Somebody else changes the file after the read.
	if err := os.WriteFile(p, []byte("changed elsewhere\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	_, err = editFileCtx(t.Context(), editFileArgs{
		Path: "a.txt", OldString: "changed elsewhere", NewString: "mine", ExpectedHash: read.Hash,
	})
	if err == nil || !strings.Contains(err.Error(), "read the file again") {
		t.Fatalf("a stale hash was not refused with a re-read instruction: %v", err)
	}
	if got, _ := os.ReadFile(p); string(got) != "changed elsewhere\n" {
		t.Errorf("the refused edit still changed the file: %q", got)
	}
	fresh, _ := readFile(nil, readFileArgs{Path: "a.txt"})
	res, err := editFileCtx(t.Context(), editFileArgs{
		Path: "a.txt", OldString: "changed elsewhere", NewString: "mine", ExpectedHash: fresh.Hash,
	})
	if err != nil {
		t.Fatal(err)
	}
	if res.Replacements != 1 || res.Diff == "" {
		t.Errorf("the fresh edit returned %+v", res)
	}
	if got, _ := os.ReadFile(p); string(got) != "mine\n" {
		t.Errorf("file = %q", got)
	}
}

func TestAnEditThatChangesNothingDoesNotWrite(t *testing.T) {
	root := t.TempDir()
	setTestRoot(t, root)
	p := filepath.Join(root, "a.txt")
	if err := os.WriteFile(p, []byte("same\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	res, err := editFileCtx(t.Context(), editFileArgs{Path: "a.txt", OldString: "same", NewString: "same"})
	if err != nil {
		t.Fatal(err)
	}
	if res.Diff != "" {
		t.Errorf("a no-op edit reported a diff:\n%s", res.Diff)
	}
	wr, err := writeFileCtx(t.Context(), writeFileArgs{Path: "a.txt", Content: "same\n"})
	if err != nil {
		t.Fatal(err)
	}
	if wr.BytesWritten != 0 || wr.Diff != "" {
		t.Errorf("writing the same content reported a change: %+v", wr)
	}
}
