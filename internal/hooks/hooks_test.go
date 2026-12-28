package hooks_test

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"google.golang.org/adk/v2/agent"
	"google.golang.org/adk/v2/model"
	"google.golang.org/adk/v2/tool"
	"google.golang.org/genai"

	"github.com/dedomorozoff/dmcode/internal/hooks"
	dmtools "github.com/dedomorozoff/dmcode/internal/tools"
)

// ---------------------------------------------------------------------------
// Config
// ---------------------------------------------------------------------------

func writeHooks(t *testing.T, name, body string) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestBothFilesApply(t *testing.T) {
	// Hooks are additive, unlike permission rules: a global formatter and a
	// project one are two things the user wants, not two answers to one
	// question.
	global := writeHooks(t, "global.json", `{"PreToolUse":[{"command":"global-hook"}]}`)
	project := writeHooks(t, "project.json", `{"PreToolUse":[{"command":"project-hook"}]}`)
	var ran []string
	s := hooks.Load("", func(_ context.Context, cmd string, _ []byte) (string, int, error) {
		ran = append(ran, cmd)
		return "", 0, nil
	}, global, project)
	s.Pre(context.Background(), "write_file", nil)
	if len(ran) != 2 || ran[0] != "global-hook" || ran[1] != "project-hook" {
		t.Errorf("ran %v, want both hooks in file order", ran)
	}
}

func TestABrokenFileIsReportedAndSkippedWhole(t *testing.T) {
	p := writeHooks(t, "hooks.json", `{"PreToolUse":[{"command":"good"},{"command":`+"\n")
	s := hooks.Load("", nil, p)
	if len(s.Broken) != 1 || !strings.Contains(s.Broken[0], p) {
		t.Errorf("broken = %v, want one entry naming the file", s.Broken)
	}
	if s.Len() != 0 {
		t.Errorf("a malformed file loaded %d hooks; half a file is not a policy", s.Len())
	}
}

func TestAnUnknownEventIsSaidOutLoud(t *testing.T) {
	// A file naming an event dmcode does not wire loads nothing for it and would
	// do nothing at all. Silence there is the worst answer: the user believes a
	// hook is running.
	p := writeHooks(t, "hooks.json", `{"Notification":[{"command":"x"}],"PermissionRequest":[{"command":"y"}]}`)
	s := hooks.Load("", nil, p)
	if s.Len() != 0 {
		t.Errorf("nothing should have loaded, got %d hooks", s.Len())
	}
	if len(s.Notes) != 2 {
		t.Fatalf("notes = %v, want one per unknown event", s.Notes)
	}
	joined := strings.Join(s.Notes, " ")
	for _, want := range []string{"Notification", "PermissionRequest"} {
		if !strings.Contains(joined, want) {
			t.Errorf("the note does not name %q: %s", want, joined)
		}
	}
}

func TestAllWiredEventsLoadAndRun(t *testing.T) {
	p := writeHooks(t, "hooks.json", `{
		"UserPromptSubmit":[{"command":"prompt-hook"}],
		"SessionStart":[{"command":"start-hook"}],
		"Stop":[{"command":"stop-hook"}],
		"SubagentStop":[{"command":"sub-hook","matcher":"reviewer"},{"command":"sub-default"}],
		"PreCompact":[{"command":"compact-hook"}]
	}`)
	ex, calls := fakeExec(t, map[string]answer{
		"prompt-hook":  {out: `{"additionalContext":"from prompt hook"}`, code: 0},
		"start-hook":   {out: "started", code: 0},
		"stop-hook":    {out: "stopped", code: 0},
		"sub-hook":     {out: "", code: 0},
		"sub-default":  {out: "", code: 0},
		"compact-hook": {out: "", code: 2},
	})
	s := hooks.Load("", ex, p)
	if s.Len() != 6 {
		t.Fatalf("loaded %d hooks, want 6", s.Len())
	}
	if out := s.UserPromptSubmit(context.Background(), "hello"); out.Context != "from prompt hook" {
		t.Errorf("UserPromptSubmit context = %+v", out)
	}
	if out := s.SessionStart(context.Background(), "startup"); out.Deny {
		t.Errorf("SessionStart unexpectedly denied: %+v", out)
	}
	if out := s.Stop(context.Background(), "done"); out.Deny {
		t.Errorf("Stop denial must become a note, got %+v", out)
	}
	// The matcher limits the SubagentStop hook to the named agent.
	s.SubagentStop(context.Background(), "reviewer", "report")
	s.SubagentStop(context.Background(), "researcher", "report")
	var ran []string
	for _, c := range *calls {
		ran = append(ran, c.command)
	}
	sub := 0
	for _, r := range ran {
		if r == "sub-hook" {
			sub++
		}
	}
	if sub != 1 {
		t.Errorf("matched SubagentStop hook ran %d times, want once: %v", sub, ran)
	}
	if out := s.PreCompact(context.Background(), "old turns"); !out.Deny || !strings.Contains(out.Reason, "refused") {
		t.Errorf("PreCompact exit 2 should deny: %+v", out)
	}
}

func TestMatcherSelectsTools(t *testing.T) {
	p := writeHooks(t, "hooks.json", `{"PreToolUse":[
		{"command":"shell-only","matcher":"run_command"},
		{"command":"mcp-only","matcher":"mcp_*"},
		{"command":"all"}
	]}`)
	ex, calls := fakeExec(t, map[string]answer{})
	s := hooks.Load("", ex, p)
	s.Pre(context.Background(), "run_command", nil)
	s.Pre(context.Background(), "mcp_github_search", nil)
	s.Pre(context.Background(), "read_file", nil)
	counts := map[string]int{}
	for _, c := range *calls {
		counts[c.command]++
	}
	if counts["shell-only"] != 1 || counts["mcp-only"] != 1 || counts["all"] != 3 {
		t.Errorf("matcher counts = %v, want shell-only 1, mcp-only 1, all 3 (every hook ran on run_command? no)", counts)
	}
	if counts["shell-only"] != 1 || counts["mcp-only"] != 1 {
		t.Errorf("a matcher hook ran on a tool it does not name: %v", counts)
	}
}

func TestAMissingFileIsNotABrokenOne(t *testing.T) {
	s := hooks.Load("", nil, filepath.Join(t.TempDir(), "nope.json"))
	if len(s.Broken) != 0 || s.Len() != 0 {
		t.Errorf("broken = %v, hooks = %d; a missing file is the normal case", s.Broken, s.Len())
	}
}

// ---------------------------------------------------------------------------
// Decisions
// ---------------------------------------------------------------------------

type execCall struct {
	command string
	stdin   []byte
}

func fakeExec(t *testing.T, answer map[string]struct {
	out  string
	code int
	err  error
}) (hooks.Exec, *[]execCall) {
	t.Helper()
	var calls []execCall
	return func(_ context.Context, cmd string, stdin []byte) (string, int, error) {
		calls = append(calls, execCall{cmd, stdin})
		a, ok := answer[cmd]
		if !ok {
			return "", 0, nil
		}
		return a.out, a.code, a.err
	}, &calls
}

type answer = struct {
	out  string
	code int
	err  error
}

func withPre(t *testing.T, body string, ex hooks.Exec) *hooks.Set {
	t.Helper()
	return hooks.Load("", ex, writeHooks(t, "hooks.json", body))
}

func TestExitTwoBlocksAndSaysWhy(t *testing.T) {
	ex, calls := fakeExec(t, map[string]answer{
		"guard.sh": {out: "no pushes from here\n", code: 2},
	})
	s := withPre(t, `{"PreToolUse":[{"command":"guard.sh"}]}`, ex)
	got := s.Pre(context.Background(), "run_command", map[string]any{"command": "git push"})
	if !got.Deny {
		t.Fatal("exit 2 did not block")
	}
	if !strings.Contains(got.Reason, "no pushes") {
		t.Errorf("reason = %q, want the hook's output", got.Reason)
	}
	if len(*calls) != 1 {
		t.Fatalf("the hook ran %d times", len(*calls))
	}
	// The payload is what the hook decides on, so it has to be there.
	var p hooks.Payload
	if err := json.Unmarshal((*calls)[0].stdin, &p); err != nil {
		t.Fatalf("stdin is not the payload JSON: %v\n%s", err, (*calls)[0].stdin)
	}
	if p.ToolName != "run_command" || p.HookEventName != "PreToolUse" {
		t.Errorf("payload = %+v, want the tool and the event", p)
	}
	if p.ToolInput["command"] != "git push" {
		t.Errorf("payload lost the tool's arguments: %v", p.ToolInput)
	}
}

func TestAJSONDecisionBlocks(t *testing.T) {
	ex, _ := fakeExec(t, map[string]answer{
		"guard.sh": {out: `{"decision":"deny","reason":"generated file"}`, code: 0},
	})
	s := withPre(t, `{"PreToolUse":[{"command":"guard.sh"}]}`, ex)
	got := s.Pre(context.Background(), "write_file", nil)
	if !got.Deny || got.Reason != "generated file" {
		t.Errorf("outcome = %+v, want a denial with the reason", got)
	}
}

func TestAFailedHookDoesNotBlock(t *testing.T) {
	// A broken hook that quietly blocked everything would be a machine nobody
	// could work on, and the user would not know which script did it.
	ex, _ := fakeExec(t, map[string]answer{
		"broken.sh": {out: "command not found\n", code: 127},
	})
	s := withPre(t, `{"PreToolUse":[{"command":"broken.sh"}]}`, ex)
	got := s.Pre(context.Background(), "read_file", nil)
	if got.Deny {
		t.Fatal("a failing hook blocked the call")
	}
	if len(got.Notes) != 1 || !strings.Contains(got.Notes[0], "127") {
		t.Errorf("notes = %v, want the exit code", got.Notes)
	}
}

func TestTheFirstDenialStopsTheRest(t *testing.T) {
	ex, calls := fakeExec(t, map[string]answer{
		"one.sh": {out: "no", code: 2},
		"two.sh": {out: "", code: 0},
	})
	s := withPre(t, `{"PreToolUse":[{"command":"one.sh"},{"command":"two.sh"}]}`, ex)
	s.Pre(context.Background(), "run_command", nil)
	if len(*calls) != 1 {
		t.Errorf("%d hooks ran after a denial, want 1", len(*calls))
	}
}

func TestAdditionalContextReachesTheModel(t *testing.T) {
	ex, _ := fakeExec(t, map[string]answer{
		"note.sh": {out: `{"additionalContext":"the build uses make, not go build"}`, code: 0},
	})
	s := withPre(t, `{"PreToolUse":[{"command":"note.sh"}]}`, ex)
	if got := s.Pre(context.Background(), "run_command", nil); got.Context == "" {
		t.Error("the hook's context was dropped")
	}
}

// ---------------------------------------------------------------------------
// Time
// ---------------------------------------------------------------------------

func TestAHookIsBoundedByItsDeadline(t *testing.T) {
	// The fake respects the context the way a real command does, which is what
	// proves the deadline is applied at all — the real process kill is measured
	// by the next test.
	blocked := func(ctx context.Context, _ string, _ []byte) (string, int, error) {
		<-ctx.Done()
		return "", -1, ctx.Err()
	}
	s := withPre(t, `{"PreToolUse":[{"command":"slow.sh","timeout_ms":50}]}`, blocked)
	start := time.Now()
	got := s.Pre(context.Background(), "read_file", nil)
	elapsed := time.Since(start)
	if elapsed > 2*time.Second {
		t.Fatalf("the deadline took %s to bite", elapsed)
	}
	if got.Deny {
		t.Error("a timed-out hook blocked the call")
	}
	if len(got.Notes) != 1 || !strings.Contains(got.Notes[0], "timed out") {
		t.Errorf("notes = %v, want a timeout", got.Notes)
	}
}

func TestARealHookThatExitsTwoBlocks(t *testing.T) {
	// Through the real shell: the one end-to-end claim that matters is that the
	// exit status a hook was told to use is the status dmcode reads. `exit 2`
	// is spelled the same way in sh and in PowerShell, which is why this test
	// is not platform-split.
	//
	// The caveat this test does not cover is worth knowing: on Windows the hook
	// runs inside pwsh, and pwsh reports a *called program's* non-zero status as
	// 1 rather than passing it through — so a bash script invoked from a hook
	// must end with `exit $LASTEXITCODE`, or speak the JSON decision instead.
	ex := func(ctx context.Context, command string, stdin []byte) (string, int, error) {
		out, err := dmtools.RunShellInput(ctx, command, t.TempDir(), stdin)
		return out, hooks.ExitCode(err), err
	}
	cfg, err := json.Marshal(hooks.Config{PreToolUse: []hooks.Entry{{Command: "exit 2"}}})
	if err != nil {
		t.Fatal(err)
	}
	p := filepath.Join(t.TempDir(), "hooks.json")
	if err := os.WriteFile(p, cfg, 0o644); err != nil {
		t.Fatal(err)
	}
	s := hooks.Load("", ex, p)
	got := s.Pre(context.Background(), "run_command", nil)
	if !got.Deny {
		t.Fatalf("exit 2 did not block: %+v", got)
	}
	if s.Blocked() != 1 {
		t.Errorf("blocked = %d, want 1", s.Blocked())
	}
}

func TestARealHookIsKilledAtTheDeadline(t *testing.T) {
	// Through the real shell, the real process and the real tree kill — the
	// same machinery run_command uses. A hook that sleeps is the cheapest way
	// to have a process that must die for the test to pass in time.
	if runtime.GOOS == "windows" {
		if _, err := os.Stat(`C:\cygwin64\bin\bash.exe`); err != nil {
			t.Skip("no bash to sleep in on this machine")
		}
	}
	sleep := "sleep 30"
	if runtime.GOOS == "windows" {
		sleep = `C:\cygwin64\bin\bash.exe -c "sleep 30"`
	}
	ex := func(ctx context.Context, command string, stdin []byte) (string, int, error) {
		out, err := dmtools.RunShellInput(ctx, command, t.TempDir(), stdin)
		return out, hooks.ExitCode(err), err
	}
	// Built by marshalling rather than by pasting a command line into a string:
	// a path with a backslash in it and a quoted argument is exactly the shape
	// that makes hand-written JSON invalid, and an invalid file is skipped whole.
	cfg, err := json.Marshal(hooks.Config{PreToolUse: []hooks.Entry{{Command: sleep, TimeoutMS: 300}}})
	if err != nil {
		t.Fatal(err)
	}
	p := filepath.Join(t.TempDir(), "hooks.json")
	if err := os.WriteFile(p, cfg, 0o644); err != nil {
		t.Fatal(err)
	}
	s := hooks.Load("", ex, p)
	if len(s.Broken) != 0 || s.Len() != 1 {
		t.Fatalf("the hook file did not load: broken=%v hooks=%d", s.Broken, s.Len())
	}
	start := time.Now()
	got := s.Pre(context.Background(), "read_file", nil)
	if elapsed := time.Since(start); elapsed > 10*time.Second {
		t.Fatalf("the sleeping hook took %s: the tree was not killed", elapsed)
	}
	if got.Deny {
		t.Error("a hook killed at its deadline blocked the call")
	}
	if len(got.Notes) == 0 {
		t.Error("the timeout was not reported")
	}
}

// ---------------------------------------------------------------------------
// The decorator
// ---------------------------------------------------------------------------

type countingTool struct {
	name string
	decl *genai.FunctionDeclaration
	runs int
}

func (c *countingTool) Name() string                            { return c.name }
func (c *countingTool) Description() string                     { return "counts" }
func (c *countingTool) IsLongRunning() bool                     { return false }
func (c *countingTool) Declaration() *genai.FunctionDeclaration { return c.decl }
func (c *countingTool) Run(_ agent.Context, _ any) (map[string]any, error) {
	c.runs++
	return map[string]any{"done": true}, nil
}

func TestABlockedCallNeverReachesTheTool(t *testing.T) {
	ex, _ := fakeExec(t, map[string]answer{"guard.sh": {out: "no", code: 2}})
	s := withPre(t, `{"PreToolUse":[{"command":"guard.sh"}]}`, ex)
	inner := &countingTool{name: "run_command", decl: &genai.FunctionDeclaration{Name: "run_command"}}
	ts, err := hooks.WrapAll([]tool.Tool{inner}, s)
	if err != nil {
		t.Fatal(err)
	}
	got, err := ts[0].(interface {
		Run(agent.Context, any) (map[string]any, error)
	}).Run(nil, map[string]any{"command": "git push"})
	if err != nil {
		t.Fatal(err)
	}
	if inner.runs != 0 {
		t.Error("the tool ran despite the hook")
	}
	if got["blocked_by_hook"] != true {
		t.Errorf("result = %v, want a hook block", got)
	}
	if s.Blocked() != 1 {
		t.Errorf("blocked = %d, want 1: the count is what a headless run exits 2 on", s.Blocked())
	}
}

func TestAPostHookRunsAfterTheTool(t *testing.T) {
	ex, _ := fakeExec(t, map[string]answer{
		"fmt.sh": {out: `{"additionalContext":"formatted"}`, code: 0},
	})
	s := hooks.Load("", ex, writeHooks(t, "hooks.json", `{"PostToolUse":[{"command":"fmt.sh"}]}`))
	inner := &countingTool{name: "write_file", decl: &genai.FunctionDeclaration{Name: "write_file"}}
	ts, err := hooks.WrapAll([]tool.Tool{inner}, s)
	if err != nil {
		t.Fatal(err)
	}
	got, err := ts[0].(interface {
		Run(agent.Context, any) (map[string]any, error)
	}).Run(nil, map[string]any{"path": "a.go"})
	if err != nil {
		t.Fatal(err)
	}
	if inner.runs != 1 {
		t.Fatalf("the tool ran %d times", inner.runs)
	}
	if got["done"] != true {
		t.Errorf("the tool's own result was lost: %v", got)
	}
	if got["hook_context"] != "formatted" {
		t.Errorf("hook_context = %v, want the hook's words", got["hook_context"])
	}
}

func TestTheHookedToolIsWhatTheRequestCarries(t *testing.T) {
	ex, _ := fakeExec(t, nil)
	s := withPre(t, `{"PreToolUse":[{"command":"x.sh"}]}`, ex)
	inner := &countingTool{name: "read_file", decl: &genai.FunctionDeclaration{Name: "read_file"}}
	ts, err := hooks.WrapAll([]tool.Tool{inner}, s)
	if err != nil {
		t.Fatal(err)
	}
	rp := ts[0].(interface {
		ProcessRequest(agent.Context, *model.LLMRequest) error
	})
	req := &model.LLMRequest{}
	if err := rp.ProcessRequest(nil, req); err != nil {
		t.Fatal(err)
	}
	if filed, _ := req.Tools["read_file"]; filed == tool.Tool(inner) {
		t.Fatal("the request carries the unwrapped tool: the hooks would never run")
	}
}

func TestNoHooksMeansNoWrapping(t *testing.T) {
	inner := &countingTool{name: "read_file"}
	ts, err := hooks.WrapAll([]tool.Tool{inner}, (&hooks.Set{}))
	if err != nil {
		t.Fatal(err)
	}
	if ts[0] != tool.Tool(inner) {
		t.Error("a set with no hooks rewrote the tool set")
	}
}

func TestTheDeclarationSurvives(t *testing.T) {
	ex, _ := fakeExec(t, nil)
	s := withPre(t, `{"PreToolUse":[{"command":"x.sh"}]}`, ex)
	inner := &countingTool{name: "read_file", decl: &genai.FunctionDeclaration{Name: "read_file", Description: "reads"}}
	ts, err := hooks.WrapAll([]tool.Tool{inner}, s)
	if err != nil {
		t.Fatal(err)
	}
	got := ts[0].(interface {
		Declaration() *genai.FunctionDeclaration
	}).Declaration()
	if got == nil || got.Name != "read_file" || got.Description != "reads" {
		t.Errorf("declaration = %+v, want the tool's own", got)
	}
}
