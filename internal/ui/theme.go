package ui

import (
	"image/color"
	"strings"

	"charm.land/lipgloss/v2"

	"github.com/dedomorozoff/dmcode/internal/theme"
)

// The pigments themselves live in internal/theme, because the editor needs
// them too and cannot import this package. What is here is the chat's half of
// the look: which role a given row of the transcript wears.
//
// Three rules hold the palette together, and each is one a reader can check:
//
//   - **Roles, not colours.** A reply is cAgent, a tool call is cTool, a failure
//     is cErr; internal/theme is the only place that decides which pigment a
//     role gets. The old scatter let the same role have two shades in two files,
//     and a "new" colour was really a fourth answer to a question already
//     answered.
//   - **Every role's bar is the profile it was written for.** The dark palette
//     keeps 3:1 against black *and* white, so it stays readable on a light
//     terminal; the light palette is darker inks that clear 4.5:1 against white.
//     That is a measurement, not a taste — TestPaletteStaysReadableOnBothProfiles
//     walks the dark roles and TestTheLightPaletteIsDarker walks the light ones.
//   - **The reply is the terminal's own foreground.** Everything else here is a
//     signal; if the body text were painted too, nothing would stand out — and
//     a near-white body is unreadable on a light profile. cAgent is NoColor on
//     purpose, and TestTheReplyUsesTheTerminalsOwnColour keeps it that way.
//
// The chrome follows from the same idea. Borders are rounded and dim, because a
// frame is furniture and the transcript inside it is the content; the input box
// is the one accented frame, because it is the one place the user acts. The
// sidebar is dimmer than the chat panel, which is the hierarchy the eye should
// get without reading a word. The brand is a ramp rather than one colour: six
// rows of the same violet would be a block, and a ramp reads as a name.
//
// Everything below is reassigned by rebuildTheme rather than initialised once,
// because the palette can change while the program runs (/theme, and the
// terminal's own answer under auto). A style that captured a colour at init is
// a style that keeps drawing the palette of the moment it was built.
var (
	hexAccent     = theme.DarkPalette.Accent
	hexAccent2    = theme.DarkPalette.Accent2
	hexBrandEnd   = theme.DarkPalette.BrandEnd
	hexTool       = theme.DarkPalette.Tool
	hexUser       = theme.DarkPalette.User
	hexErr        = theme.DarkPalette.Err
	hexSuccess    = theme.DarkPalette.Success
	hexWarning    = theme.DarkPalette.Warning
	hexDim        = theme.DarkPalette.Dim
	hexBorder     = theme.DarkPalette.Border
	hexBorderSoft = theme.DarkPalette.BorderSoft
	hexBorderHi   = theme.DarkPalette.BorderHi
	hexBarBg      = theme.DarkPalette.BarBg
	hexBarFg      = theme.DarkPalette.BarFg
	hexBadgeQuiet = theme.DarkPalette.BadgeQuiet
	// A badge is a filled chip, not text: its background has to be seen from
	// across a desk, and the role its hue comes from (success, warning, error)
	// is a *text* colour chosen to sit on white as well — a dark forest green
	// that reads as a careful diff line reads as a smudge behind a two-letter
	// chip on a dark band. These are the badge fills, and they are their own
	// roles so brightening one cannot make a diff illegible.
	hexBadgeAct  = theme.DarkPalette.BadgeAct
	hexBadgePlan = theme.DarkPalette.BadgePlan
	hexBadgeAuto = theme.DarkPalette.BadgeAuto
	hexBadgeWork = theme.DarkPalette.BadgeWork
	hexBadgeStop = theme.DarkPalette.BadgeStop
)

var (
	cUser    color.Color
	cAgent   color.Color = theme.CInk
	cTool    color.Color
	cDim     color.Color
	cErr     color.Color
	cAccent  color.Color
	cAccent2 color.Color
	cBorder  color.Color
	// One step quieter than the chat panel, and one step louder than it: the
	// sidebar is furniture, the input box is a target.
	cBorderSoft color.Color
	cBorderHi   color.Color
	cSuccess    color.Color
	cWarning    color.Color
	cBgBar      color.Color
	cFgBar      color.Color

	// cEmph carries the emphasis in colour as well as weight. Weight alone is not
	// enough: many terminals ship a font with no separate bold face and do not
	// synthesise one, so a bold span in the same colour as its surroundings comes
	// out looking exactly like the rest of the line. A second, louder channel
	// makes the emphasis visible on those terminals too.
	cEmph color.Color

	// The diff block's row backgrounds. A dim green or red wash under the syntax
	// colours reads as "this changed" without drowning the code out.
	cDiffAddBg color.Color
	cDiffDelBg color.Color

	// Rounded rather than square: the frame is a page around the transcript, and
	// the corners are the one place a terminal box can look drawn rather than
	// typed.
	boxBorder = lipgloss.RoundedBorder()

	styleUser    lipgloss.Style
	styleAgent   lipgloss.Style
	styleTool    lipgloss.Style
	styleToolRes lipgloss.Style
	styleSys     lipgloss.Style
	styleErr     lipgloss.Style
	styleHeader  lipgloss.Style
	styleHint    lipgloss.Style
	// styleKey is a keyboard shortcut in the first screen's key map: the
	// accent without the weight, because it is a label the eye jumps to,
	// not a title.
	styleKey     lipgloss.Style
	styleSuggest lipgloss.Style
	// The change tally. Additions and removals are coloured apart because a
	// signed count read at a glance is the whole point of showing them, and
	// "+12 -3" in one colour is just a number pair.
	styleAdd lipgloss.Style
	styleDel lipgloss.Style

	styleBadgeReady lipgloss.Style
	styleBadgeBusy  lipgloss.Style
	styleBadgeStop  lipgloss.Style

	// The mode badges live here with the rest of the chrome rather than beside
	// modeBadge: a chip is chrome, and a second file that knows what a badge
	// looks like is the drift the one-palette rule exists to prevent.
	styleBadgeAct  lipgloss.Style
	styleBadgePlan lipgloss.Style
	styleBadgeAuto lipgloss.Style
	// Yolo gets the alarm colour rather than a third success tone: it is the one
	// mode where the agent will not come back and ask, and the badge is the only
	// thing on screen that says so while a turn is already running.
	styleBadgeYolo lipgloss.Style

	styleStatusBar lipgloss.Style

	// The sidebar carries a one-column left margin so its border never touches
	// the chat panel's; without it the two boxes read as one ragged block.
	styleSidebar      lipgloss.Style
	styleSidebarLabel lipgloss.Style
	styleSidebarValue lipgloss.Style

	stylePanel  lipgloss.Style
	styleTopBar lipgloss.Style

	// The input box is the one frame drawn in an accent: the border says where
	// typing goes, which is the only target on the screen that moves.
	styleInputPanel lipgloss.Style

	// The version line under the brand: the brand's own colour without the
	// weight, so it reads as a caption under the name and not as a second name.
	styleVersion lipgloss.Style
)

// logoLines is the startup art as rows. The art itself lives beside this in
// ui.go; the ramp needs the count before the art is printed, and one count is
// better than two that can disagree.
var logoLines = strings.Split(logo, "\n")

// logoRamp is the brand's colour, one stop per row of the startup art. It is
// built rather than written out so the two ends are the palette's own names and
// a change to either end carries through both ends of the ramp.
var logoRamp = rampStyles(len(logoLines))

// rebuildTheme re-derives every colour and every style from the palette that is
// in force now. It runs once at startup and again after each switch, and the
// order matters: the hex words first, because the styles are built from them
// and a style built from the previous palette is exactly the bug this function
// exists to prevent.
func rebuildTheme() {
	p := theme.Active()

	hexAccent = p.Accent
	hexAccent2 = p.Accent2
	hexBrandEnd = p.BrandEnd
	hexTool = p.Tool
	hexUser = p.User
	hexErr = p.Err
	hexSuccess = p.Success
	hexWarning = p.Warning
	hexDim = p.Dim
	hexBorder = p.Border
	hexBorderSoft = p.BorderSoft
	hexBorderHi = p.BorderHi
	hexBarBg = p.BarBg
	hexBarFg = p.BarFg
	hexBadgeQuiet = p.BadgeQuiet
	hexBadgeAct = p.BadgeAct
	hexBadgePlan = p.BadgePlan
	hexBadgeAuto = p.BadgeAuto
	hexBadgeWork = p.BadgeWork
	hexBadgeStop = p.BadgeStop

	cUser = lipgloss.Color(hexUser)
	cAgent = theme.CInk
	cTool = lipgloss.Color(hexTool)
	cDim = lipgloss.Color(hexDim)
	cErr = lipgloss.Color(hexErr)
	cAccent = lipgloss.Color(hexAccent)
	cAccent2 = lipgloss.Color(hexAccent2)
	cBorder = lipgloss.Color(hexBorder)
	cBorderSoft = lipgloss.Color(hexBorderSoft)
	cBorderHi = lipgloss.Color(hexBorderHi)
	cSuccess = lipgloss.Color(hexSuccess)
	cWarning = lipgloss.Color(hexWarning)
	cBgBar = lipgloss.Color(hexBarBg)
	cFgBar = lipgloss.Color(hexBarFg)
	cEmph = lipgloss.Color(hexWarning)
	cDiffAddBg = lipgloss.Color(p.DiffAddBg)
	cDiffDelBg = lipgloss.Color(p.DiffDelBg)

	styleUser = lipgloss.NewStyle().Bold(true).Foreground(cUser)
	styleAgent = lipgloss.NewStyle().Foreground(cAgent)
	styleTool = lipgloss.NewStyle().Foreground(cTool)
	styleToolRes = lipgloss.NewStyle().Foreground(cDim)
	styleSys = lipgloss.NewStyle().Foreground(cDim).Italic(true)
	styleErr = lipgloss.NewStyle().Bold(true).Foreground(cErr)
	styleHeader = lipgloss.NewStyle().Bold(true).Foreground(cAccent)
	styleHint = lipgloss.NewStyle().Foreground(cDim)
	styleKey = lipgloss.NewStyle().Foreground(cAccent)
	styleSuggest = lipgloss.NewStyle().Bold(true).Foreground(cTool)
	styleAdd = lipgloss.NewStyle().Foreground(cSuccess)
	styleDel = lipgloss.NewStyle().Foreground(cErr)

	// On every badge the letters are black rather than the band's ink: the chip
	// is a bright fill in both palettes, and black is the one foreground that
	// reads on all of them.
	styleBadgeReady = lipgloss.NewStyle().Bold(true).Foreground(cFgBar).Background(lipgloss.Color(hexBadgeQuiet)).Padding(0, 1)
	styleBadgeBusy = lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("0")).Background(lipgloss.Color(hexBadgeWork)).Padding(0, 1)
	styleBadgeStop = lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("0")).Background(lipgloss.Color(hexBadgeStop)).Padding(0, 1)

	styleBadgeAct = lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("0")).Background(lipgloss.Color(hexBadgeAct)).Padding(0, 1)
	styleBadgePlan = lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("0")).Background(lipgloss.Color(hexBadgePlan)).Padding(0, 1)
	styleBadgeAuto = lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("0")).Background(lipgloss.Color(hexBadgeAuto)).Padding(0, 1)
	styleBadgeYolo = lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("0")).Background(lipgloss.Color(hexBadgeStop)).Padding(0, 1)

	styleStatusBar = lipgloss.NewStyle().Background(cBgBar).Foreground(cFgBar).Padding(0, 1)

	styleSidebar = lipgloss.NewStyle().Border(boxBorder, true).BorderForeground(cBorderSoft).Padding(0, 1).MarginLeft(sidebarGap)
	styleSidebarLabel = lipgloss.NewStyle().Bold(true).Foreground(cAccent)
	styleSidebarValue = lipgloss.NewStyle().Foreground(cAgent)

	stylePanel = lipgloss.NewStyle().Border(boxBorder, true).BorderForeground(cBorder)
	styleTopBar = lipgloss.NewStyle().Border(boxBorder, false, false, true, false).BorderForeground(cBorderSoft).Padding(0, 1)

	styleInputPanel = lipgloss.NewStyle().Border(boxBorder, true).BorderForeground(cBorderHi)

	styleVersion = lipgloss.NewStyle().Foreground(cAccent2)

	logoRamp = rampStyles(len(logoLines))
	rebuildMarkdownTheme()
}

func init() {
	rebuildTheme()
	theme.OnChange(rebuildTheme)
}

// rampStyles is the palette's brand ramp as one style per row: accent at the
// top, brand end at the bottom, the stops blended rather than stepped.
func rampStyles(n int) []lipgloss.Style {
	if n <= 0 {
		return nil
	}
	stops := lipgloss.Blend1D(n, lipgloss.Color(hexAccent), lipgloss.Color(hexBrandEnd))
	out := make([]lipgloss.Style, n)
	for i, c := range stops {
		out[i] = lipgloss.NewStyle().Bold(true).Foreground(c)
	}
	return out
}

// logoStyle is the ramp's style for row i. A caller with fewer rows than the
// startup art — the sidebar's three-row rendition — walks the same ramp by
// proportion, so both renditions end on the same colour.
func logoStyle(i, rows int) lipgloss.Style {
	if len(logoRamp) == 0 {
		return lipgloss.NewStyle().Bold(true).Foreground(cAccent)
	}
	if rows <= 1 {
		return logoRamp[0]
	}
	idx := i * (len(logoRamp) - 1) / (rows - 1)
	return logoRamp[idx]
}
