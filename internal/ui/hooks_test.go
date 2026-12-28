package ui

import (
	"strings"
	"testing"
)

// A hook block and a hook's note are transcript rows, not only fields inside
// the JSON the model reads.
func TestVerifyResultIsVisibleInTheTranscript(t *testing.T) {
	got := renderToolResult(map[string]any{
		"ok":     false,
		"passed": float64(1),
		"failed": float64(1),
		"commands": []any{
			map[string]any{"command": "go test ./...", "ok": false, "duration_ms": float64(420), "error_excerpt": "--- FAIL: TestX\n  expected 1"},
			map[string]any{"command": "go vet ./...", "ok": true, "duration_ms": float64(30)},
		},
	})
	for _, want := range []string{"go test ./...", "FAIL: TestX", "go vet ./...", "1"} {
		if !strings.Contains(got, want) {
			t.Errorf("verify rendering lost %q:\n%s", want, got)
		}
	}
}

func TestHookLinesAreVisibleInTheTranscript(t *testing.T) {
	blocked := renderToolResult(map[string]any{
		"blocked_by_hook": true,
		"reason":          "the push guard said no",
		"do_not_retry":    true,
	})
	if !strings.Contains(blocked, "the push guard said no") {
		t.Errorf("a hook block is not visible:\n%s", blocked)
	}
	if strings.Contains(blocked, "blocked_by_hook") {
		t.Errorf("the internal field leaked into the transcript:\n%s", blocked)
	}
	noted := renderToolResult(map[string]any{
		"output":     "ok",
		"hook_notes": []any{"a hook exited 1: broken script"},
	})
	if !strings.Contains(noted, "broken script") {
		t.Errorf("a hook note is not visible:\n%s", noted)
	}
	withContext := renderToolResult(map[string]any{
		"output":       "ok",
		"hook_context": "remember the style guide",
	})
	if !strings.Contains(withContext, "remember the style guide") {
		t.Errorf("hook context is not visible:\n%s", withContext)
	}
}
