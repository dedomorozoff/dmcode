package ui

import (
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
)

// A command's name has to end the line or be followed by a space. Without that
// rule CutPrefix matched the name inside a longer word, so a prompt beginning
// "/newer idea" started a new session and one beginning "/themes are…" got the
// /theme usage line instead of reaching the model.
func TestACommandIsNotItsOwnPrefix(t *testing.T) {
	for _, tc := range []struct {
		text string
		name string
		want string
		ok   bool
	}{
		{"/theme", "/theme", "", true},
		{"/theme light", "/theme", "light", true},
		{"/theme   light  ", "/theme", "light", true},
		{"/themes", "/theme", "", false},
		{"/themer light", "/theme", "", false},
		{"/newer idea", "/new", "", false},
		{"/new", "/new", "", true},
		{"/sessions", "/sessions", "", true},
		{"/sessionsx", "/sessions", "", false},
		{" /theme", "/theme", "", false}, // the slash has to start the line
	} {
		got, ok := commandArg(tc.text, tc.name)
		if ok != tc.ok || got != tc.want {
			t.Errorf("commandArg(%q, %q) = (%q, %v), want (%q, %v)",
				tc.text, tc.name, got, ok, tc.want, tc.ok)
		}
	}
}

// The end of it: a prompt that merely starts with a command's letters reaches
// the model. Before commandArg, "/newer idea" reset the session and the text
// went nowhere — the worst of both, because the user's prompt disappeared and
// the conversation they were having was replaced.
func TestAPromptThatStartsWithACommandReachesTheModel(t *testing.T) {
	m := themeModel(t)
	before := m.sessionID

	m.input.SetValue("/newer idea for the parser")
	_, cmd := m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	if cmd == nil {
		t.Fatalf("the prompt was swallowed; status %q", m.statusText)
	}
	if m.sessionID != before {
		t.Error("/newer started a new session")
	}
	var sent []string
	for _, l := range m.history {
		if l.kind == kindUser {
			sent = append(sent, l.text)
		}
	}
	if !strings.Contains(strings.Join(sent, "\n"), "/newer idea for the parser") {
		t.Errorf("the prompt never reached the transcript: %q", sent)
	}
}
