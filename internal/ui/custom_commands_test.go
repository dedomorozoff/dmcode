package ui

import (
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"

	"github.com/dedomorozoff/dmcode/internal/commands"
	"github.com/dedomorozoff/dmcode/internal/config"
)

// commandModel is a chat with one workspace command loaded and nothing else.
func commandModel(t *testing.T, body string) *uiModel {
	t.Helper()
	m := InitialModel(nil, nil, config.Provider{}, nil, nil, nil)
	c := commands.Command{ID: "review", Description: "Review a change", ArgumentHint: "<path>", Body: body}
	m.custom = CustomCommands{Catalog: commands.Catalog{Commands: []commands.Command{c}}}
	m.input.Focus()
	return m
}

func TestAWorkspaceCommandIsOffered(t *testing.T) {
	// A command that runs but is not offered is a command nobody finds — the
	// rule §1 states for /debug, applied to the user's own files.
	m := commandModel(t, "Review $ARGUMENTS.")
	var found *command
	all := m.commands()
	for i := range all {
		if all[i].name == "review" {
			found = &all[i]
		}
	}
	if found == nil {
		t.Fatalf("/review is not offered: %v", m.commands())
	}
	if !found.takesArg {
		t.Error("a command with an argument-hint must complete into the prompt, not run bare")
	}
	if !strings.Contains(found.desc, "<path>") {
		t.Errorf("desc = %q, want the argument hint", found.desc)
	}
}

func TestABuiltinIsNotShadowed(t *testing.T) {
	m := InitialModel(nil, nil, config.Provider{}, nil, nil, nil)
	m.custom = CustomCommands{Catalog: commands.Catalog{Commands: []commands.Command{
		{ID: "quit", Body: "do not quit"},
	}}}
	n := 0
	for _, c := range m.commands() {
		if c.name == "quit" {
			n++
		}
	}
	if n != 1 {
		t.Errorf("/quit is offered %d times, want the built-in only", n)
	}
	if _, _, ok := m.customCommand("/quit now"); ok {
		t.Error("a command file captured /quit")
	}
}

func TestACommandWithAnArgumentIsSplitAndExpanded(t *testing.T) {
	m := commandModel(t, "Review $1 and $2.")
	c, args, ok := m.customCommand("/review a.go b.go")
	if !ok || c.ID != "review" || args != "a.go b.go" {
		t.Fatalf("customCommand = %v, %q, %v", c.ID, args, ok)
	}
	prompt, _, err := c.Expand(t.Context(), args, commands.Env{})
	if err != nil {
		t.Fatal(err)
	}
	if strings.TrimSpace(prompt) != "Review a.go and b.go." {
		t.Errorf("prompt = %q", prompt)
	}
}

func TestAnUnknownSlashWordIsStillAChatLine(t *testing.T) {
	m := commandModel(t, "body")
	if _, _, ok := m.customCommand("/etc/hosts is wrong"); ok {
		t.Error("a path was taken for a command")
	}
}

func TestACommandThatCannotExpandIsALineNotATurn(t *testing.T) {
	// `!`cmd`` without allowed-tools is the acceptance case from the plan: the
	// refusal has to be visible and nothing may be sent to the model.
	m := commandModel(t, "Diff: !`git diff`")
	msg := m.expandCommand(m.custom.Catalog.Commands[0], "")().(commandExpandedMsg)
	if msg.err == nil {
		t.Fatal("a shell substitution expanded without allowed-tools")
	}
	_, cmd := m.Update(msg)
	if cmd != nil {
		// A turn would come back as a command; a line comes back as nil.
		if _, isTurn := cmd().(turnDoneMsg); isTurn {
			t.Fatal("a failed expansion started a turn")
		}
	}
	if m.busy {
		t.Error("the chat is busy after a command that never expanded")
	}
	last := m.history[len(m.history)-1]
	if last.kind != kindSys || !strings.Contains(last.text, "/review:") {
		t.Errorf("last line = %+v, want a note about /review", last)
	}
}

func TestAnExpandedCommandBecomesATurn(t *testing.T) {
	// The message a command's goroutine sends back is the prompt the user would
	// have typed: it lands in the transcript as their line and the turn starts.
	// The command the handler returns is not run here — it needs a runner — but
	// the bookkeeping in front of it is the whole of what makes the turn look
	// like a typed one.
	m := commandModel(t, "body")
	_, cmd := m.Update(commandExpandedMsg{name: "review", prompt: "Review a.go.", notes: []string{"ran \"git diff\""}})
	if cmd == nil {
		t.Fatal("an expanded command did not start a turn")
	}
	if !m.busy {
		t.Error("the chat is not busy after a command started a turn")
	}
	user := ""
	for _, l := range m.history {
		if l.kind == kindUser {
			user = l.text
		}
	}
	if user != "Review a.go." {
		t.Errorf("the user line is %q, want the expanded prompt", user)
	}
	if len(m.promptMarks) == 0 || m.promptMarks[len(m.promptMarks)-1].text != "Review a.go." {
		t.Error("the prompt mark does not carry the expanded prompt: a rewind would not find it")
	}
}

func TestEnterOnAnArgumentCommandCompletesThePrompt(t *testing.T) {
	// The rule the built-in /image already follows: enter on a row that needs
	// an argument fills the prompt in rather than running it with nothing.
	m := commandModel(t, "Review $ARGUMENTS.")
	m.input.SetValue("/rev")
	m.updateSuggest()
	m.moveSuggest(1)
	_, cmd := m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	if cmd != nil {
		t.Error("enter ran the command instead of completing it")
	}
	if got := m.input.Value(); got != "/review " {
		t.Errorf("input = %q, want %q", got, "/review ")
	}
}
