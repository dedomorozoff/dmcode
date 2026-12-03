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
//   - **Every text role clears 3:1 against black *and* white.** The pigments
//     are mid-tone on purpose. A colour that only works on a dark profile is a
//     colour that disappears on a beige terminal, and the check is a
//     measurement, not a taste: TestPaletteStaysReadableOnBothProfiles.
//   - **A fill is not a text colour.** A badge or a selection is read as a
//     shape, not as letters, so its background may be far brighter than any
//     text role would dare to be. Those live in their own group for exactly
//     that reason — brightening a badge must not touch the colour a diff line
//     is written in.
package theme

import "charm.land/lipgloss/v2"

// The pigments. The trailing comment says what the role is for, because a hex
// value alone is a question and not an answer.
const (
	Accent     = "#8E7BFF" // headings, section labels, the brand's start
	Accent2    = "#D96BC4" // the brand's end, the version, a second heading level
	BrandEnd   = "#E0508F" // the last stop of the logo ramp
	Tool       = "#0E9E9E" // a tool call, and a citation in a reply
	User       = "#2E8BFF" // the prompt the user typed
	Err        = "#E0506E" // a refusal, a failed command, a removed line
	Success    = "#1F9E5A" // an added line, a passing check
	Warning    = "#B8860B" // emphasis inside a reply, a modified file
	Dim        = "#7C7590" // hints, tool output, a line number, blame
	Border     = "#6B6390" // the chat panel's frame and every dialog's
	BorderSoft = "#565073" // the sidebar, the top bar, the editor's frame
	BorderHi   = "#7E6BE0" // the input box: the one frame that is a target

	// The status band: the same strip in both halves, so the bottom row of the
	// screen does not change colour when the editor opens.
	BarBg = "#2A2342"
	BarFg = "#CFC7E6"

	BadgeQuiet = "#37305A" // READY: a chip, not a shout
	BadgeAct   = "#28C76F" // ACT: the working mode
	BadgePlan  = "#17C3D6" // PLAN: read-only
	BadgeWork  = "#FFB020" // WORKING, LOADING
	BadgeStop  = "#FF5C7A" // STOPPED, and YOLO

	// Row washes. A dim green or red under the syntax colours reads as "this
	// changed" without drowning the code; dark enough that a light theme needs
	// its own pair, which is what the theme plan item is for.
	DiffAddBg = "#123322"
	DiffDelBg = "#3A1622"
	DiffModBg = "#3A3218"

	// The editor's active pane is a shade off the band rather than transparent:
	// two panes side by side need a surface that says which one has the cursor.
	Surface = "#241E38"
	// Selection is a fill, like a badge: it is a shape behind text, and it has
	// to win against whatever the syntax highlighter painted there.
	SelectBg = "#4A3E86"

	// Search matches are the one place a loud yellow is right: the row is the
	// answer to a question the user just typed.
	MatchBg    = "#B8860B"
	MatchCurBg = "#E8C547"
)

// The same palette as lipgloss values. A caller that only needs the hex — a
// gradient, a border drawn by hand — uses the constant above.
var (
	CAccent     = lipgloss.Color(Accent)
	CAccent2    = lipgloss.Color(Accent2)
	CBrandEnd   = lipgloss.Color(BrandEnd)
	CTool       = lipgloss.Color(Tool)
	CUser       = lipgloss.Color(User)
	CErr        = lipgloss.Color(Err)
	CSuccess    = lipgloss.Color(Success)
	CWarning    = lipgloss.Color(Warning)
	CDim        = lipgloss.Color(Dim)
	CBorder     = lipgloss.Color(Border)
	CBorderSoft = lipgloss.Color(BorderSoft)
	CBorderHi   = lipgloss.Color(BorderHi)

	CBarBg = lipgloss.Color(BarBg)
	CBarFg = lipgloss.Color(BarFg)

	CBadgeQuiet = lipgloss.Color(BadgeQuiet)
	CBadgeAct   = lipgloss.Color(BadgeAct)
	CBadgePlan  = lipgloss.Color(BadgePlan)
	CBadgeWork  = lipgloss.Color(BadgeWork)
	CBadgeStop  = lipgloss.Color(BadgeStop)

	CDiffAddBg = lipgloss.Color(DiffAddBg)
	CDiffDelBg = lipgloss.Color(DiffDelBg)
	CDiffModBg = lipgloss.Color(DiffModBg)

	CSurface = lipgloss.Color(Surface)
	CSelect  = lipgloss.Color(SelectBg)
	CMatch   = lipgloss.Color(MatchBg)
	CMatchHi = lipgloss.Color(MatchCurBg)

	// CInk is the terminal's own foreground. It is not a colour and that is the
	// point: body text — a reply, a file name, a line of code — has to be
	// readable on a profile nobody chose for it, and the terminal's default is
	// the only foreground with that property.
	CInk = lipgloss.NoColor{}
)
