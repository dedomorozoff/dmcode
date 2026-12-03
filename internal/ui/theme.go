package ui

import (
	"strings"

	"charm.land/lipgloss/v2"
)

// The look: one palette, one set of chrome styles, one file.
//
// The colours used to be a scattering of ANSI indices — 12 for a prompt, 15 for
// a reply, 6 for a tool, 8 for a hint, 240 for every border — picked one at a
// time where they were needed. On screen that reads as no colour scheme at all:
// a grey frame, a white reply and a cyan heading, with nothing saying which of
// them is the one to look at. The white reply had a second problem: 15 is the
// terminal's *brightest* foreground, not its default one, so on a light profile
// the agent's answer was very nearly invisible.
//
// Three rules hold the palette together, and each is one a reader can check:
//
//   - **Roles, not colours.** A reply is cAgent, a tool call is cTool, a failure
//     is cErr; this file is the only place that decides which pigment a role
//     gets. The old scatter let the same role have two shades in two files, and
//     a "new" colour was really a fourth answer to a question already answered.
//   - **Every text role is readable on both profiles.** The hex values are
//     mid-tone on purpose: each one keeps at least 3:1 against black *and*
//     against white, which is the bar a coloured label has to clear. That is a
//     measurement, not a taste — TestPaletteStaysReadableOnBothProfiles walks
//     the roles and fails when a "nicer" shade drops below it. A real light
//     theme, with darker pigments instead of a compromise, is still a plan item.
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
const (
	hexAccent     = "#8E7BFF" // headings, section labels, the brand's start
	hexAccent2    = "#D96BC4" // the brand's end, the version, a second heading level
	hexBrandEnd   = "#E0508F" // the last stop of the logo ramp
	hexTool       = "#169B83" // a tool call, and a citation in a reply
	hexUser       = "#2E8BFF" // the prompt the user typed
	hexErr        = "#E0506E" // a refusal, a failed command, a removed line
	hexSuccess    = "#1F9E5A" // READY, an added line
	hexWarning    = "#B8860B" // WORKING, and emphasis inside a reply
	hexDim        = "#7C7590" // hints, tool output, the id in the header
	hexBorder     = "#6B6390" // the chat panel's frame and every dialog's
	hexBorderSoft = "#565073" // the sidebar and the top bar: one step quieter
	hexBorderHi   = "#7E6BE0" // the input box: the one frame that is a target
	hexBarBg      = "#2A2342" // the status bar's band
	hexBarFg      = "#CFC7E6" // text on that band
	hexBadgeQuiet = "#37305A" // READY: a chip, not a shout
	// A badge is a filled chip, not text: its background has to be seen from
	// across a desk, and the role its hue comes from (success, warning, error)
	// is a *text* colour chosen to sit on white as well — a dark forest green
	// that reads as a careful diff line reads as a smudge behind a two-letter
	// chip on a dark band. These are the badge fills, and they are their own
	// roles so brightening one cannot make a diff illegible.
	hexBadgeAct  = "#28C76F" // ACT: the working mode
	hexBadgePlan = "#22C8B4" // PLAN: read-only
	hexBadgeWork = "#FFB020" // WORKING, LOADING
	hexBadgeStop = "#FF5C7A" // STOPPED, and YOLO
)

var (
	cUser    = lipgloss.Color(hexUser)
	cAgent   = lipgloss.NoColor{}
	cTool    = lipgloss.Color(hexTool)
	cDim     = lipgloss.Color(hexDim)
	cErr     = lipgloss.Color(hexErr)
	cAccent  = lipgloss.Color(hexAccent)
	cAccent2 = lipgloss.Color(hexAccent2)
	cBorder  = lipgloss.Color(hexBorder)
	// One step quieter than the chat panel, and one step louder than it: the
	// sidebar is furniture, the input box is a target.
	cBorderSoft = lipgloss.Color(hexBorderSoft)
	cBorderHi   = lipgloss.Color(hexBorderHi)
	cSuccess    = lipgloss.Color(hexSuccess)
	cWarning    = lipgloss.Color(hexWarning)
	cBgBar      = lipgloss.Color(hexBarBg)
	cFgBar      = lipgloss.Color(hexBarFg)

	// cEmph carries the emphasis in colour as well as weight. Weight alone is not
	// enough: many terminals ship a font with no separate bold face and do not
	// synthesise one, so a bold span in the same colour as its surroundings comes
	// out looking exactly like the rest of the line. A second, louder channel
	// makes the emphasis visible on those terminals too.
	cEmph = lipgloss.Color(hexWarning)

	// The diff block's row backgrounds. A dim green or red wash under the syntax
	// colours reads as "this changed" without drowning the code out; the two are
	// dark enough that a light theme still needs its own pair, which is part of
	// what the theme plan item is for.
	cDiffAddBg = lipgloss.Color("#123322")
	cDiffDelBg = lipgloss.Color("#3A1622")

	// Rounded rather than square: the frame is a page around the transcript, and
	// the corners are the one place a terminal box can look drawn rather than
	// typed.
	boxBorder = lipgloss.RoundedBorder()

	styleUser    = lipgloss.NewStyle().Bold(true).Foreground(cUser)
	styleAgent   = lipgloss.NewStyle().Foreground(cAgent)
	styleTool    = lipgloss.NewStyle().Foreground(cTool)
	styleToolRes = lipgloss.NewStyle().Foreground(cDim)
	styleSys     = lipgloss.NewStyle().Foreground(cDim).Italic(true)
	styleErr     = lipgloss.NewStyle().Bold(true).Foreground(cErr)
	styleHeader  = lipgloss.NewStyle().Bold(true).Foreground(cAccent)
	styleHint    = lipgloss.NewStyle().Foreground(cDim)
	// styleKey is a keyboard shortcut in the first screen's key map: the
	// accent without the weight, because it is a label the eye jumps to,
	// not a title.
	styleKey     = lipgloss.NewStyle().Foreground(cAccent)
	styleSuggest = lipgloss.NewStyle().Bold(true).Foreground(cTool)
	// The change tally. Additions and removals are coloured apart because a
	// signed count read at a glance is the whole point of showing them, and
	// "+12 -3" in one colour is just a number pair.
	styleAdd = lipgloss.NewStyle().Foreground(cSuccess)
	styleDel = lipgloss.NewStyle().Foreground(cErr)

	styleBadgeReady = lipgloss.NewStyle().Bold(true).Foreground(cFgBar).Background(lipgloss.Color(hexBadgeQuiet)).Padding(0, 1)
	styleBadgeBusy  = lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("0")).Background(lipgloss.Color(hexBadgeWork)).Padding(0, 1)
	styleBadgeStop  = lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("0")).Background(lipgloss.Color(hexBadgeStop)).Padding(0, 1)

	// The mode badges live here with the rest of the chrome rather than beside
	// modeBadge: a chip is chrome, and a second file that knows what a badge
	// looks like is the drift the one-palette rule exists to prevent.
	styleBadgeAct  = lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("0")).Background(lipgloss.Color(hexBadgeAct)).Padding(0, 1)
	styleBadgePlan = lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("0")).Background(lipgloss.Color(hexBadgePlan)).Padding(0, 1)
	// Yolo gets the alarm colour rather than a third success tone: it is the one
	// mode where the agent will not come back and ask, and the badge is the only
	// thing on screen that says so while a turn is already running.
	styleBadgeYolo = lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("0")).Background(lipgloss.Color(hexBadgeStop)).Padding(0, 1)

	styleStatusBar = lipgloss.NewStyle().Background(cBgBar).Foreground(cFgBar).Padding(0, 1)

	// The sidebar carries a one-column left margin so its border never touches
	// the chat panel's; without it the two boxes read as one ragged block.
	styleSidebar      = lipgloss.NewStyle().Border(boxBorder, true).BorderForeground(cBorderSoft).Padding(0, 1).MarginLeft(sidebarGap)
	styleSidebarLabel = lipgloss.NewStyle().Bold(true).Foreground(cAccent)
	styleSidebarValue = lipgloss.NewStyle().Foreground(cAgent)

	stylePanel  = lipgloss.NewStyle().Border(boxBorder, true).BorderForeground(cBorder)
	styleTopBar = lipgloss.NewStyle().Border(boxBorder, false, false, true, false).BorderForeground(cBorderSoft).Padding(0, 1)

	// The input box is the one frame drawn in an accent: the border says where
	// typing goes, which is the only target on the screen that moves.
	styleInputPanel = lipgloss.NewStyle().Border(boxBorder, true).BorderForeground(cBorderHi)

	// The version line under the brand: the brand's own colour without the
	// weight, so it reads as a caption under the name and not as a second name.
	styleVersion = lipgloss.NewStyle().Foreground(cAccent2)
)

// logoRamp is the brand's colour, one stop per row of the startup art. It is
// built rather than written out so the two ends are the palette's own names and
// a change to either end carries through both ends of the ramp.
var logoRamp = rampStyles(len(logoLines))

// logoLines is the startup art as rows. The art itself lives beside this in
// ui.go; the ramp needs the count before the art is printed, and one count is
// better than two that can disagree.
var logoLines = strings.Split(logo, "\n")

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
