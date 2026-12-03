package ui

import (
	"fmt"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"

	"github.com/dedomorozoff/dmcode/internal/theme"
)

// themeModel is a chat sized like a real one, with the palette pinned to dark so
// the assertions below do not depend on what the previous test left behind.
func themeModel(t *testing.T) *uiModel {
	t.Helper()
	useDarkPalette(t)
	m := framedModel(120, 40, "gpt-4o-mini")
	// The shared fixture is frozen mid-turn so the frame shows a spinner and a
	// status line; a command only runs between turns, which is what is under
	// test here.
	m.busy = false
	m.statusText = ""
	// The fixture carries a frozen command list from its own picture. These
	// tests drive the dispatcher, not the list; a real keystroke would have
	// rebuilt it, and with an argument typed it would be empty.
	m.suggest = nil
	m.suggestFor = ""
	return m
}

// /theme with no argument answers instead of guessing. The three modes look the
// same to someone who has never seen the other two, so a bare command that
// switched something would be a command that changed the screen and said
// nothing about it.
func TestBareThemeNamesTheModes(t *testing.T) {
	m := themeModel(t)
	m.input.SetValue("/theme")
	if _, cmd := m.Update(tea.KeyPressMsg{Code: tea.KeyEnter}); cmd != nil {
		// A command here would start a turn: the prompt would be sent to the
		// model, which is exactly what a command must not do.
		t.Fatalf("/theme ran something instead of reporting the mode")
	}
	if !strings.Contains(m.statusText, "auto") || !strings.Contains(m.statusText, "light") {
		t.Errorf("status %q does not show the mode and the syntax", m.statusText)
	}
	if got := theme.ActiveMode(); got != theme.DarkMode {
		t.Errorf("bare /theme changed the mode to %q", got)
	}
}

// /theme light has to reach the palette — the whole feature is that the screen
// is drawn differently afterwards, not that a preference was written.
func TestThemeLightRepaintsTheScreen(t *testing.T) {
	m := themeModel(t)
	m.input.SetValue("/theme light")
	if _, cmd := m.Update(tea.KeyPressMsg{Code: tea.KeyEnter}); cmd != nil {
		t.Fatalf("/theme light started a turn")
	}
	if got := theme.ActiveMode(); got != theme.LightMode {
		t.Fatalf("mode = %q after /theme light; status %q", got, m.statusText)
	}
	if got, want := hexAccent, theme.LightPalette.Accent; got != want {
		t.Errorf("the chat is still drawing the dark accent %q, want %q", got, want)
	}
	// The transcript is cached as finished strings, so the switch has to leave the
	// rows rebuilt in the new palette. A system row is the one thing the fixture
	// is guaranteed to hold and every one of them is drawn in the dim role, so
	// the light dim is the pixel that proves the cache was not reused.
	lightDim := mustHex(t, theme.LightPalette.Dim)
	want := fmt.Sprintf("38;2;%d;%d;%d", int(lightDim.r), int(lightDim.g), int(lightDim.b))
	if drawn := m.renderHistory(); !strings.Contains(drawn, want) {
		t.Errorf("the transcript is still drawn in the previous palette; it does not carry %q", want)
	}
	// The command says what it did, in the transcript, so the change is
	// attributable rather than mysterious.
	var said bool
	for _, l := range m.history {
		if strings.Contains(l.text, "light") && l.kind == kindSys {
			said = true
		}
	}
	if !said {
		t.Error("the switch left no line in the transcript")
	}
}

// A near miss is a prompt, not a silent no-op: "/themes" is a word someone might
// type, and swallowing it would send it nowhere and say nothing.
func TestThemeIsNotMatchedByPrefix(t *testing.T) {
	m := themeModel(t)
	m.input.SetValue("/themes are a kind of thing")
	_, cmd := m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	if cmd == nil {
		t.Fatal("/themes was swallowed by the /theme dispatcher")
	}
	if got := theme.ActiveMode(); got != theme.DarkMode {
		t.Errorf("/themes changed the mode to %q", got)
	}
}

// A bad argument is reported against the syntax rather than applied as
// something else — an unrecognised word must not fall back to auto.
func TestAnUnknownThemeIsRefused(t *testing.T) {
	m := themeModel(t)
	m.input.SetValue("/theme sepia")
	if _, cmd := m.Update(tea.KeyPressMsg{Code: tea.KeyEnter}); cmd != nil {
		t.Fatal("/theme sepia started a turn")
	}
	if got := theme.ActiveMode(); got != theme.DarkMode {
		t.Errorf("an unknown theme switched the mode to %q", got)
	}
	if !strings.Contains(m.statusText, "sepia") {
		t.Errorf("status %q does not name the word that was refused", m.statusText)
	}
}
