package ui

import (
	"strings"
	"testing"

	"github.com/dedomorozoff/dmcode/internal/audit"
)

func TestAuditCommandIsOfferedAndShowsEntries(t *testing.T) {
	m := suggestModel(t)
	if !hasCommand(suggestTexts(t, m, "/audit"), "/audit") {
		t.Error("the /audit command is not offered in the / list")
	}

	m = newSessionModel(t)
	t.Setenv(audit.EnvDir, t.TempDir())
	if err := audit.Append(m.sessionID, audit.Record{
		Tool: "run_command", Decision: "allow", DurationMS: 12,
		Args: map[string]any{"command": "go test ./..."},
	}); err != nil {
		t.Fatal(err)
	}
	m.showAudit("5")
	joined := historyText(m)
	if !strings.Contains(joined, "run_command") || !strings.Contains(joined, "go test ./...") {
		t.Errorf("/audit did not show the entry:\n%s", joined)
	}

	before := len(m.history)
	m.showAudit("many")
	if len(m.history) != before {
		t.Errorf("a bad argument appended rows instead of a usage line")
	}
	if !strings.Contains(m.statusText, "usage") {
		t.Errorf("status = %q, want a usage line", m.statusText)
	}
}

func historyText(m *uiModel) string {
	var b strings.Builder
	for _, l := range m.history {
		b.WriteString(l.text)
		b.WriteByte('\n')
	}
	return b.String()
}
