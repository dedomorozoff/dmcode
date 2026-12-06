package ui

// auto_edit_test.go — the mode between "everything runs" and "nothing does".
//
// What is asserted here is the coupling, not the policy: the policy's three
// verdicts are tested in internal/perm against a real decorated tool. These
// tests are about the interface's half of the bargain — that a mode the user
// picked is the mode the policy is in, that no other key quietly leaves it, and
// that the badge cannot claim a question the session is unable to ask.

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/dedomorozoff/dmcode/internal/perm"
)

// autoModel is a model with a real policy loaded from a temp folder, so a mode
// switch can be checked against the thing the tools consult rather than against
// a field the test also reads back.
func autoModel(t *testing.T) (*uiModel, *perm.Set) {
	t.Helper()
	// A yolo set, because a session without one refuses the mode and the tests
	// below switch through yolo on their way out of auto-edit.
	m := yoloModel(t)
	dir := t.TempDir()
	path := filepath.Join(dir, "permissions.json")
	if err := os.WriteFile(path, []byte(`{"rules":[]}`), 0o644); err != nil {
		t.Fatal(err)
	}
	set, err := perm.Load(dir, path)
	if err != nil {
		t.Fatal(err)
	}
	m.policy = set
	return m, set
}

// /mode auto is the door, and the policy is where the mode has to land: a badge
// that says AUTO over a decorator that runs everything is the exact failure a
// mode exists to prevent.
func TestAutoEditModeAsksThePolicyToAsk(t *testing.T) {
	m, set := autoModel(t)
	if set.Posture() != perm.PostureAutonomous {
		t.Fatal("a fresh policy is already asking")
	}

	m.input.SetValue("/mode auto")
	m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})

	if m.mode != modeAuto {
		t.Fatalf("mode is %v, want auto after /mode auto", m.mode)
	}
	if set.Posture() != perm.PostureAutoEdit {
		t.Fatal("the session says AUTO and the policy still runs the shell")
	}
	if _, ok := set.Asks(perm.Shell, "go test ./..."); !ok {
		t.Error("the policy would not ask about a command in auto-edit mode")
	}
	if _, ok := set.Asks(perm.Edit, "main.go"); ok {
		t.Error("auto-edit asks about an edit — files are what it edits freely")
	}
}

// Tab is the plan/act pair and shift+tab is yolo. Auto-edit is neither, so no
// key lands the session in it: a mode whose cost is a question per command has
// to be something the user asked for by name.
func TestNoKeyReachesAutoEdit(t *testing.T) {
	m, set := autoModel(t)
	m.busy = false

	// Tab walks the plan/act pair and shift+tab is yolo, which takes the question
	// away rather than adding one. Neither is a way into auto-edit.
	for _, k := range []tea.KeyPressMsg{{Code: tea.KeyTab}, {Code: tea.KeyTab, Mod: tea.ModShift}} {
		m.Update(k)
		if m.mode == modeAuto {
			t.Fatal("a key press reached auto-edit")
		}
		if set.Posture() == perm.PostureAutoEdit {
			t.Error("a key press turned the posture on")
		}
	}
	// Out of yolo first — the key put us there — and then the command that names
	// it still refuses to hand out the mode whose cost is paid while it runs.
	if m.mode == modeYolo {
		m.toggleYolo()
	}
	m.input.SetValue("/mode yolo")
	m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	if m.mode == modeYolo {
		t.Error("/mode yolo entered yolo")
	}
}

// Leaving the mode takes the question away with it. Every exit is checked,
// because the posture is one field and a path that forgets it leaves the agent
// asking in a mode whose badge says ACT.
func TestLeavingAutoEditStopsAsking(t *testing.T) {
	cases := []struct {
		name  string
		leave func(m *uiModel)
	}{
		{"tab to plan", func(m *uiModel) { m.toggleMode() }},
		{"yolo, which lasts", func(m *uiModel) { m.toggleYolo() }},
		{"/mode act", func(m *uiModel) {
			m.input.SetValue("/mode act")
			m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
		}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			m, set := autoModel(t)
			m.input.SetValue("/mode auto")
			m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
			if set.Posture() != perm.PostureAutoEdit {
				t.Fatal("the fixture did not enter auto-edit")
			}
			c.leave(m)
			if set.Posture() != perm.PostureAutonomous {
				t.Fatalf("after %s the policy still asks", c.name)
			}
		})
	}
}

// Yolo's promise is no questions, so it takes the posture away while it lasts
// and gives it back on the way out — the key returns to the mode it came from,
// and that mode's posture is part of the mode.
func TestYoloSuspendsTheQuestionAndGivesItBack(t *testing.T) {
	m, set := autoModel(t)
	m.input.SetValue("/mode auto")
	m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})

	m.toggleYolo()
	if set.Posture() != perm.PostureAutonomous {
		t.Fatal("yolo kept the policy asking")
	}
	if m.mode != modeYolo {
		t.Fatalf("mode is %v, want yolo", m.mode)
	}
	m.toggleYolo()
	if m.mode != modeAuto {
		t.Fatalf("shift+tab came back to %v, want auto", m.mode)
	}
	if set.Posture() != perm.PostureAutoEdit {
		t.Fatal("coming back to auto-edit did not restore the question")
	}
}

// The badge is the mode's whole report in the status bar, so AUTO has to be
// legible and distinct from the other three.
func TestTheAutoBadgeIsItsOwnColour(t *testing.T) {
	useDarkPalette(t)
	m, _ := autoModel(t)
	m.input.SetValue("/mode auto")
	m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})

	badge := ansi.Strip(m.modeBadge())
	if !strings.Contains(badge, "AUTO") {
		t.Fatalf("the badge reads %q", badge)
	}
	rendered := m.modeBadge()
	for _, other := range []string{styleBadgeAct.Render("x"), styleBadgePlan.Render("x"), styleBadgeYolo.Render("x")} {
		if sgrPrefix(rendered) == sgrPrefix(other) {
			t.Fatalf("AUTO is drawn in the same colour as another badge: %q", sgrPrefix(rendered))
		}
	}
}

// A session with no policy has nothing that can ask. The mode is refused rather
// than shown as a badge over an agent that will run everything.
func TestAutoEditWithoutAPolicyIsRefused(t *testing.T) {
	m := modeModel(t)
	m.input.SetValue("/mode auto")
	m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	if m.mode == modeAuto {
		t.Fatal("auto-edit was entered with no policy to carry it")
	}
	if !strings.Contains(m.statusText, "unavailable") {
		t.Errorf("the refusal does not say why: %q", m.statusText)
	}
}

// A rule with effect "ask" asks in every mode — it is the user's own decision,
// and a mode switch is not permission to ignore a file the user wrote.
func TestAnAskRuleAsksInActModeToo(t *testing.T) {
	m, set := autoModel(t)
	m.mode = modeAct
	if _, ok := set.Asks(perm.Shell, "git push --force"); ok {
		t.Fatal("a rule was already asking before it was written")
	}
	// The file a user writes is loaded by main at startup; here the rule is
	// added to the same set the wrapper holds.
	loaded, err := perm.Load("", writeRules(t, `{"rules":[{"action":"shell","resource":"git push*","effect":"ask"}]}`))
	if err != nil {
		t.Fatal(err)
	}
	if res, ok := loaded.Asks(perm.Shell, "git push --force"); !ok || res == "" {
		t.Fatal("a deny-everything act session did not ask about the rule's command")
	}
}

func writeRules(t *testing.T, body string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "permissions.json")
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	return path
}
