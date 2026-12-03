package ui

// /rewind has three modes: both, the conversation only, and the files only.
// ctrl+z is the fast "both" and is covered by rewind_test.go; these pin the two
// halves apart, because a mode that quietly did the other half would be a
// rewind that undoes work the user meant to keep.

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	dmtools "github.com/dedomorozoff/dmcode/internal/tools"
)

// writeThroughTool writes a file and tells the journal what it replaced, the
// way a turn does. The record is made through the exported seam rather than
// through the tool: the tool needs a full ADK agent.Context, and a stand-in for
// that would be more code than the thing under test.
func writeThroughTool(t *testing.T, path, before, content string,
) {
	t.Helper()
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	dmtools.RecordWrite(path, before, before != "")
}

// fileTurn is a workspace with a journal, a session model, and one turn that
// wrote a file.
func fileTurn(t *testing.T) (m *uiModel, target string) {
	t.Helper()
	root := t.TempDir()
	if err := dmtools.SetRoot(root); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = dmtools.SetRoot("") })

	m = newSessionModel(t)
	m.bindJournal()

	target = filepath.Join(root, "a.go")
	writeThroughTool(t, target, "", "before\n")
	sendTurn(t, m, "change a.go")
	dmtools.BeginTurn()
	writeThroughTool(t, target, "before\n", "after\n")
	return m, target
}

func runCommand(m *uiModel, text string) tea.Cmd {
	m.input.SetValue(text)
	_, cmd := m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	return cmd
}

func TestRewindFilesLeavesTheConversationAlone(t *testing.T) {
	m, target := fileTurn(t)
	turns := m.turnCount
	prompts := len(m.promptMarks)
	history := len(m.history)

	runCommand(m, "/rewind files")

	if got, _ := os.ReadFile(target); string(got) != "before\n" {
		t.Errorf("the file is %q, want its pre-turn content", got)
	}
	if m.turnCount != turns {
		t.Errorf("the turn counter moved to %d, want %d", m.turnCount, turns)
	}
	if len(m.promptMarks) != prompts {
		t.Error("the prompt mark was taken: a files-only rewind cut the conversation")
	}
	if len(m.history) < history {
		t.Error("the transcript lost rows: a files-only rewind cut the conversation")
	}
	if got := m.input.Value(); got != "" {
		t.Errorf("the input holds %q: the prompt came back on a files-only rewind", got)
	}
}

func TestRewindChatLeavesTheFilesAlone(t *testing.T) {
	m, target := fileTurn(t)

	runCommand(m, "/rewind chat")

	if got, _ := os.ReadFile(target); string(got) != "after\n" {
		t.Errorf("the file is %q, want the turn's own content — a chat rewind took the files", got)
	}
	if got := m.input.Value(); got != "change a.go" {
		t.Errorf("the prompt did not come back: input = %q", got)
	}
	if !dmtools.HasJournal() {
		t.Error("the file journal was consumed by a chat-only rewind")
	}
}

func TestRewindFilesWithNothingRecordedSaysSo(t *testing.T) {
	m := newSessionModel(t)
	m.bindJournal()
	runCommand(m, "/rewind files")
	if !strings.Contains(m.statusText, "no file changes") {
		t.Errorf("status = %q, want it to say there was nothing to undo", m.statusText)
	}
}

func TestRewindWithAnUnknownModePrintsTheUsage(t *testing.T) {
	m, target := fileTurn(t)
	runCommand(m, "/rewind everything")
	if got, _ := os.ReadFile(target); string(got) != "after\n" {
		t.Errorf("an unknown mode touched the file: %q", got)
	}
	if !strings.Contains(m.statusText, "usage: /rewind") {
		t.Errorf("status = %q, want the usage line", m.statusText)
	}
}
