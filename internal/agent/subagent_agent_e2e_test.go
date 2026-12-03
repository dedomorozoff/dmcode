package agent_test

// Does a definition's `model:` actually move the delegation to another
// endpoint? The plan's acceptance says an agent with `model:` goes elsewhere,
// and "elsewhere" is only provable against a server that would notice.

import (
	"context"
	"strings"
	"testing"

	"google.golang.org/adk/v2/agent"
	"google.golang.org/adk/v2/runner"
	"google.golang.org/adk/v2/tool"
	"google.golang.org/genai"

	dmagent "github.com/dedomorozoff/dmcode/internal/agent"
	"github.com/dedomorozoff/dmcode/internal/config"
	"github.com/dedomorozoff/dmcode/internal/llm"
	"github.com/dedomorozoff/dmcode/internal/memsession"
	"github.com/dedomorozoff/dmcode/internal/subagents"
	dmtools "github.com/dedomorozoff/dmcode/internal/tools"
)

// asked is how many requests an endpoint has served so far.
func asked(e *endpoint) int {
	e.mu.Lock()
	defer e.mu.Unlock()
	return len(e.requests)
}

// definitionToolSet is the act set with a delegation tool that knows the given
// definitions and delegates through the given pool.
func definitionToolSet(t *testing.T, pool []config.Provider, catalog subagents.Catalog) []tool.Tool {
	t.Helper()
	tools, err := dmtools.MakeTools()
	if err != nil {
		t.Fatal(err)
	}
	subTool, err := dmagent.SubAgentTool(pool, tools, catalog, nil)
	if err != nil {
		t.Fatal(err)
	}
	return append(tools, subTool)
}

// runOneTurn drives a whole turn and returns the text the parent produced.
func runOneTurn(t *testing.T, pool []config.Provider, catalog subagents.Catalog, script ...[]string) (*endpoint, string) {
	t.Helper()
	if err := dmtools.SetRoot(t.TempDir()); err != nil {
		t.Fatal(err)
	}
	parent := newEndpoint(t, script...)
	full := append([]config.Provider{{BaseURL: parent.url + "/v1", Model: "main-model", API: config.APIChat}}, pool...)

	m, err := llm.BuildLLM(context.Background(), full[0])
	if err != nil {
		t.Fatal(err)
	}
	a, err := dmagent.BuildAgentMode(m, definitionToolSet(t, full, catalog), dmagent.ModeAct)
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

	var out strings.Builder
	msg := genai.NewContentFromText("who reviews the change?", genai.RoleUser)
	for ev, err := range r.Run(context.Background(), "user", "s", msg, agent.RunConfig{StreamingMode: agent.StreamingModeSSE}) {
		if err != nil {
			t.Fatalf("turn: %v", err)
		}
		if ev == nil || ev.Content == nil {
			continue
		}
		for _, part := range ev.Content.Parts {
			if part != nil && part.Text != "" {
				out.WriteString(part.Text)
			}
		}
	}
	return parent, out.String()
}

// TestADefinitionsModelReachesAnotherEndpoint is the cost lever from the plan:
// a cheap model for surveying is only cheap if the delegation really runs on
// it. Two servers, and the assertion is which one was asked.
func TestADefinitionsModelReachesAnotherEndpoint(t *testing.T) {
	reviewer := newEndpoint(t, prose("I read the change. Nothing to report."))

	catalog := subagents.Catalog{Agents: []subagents.Agent{{
		ID:   "reviewer",
		Mode: subagents.ModeSubagent,
		Body: "You review changes and report only what you can point at.",
		// The model name is how the pool is asked; the label would do as well.
		Model: "review-model",
	}}}
	pool := []config.Provider{{BaseURL: reviewer.url + "/v1", Model: "review-model", API: config.APIChat}}

	parent, answer := runOneTurn(t, pool, catalog,
		toolCall(dmagent.SubAgentName, `{"task":"review the change","agent":"reviewer"}`),
		prose("The reviewer found nothing."),
	)

	if got := asked(reviewer); got != 1 {
		t.Fatalf("the reviewer's endpoint was asked %d times, want 1 — the delegation ran on the session's endpoint", got)
	}
	req := reviewer.request(t, 0)
	if model, _ := req["model"].(string); model != "review-model" {
		t.Errorf("the delegation asked for model %q, want review-model", model)
	}
	// The body is the agent: a delegation that ran the right endpoint with the
	// wrong instruction would answer in the wrong voice on the right bill.
	if sent := wholeRequest(req); !strings.Contains(sent, "You review changes") {
		t.Errorf("the agent's instruction did not reach the wire: %s", sent)
	}
	if !strings.Contains(answer, "The reviewer found nothing") {
		t.Errorf("the parent did not finish its turn: %q", answer)
	}
	if got := asked(parent); got != 2 {
		t.Errorf("the parent endpoint was asked %d times, want 2 (call, then answer)", got)
	}
}

// TestTheDefaultDelegationStaysOnTheSessionsEndpoint: no agent, no model — the
// tool has to behave exactly as it did before definitions existed.
func TestTheDefaultDelegationStaysOnTheSessionsEndpoint(t *testing.T) {
	other := newEndpoint(t, prose("I should not be asked."))
	pool := []config.Provider{{BaseURL: other.url + "/v1", Model: "review-model", API: config.APIChat}}

	parent, _ := runOneTurn(t, pool, subagents.Catalog{},
		toolCall(dmagent.SubAgentName, `{"task":"look around"}`),
		prose("done"),
	)

	if got := asked(other); got != 0 {
		t.Errorf("an endpoint the caller did not name was asked %d times", got)
	}
	// Three, not two: the tool call, the delegation's own model call, and the
	// answer. They all land here because the default sub-agent runs on the
	// session's endpoint — which is exactly the behaviour being pinned.
	if got := asked(parent); got != 3 {
		t.Errorf("the session endpoint was asked %d times, want 3 (call, delegation, answer)", got)
	}
}

// wholeRequest is the request as one string, for a "did this reach the wire"
// assertion.
func wholeRequest(req map[string]any) string {
	var b strings.Builder
	var walk func(v any)
	walk = func(v any) {
		switch x := v.(type) {
		case string:
			b.WriteString(x)
			b.WriteString("\n")
		case []any:
			for _, item := range x {
				walk(item)
			}
		case map[string]any:
			for _, item := range x {
				walk(item)
			}
		}
	}
	walk(req)
	return b.String()
}
