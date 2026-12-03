package editor

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"charm.land/lipgloss/v2"

	"github.com/dedomorozoff/dmcode/internal/theme"
)

// TestTheEditorChromeIsTheSharedPalette is the positive half of the rule: the
// styles a reader actually sees are the palette's own values. A table rather
// than a rendering test, because a colour that is one shade off is the failure
// mode here and no assertion about "some escape sequence" would notice it.
func TestTheEditorChromeIsTheSharedPalette(t *testing.T) {
	for _, c := range []struct {
		name string
		got  lipgloss.Style
		want lipgloss.Style
	}{
		{"the frame", frameStyle, lipgloss.NewStyle().Foreground(theme.CBorder)},
		{"a line number", gutterStyle, lipgloss.NewStyle().Foreground(theme.CDim)},
		{"the status band", statusStyle, lipgloss.NewStyle().Background(theme.CBarBg).Foreground(theme.CBarFg)},
		{"the active file in the band", statusHiStyle, lipgloss.NewStyle().Background(theme.CAccent).Foreground(lipgloss.Color("0"))},
		{"an added line in the git gutter", gitAddStyle, lipgloss.NewStyle().Foreground(theme.CSuccess)},
		{"a removed line in the git gutter", gitDelStyle, lipgloss.NewStyle().Foreground(theme.CErr)},
		{"a modified line in the git gutter", gitModStyle, lipgloss.NewStyle().Foreground(theme.CWarning)},
		{"a directory in the tree", treeDirStyle, lipgloss.NewStyle().Foreground(theme.CAccent)},
	} {
		if got, want := c.got.GetForeground(), c.want.GetForeground(); got != want {
			t.Errorf("%s is drawn in %v, want the palette's %v", c.name, got, want)
		}
		if got, want := c.got.GetBackground(), c.want.GetBackground(); got != want {
			t.Errorf("%s sits on %v, want the palette's %v", c.name, got, want)
		}
	}
}

// TestTheEditorHasNoColoursOfItsOwn is the negative half, and the one that
// matters over time: a table of styles catches a value that was *edited*, and
// only a scan of the sources catches a colour that was *added* at a call site —
// which is exactly how the editor grew a palette of its own the first time
// (greys 240/253, a cyan directory, an orange icon, a blue status chip).
//
// "0" is allowed and is not a palette entry on purpose: it is the black letter
// on a bright fill — a badge, a search hit, the active file's chip — and it has
// to be black whatever the terminal's default ink is. Everything else has a role.
func TestTheEditorHasNoColoursOfItsOwn(t *testing.T) {
	files, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	const marker = `lipgloss.Color("`
	scanned := 0
	for _, f := range files {
		if strings.HasSuffix(f, "_test.go") {
			continue
		}
		src, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		scanned++
		for i, line := range strings.Split(string(src), "\n") {
			at := strings.Index(line, marker)
			if at < 0 {
				continue
			}
			rest := line[at+len(marker):]
			end := strings.IndexByte(rest, '"')
			if end < 0 {
				t.Errorf("%s:%d has an unterminated colour literal", f, i+1)
				continue
			}
			if lit := rest[:end]; lit != "0" {
				t.Errorf("%s:%d paints with its own colour %q; name a role in internal/theme instead",
					f, i+1, lit)
			}
		}
	}
	if scanned == 0 {
		t.Fatal("no sources were scanned, so this test proves nothing")
	}
}
