package agent_test

// A1.1 against a real endpoint and a real runner.
//
// The store test proves RewindToLastUserMessage cuts the events. What it cannot
// prove is that a runner which has already served a turn does not keep the cut
// events in its own memory — that claim is about ADK, so it needs a real
// runner and a real model. A fake endpoint would not do: the point is to ask
// the model what it knows after the rewind.
//
// Opt in with DMCODE_LIVE=1. The anonymous Pollinations host is the default
// because it carries a conversation with no key; DMCODE_LIVE_URL /
// DMCODE_LIVE_MODEL / DMCODE_LIVE_KEY override any part of that.

import (
	"context"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	adkagent "google.golang.org/adk/v2/agent"
	"google.golang.org/adk/v2/runner"
	"google.golang.org/adk/v2/tool"
	"google.golang.org/genai"

	dmagent "github.com/dedomorozoff/dmcode/internal/agent"
	"github.com/dedomorozoff/dmcode/internal/llm"
	"github.com/dedomorozoff/dmcode/internal/memsession"
)

func liveEnvOr(fallback, name string) string {
	if v := os.Getenv(name); v != "" {
		return v
	}
	return fallback
}

// TestLiveRewindCutsModelMemory drives three turns through one runner: plant
// a word, recall it, rewind the recall and the plant, then ask again. A runner
// holding on to the cut events answers with the word it should have forgotten.
func TestLiveRewindCutsModelMemory(t *testing.T) {
	if os.Getenv("DMCODE_LIVE") != "1" {
		t.Skip("set DMCODE_LIVE=1 to hit a real endpoint")
	}
	url := liveEnvOr("https://text.pollinations.ai/openai", "DMCODE_LIVE_URL")
	modelName := liveEnvOr("openai-fast", "DMCODE_LIVE_MODEL")
	key := liveEnvOr("dmcode", "DMCODE_LIVE_KEY")

	word := fmt.Sprintf("ZQX%d", time.Now().UnixNano()%100000)
	a, err := dmagent.BuildAgentMode(llm.NewChatModel(url, key, modelName), []tool.Tool{}, dmagent.ModeAct)
	if err != nil {
		t.Fatal(err)
	}
	svc := memsession.NewMemory()
	r, err := runner.New(runner.Config{
		AppName: "dmcode", Agent: a,
		SessionService: svc, AutoCreateSession: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	ask := func(prompt string) string {
		t.Helper()
		var answer string
		for ev, err := range r.Run(ctx, "u1", "s1",
			genai.NewContentFromText(prompt, genai.RoleUser),
			adkagent.RunConfig{StreamingMode: adkagent.StreamingModeSSE}) {
			if err != nil {
				t.Fatalf("the turn failed: %v", err)
			}
			if ev == nil || ev.Content == nil {
				continue
			}
			for _, p := range ev.Content.Parts {
				if p != nil && p.Text != "" {
					answer += p.Text
				}
			}
		}
		return answer
	}

	planted := ask(fmt.Sprintf("Remember the word %s. Repeat it in your answer.", word))
	if !strings.Contains(planted, word) {
		t.Fatalf("the model did not repeat the word: %q", planted)
	}
	recalled := ask("What word did I ask you to remember? Answer with the word only.")
	if !strings.Contains(recalled, word) {
		t.Fatalf("before the rewind the model could not recall %s: %q", word, recalled)
	}

	// The last user message is the recall question. Cutting once removes it;
	// the plant is the one before it. This is why VERIFICATION.md asks for two
	// ctrl+z presses when a question was asked between plant and rewind.
	for i, want := range []string{"What word", word} {
		text, ok, err := svc.RewindToLastUserMessage(ctx, "dmcode", "u1", "s1")
		if err != nil || !ok {
			t.Fatalf("rewind %d: ok=%v err=%v", i+1, ok, err)
		}
		if !strings.Contains(text, want) {
			t.Fatalf("rewind %d cut %q, want it to contain %q", i+1, text, want)
		}
	}

	forgotten := ask("What word did I ask you to remember earlier? If you do not know, say UNKNOWN.")
	t.Logf("planted=%q recalled=%q after rewind=%q", planted, recalled, forgotten)
	if strings.Contains(forgotten, word) {
		t.Fatalf("the runner still knows %s after the store was cut: %q", word, forgotten)
	}
}
