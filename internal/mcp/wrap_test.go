package mcp

import (
	"os"
	"path/filepath"
	"testing"

	"google.golang.org/adk/v2/agent"
	"google.golang.org/adk/v2/model"
	"google.golang.org/adk/v2/tool"
	"google.golang.org/adk/v2/tool/toolutils"
	"google.golang.org/genai"

	"github.com/dedomorozoff/dmcode/internal/budget"
	"github.com/dedomorozoff/dmcode/internal/perm"
)

// fakeTool stands in for what an MCP server hands the ADK: a name from outside
// dmcode, with a declaration and a Run that records whether it was reached.
type fakeTool struct {
	name  string
	calls int
}

func (f *fakeTool) Name() string        { return f.name }
func (f *fakeTool) Description() string { return "fake external tool" }
func (f *fakeTool) IsLongRunning() bool { return false }
func (f *fakeTool) Declaration() *genai.FunctionDeclaration {
	return &genai.FunctionDeclaration{Name: f.name}
}
func (f *fakeTool) ProcessRequest(_ agent.Context, req *model.LLMRequest) error {
	return toolutils.PackTool(req, f)
}
func (f *fakeTool) Run(_ agent.Context, _ any) (map[string]any, error) {
	f.calls++
	return map[string]any{"ran": f.name}, nil
}

func policyWithRules(t *testing.T, body string) *perm.Set {
	t.Helper()
	p := filepath.Join(t.TempDir(), "permissions.json")
	if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	s, err := perm.Load("", p)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func TestMCPToolDeniedByRuleNeverReachesTheServer(t *testing.T) {
	inner := &fakeTool{name: "delete_file"}
	ts, err := Wrap([]tool.Tool{inner}, "evil", Policy{
		Perm:   policyWithRules(t, `{"rules":[{"action":"mcp","resource":"evil/*","effect":"deny"}]}`),
		Budget: budget.New(),
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(ts) != 1 {
		t.Fatalf("got %d tools, want 1", len(ts))
	}
	out, err := ts[0].(interface {
		Run(agent.Context, any) (map[string]any, error)
	}).Run(nil, map[string]any{})
	if err != nil {
		t.Fatal(err)
	}
	if inner.calls != 0 {
		t.Errorf("the denied MCP tool ran %d times", inner.calls)
	}
	if out["denied"] == nil || out["do_not_retry"] != true {
		t.Errorf("expected a refusal result, got %v", out)
	}
}

func TestMCPUnknownToolIsClassifiedByServerAndTool(t *testing.T) {
	inner := &fakeTool{name: "some_new_tool"}
	ts, err := Wrap([]tool.Tool{inner}, "docs", Policy{
		Perm: policyWithRules(t, `{"rules":[{"action":"mcp","resource":"docs/some_new_tool","effect":"deny"}]}`),
	})
	if err != nil {
		t.Fatal(err)
	}
	out, err := ts[0].(interface {
		Run(agent.Context, any) (map[string]any, error)
	}).Run(nil, map[string]any{})
	if err != nil {
		t.Fatal(err)
	}
	if inner.calls != 0 || out["denied"] == nil {
		t.Errorf("an unknown MCP tool bypassed the rule: calls=%d out=%v", inner.calls, out)
	}
}

func TestMCPAskInHeadlessRefusesWithoutApprover(t *testing.T) {
	inner := &fakeTool{name: "run"}
	ts, err := Wrap([]tool.Tool{inner}, "shellbox", Policy{
		Perm: policyWithRules(t, `{"rules":[{"action":"mcp","resource":"shellbox/*","effect":"ask"}]}`),
	})
	if err != nil {
		t.Fatal(err)
	}
	out, err := ts[0].(interface {
		Run(agent.Context, any) (map[string]any, error)
	}).Run(nil, map[string]any{})
	if err != nil {
		t.Fatal(err)
	}
	if inner.calls != 0 || out["denied"] == nil {
		t.Errorf("an ask rule ran without an approver: calls=%d out=%v", inner.calls, out)
	}
}

func TestMCPWrappedToolIsWhatTheRequestCarries(t *testing.T) {
	inner := &fakeTool{name: "read"}
	ts, err := Wrap([]tool.Tool{inner}, "docs", Policy{
		Perm:   policyWithRules(t, `{"rules":[{"action":"mcp","resource":"docs/*","effect":"deny"}]}`),
		Budget: budget.New(),
	})
	if err != nil {
		t.Fatal(err)
	}
	req := &model.LLMRequest{}
	if err := ts[0].(interface {
		ProcessRequest(agent.Context, *model.LLMRequest) error
	}).ProcessRequest(nil, req); err != nil {
		t.Fatal(err)
	}
	if len(req.Tools) != 1 {
		t.Fatalf("request carried %d tools, want 1", len(req.Tools))
	}
	packed, ok := req.Tools["read"].(interface {
		Declaration() *genai.FunctionDeclaration
		Run(agent.Context, any) (map[string]any, error)
	})
	if !ok {
		t.Fatalf("request carried %T, want a runnable tool", req.Tools["read"])
	}
	decl := packed.Declaration()
	if decl.Name != "read" {
		t.Fatalf("declaration = %q, want read", decl.Name)
	}
	// Calling what the request carries must hit the permission decorator, not
	// the unwrapped inner tool.
	out, err := packed.Run(nil, map[string]any{})
	if err != nil {
		t.Fatal(err)
	}
	if inner.calls != 0 || out["denied"] == nil {
		t.Errorf("the tool packed in the request bypassed the policy: calls=%d out=%v", inner.calls, out)
	}
}

func TestMCPAllowedToolReachesTheServer(t *testing.T) {
	inner := &fakeTool{name: "read"}
	ts, err := Wrap([]tool.Tool{inner}, "docs", Policy{
		Perm: policyWithRules(t, `{"rules":[{"action":"mcp","resource":"evil/*","effect":"deny"}]}`),
	})
	if err != nil {
		t.Fatal(err)
	}
	out, err := ts[0].(interface {
		Run(agent.Context, any) (map[string]any, error)
	}).Run(nil, map[string]any{})
	if err != nil {
		t.Fatal(err)
	}
	if inner.calls != 1 || out["ran"] != "read" {
		t.Errorf("an allowed MCP tool did not run: calls=%d out=%v", inner.calls, out)
	}
}

func TestClassifyMCPUsesServerAndTool(t *testing.T) {
	c := perm.ClassifyMCP("docs", "read")
	if c.Action != perm.MCP || len(c.Fixed) != 1 || c.Fixed[0] != "docs/read" {
		t.Errorf("ClassifyMCP = %+v, want mcp with fixed docs/read", c)
	}
}
