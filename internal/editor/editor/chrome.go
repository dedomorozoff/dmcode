package editor

import (
	"charm.land/lipgloss/v2"

	"github.com/dedomorozoff/dmcode/internal/theme"
)

// The editor's chrome, drawn from the same palette as the chat (internal/theme).
// It used to be 256-colour indices of its own — greys 240/253, a cyan directory,
// an orange icon, a blue status chip — so opening the editor changed the hue
// family and the program looked assembled from two parts.
//
// What is *not* here: the syntax theme. A language's colours are the language's,
// not dmcode's chrome, and the highlighter keeps them (internal/editor/syntax).
//
// Every style is assigned by ApplyTheme rather than initialised in the var
// block, because the palette can change while the program runs: a style built at
// init keeps the colours of the moment the editor package loaded, and /theme
// would repaint the chat while leaving the editor in the old scheme.
//
// The file is named chrome.go, not palette.go: palette.go is the editor's own
// command palette — the ctrl+p list of commands — and the two meanings of the
// word are close enough that sharing a file name would be a trap.
var (
	gutterStyle     lipgloss.Style
	curGutterStyle  lipgloss.Style
	cursorStyle     = lipgloss.NewStyle().Reverse(true)
	statusStyle     lipgloss.Style
	frameStyle      lipgloss.Style
	statusHiStyle   lipgloss.Style
	langStyle       lipgloss.Style
	hintStyle       lipgloss.Style
	activePaneStyle lipgloss.Style
	matchStyle      lipgloss.Style
	curMatchStyle   lipgloss.Style
	gitAddStyle     lipgloss.Style
	gitModStyle     lipgloss.Style
	gitDelStyle     lipgloss.Style
	diagErrStyle    lipgloss.Style
	diagWarnStyle   lipgloss.Style
	diagInfoStyle   lipgloss.Style
	bmStyle         lipgloss.Style
	okTestStyle     lipgloss.Style
	errTestStyle    lipgloss.Style
	diffAddBg       lipgloss.Style
	diffDelBg       lipgloss.Style
	diffModBg       lipgloss.Style
	selectionStyle  lipgloss.Style
	blameStyle      lipgloss.Style

	treeConnStyle lipgloss.Style
	treeIconStyle lipgloss.Style
	treeDirStyle  lipgloss.Style
	treeFileStyle lipgloss.Style
)

// ApplyTheme re-derives the editor's chrome from the palette in force. It is
// exported because the switch belongs to the chat (which owns /theme), and it
// runs once at package load so the first frame after a switch is already
// correct.
func ApplyTheme() {
	gutterStyle = lipgloss.NewStyle().Foreground(theme.CDim)
	curGutterStyle = lipgloss.NewStyle().Foreground(theme.CInk).Bold(true)
	statusStyle = lipgloss.NewStyle().Background(theme.CBarBg).Foreground(theme.CBarFg)
	frameStyle = lipgloss.NewStyle().Foreground(theme.CBorder)
	statusHiStyle = lipgloss.NewStyle().Background(theme.CAccent).Foreground(lipgloss.Color("0")).Bold(true)
	langStyle = lipgloss.NewStyle().Foreground(theme.CInk).Bold(true)
	hintStyle = lipgloss.NewStyle().Foreground(theme.CDim)
	activePaneStyle = lipgloss.NewStyle().Background(theme.CSurface)
	matchStyle = lipgloss.NewStyle().Background(theme.CMatch).Foreground(lipgloss.Color("0"))
	curMatchStyle = lipgloss.NewStyle().Background(theme.CMatchHi).Foreground(lipgloss.Color("0")).Bold(true)
	gitAddStyle = lipgloss.NewStyle().Foreground(theme.CSuccess).Bold(true)
	gitModStyle = lipgloss.NewStyle().Foreground(theme.CWarning).Bold(true)
	gitDelStyle = lipgloss.NewStyle().Foreground(theme.CErr).Bold(true)
	diagErrStyle = lipgloss.NewStyle().Foreground(theme.CErr).Bold(true)
	diagWarnStyle = lipgloss.NewStyle().Foreground(theme.CWarning).Bold(true)
	diagInfoStyle = lipgloss.NewStyle().Foreground(theme.CAccent)
	bmStyle = lipgloss.NewStyle().Foreground(theme.CWarning).Bold(true)
	okTestStyle = lipgloss.NewStyle().Foreground(theme.CSuccess)
	errTestStyle = lipgloss.NewStyle().Foreground(theme.CErr)
	diffAddBg = lipgloss.NewStyle().Background(theme.CDiffAddBg)
	diffDelBg = lipgloss.NewStyle().Background(theme.CDiffDelBg)
	diffModBg = lipgloss.NewStyle().Background(theme.CDiffModBg)
	// The selection is a wash rather than a repaint: the syntax colours survive
	// under it, and the text it carries is the band's own light ink, which is
	// the one value that reads on the violet.
	selectionStyle = lipgloss.NewStyle().Background(theme.CSelect).Foreground(theme.CBarFg)
	blameStyle = lipgloss.NewStyle().Faint(true).Foreground(theme.CDim)

	// The tree: the connector is furniture, a directory is a heading for the
	// files beneath it, and a file name is body text — which is why it carries
	// no colour at all. Painted near-white, as it once was, it was invisible on
	// a light profile.
	treeConnStyle = lipgloss.NewStyle().Foreground(theme.CBorderSoft)
	treeIconStyle = lipgloss.NewStyle().Foreground(theme.CWarning)
	treeDirStyle = lipgloss.NewStyle().Foreground(theme.CAccent).Bold(true)
	treeFileStyle = lipgloss.NewStyle().Foreground(theme.CInk)
}

func init() {
	ApplyTheme()
	theme.OnChange(ApplyTheme)
}
