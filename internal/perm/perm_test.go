package perm_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"google.golang.org/adk/v2/agent"
	"google.golang.org/adk/v2/model"
	"google.golang.org/adk/v2/tool"
	"google.golang.org/adk/v2/tool/functiontool"
	"google.golang.org/genai"

	"github.com/dedomorozoff/dmcode/internal/perm"
	dmtools "github.com/dedomorozoff/dmcode/internal/tools"
)

// ---------------------------------------------------------------------------
// The rules themselves
// ---------------------------------------------------------------------------

func load(t *testing.T, root string, files map[string]string) *perm.Set {
	t.Helper()
	var paths []string
	for name, body := range files {
		p := filepath.Join(t.TempDir(), name)
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
		paths = append(paths, p)
	}
	s, err := perm.Load(root, paths...)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	return s
}

func TestNoRulesAllowsEverything(t *testing.T) {
	s, err := perm.Load("", filepath.Join(t.TempDir(), "absent.json"))
	if err != nil {
		t.Fatalf("a missing file is not an error: %v", err)
	}
	if d := s.Check(perm.Shell, "rm -rf /"); d != nil {
		t.Errorf("an empty policy refused something: %v", d)
	}
	if len(s.Rules()) != 0 {
		t.Errorf("rules = %v, want none", s.Rules())
	}
}

func TestTheLastMatchingRuleWins(t *testing.T) {
	s := load(t, "", map[string]string{"p.json": `{"rules":[
		{"action":"shell","resource":"git push*","effect":"deny"},
		{"action":"shell","resource":"git push --dry-run*","effect":"allow"}
	]}`})
	if d := s.Check(perm.Shell, "git push --dry-run origin main"); d != nil {
		t.Errorf("the later allow did not win: %v", d)
	}
	if d := s.Check(perm.Shell, "git push origin main"); d == nil {
		t.Error("the blanket deny stopped applying")
	}
}

func TestTheFirstMatchingRuleDoesNotWin(t *testing.T) {
	// The mirror of the test above, and the reason the order is what it is: a
	// user who appends a deny under an allow means it.
	s := load(t, "", map[string]string{"p.json": `[
		{"action":"shell","resource":"*","effect":"allow"},
		{"action":"shell","resource":"rm *","effect":"deny"}
	]`})
	if d := s.Check(perm.Shell, "rm -rf build"); d == nil {
		t.Error("the appended deny did not apply")
	}
}

func TestAWildcardCrossesSeparators(t *testing.T) {
	s := load(t, "", map[string]string{"p.json": `{"rules":[
		{"action":"edit","resource":"internal/*","effect":"deny"}
	]}`})
	for _, p := range []string{"internal/tools/tools.go", "internal/x", "internal/a/b/c.go"} {
		if d := s.Check(perm.Edit, p); d == nil {
			t.Errorf("%q was not refused", p)
		}
	}
	if d := s.Check(perm.Edit, "cmd/main.go"); d != nil {
		t.Errorf("a path outside the rule was refused: %v", d)
	}
}

func TestAPathIsMatchedInTheShapeItIsWritten(t *testing.T) {
	root := t.TempDir()
	s := load(t, root, map[string]string{"p.json": `{"rules":[
		{"action":"edit","resource":"internal/*","effect":"deny"}
	]}`})
	abs := filepath.Join(root, "internal", "tools", "tools.go")
	for _, p := range []string{"internal/tools/tools.go", "./internal/tools/tools.go", abs} {
		if d := s.Check(perm.Edit, p); d == nil {
			t.Errorf("%q was not refused — the same file has several spellings", p)
		}
	}
	if d := s.Check(perm.Edit, filepath.Join(root, "..", "outside.go")); d != nil {
		t.Errorf("a path outside the root was folded into it: %v", d)
	}
}

func TestAnActionWideRuleIsOneLine(t *testing.T) {
	s := load(t, "", map[string]string{"p.json": `{"rules":[
		{"action":"*","resource":"","effect":"deny"}
	]}`})
	for _, a := range []perm.Action{perm.Read, perm.Edit, perm.Shell, perm.Web, perm.Subagent, perm.UI} {
		if d := s.Check(a, "anything"); d == nil {
			t.Errorf("action %q escaped a blanket deny", a)
		}
	}
}

func TestEveryResourceOfACallIsChecked(t *testing.T) {
	s := load(t, "", map[string]string{"p.json": `{"rules":[
		{"action":"edit","resource":"*.env","effect":"deny"}
	]}`})
	if d := s.Check(perm.Edit, "internal/x.go", ".env"); d == nil {
		t.Error("a call whose second resource is refused was allowed")
	}
}

func TestADenialNamesTheFileAndTheRule(t *testing.T) {
	path := filepath.Join(t.TempDir(), "permissions.json")
	if err := os.WriteFile(path, []byte(`{"rules":[{"action":"shell","resource":"git push*","effect":"deny"}]}`), 0o644); err != nil {
		t.Fatal(err)
	}
	s, err := perm.Load("", path)
	if err != nil {
		t.Fatal(err)
	}
	d := s.Check(perm.Shell, "git push origin main")
	if d == nil {
		t.Fatal("no denial")
	}
	msg := d.Error()
	for _, want := range []string{path, "shell", "git push*", "git push origin main"} {
		if !strings.Contains(msg, want) {
			t.Errorf("the refusal does not mention %q: %s", want, msg)
		}
	}
}

func TestAMalformedFileIsAnErrorNamingIt(t *testing.T) {
	path := filepath.Join(t.TempDir(), "permissions.json")
	if err := os.WriteFile(path, []byte(`{"rules": [ {"action": }`), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := perm.Load("", path); err == nil || !strings.Contains(err.Error(), path) {
		t.Fatalf("err = %v, want one naming the file", err)
	}
}

func TestAnAskRuleLoadsAndAsks(t *testing.T) {
	// An ask rule is neither of the other two, and reading it as either would be
	// the user getting the opposite of what they wrote: as allow it runs, as deny
	// it is never offered.
	path := filepath.Join(t.TempDir(), "permissions.json")
	body := `{"rules":[{"action":"shell","resource":"git push*","effect":"ask"}]}`
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	set, err := perm.Load("", path)
	if err != nil {
		t.Fatalf("an ask rule did not load: %v", err)
	}
	if res, ok := set.Asks(perm.Shell, "git push --force"); !ok || res != "git push --force" {
		t.Fatalf("the rule did not ask about the command it names: %q %v", res, ok)
	}
	if _, ok := set.Asks(perm.Shell, "go test ./..."); ok {
		t.Error("a rule about git push asked about go test")
	}
	if d := set.Check(perm.Shell, "git push --force"); d != nil {
		t.Errorf("an ask rule refused instead of asking: %v", d)
	}
}

func TestAnUnknownEffectIsAnError(t *testing.T) {
	path := filepath.Join(t.TempDir(), "permissions.json")
	body := `{"rules":[{"action":"shell","resource":"*","effect":"maybe"}]}`
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := perm.Load("", path); err == nil {
		t.Fatal("a misspelled effect loaded without complaint")
	}
}

// ---------------------------------------------------------------------------
// The decorator
// ---------------------------------------------------------------------------

type fakeTool struct {
	name string
	desc string
	decl *genai.FunctionDeclaration
	runs int
	args []any
}

func (f *fakeTool) Name() string                            { return f.name }
func (f *fakeTool) Description() string                     { return f.desc }
func (f *fakeTool) IsLongRunning() bool                     { return false }
func (f *fakeTool) Declaration() *genai.FunctionDeclaration { return f.decl }
func (f *fakeTool) Run(_ agent.Context, args any) (map[string]any, error) {
	f.runs++
	f.args = append(f.args, args)
	return map[string]any{"ran": true}, nil
}

func deniedSet(t *testing.T) *perm.Set {
	t.Helper()
	return load(t, "", map[string]string{"p.json": `{"rules":[
		{"action":"shell","resource":"git push*","effect":"deny"}
	]}`})
}

func TestADeniedCallDoesNotReachTheTool(t *testing.T) {
	inner := &fakeTool{name: "run_command", decl: &genai.FunctionDeclaration{Name: "run_command"}}
	guarded, err := perm.WrapAll([]tool.Tool{inner}, deniedSet(t))
	if err != nil {
		t.Fatal(err)
	}
	got, err := guarded[0].(interface {
		Run(agent.Context, any) (map[string]any, error)
	}).Run(nil, map[string]any{"command": "git push origin main"})
	if err != nil {
		t.Fatalf("a refusal is not an error: %v", err)
	}
	if inner.runs != 0 {
		t.Error("the tool ran despite the rule")
	}
	if got["denied"] == nil {
		t.Errorf("the result does not say what was refused: %v", got)
	}
	if got["do_not_retry"] != true {
		t.Errorf("the result does not tell the model to stop: %v", got)
	}
}

func TestAnAllowedCallReachesTheTool(t *testing.T) {
	inner := &fakeTool{name: "run_command", decl: &genai.FunctionDeclaration{Name: "run_command"}}
	guarded, err := perm.WrapAll([]tool.Tool{inner}, deniedSet(t))
	if err != nil {
		t.Fatal(err)
	}
	got, err := guarded[0].(interface {
		Run(agent.Context, any) (map[string]any, error)
	}).Run(nil, map[string]any{"command": "go test ./..."})
	if err != nil {
		t.Fatal(err)
	}
	if inner.runs != 1 || got["ran"] != true {
		t.Error("an allowed call did not reach the tool")
	}
}

func TestTheGuardedToolKeepsItsDeclaration(t *testing.T) {
	// The bug this defends against is the one the repo has already paid for:
	// a decorator that hands the endpoint a schema the tool does not answer to.
	type args struct {
		Path string `json:"path" jsonschema:"the file to read"`
	}
	real, err := functiontool.New(functiontool.Config{
		Name:        "read_file",
		Description: "Reads a file.",
	}, func(_ agent.Context, in args) (string, error) { return in.Path, nil })
	if err != nil {
		t.Fatal(err)
	}
	want := real.(interface {
		Declaration() *genai.FunctionDeclaration
	}).Declaration()

	guarded, err := perm.WrapAll([]tool.Tool{real}, deniedSet(t))
	if err != nil {
		t.Fatal(err)
	}
	got := guarded[0].(interface {
		Declaration() *genai.FunctionDeclaration
	}).Declaration()
	if got == nil || want == nil {
		t.Fatalf("a declaration went missing: want %v, got %v", want, got)
	}
	if got.Name != want.Name {
		t.Errorf("the guarded tool is called %q on the wire, the tool calls itself %q", got.Name, want.Name)
	}
	// Compared as JSON rather than field by field: the schema is nested, and a
	// comparison that only looked at the top level would pass on a decorator
	// that rebuilt an empty schema.
	gotJSON, err := json.Marshal(got)
	if err != nil {
		t.Fatal(err)
	}
	wantJSON, err := json.Marshal(want)
	if err != nil {
		t.Fatal(err)
	}
	if string(gotJSON) != string(wantJSON) {
		t.Errorf("the guarded tool declares a different schema:\nwant %s\ngot  %s", wantJSON, gotJSON)
	}
	if guarded[0].Name() != real.Name() || guarded[0].Description() != real.Description() {
		t.Error("the guarded tool lost its name or description")
	}
}

func TestAnUnclassifiedToolStopsTheStartup(t *testing.T) {
	inner := &fakeTool{name: "mystery_tool", decl: &genai.FunctionDeclaration{Name: "mystery_tool"}}
	_, err := perm.WrapAll([]tool.Tool{inner}, deniedSet(t))
	if err == nil || !strings.Contains(err.Error(), "mystery_tool") {
		t.Fatalf("err = %v, want one naming the tool", err)
	}
}

func TestNoRulesMeansNoWrapping(t *testing.T) {
	inner := &fakeTool{name: "mystery_tool"}
	got, err := perm.WrapAll([]tool.Tool{inner}, nil)
	if err != nil {
		t.Fatalf("an empty policy refused to build the set: %v", err)
	}
	if len(got) != 1 || got[0] != tool.Tool(inner) {
		t.Error("the tool set was rewritten for a policy with no rules")
	}
}

func TestRefusalsAreCounted(t *testing.T) {
	inner := &fakeTool{name: "run_command", decl: &genai.FunctionDeclaration{Name: "run_command"}}
	s := deniedSet(t)
	guarded, err := perm.WrapAll([]tool.Tool{inner}, s)
	if err != nil {
		t.Fatal(err)
	}
	run := guarded[0].(interface {
		Run(agent.Context, any) (map[string]any, error)
	})
	for i := 0; i < 3; i++ {
		if _, err := run.Run(nil, map[string]any{"command": "git push"}); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := run.Run(nil, map[string]any{"command": "git status"}); err != nil {
		t.Fatal(err)
	}
	if got := s.Denials(); got != 3 {
		t.Errorf("denials = %d, want 3", got)
	}
}

func TestTheGuardedToolIsWhatTheRequestCarries(t *testing.T) {
	// The bug this pins: a decorator that delegates ProcessRequest to the inner
	// tool puts the inner tool in req.Tools, and the framework then calls Run on
	// that one. Every direct-Run test still passes and no rule runs in a session.
	inner := &fakeTool{name: "run_command", decl: &genai.FunctionDeclaration{Name: "run_command"}}
	guarded, err := perm.WrapAll([]tool.Tool{inner}, deniedSet(t))
	if err != nil {
		t.Fatal(err)
	}
	rp, ok := guarded[0].(interface {
		ProcessRequest(agent.Context, *model.LLMRequest) error
	})
	if !ok {
		t.Fatal("the guarded tool does not implement ProcessRequest: the agent would refuse to start a turn")
	}
	req := &model.LLMRequest{}
	if err := rp.ProcessRequest(nil, req); err != nil {
		t.Fatal(err)
	}
	filed, ok := req.Tools["run_command"]
	if !ok {
		t.Fatalf("the request carries no run_command: %v", req.Tools)
	}
	if filed == tool.Tool(inner) {
		t.Fatal("the request carries the unguarded tool: every rule would be skipped")
	}
	if filed != tool.Tool(guarded[0]) {
		t.Fatalf("the request carries %T, want the guarded tool", filed)
	}
}

func TestWrappingTwiceIsWrappingOnce(t *testing.T) {
	inner := &fakeTool{name: "run_command", decl: &genai.FunctionDeclaration{Name: "run_command"}}
	s := deniedSet(t)
	once, err := perm.WrapAll([]tool.Tool{inner}, s)
	if err != nil {
		t.Fatal(err)
	}
	twice, err := perm.WrapAll(once, s)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := twice[0].(interface {
		Run(agent.Context, any) (map[string]any, error)
	}).Run(nil, map[string]any{"command": "git push"}); err != nil {
		t.Fatal(err)
	}
	if got := s.Denials(); got != 1 {
		t.Errorf("one refused call counted %d times", got)
	}
	if inner.runs != 0 {
		t.Error("the tool ran")
	}
}

func TestAListOfPathsIsEveryOneOfThem(t *testing.T) {
	inner := &fakeTool{name: "read_files", decl: &genai.FunctionDeclaration{Name: "read_files"}}
	set := load(t, "", map[string]string{"p.json": `{"rules":[
		{"action":"read","resource":"secrets*","effect":"deny"}
	]}`})
	guarded, err := perm.WrapAll([]tool.Tool{inner}, set)
	if err != nil {
		t.Fatal(err)
	}
	run := guarded[0].(interface {
		Run(agent.Context, any) (map[string]any, error)
	})
	// []any is the shape a decoded JSON array arrives in; []string is what a
	// caller inside the program would pass.
	for _, paths := range []any{
		[]any{"README.md", "secrets.txt"},
		[]string{"README.md", "secrets.txt"},
	} {
		got, err := run.Run(nil, map[string]any{"paths": paths})
		if err != nil {
			t.Fatal(err)
		}
		if got["denied"] == nil {
			t.Errorf("a list naming a refused path (%T) was allowed: %v", paths, got)
		}
	}
	if inner.runs != 0 {
		t.Errorf("the tool ran %d times", inner.runs)
	}
}

// ---------------------------------------------------------------------------
// The table against the tools that actually ship
// ---------------------------------------------------------------------------

// TestEveryShippedToolIsClassified is the guard on classify.go, and it is the
// reason WrapAll can be strict: the set is built here from the real
// constructors, so a new tool fails this test instead of failing a session at
// startup with a message about a hole nobody meant to leave.
func TestEveryShippedToolIsClassified(t *testing.T) {
	all, err := dmtools.MakeTools()
	if err != nil {
		t.Fatal(err)
	}
	shipped := map[string]bool{}
	for _, tl := range all {
		shipped[tl.Name()] = true
		if _, ok := perm.Classify(tl.Name()); !ok {
			t.Errorf("tool %q has no class in perm/classify.go", tl.Name())
		}
	}
	// The tools built outside internal/tools: the question, the skill loader,
	// the plan, the mode switch, delegation, and the background handle.
	for _, name := range []string{
		"ask_user", "skill", "todo_write", "todo_set", "todo_read",
		"sub_agent", "switch_mode", "command_output",
	} {
		shipped[name] = true
		if _, ok := perm.Classify(name); !ok {
			t.Errorf("tool %q has no class in perm/classify.go", name)
		}
	}
	for _, name := range perm.Classified() {
		if !shipped[name] {
			t.Errorf("perm/classify.go names %q, which no tool set ships — a class nobody can reach is a rule that never applies", name)
		}
	}
}
