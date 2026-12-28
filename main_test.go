package main

import (
	"bytes"
	"errors"
	"flag"
	"fmt"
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

// The usage a shell sees is the only place -s can be discovered: it is taken
// out of os.Args by hand before flag.Parse, so PrintDefaults never names it.
func TestUsageNamesTheResumeFlag(t *testing.T) {
	var buf bytes.Buffer
	fs := flag.NewFlagSet("dmcode", flag.ContinueOnError)
	fs.SetOutput(&buf)
	old := flag.CommandLine
	flag.CommandLine = fs
	t.Cleanup(func() { flag.CommandLine = old })

	fs.Bool("version", false, "print the dmcode version and exit")
	fs.String("C", "", "work as if dmcode was started in this directory")
	fs.Bool("e", false, "open the file editor instead of the agent session")
	usage()

	got := buf.String()
	for _, want := range []string{"-s [id]", "--session", "-C", "-e", "-version"} {
		if !strings.Contains(got, want) {
			t.Errorf("usage does not name %q:\n%s", want, got)
		}
	}
}

// -s takes an optional value, which is the whole difficulty: Go's flag package
// demands an argument for a string flag and refuses one for a bool, so "the
// newest session" and "that session" have to come out of the arguments by hand.
//
// It matters because the id is opaque and the program only prints it on the way
// out. A user who wants the conversation they just had types -s and it works; a
// parser that swallowed -s as a bool would resume nothing and say nothing, which
// is the failure mode this table exists to rule out.

func TestTakeResumeFlag(t *testing.T) {
	for _, tc := range []struct {
		name string
		args []string
		want []string
		res  resumeFlag
	}{
		{name: "absent", args: []string{"-C", "/tmp"}, want: []string{"-C", "/tmp"}},
		{name: "nothing at all", args: nil, want: nil},
		{
			name: "bare, means the newest session",
			args: []string{"-s"},
			want: nil,
			res:  resumeFlag{Asked: true},
		},
		{
			name: "with an id",
			args: []string{"-s", "sess-42"},
			want: nil,
			res:  resumeFlag{Asked: true, ID: "sess-42"},
		},
		{
			name: "long form with an id",
			args: []string{"--session", "sess-42"},
			want: nil,
			res:  resumeFlag{Asked: true, ID: "sess-42"},
		},
		{
			name: "long form, joined",
			args: []string{"--session=sess-42"},
			want: nil,
			res:  resumeFlag{Asked: true, ID: "sess-42"},
		},
		{
			name: "short form, joined",
			args: []string{"-s=sess-42"},
			want: nil,
			res:  resumeFlag{Asked: true, ID: "sess-42"},
		},
		{
			// The other flags keep working beside it. Reading "-C" as a session id
			// would resume nothing *and* ignore the directory.
			name: "a following flag is not the id",
			args: []string{"-s", "-C", "/tmp/project"},
			want: []string{"-C", "/tmp/project"},
			res:  resumeFlag{Asked: true},
		},
		{
			name: "keeps the other flags in order",
			args: []string{"-C", "/tmp", "-s", "sess-42", "-e"},
			want: []string{"-C", "/tmp", "-e"},
			res:  resumeFlag{Asked: true, ID: "sess-42"},
		},
		{
			name: "last one wins, as a flag does",
			args: []string{"-s", "sess-1", "--session=sess-2"},
			want: nil,
			res:  resumeFlag{Asked: true, ID: "sess-2"},
		},
		{
			// A flag that only looks like this one is left alone: "dmcode -see"
			// is not a session request.
			name: "a longer flag is untouched",
			args: []string{"-see"},
			want: []string{"-see"},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rest, got := takeResumeFlag(tc.args)
			if got != tc.res {
				t.Errorf("resume = %+v, want %+v", got, tc.res)
			}
			if strings.Join(rest, " ") != strings.Join(tc.want, " ") {
				t.Errorf("rest = %v, want %v", rest, tc.want)
			}
		})
	}
}

// TestTakeResumeFlagDoesNotEatAPositional: the flag is taken out and everything
// else is handed back in order, because the editor subcommand and flag.Args() both
// depend on the rest still being what the user typed.
func TestTakeResumeFlagDoesNotEatAPositional(t *testing.T) {
	rest, res := takeResumeFlag([]string{"-s", "sess-42"})
	if len(rest) != 0 {
		t.Errorf("rest = %v, want nothing", rest)
	}
	if res.ID != "sess-42" {
		t.Errorf("id = %q, want sess-42", res.ID)
	}
}

// The exit code is the only thing a script reads when it does not parse the
// answer, so the distinction between "the turn failed" and "the policy refused
// something" has to survive the trip out of run().
func TestExitCodeSeparatesThePolicyFromAFailure(t *testing.T) {
	if got := exitCode(fmt.Errorf("the endpoint refused the key")); got != 1 {
		t.Errorf("a plain failure exits %d, want 1", got)
	}
	if got := exitCode(&blockedRun{Calls: 2}); got != 2 {
		t.Errorf("a policy refusal exits %d, want 2", got)
	}
	wrapped := fmt.Errorf("turn: %w", &blockedRun{Calls: 1})
	if got := exitCode(wrapped); got != 2 {
		t.Errorf("a wrapped refusal exits %d, want 2", got)
	}
}

type decorateFakeTool struct {
	name  string
	calls int
	err   error
}

func (f *decorateFakeTool) Name() string        { return f.name }
func (f *decorateFakeTool) Description() string { return "fake tool" }
func (f *decorateFakeTool) IsLongRunning() bool { return false }
func (f *decorateFakeTool) Declaration() *genai.FunctionDeclaration {
	return &genai.FunctionDeclaration{Name: f.name}
}
func (f *decorateFakeTool) ProcessRequest(_ agent.Context, req *model.LLMRequest) error {
	return toolutils.PackTool(req, f)
}
func (f *decorateFakeTool) Run(_ agent.Context, _ any) (map[string]any, error) {
	f.calls++
	if f.err != nil {
		return nil, f.err
	}
	return map[string]any{"ok": true}, nil
}

func decorateTestPolicy(t *testing.T, body string) *perm.Set {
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

// decorateToolSet is the one place main builds the chain every set uses. It is
// easy to get the order wrong in a way that compiles and only shows up as a
// bypassed rule or an unredacted secret, so this pins the behavior end to end:
// a denied call is audited as deny without reaching the tool, a tool error is
// classified inside the audit record, and ProcessRequest packs the outermost
// layer rather than a bare tool.
func TestDecorateToolSetAppliesTheWholeChain(t *testing.T) {
	t.Setenv(audit.EnvDir, t.TempDir())
	redact.Reset()
	t.Cleanup(redact.Reset)
	audit.SetSession("decorate-test")
	t.Cleanup(func() { audit.SetSession("") })

	t.Run("denied call is audited and never runs", func(t *testing.T) {
		inner := &decorateFakeTool{name: "run_command"}
		policy := decorateTestPolicy(t, `{"rules":[{"action":"shell","resource":"rm *","effect":"deny"}]}`)
		ts, err := decorateToolSet([]tool.Tool{inner}, budget.New(), policy, nil)
		if err != nil {
			t.Fatal(err)
		}
		out, err := ts[0].(interface {
			Run(agent.Context, any) (map[string]any, error)
		}).Run(nil, map[string]any{"command": "rm -rf ./tmp"})
		if err != nil {
			t.Fatal(err)
		}
		if inner.calls != 0 {
			t.Errorf("the denied tool ran %d times", inner.calls)
		}
		if out["denied"] == nil || out["do_not_retry"] != true {
			t.Errorf("expected a refusal result, got %v", out)
		}
		recs, err := audit.Tail("decorate-test", 10)
		if err != nil || len(recs) != 1 {
			t.Fatalf("audit tail = %v, %v; want one record", recs, err)
		}
		if recs[0].Tool != "run_command" || recs[0].Decision != "deny" {
			t.Errorf("audit record = %+v, want tool run_command decision deny", recs[0])
		}
	})

	t.Run("tool error is classified and audited", func(t *testing.T) {
		inner := &decorateFakeTool{name: "run_command", err: errors.New("open x: permission denied")}
		policy := decorateTestPolicy(t, `{"rules":[{"action":"shell","resource":"echo*","effect":"allow"}]}`)
		ts, err := decorateToolSet([]tool.Tool{inner}, budget.New(), policy, nil)
		if err != nil {
			t.Fatal(err)
		}
		req := &model.LLMRequest{}
		if err := ts[0].(interface {
			ProcessRequest(agent.Context, *model.LLMRequest) error
		}).ProcessRequest(nil, req); err != nil {
			t.Fatal(err)
		}
		packed, ok := req.Tools["run_command"].(interface {
			Run(agent.Context, any) (map[string]any, error)
		})
		if !ok {
			t.Fatalf("request carried %T, want a runnable tool", req.Tools["run_command"])
		}
		out, err := packed.Run(nil, map[string]any{"command": "echo hi"})
		if err != nil {
			t.Fatalf("the classifier should turn a tool error into a result: %v", err)
		}
		if out["error_category"] != toolerr.Permission {
			t.Errorf("error_category = %v, want %q (out=%v)", out["error_category"], toolerr.Permission, out)
		}
		recs, err := audit.Tail("decorate-test", 10)
		if err != nil || len(recs) != 2 {
			t.Fatalf("audit tail = %v, %v; want two records", recs, err)
		}
		last := recs[len(recs)-1]
		if last.Decision != "error" || !strings.Contains(last.Reason, "permission denied") {
			t.Errorf("audit record = %+v", last)
		}
	})
}
