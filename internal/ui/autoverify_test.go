package ui

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/dedomorozoff/dmcode/internal/settings"
)

func TestAutoVerifyCommandIsOfferedAndChangesTheSetting(t *testing.T) {
	m := suggestModel(t)
	if !hasCommand(suggestTexts(t, m, "/auto_verify"), "/auto_verify") {
		t.Error("the /auto_verify command is not offered in the / list")
	}

	t.Setenv("DMCODE_SETTINGS_PATH", filepath.Join(t.TempDir(), "settings.json"))
	m = newSessionModel(t)
	m.showAutoVerify("")
	if !strings.Contains(historyText(m), "off") {
		t.Errorf("/auto_verify did not report the default mode:\n%s", historyText(m))
	}

	m.showAutoVerify("always")
	st, err := settings.Load()
	if err != nil {
		t.Fatal(err)
	}
	if st.AutoVerify != settings.AutoVerifyAlways {
		t.Errorf("settings.AutoVerify = %q, want always", st.AutoVerify)
	}

	before := len(m.history)
	m.showAutoVerify("sometimes")
	if len(m.history) != before {
		t.Error("a bad argument appended rows instead of a usage line")
	}
	if !strings.Contains(m.statusText, "usage") {
		t.Errorf("status = %q, want a usage line", m.statusText)
	}
}

func TestAnEditShowsItsAutoVerifyResult(t *testing.T) {
	got := renderToolResult(map[string]any{
		"replacements": float64(1),
		"diff":         "+1: two",
		"auto_verify": map[string]any{
			"ok":     false,
			"passed": float64(0),
			"failed": float64(1),
			"commands": []any{
				map[string]any{"command": "go vet ./...", "ok": false, "error_excerpt": "x.go:2: undefined: y"},
			},
		},
	})
	if !strings.Contains(got, "go vet ./...") || !strings.Contains(got, "undefined: y") {
		t.Errorf("the edit result did not show the failed check:\n%s", got)
	}
}
