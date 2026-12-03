package ui

// /export — the conversation as one Markdown file.
//
// The rendering lives in internal/export because it is a pure function of what
// the store holds; this file is the two things a terminal adds: the path check
// and the fact that the work happens on a goroutine.

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/dedomorozoff/dmcode/internal/export"
	"github.com/dedomorozoff/dmcode/internal/i18n"
	dmtools "github.com/dedomorozoff/dmcode/internal/tools"
)

// exportDoneMsg carries the outcome of a finished export back to the event
// loop. The document is written inside the command, not in Update: reading the
// store and writing a file are I/O, and either would freeze the interface.
type exportDoneMsg struct {
	// path is workspace-relative, the form the transcript line shows.
	path  string
	turns int
	err   error
}

// exportCmd turns the current conversation into Markdown at path.
func (m *uiModel) exportCmd(arg string) tea.Cmd {
	if m.busy {
		m.statusText = i18n.T("wait for the turn to finish before exporting")
		return nil
	}
	target := strings.TrimSpace(arg)
	if target == "" {
		m.statusText = i18n.T("usage: /export <file.md>")
		return nil
	}
	if m.sessions == nil {
		m.statusText = i18n.T("this session has no session store")
		return nil
	}
	root := dmtools.Root()
	path := target
	if !filepath.IsAbs(path) {
		path = filepath.Join(root, path)
	}
	abs, err := filepath.Abs(path)
	if err != nil {
		m.statusText = i18n.T("could not export: ") + err.Error()
		return nil
	}
	// An export writes into the workspace or not at all. The alternative — any
	// path the user typed — is a command that can put a conversation's contents
	// anywhere on disk, and the one thing the workspace boundary exists to stop.
	rel, err := filepath.Rel(root, abs)
	if root == "" || err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		m.statusText = i18n.T("the export must stay inside the workspace")
		return nil
	}
	id, sessions, model := m.sessionID, m.sessions, m.prov.Model
	shown := filepath.ToSlash(rel)
	return func() tea.Msg {
		tr, err := sessions.FullTranscript(sessionApp, sessionUser, id)
		if err != nil {
			return exportDoneMsg{err: err}
		}
		doc := export.Markdown(tr, export.Options{Model: model, Now: time.Now()})
		if dir := filepath.Dir(abs); dir != "" {
			if err := os.MkdirAll(dir, 0o755); err != nil {
				return exportDoneMsg{err: err}
			}
		}
		// Written plainly, not through the tools' atomic writer: this file is
		// the user's copy of the conversation, not an edit the agent made. The
		// tally and the undo journal belong to the agent's writes, and a rewind
		// that deleted the export would be undoing something nobody asked it to
		// touch.
		if err := os.WriteFile(abs, []byte(doc), 0o644); err != nil {
			return exportDoneMsg{err: err}
		}
		return exportDoneMsg{path: shown, turns: len(tr.Turns)}
	}
}

// exportDone reports one export in the transcript.
func (m *uiModel) exportDone(msg exportDoneMsg) {
	if msg.err != nil {
		m.statusText = i18n.T("could not export: ") + msg.err.Error()
		m.history = append(m.history, line{kindErr, m.statusText})
		m.historyDirty = true
		m.followVP()
		return
	}
	m.statusText = i18n.T("exported to ") + msg.path
	m.history = append(m.history, line{kindSys, fmt.Sprintf(i18n.T("exported %d turns to %s"), msg.turns, msg.path)})
	m.historyDirty = true
	m.followVP()
}
