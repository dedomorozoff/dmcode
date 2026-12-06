package ui

import (
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"

	"github.com/dedomorozoff/dmcode/internal/i18n"
)

// The first screen is the only place with room to say what the agent is for
// before there is a conversation to ask in. Three examples say it as things a
// person can do, which a list of capabilities does not.
func TestTheFirstScreenShowsWhatCanBeAsked(t *testing.T) {
	m := modeModel(t)
	screen := ansi.Strip(m.renderHistory())

	if !strings.Contains(screen, i18n.T("what the agent can be asked — in your own words:")) {
		t.Fatalf("the first screen has no introduction to the examples:\n%s", screen)
	}
	for _, ex := range []string{
		i18n.T("add a test for the empty-input case, then make it pass"),
		i18n.T("why does /compact say there is nothing to compact?"),
		i18n.T("run the tests and fix what fails, one failure at a time"),
	} {
		if !strings.Contains(screen, ex) {
			t.Errorf("the first screen does not offer %q", ex)
		}
	}
	// The examples are the welcome's, so they are in the transcript once — not
	// in a separate block painted over it, which would scroll away from the
	// banner it belongs to.
	if got := strings.Count(screen, i18n.T("run the tests and fix what fails, one failure at a time")); got != 1 {
		t.Errorf("the third example appears %d times", got)
	}
}

// A narrow panel wraps the examples rather than cutting them: a half example is
// a sentence that ends mid-word, which reads as a rendering bug rather than as a
// short terminal.
func TestTheExamplesWrapOnANarrowScreen(t *testing.T) {
	m := modeModel(t)
	m.width = 44
	m.height = 30
	m.layout()
	for i, row := range strings.Split(m.renderHistory(), "\n") {
		if w := ansi.StringWidth(ansi.Strip(row)); w > m.contentWidth() {
			t.Errorf("row %d is %d cells, the panel is %d: %q", i, w, m.contentWidth(), ansi.Strip(row))
		}
	}
	screen := ansi.Strip(m.renderHistory())
	if !strings.Contains(screen, "one failure at a time") {
		t.Errorf("the wrapped example lost its tail:\n%s", screen)
	}
}
