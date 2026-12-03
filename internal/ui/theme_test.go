package ui

import (
	"math"
	"regexp"
	"strconv"
	"strings"
	"testing"

	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/dedomorozoff/dmcode/internal/theme"
)

// useDarkPalette pins the process to the dark palette for one test, and leaves
// it on the dark palette afterwards.
//
// The palette is process-wide state now that /theme can switch it, so a test
// that names hexAccent is reading whichever palette was last in force. Tests
// about *a* palette have to say which one, or they become tests about the order
// the package happened to run in.
func useDarkPalette(t *testing.T) {
	t.Helper()
	if err := theme.SetMode(theme.DarkMode); err != nil {
		t.Fatalf("pin the dark palette: %v", err)
	}
	t.Cleanup(func() {
		_ = theme.SetMode(theme.Auto)
		theme.SetDark(true)
	})
}

// The palette is a set of roles, and this is the test that keeps a "nicer"
// shade from being a shade nobody can read. A text role has to clear 3:1
// against black *and* against white: the terminal's background is not ours to
// choose, so a colour that only works on a dark profile is half a colour.
//
// 3:1 rather than 4.5:1 is deliberate. These are labels and markers, not body
// text — the body is the terminal's own foreground (see
// TestTheReplyUsesTheTerminalsOwnColour), and 4.5:1 on both profiles at once
// leaves a band so narrow that every accent turns brown.
func TestPaletteStaysReadableOnBothProfiles(t *testing.T) {
	useDarkPalette(t)
	roles := map[string]string{
		"accent":   hexAccent,
		"accent 2": hexAccent2,
		"tool":     hexTool,
		"user":     hexUser,
		"error":    hexErr,
		"success":  hexSuccess,
		"warning":  hexWarning,
		"dim":      hexDim,
	}
	black, white := rgb{0, 0, 0}, rgb{255, 255, 255}
	for name, hex := range roles {
		c := mustHex(t, hex)
		for _, bg := range []struct {
			name string
			c    rgb
		}{{"black", black}, {"white", white}} {
			if got := contrastRatio(c, bg.c); got < 3 {
				t.Errorf("%s (%s) on %s: %.2f:1, want at least 3:1", name, hex, bg.name, got)
			}
		}
	}
}

// TestTheReplyUsesTheTerminalsOwnColour pins the one palette decision that is
// invisible until it is wrong: the agent's answer is not painted. A white
// foreground reads well on a dark profile and disappears on a light one, and a
// reply is the last text in the interface that may be unreadable on somebody's
// terminal. Every colour around it is a signal; the body is the signal's
// background.
func TestTheReplyUsesTheTerminalsOwnColour(t *testing.T) {
	if _, ok := styleAgent.GetForeground().(lipgloss.NoColor); !ok {
		t.Fatalf("the reply is painted %#v, want no colour at all", styleAgent.GetForeground())
	}
	if drawn := styleAgent.Render("hello"); strings.Contains(drawn, "[38") {
		t.Errorf("the reply carries a foreground colour: %q", drawn)
	}
}

// TestTheLogoRampKeepsItsWidth measures the two things a gradient over
// pre-formatted art can break: the art is still the art once the escapes are
// stripped, and it is still the same number of cells — the logo is dropped
// whole when it does not fit, so one extra cell from a styling bug would make
// the banner disappear on a terminal that used to hold it.
//
// It also asserts the ramp exists at all. One colour for all six rows is what
// the logo wore before, and it is exactly the difference this feature is.
func TestTheLogoRampKeepsItsWidth(t *testing.T) {
	m := newSessionModel(t)
	m.width = 200
	m.height = 40
	m.history = []line{{kind: kindLogo, text: logo}}
	m.cachedRows = nil
	m.historyDirty = true

	out := m.renderHistory()
	rows := strings.Split(strings.TrimRight(out, "\n"), "\n")
	want := strings.Split(logo, "\n")
	if len(rows) != len(want) {
		t.Fatalf("the logo drew %d rows, want %d", len(rows), len(want))
	}

	colour := regexp.MustCompile(`\x1b\[[0-9;]*38;[0-9;]*m`)
	seen := map[string]bool{}
	indent := strings.Repeat(" ", chatIndent)
	for i, row := range rows {
		if got := plainText(row); got != indent+want[i] {
			t.Errorf("logo row %d reads %q, want %q", i, got, indent+want[i])
		}
		if got, wantW := ansi.StringWidth(row), ansi.StringWidth(want[i])+chatIndent; got != wantW {
			t.Errorf("logo row %d is %d cells wide, want %d", i, got, wantW)
		}
		for _, sgr := range colour.FindAllString(row, -1) {
			seen[sgr] = true
		}
	}
	if len(seen) < 3 {
		t.Errorf("the logo has %d colours over %d rows; a ramp needs more than one", len(seen), len(rows))
	}
}

// TestAnActiveBadgeStandsOffTheBar is the guard on the report "ACT WORKING
// блеклый цвет". A badge is a filled chip, not a word: it has to be found
// without reading it, and both of the roles it used to borrow were *text*
// colours — a forest green and a dark goldenrod chosen to sit on white. Behind
// two letters on a dark band those are smudges, and the status bar said nothing
// at a glance.
//
// Two numbers, each an answer to a different question: luminance says the fill
// is a bright thing rather than a dark one, and the contrast against the band
// says it is a chip on the band rather than a shade of it. READY is deliberately
// not in the list — a quiet chip is the whole point of the resting state.
func TestAnActiveBadgeStandsOffTheBar(t *testing.T) {
	useDarkPalette(t)
	band := mustHex(t, hexBarBg)
	for _, b := range []struct {
		name  string
		style lipgloss.Style
		hex   string
	}{
		{"ACT", styleBadgeAct, hexBadgeAct},
		{"PLAN", styleBadgePlan, hexBadgePlan},
		{"WORKING", styleBadgeBusy, hexBadgeWork},
		{"STOPPED", styleBadgeStop, hexBadgeStop},
	} {
		fill := mustHex(t, b.hex)
		// The constant and the style have to be the same colour: a test that only
		// measured the constant would pass while the badge rendered something
		// else, which is the drift a palette file exists to stop.
		want := "48;2;" + strconv.Itoa(int(fill.r)) + ";" + strconv.Itoa(int(fill.g)) + ";" + strconv.Itoa(int(fill.b))
		if got := backgroundSGR(b.style.Render("x")); !strings.Contains(got, want) {
			t.Errorf("%s renders with %q, want the %s fill (%s)", b.name, got, b.hex, want)
		}
		if l := luminance(fill); l < 0.28 {
			t.Errorf("%s is drawn at luminance %.2f; a chip that dark reads as a word on the bar, not as a badge", b.name, l)
		}
		if r := contrastRatio(fill, band); r < 3 {
			t.Errorf("%s stands at %.1f:1 against the status bar, so it does not read as a chip on it", b.name, r)
		}
		// The letters are black on the fill, which is why the fill has to be the
		// bright half of the pair.
		if r := contrastRatio(fill, rgb{0, 0, 0}); r < 4.5 {
			t.Errorf("%s is %.1f:1 against its own black text", b.name, r)
		}
	}
}

// rgb is the palette in the units the contrast formula wants.
type rgb struct{ r, g, b float64 }

func mustHex(t *testing.T, s string) rgb {
	t.Helper()
	s = strings.TrimPrefix(s, "#")
	if len(s) != 6 {
		t.Fatalf("%q is not a six-digit hex colour", s)
	}
	parse := func(part string) float64 {
		v, err := strconv.ParseUint(part, 16, 8)
		if err != nil {
			t.Fatalf("%q is not a hex colour: %v", s, err)
		}
		return float64(v)
	}
	return rgb{parse(s[0:2]), parse(s[2:4]), parse(s[4:6])}
}

// channel is one sRGB channel linearised the way WCAG measures luminance.
func channel(v float64) float64 {
	v /= 255
	if v <= 0.03928 {
		return v / 12.92
	}
	return math.Pow((v+0.055)/1.055, 2.4)
}

func luminance(c rgb) float64 {
	return 0.2126*channel(c.r) + 0.7152*channel(c.g) + 0.0722*channel(c.b)
}

func contrastRatio(a, b rgb) float64 {
	hi, lo := luminance(a), luminance(b)
	if lo > hi {
		hi, lo = lo, hi
	}
	return (hi + 0.05) / (lo + 0.05)
}

// sgrPrefix is the first escape sequence of a rendered string: the style's own
// SGR, before any text. Tests use it to ask a style what it paints with instead
// of hard-coding a code the palette owns.
func sgrPrefix(s string) string {
	if !strings.HasPrefix(s, "\x1b[") {
		return ""
	}
	if i := strings.IndexByte(s, 'm'); i >= 0 {
		return s[:i+1]
	}
	return ""
}

// backgroundSGR finds the first sequence that sets a background, with 48 as a
// whole parameter rather than the tail of a longer number.
func backgroundSGR(s string) string {
	re := regexp.MustCompile(`\x1b\[(?:[0-9]+;)*48;[0-9;]*m`)
	return re.FindString(s)
}
