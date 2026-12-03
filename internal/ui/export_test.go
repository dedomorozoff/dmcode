package ui

// /export is the one command that turns the session store back into a document,
// so these tests drive the real dispatch path — the text goes in, enter goes in,
// and a file comes out — rather than calling exportCmd directly. The two ways it
// can be wrong without a test are the ones a user would notice: a file written
// outside the workspace, and a bare /export that guesses a name.

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"

	"github.com/dedomorozoff/dmcode/internal/i18n"
	dmtools "github.com/dedomorozoff/dmcode/internal/tools"
)

// exportModel returns a session model whose workspace is a scratch directory, so
// the boundary check has a root to compare against and no test writes into the
// repository.
func exportModel(t *testing.T) (*uiModel, string) {
	t.Helper()
	dir := t.TempDir()
	prev := dmtools.Root()
	if err := dmtools.SetRoot(dir); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if prev != "" {
			_ = dmtools.SetRoot(prev)
			return
		}
		// SetRoot cannot clear a root; restoring the process directory is the
		// closest the API offers and is what the other ui tests do.
		_ = dmtools.SetRoot("")
	})
	m := newSessionModel(t)
	m.workDir = dir
	return m, dir
}

// TestExportWritesTheConversation drives /export from the prompt and reads the
// file it produced. The document itself is internal/export's test; this one is
// about the command reaching the store and the path it was given.
func TestExportWritesTheConversation(t *testing.T) {
	m, dir := exportModel(t)
	sendTurn(t, m, "make the parser handle CRLF")
	sendTurn(t, m, "and the tests?")

	m.input.SetValue("/export out.md")
	_, cmd := m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	if cmd == nil {
		t.Fatalf("/export produced no work; status %q", m.statusText)
	}
	msg := cmd()
	done, ok := msg.(exportDoneMsg)
	if !ok {
		t.Fatalf("/export produced %T, want exportDoneMsg", msg)
	}
	if done.err != nil {
		t.Fatalf("export failed: %v", done.err)
	}
	m.Update(done)

	b, err := os.ReadFile(filepath.Join(dir, "out.md"))
	if err != nil {
		t.Fatalf("the export wrote no file: %v", err)
	}
	doc := string(b)
	for _, want := range []string{
		"### You", "make the parser handle CRLF",
		"### dmcode", "ответ: make the parser handle CRLF",
		"2 turns",
	} {
		if !strings.Contains(doc, want) {
			t.Errorf("the document does not contain %q:\n%s", want, doc)
		}
	}
	if !strings.Contains(m.statusText, "out.md") {
		t.Errorf("status = %q, want it to name the file", m.statusText)
	}
	if !strings.Contains(m.history[len(m.history)-1].text, "exported 2 turns to out.md") {
		t.Errorf("the transcript does not report the export: %q", m.history[len(m.history)-1].text)
	}
}

// TestBareExportNamesTheFileItNeeds: an export that appears somewhere nobody
// named is a file nobody finds, so bare /export says how to use itself instead
// of guessing a name.
func TestBareExportNamesTheFileItNeeds(t *testing.T) {
	m, dir := exportModel(t)

	m.input.SetValue("/export")
	_, cmd := m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	if cmd != nil {
		t.Error("bare /export started work")
	}
	if !strings.Contains(m.statusText, "usage: /export") {
		t.Errorf("status = %q, want a usage line", m.statusText)
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 0 {
		t.Errorf("bare /export wrote %d entries into the workspace", len(entries))
	}
}

// TestExportRefusesToLeaveTheWorkspace: a command that writes wherever it is
// told is the one thing the workspace boundary exists to stop.
func TestExportRefusesToLeaveTheWorkspace(t *testing.T) {
	m, _ := exportModel(t)
	outside := filepath.Join(t.TempDir(), "leak.md")

	m.input.SetValue("/export " + outside)
	_, cmd := m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	if cmd != nil {
		t.Error("an outside path started work")
	}
	if !strings.Contains(m.statusText, "inside the workspace") {
		t.Errorf("status = %q, want the boundary refusal", m.statusText)
	}
	if _, err := os.Stat(outside); err == nil {
		t.Error("the export wrote outside the workspace")
	}
}

// TestTheExportStringsAreTranslated keeps the command from being the only
// English left in a Russian interface.
func TestTheExportStringsAreTranslated(t *testing.T) {
	restore := i18n.Current()
	t.Cleanup(func() { i18n.Set(restore) })
	i18n.Set(i18n.Russian)

	for _, s := range []string{
		"save the conversation as Markdown (/export <file.md>)",
		"save the conversation as Markdown",
		"wait for the turn to finish before exporting",
		"usage: /export <file.md>",
		"could not export: ",
		"the export must stay inside the workspace",
		"exported to ",
		"exported %d turns to %s",
	} {
		if got := i18n.T(s); got == s {
			t.Errorf("%q has no Russian translation", s)
		}
	}
}
