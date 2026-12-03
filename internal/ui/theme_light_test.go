package ui

import (
	"testing"

	"github.com/dedomorozoff/dmcode/internal/theme"
)

// The light palette is not the dark one brightened: it is darker inks, because
// that is what a light profile needs. This is the test that keeps a later
// "make it prettier" edit from quietly turning it back into a compromise — a
// mid-tone that clears 3:1 on both profiles cannot clear 4.5:1 on white, and
// 4.5:1 on white is the whole reason the second palette exists.
func TestTheLightPaletteIsDarkerThanTheDarkOne(t *testing.T) {
	p := theme.LightPalette
	roles := map[string]string{
		"accent":   p.Accent,
		"accent 2": p.Accent2,
		"tool":     p.Tool,
		"user":     p.User,
		"error":    p.Err,
		"success":  p.Success,
		"warning":  p.Warning,
		"dim":      p.Dim,
	}
	white := rgb{255, 255, 255}
	dark := map[string]string{
		"accent":   theme.DarkPalette.Accent,
		"accent 2": theme.DarkPalette.Accent2,
		"tool":     theme.DarkPalette.Tool,
		"user":     theme.DarkPalette.User,
		"error":    theme.DarkPalette.Err,
		"success":  theme.DarkPalette.Success,
		"warning":  theme.DarkPalette.Warning,
		"dim":      theme.DarkPalette.Dim,
	}
	for name, hex := range roles {
		c := mustHex(t, hex)
		if got := contrastRatio(c, white); got < 4.5 {
			t.Errorf("%s (%s) on white: %.2f:1, want at least 4.5:1 — the light palette is darker inks, not mid-tones", name, hex, got)
		}
		// "Darker" is the claim, so it is what is measured: the light role has
		// to sit below its dark counterpart in luminance. A light palette that
		// cleared 4.5:1 by accident of hue while being the same brightness would
		// pass the ratio and still read as a mid-tone wash on a white page.
		if l, d := luminance(c), luminance(mustHex(t, dark[name])); l >= d {
			t.Errorf("%s: light luminance %.3f is not below the dark palette's %.3f", name, l, d)
		}
	}
}

// The band is a fill, not a text role: what has to be measured is the band's
// own text against the band, and the band against the terminal. A light
// palette whose band stayed dark would look like a dark theme with the text
// repainted.
func TestTheLightBandCarriesItsOwnInk(t *testing.T) {
	p := theme.LightPalette
	band := mustHex(t, p.BarBg)
	if got := contrastRatio(band, rgb{255, 255, 255}); got > 2 {
		t.Errorf("the light band (%s) is too dark for a light page: %.2f:1 against white", p.BarBg, got)
	}
	if got := contrastRatio(mustHex(t, p.BarFg), band); got < 4.5 {
		t.Errorf("the band's text (%s) on the band (%s): %.2f:1, want at least 4.5:1", p.BarFg, p.BarBg, got)
	}
}

// A switch has to reach every style, not only the ones the frame happens to
// rebuild: a heading built once at init is a heading that keeps the palette of
// the moment the program started, and the reply would stay dark-on-dark after
// /theme light while the chrome around it turned.
func TestASwitchRepaintsTheChat(t *testing.T) {
	restore := theme.ActiveMode()
	t.Cleanup(func() { _ = theme.SetMode(restore) })

	if err := theme.SetMode(theme.LightMode); err != nil {
		t.Fatalf("SetMode(light): %v", err)
	}
	if got, want := hexAccent, theme.LightPalette.Accent; got != want {
		t.Errorf("hexAccent = %q after the switch, want the light palette's %q", got, want)
	}
	if got, want := styleHeader.GetForeground(), theme.CAccent; got != want {
		t.Errorf("a heading is still drawn in %v, want %v", got, want)
	}
	if got, want := styleH1.GetForeground(), theme.CAccent; got != want {
		t.Errorf("a markdown heading is still drawn in %v, want %v — the reply kept the old palette", got, want)
	}
	if got, want := styleBadgeAct.GetBackground(), theme.CBadgeAct; got != want {
		t.Errorf("the ACT badge is still drawn on %v, want %v", got, want)
	}

	if err := theme.SetMode(theme.DarkMode); err != nil {
		t.Fatalf("SetMode(dark): %v", err)
	}
	if got, want := hexAccent, theme.DarkPalette.Accent; got != want {
		t.Errorf("hexAccent = %q after switching back, want %q", got, want)
	}
}

// Auto follows the terminal, and only auto does. A user who asked for the dark
// palette on a light terminal meant it; the answer to "what colour is your
// background" must not overrule them.
func TestOnlyAutoFollowsTheTerminalBackground(t *testing.T) {
	restore := theme.ActiveMode()
	t.Cleanup(func() { _ = theme.SetMode(restore) })

	if err := theme.SetMode(theme.Auto); err != nil {
		t.Fatalf("SetMode(auto): %v", err)
	}
	theme.SetDark(false)
	if _, isDark := styleStatusBar.GetBackground().(interface {
		RGBA() (uint32, uint32, uint32, uint32)
	}); !isDark {
		t.Fatal("the status band lost its colour")
	}
	if got, want := hexAccent, theme.LightPalette.Accent; got != want {
		t.Errorf("auto on a light terminal drew %q, want the light accent %q", got, want)
	}

	if err := theme.SetMode(theme.DarkMode); err != nil {
		t.Fatalf("SetMode(dark): %v", err)
	}
	if changed := theme.SetDark(false); changed {
		t.Error("an explicit dark choice was overruled by the terminal's background")
	}
	if got, want := hexAccent, theme.DarkPalette.Accent; got != want {
		t.Errorf("hexAccent = %q, want %q — the terminal overruled a deliberate choice", got, want)
	}
}
