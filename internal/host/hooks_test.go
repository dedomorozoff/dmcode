package host_test

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	dmagent "github.com/dedomorozoff/dmcode/internal/agent"
	"github.com/dedomorozoff/dmcode/internal/config"
	"github.com/dedomorozoff/dmcode/internal/hooks"
	"github.com/dedomorozoff/dmcode/internal/host"
)

func loadHooks(t *testing.T, config string, exec hooks.Exec) *hooks.Set {
	t.Helper()
	p := filepath.Join(t.TempDir(), "hooks.json")
	if err := os.WriteFile(p, []byte(config), 0o644); err != nil {
		t.Fatal(err)
	}
	return hooks.Load("", exec, p)
}

func TestHeadlessLifecycleHooksRunLikeTheTUI(t *testing.T) {
	var mu sync.Mutex
	var payloads []map[string]any
	exec := func(ctx context.Context, command string, stdin []byte) (string, int, error) {
		var p map[string]any
		_ = json.Unmarshal(stdin, &p)
		mu.Lock()
		payloads = append(payloads, p)
		mu.Unlock()
		switch command {
		case "session-hook":
			return `{"additionalContext":"welcome from hook"}`, 0, nil
		case "prompt-hook":
			return `{"additionalContext":"extra prompt context"}`, 0, nil
		case "stop-hook":
			return `{"decision":"deny","reason":"stop trying"}`, 0, nil
		}
		return "", 0, nil
	}
	hs := loadHooks(t, `{
		"SessionStart": [{"command":"session-hook"}],
		"UserPromptSubmit": [{"command":"prompt-hook"}],
		"Stop": [{"command":"stop-hook"}]
	}`, exec)

	var got []string
	e := newEndpoint(t, prose("Hello"))
	s, err := host.Open(context.Background(), host.Config{
		Pool:        []config.Provider{newProvider(e)},
		Tools:       nil,
		Mode:        dmagent.ModeAct,
		SessionsDir: t.TempDir(),
		Hooks:       hs,
		OnHook: func(event string, out hooks.Outcome) {
			got = append(got, host.HookLines(event, out)...)
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	res := host.Print(context.Background(), s, host.PrintOptions{
		Prompt: "hi", Format: host.FormatText,
	})
	if res.Err != nil {
		t.Fatalf("the turn failed: %v", res.Err)
	}
	if res.Text != "Hello" {
		t.Errorf("answer = %q, want Hello", res.Text)
	}

	// SessionStart was given the session id dmcode settled on, source startup.
	mu.Lock()
	seen := append([]map[string]any(nil), payloads...)
	mu.Unlock()
	if len(seen) != 3 {
		t.Fatalf("hook payloads = %d, want SessionStart, UserPromptSubmit and Stop: %v", len(seen), seen)
	}
	if seen[0]["hook_event_name"] != "SessionStart" || seen[0]["source"] != "startup" || seen[0]["session_id"] != s.SessionID {
		t.Errorf("SessionStart payload = %v", seen[0])
	}
	if seen[1]["hook_event_name"] != "UserPromptSubmit" || seen[1]["prompt"] != "hi" {
		t.Errorf("UserPromptSubmit payload = %v", seen[1])
	}
	if seen[2]["hook_event_name"] != "Stop" || seen[2]["message"] != "Hello" {
		t.Errorf("Stop payload = %v, want the answer as message", seen[2])
	}

	// The prompt context reached the model, not just the transcript.
	body := e.request(t, 0)
	raw, _ := json.Marshal(body)
	if !strings.Contains(string(raw), "extra prompt context") {
		t.Errorf("UserPromptSubmit context never reached the model: %s", raw)
	}

	joined := strings.Join(got, "\n")
	for _, want := range []string{"welcome from hook", "extra prompt context", "stop trying"} {
		if !strings.Contains(joined, want) {
			t.Errorf("hook report %q does not name %q", joined, want)
		}
	}
}

func TestAHeadlessPromptRefusedByAHookEndsAsAPolicyRefusal(t *testing.T) {
	hs := loadHooks(t, `{"UserPromptSubmit":[{"command":"prompt-hook"}]}`,
		func(ctx context.Context, command string, stdin []byte) (string, int, error) {
			return "not today", 2, nil
		})
	e := newEndpoint(t, prose("should not be asked"))
	var got []string
	s, err := host.Open(context.Background(), host.Config{
		Pool:        []config.Provider{newProvider(e)},
		Mode:        dmagent.ModeAct,
		SessionsDir: t.TempDir(),
		Hooks:       hs,
		OnHook: func(event string, out hooks.Outcome) {
			got = append(got, host.HookLines(event, out)...)
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	res := host.Print(context.Background(), s, host.PrintOptions{
		Prompt: "hi", Format: host.FormatText,
	})
	if res.Err == nil {
		t.Fatal("a refused prompt still ran the turn")
	}
	var refused *host.HookRefusedError
	if !errors.As(res.Err, &refused) || !strings.Contains(res.Err.Error(), "not today") {
		t.Errorf("err = %v, want a HookRefusedError naming the reason", res.Err)
	}
	if !strings.Contains(strings.Join(got, "\n"), "not today") {
		t.Errorf("the refusal was not reported: %q", got)
	}
	// The model must never have been asked: the prompt was refused before the turn.
	e.mu.Lock()
	reqs := len(e.requests)
	e.mu.Unlock()
	if reqs != 0 {
		t.Errorf("the refused prompt reached the endpoint %d time(s)", reqs)
	}
}
