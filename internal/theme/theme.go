// Package theme is the palette both halves of dmcode draw with: the chat
// (internal/ui) and the editor (internal/editor).
//
// It exists because the editor could not import internal/ui — the dependency
// runs the other way — so the editor kept its own ANSI indices: greys 240/253,
// a cyan directory, an orange icon, a blue status chip. Switching between the
// chat and the editor changed the hue family, and two palettes in one program
// is a program that looks assembled rather than designed. A package below both
// is the only place the two can share one set of pigments without a cycle.
//
// Three rules, and they are the same three the chat has always had:
//
//   - **Roles, not colours.** Accent, Dim, Border, Err, Success — a call site
//     names what a thing *is*. The hex values live here and nowhere else; a
//     second file with its own copy is how "accent" becomes three violets.
//   - **Every role's bar is the profile it was written for.** The dark palette
//     is mid-tone on purpose: each text role keeps 3:1 against black *and*
//     against white, because a dark palette is often used on a light terminal
//     by someone who has not switched yet. The light palette is *not* the same
//     palette brightened — it is darker inks chosen to clear 4.5:1 against
//     white, which a mid-tone cannot do. That is the difference between a theme
//     and a compromise, and it is measured, not asserted:
//     TestPaletteStaysReadableOnBothProfiles and TestTheLightPaletteIsDarker.
//   - **A fill is not a text colour.** A badge or a selection is read as a
//     shape, not as letters, so its background may be far brighter than any
//     text role would dare to be. Those live in the Palette as their own
//     fields — brightening a badge must not touch the colour a diff line is
//     written in.
//
// A mode is one of auto, dark, light. Auto follows the terminal's own
// background, which the interface asks for once and then reports through
// SetDark; until an answer arrives the dark palette is shown, because that is
// the look the program had before the choice existed.
package theme

import (
	"image/color"
	"os"
	"strings"
	"sync"

	"charm.land/lipgloss/v2"

	"github.com/dedomorozoff/dmcode/internal/settings"
)

// Mode is which palette the interface should draw with.
type Mode string

const (
	// Auto follows the terminal's background colour.
	Auto Mode = "auto"
	// DarkMode always draws the dark palette, even on a light terminal.
	DarkMode Mode = "dark"
	// LightMode always draws the light palette.
	LightMode Mode = "light"
)

// Modes is the selectable list in menu order.
var Modes = []Mode{Auto, DarkMode, LightMode}

// Parse maps a user- or env-supplied name onto a Mode. Anything unrecognised
// falls back to Auto, which is the documented default.
func Parse(s string) (Mode, bool) {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "", "auto", "terminal":
		return Auto, true
	case "dark", "тёмная", "темная":
		return DarkMode, true
	case "light", "светлая":
		return LightMode, true
	}
	return Auto, false
}

// Palette is one complete set of pigments: every role the two halves draw with,
// as hex strings. A zero Ink means "the terminal's own foreground", which is not
// a colour and is carried beside the palette rather than inside it.
type Palette struct {
	// Text roles. Each one is a signal carried by letters and has to be
	// legible against the background its palette was written for.
	Accent     string // headings, section labels, the brand's start
	Accent2    string // the brand's end, the version, a second heading level
	BrandEnd   string // the last stop of the logo ramp
	Tool       string // a tool call, and a citation in a reply
	User       string // the prompt the user typed
	Err        string // a refusal, a failed command, a removed line
	Success    string // an added line, a passing check
	Warning    string // emphasis inside a reply, a modified file
	Dim        string // hints, tool output, a line number, blame
	Border     string // the chat panel's frame and every dialog's
	BorderSoft string // the sidebar, the top bar, the editor's frame
	BorderHi   string // the input box: the one frame that is a target

	// The status band. Its text sits on BarBg, so BarFg is checked against the
	// band and not against the terminal.
	BarBg string
	BarFg string

	// Fills. Read as shapes, so they may be much brighter than a text role; the
	// text on them is always black, which is why they are checked for contrast
	// against black and not against the terminal.
	BadgeQuiet string
	BadgeAct   string
	BadgePlan  string
	BadgeAuto  string
	BadgeWork  string
	BadgeStop  string

	// Row washes under syntax-coloured code.
	DiffAddBg string
	DiffDelBg string
	DiffModBg string

	// Chrome surfaces: the editor's active pane, a selection, a search hit.
	Surface string
	Select  string
	Match   string
	MatchHi string
}

// DarkPalette is dmcode's own look, and the default. The values are mid-tone by
// design: they hold 3:1 against black and against white, so the program is
// readable on a light terminal even before the light palette is chosen.
var DarkPalette = Palette{
	Accent:     "#8E7BFF",
	Accent2:    "#D96BC4",
	BrandEnd:   "#E0508F",
	Tool:       "#0E9E9E",
	User:       "#2E8BFF",
	Err:        "#E0506E",
	Success:    "#1F9E5A",
	Warning:    "#B8860B",
	Dim:        "#7C7590",
	Border:     "#6B6390",
	BorderSoft: "#565073",
	BorderHi:   "#7E6BE0",
	BarBg:      "#2A2342",
	BarFg:      "#CFC7E6",
	BadgeQuiet: "#37305A",
	BadgeAct:   "#28C76F",
	BadgePlan:  "#17C3D6",
	// AUTO sits between ACT and YOLO in what it permits, so it is the one fill
	// that is neither: a violet, which is the accent family the rest of the
	// chrome is drawn in.
	BadgeAuto: "#A66BFF",
	BadgeWork: "#FFB020",
	BadgeStop: "#FF5C7A",
	DiffAddBg: "#123322",
	DiffDelBg: "#3A1622",
	DiffModBg: "#3A3218",
	Surface:   "#241E38",
	Select:    "#4A3E86",
	Match:     "#B8860B",
	MatchHi:   "#E8C547",
}

// LightPalette is the same roles as darker inks: each text role clears 4.5:1
// against white, which is the bar body-adjacent text has to meet, and which no
// mid-tone can. The fills stay bright — a chip is a shape — but the washes and
// surfaces are flipped to tints, because a dark wash on a light page reads as a
// hole rather than as a mark.
var LightPalette = Palette{
	Accent:     "#5A3FD0",
	Accent2:    "#A82F86",
	BrandEnd:   "#B8275F",
	Tool:       "#0B6E63",
	User:       "#1A56C4",
	Err:        "#B3253F",
	Success:    "#0F6B3C",
	Warning:    "#7A5A00",
	Dim:        "#584F6E",
	Border:     "#8E86AB",
	BorderSoft: "#A79FBE",
	BorderHi:   "#5F49C8",
	BarBg:      "#E2DDF0",
	BarFg:      "#2E2846",
	BadgeQuiet: "#CFC8E2",
	BadgeAct:   "#1FA95C",
	BadgePlan:  "#1098A8",
	BadgeAuto:  "#8A4FD8",
	BadgeWork:  "#D99400",
	BadgeStop:  "#D93F5C",
	DiffAddBg:  "#DDF2E3",
	DiffDelBg:  "#FBE0E5",
	DiffModBg:  "#FBF0D4",
	Surface:    "#F1EDFA",
	Select:     "#C9BEF0",
	Match:      "#F0D48A",
	MatchHi:    "#F5C542",
}

var (
	mu     sync.RWMutex
	mode   = Auto
	active = DarkPalette
	// dark is the last answer to "is the terminal dark", so a switch back to
	// Auto does not have to wait for a second reply.
	dark     = true
	onChange []func()
)

// Init picks the mode at startup: DMCODE_THEME if set, otherwise the persisted
// choice, otherwise Auto. It does not know the terminal's background yet — the
// interface asks, and answers through SetDark.
func Init() {
	if v := os.Getenv("DMCODE_THEME"); v != "" {
		if m, ok := Parse(v); ok {
			setModeNoSave(m)
			return
		}
	}
	if s, err := settings.Load(); err == nil && s.Theme != "" {
		if m, ok := Parse(s.Theme); ok {
			setModeNoSave(m)
		}
	}
}

// ActiveMode reports the mode in force.
func ActiveMode() Mode {
	mu.RLock()
	defer mu.RUnlock()
	return mode
}

// Active reports the palette in force.
func Active() Palette {
	mu.RLock()
	defer mu.RUnlock()
	return active
}

// SetDark records what the terminal's background turned out to be. Under Auto
// it switches the palette; under an explicit choice it changes nothing, because
// a user who asked for the dark palette on a light terminal meant it.
func SetDark(isDark bool) bool {
	mu.Lock()
	dark = isDark
	changed := false
	if mode == Auto {
		want := paletteFor(isDark)
		if want != active {
			active = want
			changed = true
		}
	}
	fns := append([]func(){}, onChange...)
	mu.Unlock()
	if changed {
		apply()
		for _, fn := range fns {
			fn()
		}
	}
	return changed
}

// SetMode switches the mode, applies it, persists it and reports whether the
// file could be written — a read-only home directory should not stop the switch
// from taking effect for this session.
func SetMode(m Mode) error {
	mu.Lock()
	mode = m
	want := paletteFor(dark)
	if m == DarkMode {
		want = DarkPalette
	}
	if m == LightMode {
		want = LightPalette
	}
	active = want
	fns := append([]func(){}, onChange...)
	mu.Unlock()

	apply()
	for _, fn := range fns {
		fn()
	}
	os.Setenv("DMCODE_THEME", string(m))
	return settings.Update(func(s *settings.S) {
		s.Theme = string(m)
	})
}

// setModeNoSave is SetMode for startup, where the value has just been read from
// the file being written.
func setModeNoSave(m Mode) {
	mu.Lock()
	mode = m
	active = paletteFor(dark)
	if m == DarkMode {
		active = DarkPalette
	}
	if m == LightMode {
		active = LightPalette
	}
	mu.Unlock()
	apply()
}

func paletteFor(isDark bool) Palette {
	if isDark {
		return DarkPalette
	}
	return LightPalette
}

// OnChange registers a function to run after the palette changes. The two
// halves of the interface each rebuild their styles through it, which is what
// keeps a switch from needing a restart — and, more importantly, from leaving
// one half on the old palette.
func OnChange(fn func()) {
	mu.Lock()
	onChange = append(onChange, fn)
	mu.Unlock()
}

// The same palette as lipgloss values, re-derived on every switch. A call site
// that draws with one of these is reading the *current* palette; a style that
// captured one at init is reading the palette of the moment it was built, which
// is why every style has to be rebuilt through OnChange.
var (
	CAccent     color.Color
	CAccent2    color.Color
	CBrandEnd   color.Color
	CTool       color.Color
	CUser       color.Color
	CErr        color.Color
	CSuccess    color.Color
	CWarning    color.Color
	CDim        color.Color
	CBorder     color.Color
	CBorderSoft color.Color
	CBorderHi   color.Color

	CBarBg color.Color
	CBarFg color.Color

	CBadgeQuiet color.Color
	CBadgeAct   color.Color
	CBadgePlan  color.Color
	CBadgeAuto  color.Color
	CBadgeWork  color.Color
	CBadgeStop  color.Color

	CDiffAddBg color.Color
	CDiffDelBg color.Color
	CDiffModBg color.Color

	CSurface color.Color
	CSelect  color.Color
	CMatch   color.Color
	CMatchHi color.Color
)

// CInk is the terminal's own foreground. It is not a colour and that is the
// point: body text — a reply, a file name, a line of code — has to be readable
// on a profile nobody chose for it, and the terminal's default is the only
// foreground with that property.
var CInk = lipgloss.NoColor{}

// apply re-derives the lipgloss values from the active palette. It is called
// with mu released: the values are read by rendering code, and holding the lock
// across a redraw would serialise frames behind a colour switch.
func apply() {
	p := Active()
	CAccent = lipgloss.Color(p.Accent)
	CAccent2 = lipgloss.Color(p.Accent2)
	CBrandEnd = lipgloss.Color(p.BrandEnd)
	CTool = lipgloss.Color(p.Tool)
	CUser = lipgloss.Color(p.User)
	CErr = lipgloss.Color(p.Err)
	CSuccess = lipgloss.Color(p.Success)
	CWarning = lipgloss.Color(p.Warning)
	CDim = lipgloss.Color(p.Dim)
	CBorder = lipgloss.Color(p.Border)
	CBorderSoft = lipgloss.Color(p.BorderSoft)
	CBorderHi = lipgloss.Color(p.BorderHi)

	CBarBg = lipgloss.Color(p.BarBg)
	CBarFg = lipgloss.Color(p.BarFg)

	CBadgeQuiet = lipgloss.Color(p.BadgeQuiet)
	CBadgeAct = lipgloss.Color(p.BadgeAct)
	CBadgePlan = lipgloss.Color(p.BadgePlan)
	CBadgeAuto = lipgloss.Color(p.BadgeAuto)
	CBadgeWork = lipgloss.Color(p.BadgeWork)
	CBadgeStop = lipgloss.Color(p.BadgeStop)

	CDiffAddBg = lipgloss.Color(p.DiffAddBg)
	CDiffDelBg = lipgloss.Color(p.DiffDelBg)
	CDiffModBg = lipgloss.Color(p.DiffModBg)

	CSurface = lipgloss.Color(p.Surface)
	CSelect = lipgloss.Color(p.Select)
	CMatch = lipgloss.Color(p.Match)
	CMatchHi = lipgloss.Color(p.MatchHi)
}

func init() { apply() }
