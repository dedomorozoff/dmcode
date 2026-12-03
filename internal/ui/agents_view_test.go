package ui

import (
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"

	"github.com/dedomorozoff/dmcode/internal/config"
)

// enterSlash types a command into the prompt and presses enter, the way a user
// reaches it.
func enterSlash(t *testing.T, m *uiModel, text string) tea.Cmd {
	t.Helper()
	m.input.SetValue(text)
	_, cmd := m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	return cmd
}

// TestAgentsListsTheDefinitions: the command a user reaches for after writing
// an agent file has to show that file, with the things that decide whether the
// model can use it — its mode, its model and the tools it narrows to.
func TestAgentsListsTheDefinitions(t *testing.T) {
	m := InitialModel(nil, nil, config.Provider{}, nil, nil, nil)
	m.agentLines = []string{"reviewer — Reviewer · subagent · model gpt-4o · read_file, grep — Reads a change"}
	if cmd := enterSlash(t, m, "/agents"); cmd != nil {
		t.Fatal("/agents returned a command; a list is a transcript line, not a turn")
	}
	found := false
	for _, l := range m.history {
		if l.kind == kindSys && strings.Contains(l.text, "reviewer — Reviewer") {
			found = true
		}
	}
	if !found {
		t.Errorf("the definition was not listed: %v", m.history)
	}
}

// TestAgentsWithNothingDefinedSaysHowToDefineOne: an empty list is
// indistinguishable from a broken command, so the empty answer names the folder.
func TestAgentsWithNothingDefinedSaysHowToDefineOne(t *testing.T) {
	m := InitialModel(nil, nil, config.Provider{}, nil, nil, nil)
	enterSlash(t, m, "/agents")
	last := m.history[len(m.history)-1]
	if !strings.Contains(last.text, ".dmcode/agents") {
		t.Errorf("last line = %q, want it to name the folder", last.text)
	}
}
