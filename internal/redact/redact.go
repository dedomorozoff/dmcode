// Package redact hides secrets before they reach a transcript, an export, an
// audit log or a JSON stream.
//
// Two kinds of secret are removed:
//
//   - values the process already knows: provider keys from settings.json and
//     environment variables whose names say they hold a secret (TOKEN, SECRET,
//     PASSWORD, API_KEY, …);
//   - shapes that are credentials even when the value is unknown: `Bearer ...`
//     and `sk-...`.
//
// The first list only catches exact values, so it is backed by the second: a
// secret echoed from a file the process never read is still matched by its
// shape. Both leave a visible marker, [REDACTED], because a silent removal
// would make the surrounding output look complete when part of it is gone.
package redact

import (
	"os"
	"regexp"
	"sort"
	"strings"
	"sync"

	"github.com/dedomorozoff/dmcode/internal/settings"
)

// Marker replaces every removed secret.
const Marker = "[REDACTED]"

var (
	mu      sync.RWMutex
	secrets []string
)

// Register adds exact secret values to redact. Short values are ignored: a
// one- or two-character variable name accidentally caught by the name heuristics
// would otherwise turn every occurrence of that character in every result into
// [REDACTED].
func Register(values ...string) {
	mu.Lock()
	defer mu.Unlock()
	for _, v := range values {
		v = strings.TrimSpace(v)
		if len(v) < 4 {
			continue
		}
		dup := false
		for _, s := range secrets {
			if s == v {
				dup = true
				break
			}
		}
		if !dup {
			secrets = append(secrets, v)
		}
	}
	// Longest first so a key that contains another key is replaced whole.
	sort.Slice(secrets, func(i, j int) bool { return len(secrets[i]) > len(secrets[j]) })
}

// Reset clears the registered values (tests and a config reload).
func Reset() {
	mu.Lock()
	secrets = nil
	mu.Unlock()
}

// LoadConfigured registers the secrets the session already knows: the API key
// from settings.json and values of environment variables with a secret-like
// name. It is called once after config.LoadSettings.
func LoadConfigured() {
	var vals []string
	if s, err := settings.Load(); err == nil && s.APIKey != "" {
		vals = append(vals, s.APIKey)
	}
	if s, err := settings.Load(); err == nil && s.APIKeyVar != "" {
		if v := os.Getenv(s.APIKeyVar); v != "" {
			vals = append(vals, v)
		}
	}
	for _, kv := range os.Environ() {
		name, value, ok := strings.Cut(kv, "=")
		if !ok || value == "" {
			continue
		}
		if secretName(name) {
			vals = append(vals, value)
		}
	}
	Register(vals...)
}

// secretName reports whether an environment variable's name says it holds a
// credential. It is deliberately a name test, not a value test: guessing from
// the value would either leak a key that looks ordinary or redact every path
// and identifier in the transcript.
func secretName(name string) bool {
	n := strings.ToUpper(name)
	for _, w := range []string{"TOKEN", "SECRET", "PASSWORD", "PASSWD", "CREDENTIAL", "API_KEY", "APIKEY", "PRIVATE_KEY"} {
		if strings.Contains(n, w) {
			return true
		}
	}
	return strings.HasSuffix(n, "_KEY") || n == "KEY"
}

var (
	bearerRe = regexp.MustCompile(`(?i)\bBearer\s+[A-Za-z0-9._~+/=-]{6,}`)
	skRe     = regexp.MustCompile(`\bsk-[A-Za-z0-9_-]{8,}`)
)

// Text returns s with known and recognizable secrets replaced.
func Text(s string) string {
	if s == "" {
		return s
	}
	mu.RLock()
	vals := append([]string(nil), secrets...)
	mu.RUnlock()
	for _, v := range vals {
		if strings.Contains(s, v) {
			s = strings.ReplaceAll(s, v, Marker)
		}
	}
	s = bearerRe.ReplaceAllString(s, "Bearer "+Marker)
	s = skRe.ReplaceAllString(s, Marker)
	return s
}

// Value redacts every string inside a decoded JSON value, keeping its shape so
// the model still sees that a field was present and what type it held.
func Value(v any) any {
	switch x := v.(type) {
	case string:
		return Text(x)
	case map[string]any:
		out := make(map[string]any, len(x))
		for k, val := range x {
			out[k] = Value(val)
		}
		return out
	case []any:
		out := make([]any, len(x))
		for i, val := range x {
			out[i] = Value(val)
		}
		return out
	case []string:
		out := make([]string, len(x))
		for i, val := range x {
			out[i] = Text(val)
		}
		return out
	default:
		return v
	}
}
