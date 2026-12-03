package ui

import (
	"strings"
	"testing"

	"github.com/dedomorozoff/dmcode/internal/llm"
)

// TestAShrinkNoteIsPrinted: an endpoint that forced a smaller tool set is not a
// retry, and the transcript must not describe it as one. "attempt 1/1 in 0ms"
// would answer a question nobody asked; the figure and the count are the part
// the user can act on.
func TestAShrinkNoteIsPrinted(t *testing.T) {
	m := &uiModel{}
	m.Update(retryMsg{ev: llm.RetryEvent{Shrink: &llm.Shrink{
		Cap: 16000, Kept: 6, Total: 28, Trimmed: 2,
	}}})
	if len(m.history) != 1 {
		t.Fatalf("the note produced %d history rows, want 1", len(m.history))
	}
	got := m.history[0].text
	for _, want := range []string{"16000", "6", "28", "2"} {
		if !strings.Contains(got, want) {
			t.Errorf("the note does not mention %q: %q", want, got)
		}
	}
	if strings.Contains(got, "0ms") || strings.Contains(got, "attempt") {
		t.Errorf("a shrink was drawn as a retry: %q", got)
	}
	if m.statusText == "" {
		t.Error("the status line was left empty")
	}
	if m.history[0].kind != kindSys {
		t.Errorf("the note is not a system row: %d", m.history[0].kind)
	}
}

// TestAnOrdinaryRetryStillReadsAsARetry: the shrink branch must not swallow the
// backoff note the transcript already had.
func TestAnOrdinaryRetryStillReadsAsARetry(t *testing.T) {
	m := &uiModel{}
	m.Update(retryMsg{ev: llm.RetryEvent{Attempt: 2, Max: 3, Wait: 1500, Reason: "HTTP 429"}})
	if len(m.history) != 1 {
		t.Fatalf("the retry produced %d history rows, want 1", len(m.history))
	}
	if got := m.history[0].text; !strings.Contains(got, "2/3") {
		t.Errorf("the attempt count is missing: %q", got)
	}
}
