package ui

// The editor writes through the same record as the agent's tools: a file saved
// in the editor shows up in CHANGES and is put back by a rewind. These tests
// drive the embedded editor the way the workspace does — open, type, save — and
// then assert the two records the panel and ctrl+z read.

import (
	"os"
	"path/filepath"
	"testing"

	dmtools "github.com/dedomorozoff/dmcode/internal/tools"
)

func changedEntry(path string) (dmtools.FileChange, bool) {
	for _, f := range dmtools.ChangedFilesDetailed() {
		if f.Path == path {
			return f, true
		}
	}
	return dmtools.FileChange{}, false
}

func TestAnEditorSaveIsCountedAndRewound(t *testing.T) {
	m := newTurnModel(t)
	m.workDir = editorWorkDir(t)
	// The change tally lives in the tools package; point it at the folder the
	// editor is rooted in, the way /cd and startup do.
	t.Chdir(m.workDir)
	if err := dmtools.SetRoot(m.workDir); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = dmtools.SetRoot("") })
	dmtools.ResetChanges()
	t.Cleanup(dmtools.ResetChanges)

	path := filepath.Join(m.workDir, "a.txt")
	if err := os.WriteFile(path, []byte("before\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	_ = m.openEditor()
	if !m.ed.OpenAt(path, 1) {
		t.Fatal("the editor must open the file")
	}
	m.ed.Insert("draft ")
	m.ed.Save()

	if got, _ := os.ReadFile(path); string(got) != "draft before\n" {
		t.Fatalf("saved file = %q, want the edited text", got)
	}
	f, ok := changedEntry(path)
	if !ok {
		t.Fatalf("an editor save is missing from the CHANGES tally: %+v", dmtools.ChangedFilesDetailed())
	}
	if f.Added != 1 || f.Removed != 1 || f.Touched {
		t.Errorf("change entry = %+v, want +1 -1 measured", f)
	}

	// ctrl+z in the chat takes the file back even though no model turn ran:
	// the save is the last thing in the journal, and nothing else can undo it.
	m.rewind()
	if got, _ := os.ReadFile(path); string(got) != "before\n" {
		t.Fatalf("after rewind file = %q, want the pre-save content", got)
	}
	if _, ok := changedEntry(path); ok {
		t.Errorf("the undone save is still in the CHANGES tally: %+v", dmtools.ChangedFilesDetailed())
	}
}

// TestAnEditorSaveUndoesBeforeTheAgentsWriteOrder: a turn wrote the file, then
// the user edited it in the editor and saved. One rewind must roll the file
// back to how the turn found it — the save undone first, then the agent's
// write, not the other way round.
func TestAnEditorSaveUndoesWithTheTurn(t *testing.T) {
	m := newTurnModel(t)
	m.workDir = editorWorkDir(t)
	t.Chdir(m.workDir)
	if err := dmtools.SetRoot(m.workDir); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = dmtools.SetRoot("") })
	dmtools.ResetChanges()
	t.Cleanup(dmtools.ResetChanges)

	path := filepath.Join(m.workDir, "a.txt")
	if err := os.WriteFile(path, []byte("start\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	// The turn wrote the file: same record the tools make.
	dmtools.BeginTurn()
	if err := os.WriteFile(path, []byte("from agent\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	dmtools.RecordChange(path, "start\n", "from agent\n")
	dmtools.RecordWrite(path, "start\n", true)

	_ = m.openEditor()
	if !m.ed.OpenAt(path, 1) {
		t.Fatal("the editor must open the file")
	}
	m.ed.Insert("user ")
	m.ed.Save()
	if got, _ := os.ReadFile(path); string(got) != "user from agent\n" {
		t.Fatalf("after save = %q", got)
	}

	m.rewind()
	if got, _ := os.ReadFile(path); string(got) != "start\n" {
		t.Fatalf("after rewind = %q, want the file as the turn found it", got)
	}
}
