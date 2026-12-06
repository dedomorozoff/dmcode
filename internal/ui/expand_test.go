package ui

import (
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
	"google.golang.org/genai"

	"github.com/dedomorozoff/dmcode/internal/i18n"
)

// longResult is a tool result long enough to be cut by the transcript's caps,
// and the pair a caller gets back from renderToolResponseFull for it.
func longResult(t *testing.T) (clipped, full string) {
	t.Helper()
	body := strings.Repeat("a line of command output\n", 40)
	resp := map[string]any{"output": body}
	clipped = renderToolResult(resp)
	full = renderToolResultUncapped(resp)
	if !strings.Contains(clipped, "more lines") {
		t.Fatalf("the fixture was not clipped: %q", clipped)
	}
	if len(full) <= len(clipped) {
		t.Fatalf("the full rendering is not longer than the clipped one")
	}
	return clipped, full
}

// clipRow draws a model with one clipped result and returns the frame row the
// marker ended up on. Finding the row rather than computing it is deliberate:
// the click arithmetic is transcriptTop + the viewport's offset, and an
// off-by-one there would still land on "a row" if the test guessed one.
func clipRow(t *testing.T, m *uiModel) int {
	t.Helper()
	rows := strings.Split(m.renderHistory(), "\n")
	for i, r := range rows {
		if strings.Contains(ansi.Strip(r), "more lines") {
			return i
		}
	}
	t.Fatalf("no row carries the marker")
	return 0
}

// The full text is the same rendering with the caps removed, not a different one:
// the lines the capped form joined into one row come back as lines. And a result
// that fitted returns no full text at all, so nothing offers to expand it.
func TestTheFullTextIsTheSameRenderingUncapped(t *testing.T) {
	body := strings.Repeat("a line of command output\n", 40)
	fr := &genai.FunctionResponse{Name: "run_command", Response: map[string]any{"output": body}}
	_, full, _ := renderToolResponseFull(fr)
	if full == "" {
		t.Fatal("a clipped result returned no full text")
	}
	if !strings.HasSuffix(strings.TrimRight(full, "\n"), "a line of command output") {
		t.Fatalf("the full text does not end with the payload:\n…%s", tail(full, 120))
	}
	if strings.Contains(full, "more lines") {
		t.Error("the full text still carries the marker it is the answer to")
	}
	// Every line of the payload survives as its own row.
	if got := strings.Count(full, "\n"); got < 39 {
		t.Errorf("the full text has %d newlines, want the 40 lines of output", got)
	}

	short := &genai.FunctionResponse{Name: "read_file", Response: map[string]any{"output": "one line"}}
	_, none, _ := renderToolResponseFull(short)
	if none != "" {
		t.Errorf("a result that fitted produced a full text: %q", none)
	}
}

func tail(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[len(s)-n:]
}

// The marker "+N more lines" is a promise. A click on the row keeps it: the row
// becomes the whole result, and a second click puts it back.
func TestAClippedResultOpensOnAClick(t *testing.T) {
	clipped, full := longResult(t)
	m := framedModel(120, 40, "gpt-4o-mini")
	m.busy = false
	m.mouseEnabled = true
	m.history = nil
	m.cachedRows = nil
	m.Update(toolResMsg{name: "run_command", output: clipped, full: full})

	idx := len(m.history) - 1
	if got := m.history[idx].text; got != clipped {
		t.Fatalf("the result was not stored clipped")
	}

	m.syncVP()
	m.layout()
	row := clipRow(t, m)
	y := m.transcriptTop() + row - m.vp.YOffset()

	// The press arms the selection; the release is what acts on a click.
	m.chatClick(tea.MouseClickMsg{X: chatIndent + 2, Y: y, Button: tea.MouseLeft})
	m.chatRelease(tea.MouseReleaseMsg{X: chatIndent + 2, Y: y, Button: tea.MouseLeft})

	if got := m.history[idx].text; got != full {
		t.Fatalf("the click did not open the result (row %d, y %d)", row, y)
	}
	if strings.Contains(m.history[idx].text, "more lines") {
		t.Error("the opened result still carries the marker")
	}

	// The row moved when it grew, so the second click is aimed again.
	row = clipRowAfterExpand(t, m)
	y = m.transcriptTop() + row - m.vp.YOffset()
	m.chatClick(tea.MouseClickMsg{X: chatIndent + 2, Y: y, Button: tea.MouseLeft})
	m.chatRelease(tea.MouseReleaseMsg{X: chatIndent + 2, Y: y, Button: tea.MouseLeft})
	if got := m.history[idx].text; got != clipped {
		t.Error("a second click did not close the result again")
	}
}

// clipRowAfterExpand finds a row of the now-open result: the first line of the
// output, which is stable in both forms.
func clipRowAfterExpand(t *testing.T, m *uiModel) int {
	t.Helper()
	rows := strings.Split(m.renderHistory(), "\n")
	for i, r := range rows {
		if strings.Contains(ansi.Strip(r), "a line of command output") {
			return i
		}
	}
	t.Fatalf("the opened result is not on screen")
	return 0
}

// With the mouse off — or on a terminal that reports no clicks — the keyboard
// is the only route to the rest of the result.
func TestAShortenedResultOpensWithoutAMouse(t *testing.T) {
	clipped, full := longResult(t)
	m := themeModel(t)
	m.history = nil
	m.Update(toolResMsg{name: "run_command", output: clipped, full: full})
	idx := len(m.history) - 1

	m.input.SetValue("/expand")
	if _, cmd := m.Update(tea.KeyPressMsg{Code: tea.KeyEnter}); cmd != nil {
		t.Fatal("/expand started a turn")
	}
	if got := m.history[idx].text; got != full {
		t.Fatalf("/expand did not open the last shortened result; status %q", m.statusText)
	}

	m.input.SetValue("/expand")
	m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	if got := m.history[idx].text; got != clipped {
		t.Error("/expand did not close it again")
	}
}

// A result that fitted is not clickable: an affordance that leads nowhere is
// worse than none, because it teaches the user that clicks do nothing.
func TestAShortResultIsNotClickable(t *testing.T) {
	m := themeModel(t)
	m.mouseEnabled = true
	m.history = nil
	m.Update(toolResMsg{name: "read_file", output: "wrote 12 bytes"})
	if got := len(m.clippedResults); got != 0 {
		t.Fatalf("%d short results were recorded as expandable", got)
	}
	if m.expandLast() {
		t.Error("/expand found something to expand in a result that was never shortened")
	}
}

// The map is keyed by history index, and a rewind lets the next turn write into
// the indices the cut one left. A stale entry there would not merely open the
// wrong text — it would make a row clickable that has nothing more to show.
func TestARewindForgetsWhatCouldBeExpanded(t *testing.T) {
	clipped, full := longResult(t)
	m := newSessionModel(t)

	// A user turn, then a clipped result, so there is a mark to rewind to and a
	// session event for the store to cut at.
	sendTurn(t, m, "run the tests")
	m.history = append(m.history, line{kindToolRes, clipped})
	m.keepClipped(len(m.history)-1, clipped, full)
	if len(m.clippedResults) == 0 {
		t.Fatal("the fixture recorded nothing to expand")
	}

	m.rewind()
	if got := len(m.clippedResults); got != 0 {
		t.Errorf("%d expandable results survived the rewind", got)
	}
	// The guard has to fire on the cut, not on the length: the map entry the
	// next turn would have inherited is the one at the cut index.
	if len(m.history) > 0 {
		for idx := range m.clippedResults {
			if idx >= len(m.history) {
				t.Fatalf("a stale entry survived at index %d", idx)
			}
		}
	}
}

// The note is advice, not a refusal, and it rides in the result the model asked
// for — but the user is reading this transcript too, so the same line is drawn
// under the result. A program that quietly steers the agent is a program whose
// behaviour changes with nothing on screen to explain it.
func TestANoteIsDrawnUnderTheResult(t *testing.T) {
	body := renderToolResult(map[string]any{
		"output": "a.go:1: package a\n",
		"note":   "12 calls in a row have only read. Reading stops paying once you know what to change.",
	})
	if !strings.Contains(body, "a.go:1: package a") {
		t.Fatal("the note replaced the result it was attached to")
	}
	if !strings.Contains(body, "12 calls in a row") {
		t.Fatalf("the note is not on screen: %q", body)
	}
	// A result with no note gains nothing: the line appears only when a decorator
	// put one there, and an empty one is not worth a row.
	plain := renderToolResult(map[string]any{"output": "a.go:1: package a\n"})
	if strings.Contains(plain, i18n.T("note: ")) {
		t.Errorf("a result with no note grew one: %q", plain)
	}
}
