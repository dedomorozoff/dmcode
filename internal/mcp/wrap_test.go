package mcp

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"google.golang.org/adk/v2/agent"
	"google.golang.org/adk/v2/model"
	"google.golang.org/adk/v2/tool"
	"google.golang.org/adk/v2/tool/toolutils"
	"google.golang.org/genai"

	"github.com/dedomorozoff/dmcode/internal/audit"
	"github.com/dedomorozoff/dmcode/internal/budget"
	"github.com/dedomorozoff/dmcode/internal/perm"
	"github.com/dedomorozoff/dmcode/internal/redact"
	"github.com/dedomorozoff/dmcode/internal/toolerr"
)

// fakeTool stands in for what an MCP server hands the ADK: a name from outside
// dmcode, with a declaration and a Run that records whether it was reached.
type fakeTool struct {
	name   string
	calls  int
	result map[string]any
	err    error
}

func isolateAudit(t *testing.T) {
	t.Helper()
	t.Setenv(audit.EnvDir, t.TempDir())
	redact.Reset()
	t.Cleanup(redact.Reset)
	audit.SetSession("mcp-test")
	t.Cleanup(func() { audit.SetSession("") })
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
	if f.result != nil {
		return f.result, f.err
	}
	if f.err != nil {
		return nil, f.err
	}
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
	isolateAudit(t)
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
	isolateAudit(t)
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
	isolateAudit(t)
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
	isolateAudit(t)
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
	isolateAudit(t)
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

func TestMCPAllowedCallIsRedactedAndAudited(t *testing.T) {
	isolateAudit(t)
	redact.Register("mcp-secret-token")
	inner := &fakeTool{
		name:   "fetch",
		result: map[string]any{"text": "token=mcp-secret-token"},
	}
	ts, err := Wrap([]tool.Tool{inner}, "docs", Policy{
		Perm:   policyWithRules(t, `{"rules":[{"action":"mcp","resource":"docs/*","effect":"allow"}]}`),
		Budget: budget.New(),
	})
	if err != nil {
		t.Fatal(err)
	}
	out, err := ts[0].(interface {
		Run(agent.Context, any) (map[string]any, error)
	}).Run(nil, map[string]any{"q": "mcp-secret-token"})
	if err != nil {
		t.Fatal(err)
	}
	text, _ := out["text"].(string)
	if strings.Contains(text, "mcp-secret-token") || !strings.Contains(text, redact.Marker) {
		t.Errorf("the MCP result was not redacted: %q", text)
	}
	recs, err := audit.Tail("mcp-test", 10)
	if err != nil || len(recs) != 1 {
		t.Fatalf("audit tail = %v, %v; want one record", recs, err)
	}
	if recs[0].Tool != "fetch" || recs[0].Decision != "allow" {
		t.Errorf("audit record = %+v", recs[0])
	}
	argsJSON, _ := json.Marshal(recs[0].Args)
	if strings.Contains(string(argsJSON), "mcp-secret-token") {
		t.Errorf("secret leaked into audit args: %s", argsJSON)
	}
	raw, err := os.ReadFile(audit.File("mcp-test"))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), "mcp-secret-token") {
		t.Errorf("secret leaked into the audit file: %s", raw)
	}
}

func TestMCPToolErrorIsClassifiedAndAudited(t *testing.T) {
	isolateAudit(t)
	inner := &fakeTool{name: "boom", err: errors.New("open x: permission denied")}
	ts, err := Wrap([]tool.Tool{inner}, "docs", Policy{
		Perm:   policyWithRules(t, `{"rules":[{"action":"mcp","resource":"docs/*","effect":"allow"}]}`),
		Budget: budget.New(),
	})
	if err != nil {
		t.Fatal(err)
	}
	out, err := ts[0].(interface {
		Run(agent.Context, any) (map[string]any, error)
	}).Run(nil, map[string]any{})
	if err != nil {
		t.Fatalf("the classifier should turn a tool error into a result: %v", err)
	}
	if out["error_category"] != toolerr.Permission {
		t.Errorf("error_category = %v, want %q (out=%v)", out["error_category"], toolerr.Permission, out)
	}
	if _, ok := out["what_to_do"]; !ok {
		t.Errorf("classified result has no what_to_do: %v", out)
	}
	recs, err := audit.Tail("mcp-test", 10)
	if err != nil || len(recs) != 1 {
		t.Fatalf("audit tail = %v, %v; want one record", recs, err)
	}
	if recs[0].Decision != "error" || !strings.Contains(recs[0].Reason, "permission denied") {
		t.Errorf("audit record = %+v", recs[0])
	}
}

func TestMCPPackedToolCarriesAuditAndClassifier(t *testing.T) {
	isolateAudit(t)
	inner := &fakeTool{name: "read", err: errors.New("not found")}
	ts, err := Wrap([]tool.Tool{inner}, "docs", Policy{
		Perm:   policyWithRules(t, `{"rules":[{"action":"mcp","resource":"docs/*","effect":"allow"}]}`),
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
	packed, ok := req.Tools["read"].(interface {
		Run(agent.Context, any) (map[string]any, error)
	})
	if !ok {
		t.Fatalf("request carried %T, want a runnable tool", req.Tools["read"])
	}
	out, err := packed.Run(nil, map[string]any{})
	if err != nil {
		t.Fatal(err)
	}
	if out["error_category"] != toolerr.FixArguments {
		t.Errorf("the packed tool bypassed the error classifier: %v", out)
	}
	recs, err := audit.Tail("mcp-test", 10)
	if err != nil || len(recs) != 1 {
		t.Fatalf("the packed tool bypassed the audit layer: tail=%v err=%v", recs, err)
	}
}

func TestClassifyMCPUsesServerAndTool(t *testing.T) {
	c := perm.ClassifyMCP("docs", "read")
	if c.Action != perm.MCP || len(c.Fixed) != 1 || c.Fixed[0] != "docs/read" {
		t.Errorf("ClassifyMCP = %+v, want mcp with fixed docs/read", c)
	}
}
