package ui

import (
	"bytes"
	"strings"
	"testing"

	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/colorprofile"
	"github.com/charmbracelet/x/ansi"
)

// atProfile renders s the way a terminal with the given colour profile would
// receive it. Styles build truecolor escapes and the writer downsamples them,
// which is why the measurement goes through a writer rather than through
// Render alone — the first attempt at this returned an empty string and would
// have "proved" that every role survives a 16-colour terminal.
func atProfile(p colorprofile.Profile, s string) string {
	var buf bytes.Buffer
	w := &colorprofile.Writer{Forward: &buf, Profile: p}
	_, _ = w.WriteString(s)
	return buf.String()
}

// sgrCode is the parameter list of the first escape sequence: "94" for a bright
// blue foreground, "38;5;105" for a 256-colour one.
func sgrCode(s string) string {
	if !strings.HasPrefix(s, "\x1b[") {
		return ""
	}
	end := strings.IndexByte(s, 'm')
	if end < 0 {
		return ""
	}
	return s[2:end]
}

// TestTheRolesSurviveASixteenColourTerminal is G6's measurement: a 16-colour
// terminal has sixteen slots for eight signal roles, so something has to be
// given up — but which one is a decision, and it has to be the right one.
//
// What is checked here is the pairs whose collapse would change *meaning*: two
// modes that look the same, or a tool call that looks like a passing test. What
// is deliberately not checked: the prompt and a heading share the only
// saturated blue a 16-colour palette has (94), and WORKING and STOPPED share
// its bright red — the words are on screen, and the prompt is bold and barred,
// which is what tells the reader which is which. Trading the truecolor palette
// for a distinction only a 16-colour terminal needs is the wrong direction.
func TestTheRolesSurviveASixteenColourTerminal(t *testing.T) {
	useDarkPalette(t)
	pairs := []struct {
		name string
		a, b string
	}{
		{"two modes", hexBadgeAct, hexBadgePlan},
		{"ACT and AUTO", hexBadgeAct, hexBadgeAuto},
		{"a tool call and a passing check", hexTool, hexSuccess},
		{"a heading and a failure", hexAccent, hexErr},
		{"a hint and a border", hexDim, hexBorder},
	}
	for _, p := range pairs {
		a := sgrCode(atProfile(colorprofile.ANSI, lipgloss.NewStyle().Foreground(lipgloss.Color(p.a)).Render("x")))
		b := sgrCode(atProfile(colorprofile.ANSI, lipgloss.NewStyle().Foreground(lipgloss.Color(p.b)).Render("x")))
		if a == "" || b == "" {
			t.Fatalf("%s: one of the colours produced no escape at all (%q vs %q)", p.name, a, b)
		}
		if a == b {
			t.Errorf("%s are the same colour on a 16-colour terminal (both %q)", p.name, a)
		}
	}
}

// TestAGreyscaleTerminalKeepsTheWords is the other end: when the writer cannot
// paint at all, the text still has to arrive. A palette that degrades into
// missing words is worse than a palette that degrades into one colour.
func TestAGreyscaleTerminalKeepsTheWords(t *testing.T) {
	out := atProfile(colorprofile.ASCII, lipgloss.NewStyle().Foreground(cAccent).Bold(true).Render("готово"))
	if got := ansi.Strip(out); got != "готово" {
		t.Fatalf("the text did not survive a greyscale writer: %q", got)
	}
	if strings.Contains(out, "38;") || strings.Contains(out, "48;") {
		t.Errorf("a greyscale writer still received colour codes: %q", out)
	}
}
