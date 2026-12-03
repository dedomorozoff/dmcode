package tools

// The acceptance of stage 3.1 is a rewind after the process is gone. These
// tests are the closest thing to that a unit test can be: the journal is
// emptied from memory the way a restart does, then opened again at the same
// directory, and the undo has nothing but the files on disk to work from.

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// journalIn is a workspace with a journal directory, cleaned up afterwards.
func journalIn(t *testing.T) (root, dir string) {
	t.Helper()
	root = t.TempDir()
	if err := SetRoot(root); err != nil {
		t.Fatal(err)
	}
	dir = filepath.Join(t.TempDir(), "session-1")
	if err := OpenJournal(dir); err != nil {
		t.Fatalf("OpenJournal: %v", err)
	}
	t.Cleanup(func() {
		CloseJournal()
		_ = SetRoot("")
	})
	return root, dir
}

func writeIn(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func readIn(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	return string(data)
}

// TestACheckpointSurvivesARestart is the whole point of the file: a turn from
// two turns ago comes back after the process that made it is gone.
func TestACheckpointSurvivesARestart(t *testing.T) {
	_, dir := journalIn(t)
	target := filepath.Join(Root(), "a.go")
	writeIn(t, target, "v1\n")

	BeginTurn()
	writeFileAtomic(target, []byte("v2\n"))
	BeginTurn()
	writeFileAtomic(target, []byte("v3\n"))

	// A restart: memory is dropped, the directory is all that is left.
	CloseJournal()
	if err := OpenJournal(dir); err != nil {
		t.Fatal(err)
	}
	if !HasJournal() {
		t.Fatal("the journal is empty after reopening: nothing would be rewindable")
	}

	if rep := UndoTurn(); len(rep.Errors) > 0 {
		t.Fatalf("first undo: %v", rep.Errors)
	}
	if got := readIn(t, target); got != "v2\n" {
		t.Errorf("after one undo the file is %q, want v2", got)
	}
	if rep := UndoTurn(); len(rep.Errors) > 0 {
		t.Fatalf("second undo: %v", rep.Errors)
	}
	if got := readIn(t, target); got != "v1\n" {
		t.Errorf("after two undos the file is %q, want v1", got)
	}
	if HasJournal() {
		t.Error("the journal still has groups after both turns were taken back")
	}
}

// TestABigFileSurvivesTheJournal: memsession loses an event whose line is over
// 8 MB, and an inlined snapshot would have the same problem here. The blob is
// why it does not.
func TestABigFileSurvivesTheJournal(t *testing.T) {
	_, dir := journalIn(t)
	target := filepath.Join(Root(), "big.bin")
	before := strings.Repeat("0123456789abcdef", 400*1024) // 6.4 MB
	writeIn(t, target, before)

	BeginTurn()
	writeFileAtomic(target, []byte("small now\n"))

	// The journal line must stay small: the content belongs in the blob, or the
	// file hits the same per-line limit memsession has and the entry is lost.
	info, err := os.Stat(filepath.Join(dir, "journal.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	if info.Size() > 64*1024 {
		t.Errorf("the journal line is %d bytes for a 6 MB file: the content was inlined", info.Size())
	}

	CloseJournal()
	if err := OpenJournal(dir); err != nil {
		t.Fatal(err)
	}
	rep := UndoTurn()
	if len(rep.Errors) > 0 {
		t.Fatalf("undo: %v", rep.Errors)
	}
	if got := readIn(t, target); got != before {
		t.Errorf("the 6 MB content did not survive: %d bytes back, want %d", len(got), len(before))
	}
}

// TestARewindDoesNotJournalItself: the restore writes through the bare writer,
// so a rewind can never become a turn that can be rewound again.
func TestARewindDoesNotJournalItself(t *testing.T) {
	_, dir := journalIn(t)
	target := filepath.Join(Root(), "a.go")
	writeIn(t, target, "one\n")
	BeginTurn()
	writeFileAtomic(target, []byte("two\n"))

	before := journalLineCount(t, dir)
	UndoTurn()
	after := journalLineCount(t, dir)
	if after >= before {
		t.Errorf("the journal has %d lines after the undo, %d before: the rewind journaled itself", after, before)
	}
	// Reopening must not resurrect the undone group.
	CloseJournal()
	if err := OpenJournal(dir); err != nil {
		t.Fatal(err)
	}
	if HasJournal() {
		t.Error("the undone turn came back after a restart")
	}
}

func journalLineCount(t *testing.T, dir string) int {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(dir, "journal.jsonl"))
	if err != nil {
		t.Fatalf("read journal: %v", err)
	}
	n := 0
	for _, l := range splitLines(string(data)) {
		if strings.TrimSpace(l) != "" {
			n++
		}
	}
	return n
}

// TestContentThatWasNotSavedIsReported: a line that names no blob is an entry
// the journal can recognize but not restore. Saying so is the difference
// between an honest rewind and one that leaves a file behind without a word.
func TestContentThatWasNotSavedIsReported(t *testing.T) {
	root, dir := journalIn(t)
	target := filepath.Join(root, "a.go")
	writeIn(t, target, "current\n")

	// A journal written by a process whose blob write failed, or one whose
	// blob was removed: both look like this on disk.
	line := `{"g":1,"k":"write","p":` + quote(target) + `,"b":"missing-blob","e":true}` + "\n"
	if err := os.WriteFile(filepath.Join(dir, "journal.jsonl"), []byte(line), 0o644); err != nil {
		t.Fatal(err)
	}
	CloseJournal()
	if err := OpenJournal(dir); err != nil {
		t.Fatal(err)
	}
	rep := UndoTurn()
	if len(rep.Errors) != 1 {
		t.Fatalf("errors = %v, want one saying the content is gone", rep.Errors)
	}
	if !strings.Contains(rep.Errors[0], "content") {
		t.Errorf("error = %q, want it to name the missing content", rep.Errors[0])
	}
	if got := readIn(t, target); got != "current\n" {
		t.Errorf("the file was touched despite the missing content: %q", got)
	}
}

// quote renders a path as a JSON string without pulling encoding/json into the
// test's expectations.
func quote(s string) string {
	var b strings.Builder
	b.WriteByte('"')
	for _, r := range s {
		if r == '\\' || r == '"' {
			b.WriteByte('\\')
		}
		b.WriteRune(r)
	}
	b.WriteByte('"')
	return b.String()
}

// TestAnOldCheckpointIsCollected: 30 days is the plan's number, and a safety
// net nobody collects is a directory that grows forever.
func TestAnOldCheckpointIsCollected(t *testing.T) {
	root := t.TempDir()
	old := filepath.Join(root, "old-session")
	fresh := filepath.Join(root, "fresh-session")
	for _, d := range []string{old, fresh} {
		if err := os.MkdirAll(filepath.Join(d, "blobs"), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(d, "journal.jsonl"), []byte("{}\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	past := time.Now().Add(-31 * 24 * time.Hour)
	if err := os.Chtimes(filepath.Join(old, "journal.jsonl"), past, past); err != nil {
		t.Fatal(err)
	}
	if err := OpenJournal(fresh); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { CloseJournal() })
	if _, err := os.Stat(old); !os.IsNotExist(err) {
		t.Errorf("a 31-day-old checkpoint was not collected (stat: %v)", err)
	}
	if _, err := os.Stat(fresh); err != nil {
		t.Errorf("the checkpoint being opened was collected: %v", err)
	}
}

// TestTheJournalIsBounded: a session that runs for a week must not turn every
// write into a rewrite of its whole history.
func TestTheJournalIsBounded(t *testing.T) {
	root, _ := journalIn(t)
	target := filepath.Join(root, "a.go")
	for i := 0; i < checkpointMaxGroups+5; i++ {
		writeIn(t, target, "x\n")
		BeginTurn()
		writeFileAtomic(target, []byte(strings.Repeat("y", i+1)))
	}
	undoJournal.mu.Lock()
	n := len(undoJournal.groups)
	undoJournal.mu.Unlock()
	if n > checkpointMaxGroups {
		t.Errorf("the journal holds %d groups, want at most %d", n, checkpointMaxGroups)
	}
}

// TestUnreferencedBlobsAreCollected: trimming groups must not leave their
// content behind — the blobs are the part that grows.
func TestUnreferencedBlobsAreCollected(t *testing.T) {
	_, dir := journalIn(t)
	target := filepath.Join(Root(), "a.go")
	writeIn(t, target, "one\n")
	BeginTurn()
	writeFileAtomic(target, []byte("two\n"))
	UndoTurn()

	entries, err := os.ReadDir(filepath.Join(dir, "blobs"))
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 0 {
		t.Errorf("%d blobs remain after the only group referencing them was undone", len(entries))
	}
}

// TestJournalDirForStaysInItsFolder: the id can arrive from a flag, so it is a
// path component that has to be cleaned rather than trusted.
func TestJournalDirForStaysInItsFolder(t *testing.T) {
	t.Setenv("DMCODE_CHECKPOINTS_DIR", filepath.Join(t.TempDir(), "cp"))
	dir := JournalDirFor("../../etc")
	if strings.Contains(dir, "..") {
		t.Errorf("JournalDirFor kept a traversal: %q", dir)
	}
	if filepath.Dir(dir) != filepath.Join(os.Getenv("DMCODE_CHECKPOINTS_DIR")) {
		t.Errorf("JournalDirFor = %q, want it inside the checkpoints root", dir)
	}
}
