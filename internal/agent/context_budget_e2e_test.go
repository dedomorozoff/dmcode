package agent_test

// The first prompt a local model sees includes the agent instruction and every
// tool schema. Before the endpoint's context reached the chat client, the
// output budget was computed from the model's name (a qwen name meant 32k), so
// on an 8k llama-server the request was prompt + max_tokens > 8k and failed on
// the very first message with "context exceeded". This drives a real turn with
// the real tool set and asks what actually went on the wire.

import (
	"context"
	"testing"

	adkagent "google.golang.org/adk/v2/agent"
	"google.golang.org/adk/v2/runner"
	"google.golang.org/genai"

	dmagent "github.com/dedomorozoff/dmcode/internal/agent"
	"github.com/dedomorozoff/dmcode/internal/config"
	"github.com/dedomorozoff/dmcode/internal/llm"
	"github.com/dedomorozoff/dmcode/internal/memsession"
)

func TestALocalModelFirstTurnLeavesRoomForTheAgentPrompt(t *testing.T) {
	ep := newEndpoint(t, prose("ok"))
	m, err := llm.BuildLLM(context.Background(), config.Provider{
		BaseURL: ep.url + "/v1",
		Model:   "qwen2.5-coder:7b",
		API:     config.APIChat,
		// The endpoint reported an 8k slot, far below the 32k the name table
		// guesses for qwen.
		Context: 8192,
	})
	if err != nil {
		t.Fatal(err)
	}
	a, err := dmagent.BuildAgentMode(m, toolSet(t), dmagent.ModeAct)
	if err != nil {
		t.Fatal(err)
	}
	r, err := runner.New(runner.Config{
		AppName: "dmcode", Agent: a,
		SessionService: memsession.NewMemory(), AutoCreateSession: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	for ev, err := range r.Run(context.Background(), "u1", "s1",
		genai.NewContentFromText("hello", genai.RoleUser),
		adkagent.RunConfig{StreamingMode: adkagent.StreamingModeSSE}) {
		if err != nil {
			t.Fatalf("the first turn failed: %v", err)
		}
		_ = ev
	}

	body := ep.request(t, 0)
	raw, ok := body["max_tokens"].(float64)
	if !ok {
		t.Fatalf("the first turn sent no max_tokens: %v", body)
	}
	got := int(raw)
	if got <= 0 || got >= 4096 {
		t.Errorf("max_tokens = %d; with an 8k endpoint context and the real tool set the prompt needs room too", got)
	}

	// The agent instruction plus every schema is larger than an 8k window, so
	// the least useful tools must have been dropped, and the coding core must
	// remain.
	tools, _ := body["tools"].([]any)
	if len(tools) == 0 {
		t.Fatal("every tool was dropped; the turn cannot edit anything")
	}
	kept := map[string]bool{}
	for _, raw := range tools {
		tool, _ := raw.(map[string]any)
		fn, _ := tool["function"].(map[string]any)
		if name, ok := fn["name"].(string); ok {
			kept[name] = true
		}
	}
	for _, name := range []string{"read_file", "write_file", "edit_file", "run_command"} {
		if !kept[name] {
			t.Errorf("%s was dropped while fitting the 8k window: %v", name, kept)
		}
	}
	if len(kept) >= 29 {
		t.Errorf("all %d tools were sent on an 8k window; the request cannot fit", len(kept))
	}
}
