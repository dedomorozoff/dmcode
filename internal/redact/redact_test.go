package redact

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestTextHidesKnownSecretsAndCredentialShapes(t *testing.T) {
	Reset()
	t.Cleanup(Reset)
	Register("my-provider-key-123456")
	in := "key=my-provider-key-123456 auth: Bearer abcdef1234567890 other sk-abcdefghijklmnop"
	got := Text(in)
	for _, leak := range []string{"my-provider-key-123456", "abcdef1234567890", "sk-abcdefghijklmnop"} {
		if strings.Contains(got, leak) {
			t.Errorf("redaction leaked %q: %s", leak, got)
		}
	}
	if strings.Count(got, Marker) != 3 {
		t.Errorf("expected three markers, got %q", got)
	}
}

func TestShortValuesAreNotRegistered(t *testing.T) {
	Reset()
	t.Cleanup(Reset)
	Register("ab", "abcdef")
	if got := Text("ab cd abcdef"); !strings.Contains(got, "ab") || strings.Contains(got, "abcdef") {
		t.Errorf("short value was redacted or long value was not: %q", got)
	}
}

func TestLoadConfiguredReadsSettingsAndSecretEnvNames(t *testing.T) {
	Reset()
	t.Cleanup(Reset)
	dir := t.TempDir()
	cfg := filepath.Join(dir, "settings.json")
	if err := os.WriteFile(cfg, []byte(`{"api_key":"settings-secret-value"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("DMCODE_SETTINGS_PATH", cfg)
	t.Setenv("MY_EXAMPLE_TOKEN", "env-token-secret-value")
	t.Setenv("ORDINARY_VAR", "ordinary-value")
	LoadConfigured()
	got := Text("a settings-secret-value b env-token-secret-value c ordinary-value")
	if strings.Contains(got, "settings-secret-value") || strings.Contains(got, "env-token-secret-value") {
		t.Errorf("configured secrets leaked: %q", got)
	}
	if !strings.Contains(got, "ordinary-value") {
		t.Errorf("a non-secret variable was redacted: %q", got)
	}
}

func TestValueKeepsShape(t *testing.T) {
	Reset()
	t.Cleanup(Reset)
	Register("secret-value-xyz")
	got := Value(map[string]any{
		"output": "has secret-value-xyz inside",
		"n":      3,
		"list":   []any{"secret-value-xyz", true},
	}).(map[string]any)
	if got["n"] != 3 || got["list"].([]any)[1] != true {
		t.Errorf("structure was disturbed: %#v", got)
	}
	if strings.Contains(got["output"].(string), "secret-value-xyz") {
		t.Errorf("nested value leaked: %#v", got)
	}
	if strings.Contains(got["list"].([]any)[0].(string), "secret-value-xyz") {
		t.Errorf("nested list leaked: %#v", got)
	}
}
