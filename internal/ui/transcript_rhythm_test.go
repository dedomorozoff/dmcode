package ui

import (
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"
)

// turnBlock is the transcript two ordinary turns produce: a prompt, a tool
// call and its output, and a reply.
func turnBlock(prompt, reply string) []line {
	return []line{
		{kindUser, prompt},
		{kindTool, "read_file main.go"},
		{kindToolRes, "     1 package main"},
		{kindAgent, reply},
	}
}

// TestATurnIsSetOffByABlankRow pins the rhythm of the transcript: the eye has
// to be able to find where one turn ended without reading the text, and one
// blank row before each prompt but the first is the whole of that rule.
//
// The row is drawn, not stored. The history is the record of the conversation —
// a rewind counts it, an export prints it, /debug lists it — so a blank line in
// it would be a message nobody sent, and a rewind would cut at a message that
// was never there.
func TestATurnIsSetOffByABlankRow(t *testing.T) {
	m := newTurnModel(t)
	first := turnBlock("первый вопрос", "первый ответ")
	second := turnBlock("второй вопрос", "второй ответ")
	m.history = append(m.history, first...)
	m.history = append(m.history, second...)
	before := len(m.history)

	rows := strings.Split(ansi.Strip(m.renderHistory()), "\n")
	if len(m.history) != before {
		t.Fatalf("the renderer changed the history: %d lines, want %d", len(m.history), before)
	}

	// The second prompt is the only row that may be preceded by a blank one.
	promptRow := -1
	for i, r := range rows {
		if strings.Contains(r, "второй вопрос") {
			promptRow = i
			break
		}
	}
	if promptRow < 1 {
		t.Fatalf("the second prompt is not in the transcript:\n%s", strings.Join(rows, "\n"))
	}
	if strings.TrimSpace(rows[promptRow-1]) != "" {
		t.Errorf("no blank row before the second prompt; the row above is %q", rows[promptRow-1])
	}
	// And the gap is a gap, not a growing one: two rows would read as a missing
	// message, and a renderer that appended one on every frame would never be
	// noticed by a test that only looked at the line above.
	if promptRow >= 2 && strings.TrimSpace(rows[promptRow-2]) == "" {
		t.Errorf("the turn gap is two rows thick:\n%s", strings.Join(rows, "\n"))
	}
}

// TestTheFirstTurnIsNotPushedDown keeps the banner and the first prompt
// together: the welcome already ends with a blank row, and a second one there
// would leave the first screen with a hole in it.
func TestTheFirstTurnIsNotPushedDown(t *testing.T) {
	m := newTurnModel(t)
	m.history = append(m.history, line{kindSys, ""}, line{kindLogo, logo}, line{kindKeys, "esc stop"})
	m.history = append(m.history, turnBlock("первый вопрос", "ответ")...)

	rows := strings.Split(ansi.Strip(m.renderHistory()), "\n")
	for i, r := range rows {
		if strings.Contains(r, "первый вопрос") {
			if i+1 < len(rows) && strings.TrimSpace(rows[i+1]) == "" {
				// A trailing blank after the prompt is a wrap artefact, not a gap.
				continue
			}
			if i > 0 && strings.TrimSpace(rows[i-1]) != "" {
				t.Errorf("the first prompt has no breathing room above it")
			}
			return
		}
	}
	t.Fatal("the first prompt is not in the transcript")
}

// TestTheClickIndexCountsTheTurnGap is the guard on the half of the gap that a
// picture cannot show: rowRefs is positional, so a screen row written without
// an entry shifts every citation and every change block below it by one — and
// the click then opens the file at the wrong line, silently.
func TestTheClickIndexCountsTheTurnGap(t *testing.T) {
	m := newTurnModel(t)
	m.history = append(m.history, turnBlock("первый вопрос", "ответ")...)
	// A change block two turns later is the row a click has to resolve.
	m.history = append(m.history, turnBlock("второй вопрос", "ответ")...)
	m.history = append(m.history, line{kindTool, "edit_file main.go"}, line{
		kind: kindDiff,
		text: "── main.go\n-12: old\n+12: new",
	})

	content := m.renderHistory()
	rows := strings.Split(content, "\n")
	if len(rows) > 0 && rows[len(rows)-1] == "" {
		rows = rows[:len(rows)-1]
	}
	if len(m.rowRefs) != len(rows) {
		t.Fatalf("the click index has %d entries for %d rows", len(m.rowRefs), len(rows))
	}
	for i, r := range rows {
		ref := m.rowRefs[i]
		if ref.line == 0 {
			continue
		}
		if !strings.Contains(ansi.Strip(r), "12") {
			t.Errorf("row %d (%q) is indexed as %s, which is not a number on it", i, ansi.Strip(r), ref.String())
		}
		if ref.path != "main.go" || ref.line != 12 {
			t.Errorf("row %d resolved to %s, want main.go:12", i, ref.String())
		}
	}
}

// TestAPromptWearsItsBarOnEveryRow keeps a wrapped prompt reading as one block.
// A marker on the first row only leaves the continuation looking like something
// the agent said, which is exactly the confusion the bar exists to remove.
func TestAPromptWearsItsBarOnEveryRow(t *testing.T) {
	m := newTurnModel(t)
	m.width = 60
	m.layout()
	m.history = append(m.history, line{kindUser, strings.Repeat("слово ", 30)})

	rows := strings.Split(ansi.Strip(m.renderHistory()), "\n")
	seen := 0
	for _, r := range rows {
		r = strings.TrimRight(r, " ")
		if r == "" {
			continue
		}
		if !strings.HasPrefix(strings.TrimLeft(r, " "), promptBar) {
			t.Errorf("a row of the prompt has no bar: %q", r)
		}
		seen++
	}
	if seen < 3 {
		t.Fatalf("the prompt did not wrap (%d rows), so the test proves nothing", seen)
	}
}

// stripAll is a list of rows with their escapes removed, for a failure message a
// reader can compare line by line.
func stripAll(rows []string) string {
	out := make([]string, len(rows))
	for i, r := range rows {
		out[i] = ansi.Strip(r)
	}
	return strings.Join(out, "\n")
}

// TestTheKeyMapIsTwoColumnsWhenThereIsRoom pins the first screen's layout: the
// hint is a table of keys, and its columns are as wide as their own contents so
// the right-hand key starts a column instead of floating mid-row.
func TestTheKeyMapIsTwoColumnsWhenThereIsRoom(t *testing.T) {
	hint := "ctrl+e editor · ctrl+p commands · ctrl+b panel · ctrl+y copy · ctrl+q quit · up/down history · esc stop"
	rows := rowRows(hint, 54, m0(kindKeys)).rows
	if len(rows) != 4 {
		t.Fatalf("the key map took %d rows for 7 keys, want 4 (two columns):\n%s", len(rows), strings.Join(rows, "\n"))
	}

	// Every row that has a second key puts it at the same column. The test finds
	// the key by name rather than by counting spaces: the left cell is padded to
	// its column width, so a run of spaces is the padding and the gutter run
	// together and its length says nothing about where the column starts.
	rightKeys := []string{"ctrl+q", "up/down", "esc"}
	col := -1
	for i, r := range rows {
		if i >= len(rightKeys) {
			break
		}
		at := strings.Index(ansi.Strip(r), rightKeys[i])
		if at < 0 {
			t.Fatalf("row %d has no second key (%s): %q", i, rightKeys[i], ansi.Strip(r))
		}
		if col < 0 {
			col = at
			continue
		}
		if at != col {
			t.Errorf("the second column starts at %d on one row and %d on another:\n%s", col, at, stripAll(rows))
		}
	}
	if col < 0 {
		t.Fatalf("no row carries a second column:\n%s", stripAll(rows))
	}

	// The two styles are both applied: a key and its meaning are not the same
	// colour, or the table is one column of dim text again.
	if !strings.Contains(rows[0], sgrPrefix(styleKey.Render("x"))) {
		t.Errorf("the keys are not drawn in the key style: %q", rows[0])
	}
	if !strings.Contains(rows[0], sgrPrefix(styleHint.Render("x"))) {
		t.Errorf("the meanings are not drawn in the hint style: %q", rows[0])
	}
}

// TestTheKeyMapFallsBackToProse narrows the panel until a column cannot hold
// its labels, and asserts the sentence comes back: a clipped table is worse than
// the paragraph it replaced, because half a hint is not a hint.
func TestTheKeyMapFallsBackToProse(t *testing.T) {
	hint := "ctrl+e editor · ctrl+p commands · ctrl+b panel · ctrl+y copy · ctrl+q quit · up/down history · esc stop"
	for width := 20; width <= 40; width++ {
		for _, r := range rowRows(hint, width, m0(kindKeys)).rows {
			if w := ansi.StringWidth(r); w > width {
				t.Errorf("width %d: a row is %d cells wide: %q", width, w, ansi.Strip(r))
			}
			if strings.Contains(ansi.Strip(r), "·") {
				t.Errorf("width %d: the sentence was not reshaped at all: %q", width, ansi.Strip(r))
			}
		}
	}
}
