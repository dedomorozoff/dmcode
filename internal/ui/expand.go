package ui

import (
	"sort"
	"strings"

	tea "charm.land/bubbletea/v2"

	"github.com/dedomorozoff/dmcode/internal/i18n"
)

// clippedResult is a tool result the transcript had to shorten, kept in both
// forms so a click can trade one for the other.
//
// The pair is stored rather than recomputed because the two must agree: the
// capped form is what the reader is looking at, and re-deriving it later would
// be a second rendering that could drift from the first. Both came out of one
// call to renderToolResponseFull.
type clippedResult struct {
	clipped string
	full    string
}

// keepClipped records that line idx of the history was clipped, and what the
// whole of it says. A result that fitted is not recorded at all: there is
// nothing to expand, and a map entry would make the row clickable for no reason.
func (m *uiModel) keepClipped(idx int, clipped, full string) {
	if full == "" || clipped == full {
		return
	}
	if m.clippedResults == nil {
		m.clippedResults = make(map[int]clippedResult)
	}
	m.clippedResults[idx] = clippedResult{clipped: clipped, full: full}
}

// forgetClipped drops the entries at or beyond n.
//
// The map is keyed by history index, and a history that shrank can grow again
// over the same indices — a rewind cuts a turn and the next one writes its tool
// result into the slot the old one left. A stale entry there would not merely
// expand the wrong text: it would make a row clickable that has nothing more to
// show.
func (m *uiModel) forgetClipped(n int) {
	for idx := range m.clippedResults {
		if idx >= n {
			delete(m.clippedResults, idx)
		}
	}
}

// toggleClipped expands or collapses one clipped result. It reports whether the
// index named something, because a click that lands on nothing must not look
// like a click that worked.
func (m *uiModel) toggleClipped(idx int) bool {
	cr, ok := m.clippedResults[idx]
	if !ok || idx < 0 || idx >= len(m.history) {
		return false
	}
	l := &m.history[idx]
	if l.kind != kindToolRes {
		return false
	}
	if l.text == cr.full {
		l.text = cr.clipped
	} else {
		l.text = cr.full
	}
	// A row that grew or shrank changes what every row below it means, and the
	// cache is aligned with the history rather than with the screen — dirtying
	// it is what makes renderHistory lay the transcript out again.
	m.historyDirty = true
	m.followVP()
	return true
}

// expandLast opens the newest clipped result that is still collapsed, or closes
// it if it is already open.
//
// It exists because a mouse is not always available: /mouse can be off, and a
// terminal that does not report clicks has no other way to reach the rest of a
// result. The newest one is the one a reader is looking at, and the one whose
// "+N more lines" they just noticed.
func (m *uiModel) expandLast() bool {
	idxs := make([]int, 0, len(m.clippedResults))
	for idx := range m.clippedResults {
		if idx < len(m.history) && m.history[idx].kind == kindToolRes {
			idxs = append(idxs, idx)
		}
	}
	if len(idxs) == 0 {
		return false
	}
	sort.Ints(idxs)
	return m.toggleClipped(idxs[len(idxs)-1])
}

// expandFrom opens or closes the result a click landed on. It is the click
// half of the same toggle /expand drives, and it is deliberately not routed
// through the file jump: a tool result names no line in any file, so a ref that
// carried both would be two meanings in one value.
func (m *uiModel) expandFrom(ref codeRef) tea.Cmd {
	if ref.expand < 0 {
		return nil
	}
	if !m.toggleClipped(ref.expand) {
		return nil
	}
	open := m.history[ref.expand].text == m.clippedResults[ref.expand].full
	if open {
		m.statusText = i18n.T("expanded the result")
	} else {
		m.statusText = strings.TrimSpace(i18n.T("collapsed the result"))
	}
	return nil
}
