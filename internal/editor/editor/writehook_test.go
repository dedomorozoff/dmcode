package editor

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
)

// TestCtrlSReportsTheWriteToOnWrite pins the seam that makes editor saves
// visible to the session: the save names the file, what it held before, what
// it holds now, and that it existed.
func TestCtrlSReportsTheWriteToOnWrite(t *testing.T) {
	dir := t.TempDir()
	p := writeTemp(t, dir, "a.txt", "old\n")

	m := New(p)
	m.width, m.height = 80, 24
	var got []WriteRecord
	m.OnWrite = func(r WriteRecord) { got = append(got, r) }

	m.cur().buf.InsertText("draft ")
	m.saveActive()

	if len(got) != 1 {
		t.Fatalf("OnWrite calls = %d, want 1: %+v", len(got), got)
	}
	rec := got[0]
	if rec.Path != p {
		t.Errorf("Path = %q, want %q", rec.Path, p)
	}
	if rec.Before != "old\n" {
		t.Errorf("Before = %q, want %q", rec.Before, "old\n")
	}
	if rec.After != "draft old\n" {
		t.Errorf("After = %q, want %q", rec.After, "draft old\n")
	}
	if !rec.Existed {
		t.Error("Existed = false, want true for a save over an existing file")
	}
	if data, _ := os.ReadFile(p); string(data) != "draft old\n" {
		t.Errorf("file = %q, want the saved text", data)
	}
	if m.cur().buf.Dirty() {
		t.Error("buffer still dirty after a reported save")
	}
}

// TestSaveAsReportsTheCreatedFile: save-as on an untitled tab creates a file
// that did not exist, and the record says so — the journal needs that fact to
// remove the file on undo rather than leave an empty one behind.
func TestSaveAsReportsTheCreatedFile(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "new.txt")

	m := New()
	m.width, m.height = 80, 24
	var got []WriteRecord
	m.OnWrite = func(r WriteRecord) { got = append(got, r) }

	typeStr(m, "hello")
	m = press(m, tea.KeyPressMsg{Code: 's', Mod: tea.ModCtrl})
	if !m.promptSave {
		t.Fatal("untitled ctrl+s must open the save prompt")
	}
	m.promptSaveIn = []rune(target)
	m = press(m, tea.KeyPressMsg{Code: tea.KeyEnter})

	if len(got) != 1 {
		t.Fatalf("OnWrite calls = %d, want 1: %+v", len(got), got)
	}
	rec := got[0]
	if rec.Path != target || rec.Before != "" || rec.Existed {
		t.Errorf("record = %+v, want a new file at %s", rec, target)
	}
	if rec.After != "hello\n" {
		t.Errorf("After = %q, want %q", rec.After, "hello\n")
	}
}

// TestSaveAsOverAnExistingFileReportsItsOldContent: the overwritten file is
// what an undo must put back, not an absence.
func TestSaveAsOverAnExistingFileReportsItsOldContent(t *testing.T) {
	dir := t.TempDir()
	target := writeTemp(t, dir, "existing.txt", "was here\n")

	m := New()
	m.width, m.height = 80, 24
	var got []WriteRecord
	m.OnWrite = func(r WriteRecord) { got = append(got, r) }

	typeStr(m, "hello")
	m = press(m, tea.KeyPressMsg{Code: 's', Mod: tea.ModCtrl})
	m.promptSaveIn = []rune(target)
	m = press(m, tea.KeyPressMsg{Code: tea.KeyEnter})

	if len(got) != 1 {
		t.Fatalf("OnWrite calls = %d, want 1: %+v", len(got), got)
	}
	if got[0].Before != "was here\n" || !got[0].Existed {
		t.Errorf("record = %+v, want Before=%q Existed=true", got[0], "was here\n")
	}
}

// TestASaveThatChangesNothingTouchesNothing: ctrl+s on an unchanged buffer
// must not rewrite the file or grow the journal with a no-op entry.
func TestASaveThatChangesNothingTouchesNothing(t *testing.T) {
	dir := t.TempDir()
	p := writeTemp(t, dir, "same.txt", "same\n")
	before, err := os.Stat(p)
	if err != nil {
		t.Fatal(err)
	}

	m := New(p)
	m.width, m.height = 80, 24
	var got []WriteRecord
	m.OnWrite = func(r WriteRecord) { got = append(got, r) }
	m.saveActive()

	if len(got) != 0 {
		t.Errorf("an unchanged save reported %+v, want nothing", got)
	}
	after, err := os.Stat(p)
	if err != nil {
		t.Fatal(err)
	}
	if !after.ModTime().Equal(before.ModTime()) {
		t.Errorf("an unchanged save rewrote the file: mtime %v -> %v", before.ModTime(), after.ModTime())
	}
}

// TestSaveKeepsCRLF: the editor converts the buffer back to CRLF for a CRLF
// file, and the record carries the bytes that actually went to disk so the
// tally's line count matches.
func TestSaveKeepsCRLF(t *testing.T) {
	dir := t.TempDir()
	p := writeTemp(t, dir, "win.txt", "a\r\nb\r\n")

	m := New(p)
	m.width, m.height = 80, 24
	var got []WriteRecord
	m.OnWrite = func(r WriteRecord) { got = append(got, r) }

	m.cur().buf.InsertText("x")
	m.saveActive()

	data, _ := os.ReadFile(p)
	if string(data) != "xa\r\nb\r\n" {
		t.Errorf("saved = %q, want CRLF preserved", data)
	}
	if len(got) != 1 || got[0].Before != "a\r\nb\r\n" || got[0].After != "xa\r\nb\r\n" {
		t.Errorf("record = %+v, want CRLF before and after", got)
	}
}

// TestDuplicateTreeEntryReportsTheCreatedFile: "creating files from the tree"
// is the other write route the plan names; duplicating an entry lands in the
// same tally and journal as a ctrl+s.
func TestDuplicateTreeEntryReportsTheCreatedFile(t *testing.T) {
	dir := t.TempDir()
	writeTemp(t, dir, "a.txt", "data\n")

	m := NewEmbedded(dir)
	m.width, m.height = 80, 24
	var got []WriteRecord
	m.OnWrite = func(r WriteRecord) { got = append(got, r) }

	m.duplicateTreeEntry("a.txt")

	target := filepath.Join(dir, "a_copy.txt")
	if len(got) != 1 {
		t.Fatalf("OnWrite calls = %d, want 1: %+v", len(got), got)
	}
	if got[0].Path != target || got[0].After != "data\n" || got[0].Before != "" || got[0].Existed {
		t.Errorf("record = %+v, want a new file at %s", got[0], target)
	}
	if data, err := os.ReadFile(target); err != nil || string(data) != "data\n" {
		t.Errorf("duplicate on disk = %q, %v", data, err)
	}
}

// TestPluginInstallAndUninstallAreReported: the plugin store writes into the
// global plugin directory with os.WriteFile before this; it now goes through
// the same writer and the same hook, and an uninstall is reported as a removal
// with the content to put back.
func TestPluginInstallAndUninstallAreReported(t *testing.T) {
	pdir := filepath.Join(t.TempDir(), "plugins")
	t.Setenv("DMCODE_PLUGIN_DIR", pdir)

	m := New()
	m.width, m.height = 80, 24
	var got []WriteRecord
	m.OnWrite = func(r WriteRecord) { got = append(got, r) }

	src := "return {}\n"
	m.installFromSource("hello.lua", src)
	target := filepath.Join(pdir, "hello.lua")
	if len(got) != 1 {
		t.Fatalf("install OnWrite calls = %d, want 1: %+v", len(got), got)
	}
	if got[0].Path != target || got[0].After != src || got[0].Existed {
		t.Errorf("install record = %+v, want a new file at %s", got[0], target)
	}

	m.uninstallStoreItem("hello.lua")
	if len(got) != 2 {
		t.Fatalf("OnWrite calls after uninstall = %d, want 2: %+v", len(got), got)
	}
	rec := got[1]
	if rec.Path != target || rec.Before != src || rec.After != "" || !rec.Existed {
		t.Errorf("uninstall record = %+v, want removal of %s with Before=%q", rec, target, src)
	}
	if _, err := os.Stat(target); !os.IsNotExist(err) {
		t.Errorf("plugin file still exists after uninstall: %v", err)
	}
}

// TestAWriteIntoAMissingDirectoryFails: the writer never invents a directory
// the caller did not ask for, and no .dmcode-* temporary is left beside the
// failed target.
func TestAWriteIntoAMissingDirectoryFails(t *testing.T) {
	dir := t.TempDir()
	p := writeTemp(t, dir, "a.txt", "a\n")
	m := New(p)
	m.width, m.height = 80, 24
	missing := filepath.Join(dir, "missing", "b.txt")
	if err := m.writeFile(missing, []byte("x")); err == nil {
		t.Fatal("writeFile into a missing directory succeeded")
	}
	entries, _ := os.ReadDir(dir)
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), ".dmcode-") {
			t.Errorf("a failed write left %s behind", e.Name())
		}
	}
}
