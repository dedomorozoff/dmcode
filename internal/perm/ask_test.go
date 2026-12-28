package perm_test

// ask_test.go — the third verdict: run it, refuse it, or ask.
//
// The tests are written around the three ways an asking call can end, because
// they are the whole of the feature: the user says yes, the user says no, and
// nobody is there to ask. Only the first runs anything, and the other two are
// the ones a policy must never get wrong.

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"google.golang.org/adk/v2/agent"
	"google.golang.org/adk/v2/tool"
	"google.golang.org/genai"

	"github.com/dedomorozoff/dmcode/internal/perm"
)

// guardedShell wraps a fake run_command with the policy and hands back both, so
// a test can tell "asked and allowed" from "asked and refused" by whether the
// tool body ran.
func guardedShell(t *testing.T, set *perm.Set) (run func(string, map[string]any) map[string]any, inner *fakeTool) {
	t.Helper()
	inner = &fakeTool{name: "run_command", decl: &genai.FunctionDeclaration{Name: "run_command"}}
	wrapped, err := perm.WrapAll([]tool.Tool{inner}, set)
	if err != nil {
		t.Fatalf("WrapAll: %v", err)
	}
	r := wrapped[0].(interface {
		Run(agent.Context, any) (map[string]any, error)
	})
	return func(_ string, args map[string]any) map[string]any {
		got, err := r.Run(nil, args)
		if err != nil {
			t.Fatalf("Run: %v", err)
		}
		return got
	}, inner
}

func TestAnAskingCallRunsOnlyOnAYes(t *testing.T) {
	cases := []struct {
		name string
		yes  bool
		ran  bool
	}{
		{"the user agrees", true, true},
		{"the user refuses", false, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			set := load(t, "", map[string]string{
				"p.json": `{"rules":[{"action":"shell","resource":"git push*","effect":"ask"}]}`,
			})
			asked := 0
			set.SetApprover(func(_ context.Context, call perm.Call) bool {
				asked++
				if call.Resource != "git push --force" {
					t.Errorf("the question named %q", call.Resource)
				}
				if call.Tool != "run_command" || call.Action != perm.Shell {
					t.Errorf("the question named %q %q", call.Tool, call.Action)
				}
				return c.yes
			})

			run, inner := guardedShell(t, set)
			got := run("run_command", map[string]any{"command": "git push --force"})

			if asked != 1 {
				t.Fatalf("the user was asked %d times, want once", asked)
			}
			if (inner.runs == 1) != c.ran {
				t.Fatalf("the tool ran %d times, want ran=%v", inner.runs, c.ran)
			}
			if !c.ran {
				if got["do_not_retry"] != true {
					t.Errorf("a refusal does not tell the model to stop: %v", got)
				}
				if !strings.Contains(got["denied"].(string), "refused by the user") {
					t.Errorf("the refusal does not say who refused: %q", got["denied"])
				}
				if set.Denials() != 1 {
					t.Errorf("the refusal was not counted (%d)", set.Denials())
				}
			}
		})
	}
}

// A policy that asks with nobody to ask is a policy that refuses. Running the
// call would be the program agreeing on the user's behalf, which is the one
// thing a confirmation exists to prevent — and a headless -p run is exactly the
// session where nobody is watching.
func TestAskingWithNobodyThereRefuses(t *testing.T) {
	set := load(t, "", map[string]string{
		"p.json": `{"rules":[{"action":"shell","resource":"*","effect":"ask"}]}`,
	})
	run, inner := guardedShell(t, set)
	got := run("run_command", map[string]any{"command": "rm -rf build"})

	if inner.runs != 0 {
		t.Fatal("the command ran with nobody to confirm it")
	}
	if !strings.Contains(got["denied"].(string), "no interface") {
		t.Errorf("the refusal does not say why: %q", got["denied"])
	}
}

// The auto-edit posture is the mode without a file: shell calls ask, edits run,
// and a rule can still say otherwise in either direction — which is what makes
// it the same policy rather than a second one.
func TestTheAutoEditPostureAsksAboutTheShellAndNothingElse(t *testing.T) {
	set, err := perm.Load(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := set.Asks(perm.Shell, "go test ./..."); ok {
		t.Fatal("an autonomous policy asked about a shell call")
	}
	set.SetPosture(perm.PostureAutoEdit)
	if _, ok := set.Asks(perm.Shell, "go test ./..."); !ok {
		t.Error("auto-edit did not ask about a shell call")
	}
	if _, ok := set.Asks(perm.Edit, "main.go"); ok {
		t.Error("auto-edit asked about an edit — files are what it edits freely")
	}
	if _, ok := set.Asks(perm.Read, "main.go"); ok {
		t.Error("auto-edit asked about a read")
	}

	// An allow is the user having decided about one command, and it outranks a
	// posture for the same reason it outranks a rule above it in the file.
	allowed := load(t, "", map[string]string{
		"p.json": `{"rules":[{"action":"shell","resource":"go test*","effect":"allow"}]}`,
	})
	allowed.SetPosture(perm.PostureAutoEdit)
	if _, ok := allowed.Asks(perm.Shell, "go test ./..."); ok {
		t.Error("an explicit allow did not override the posture")
	}
	if _, ok := allowed.Asks(perm.Shell, "go build ./..."); !ok {
		t.Error("the posture stopped asking about a command the rule does not name")
	}
}

// A deny is decided before the question is: a call the file refuses is never put
// to the user, because there is nothing to decide.
func TestARefusedCallIsNeverAskedAbout(t *testing.T) {
	set := load(t, "", map[string]string{
		"p.json": `{"rules":[
		  {"action":"shell","resource":"*","effect":"ask"},
		  {"action":"shell","resource":"rm -rf*","effect":"deny"}]}`,
	})
	asked := 0
	set.SetApprover(func(context.Context, perm.Call) bool { asked++; return true })
	run, inner := guardedShell(t, set)
	got := run("run_command", map[string]any{"command": "rm -rf build"})

	if asked != 0 {
		t.Error("the user was asked about a call the file refuses")
	}
	if inner.runs != 0 {
		t.Fatal("a denied call ran")
	}
	if !strings.Contains(got["denied"].(string), "permission denied") {
		t.Errorf("the denial does not read as one: %q", got["denied"])
	}
}

// The posture is read at call time, which is what makes the mode switch cheap:
// the same wrapped tool asks or does not ask depending on where the session is
// now. A decorator that captured the posture when it was built would need the
// runner rebuilt on every mode change, and would answer about the session that
// started rather than the one running.
// AuthorizeShell is the seam a tool uses for a command it chooses itself
// (detected verify checks, auto_verify). It must give the same deny/ask
// verdict as the decorator and count the same refusals.
func TestAuthorizeShellUsesTheSameDenyAndAskPolicy(t *testing.T) {
	t.Run("deny counts and never asks", func(t *testing.T) {
		set := load(t, "", map[string]string{
			"p.json": `{"rules":[{"action":"shell","resource":"go test*","effect":"deny"}]}`,
		})
		asked := false
		set.SetApprover(func(context.Context, perm.Call) bool { asked = true; return true })
		refused := set.AuthorizeShell(t.Context(), "verify", "go test ./...")
		if refused == nil || refused["do_not_retry"] != true {
			t.Fatalf("deny did not produce a refusal map: %v", refused)
		}
		if !strings.Contains(refused["denied"].(string), "permission denied") {
			t.Errorf("refusal does not name the rule: %q", refused["denied"])
		}
		if asked {
			t.Error("a denied command was put to the user")
		}
		if set.Denials() != 1 {
			t.Errorf("denials = %d, want 1", set.Denials())
		}
	})

	t.Run("ask runs only on yes", func(t *testing.T) {
		set := load(t, "", map[string]string{
			"p.json": `{"rules":[{"action":"shell","resource":"go vet*","effect":"ask"}]}`,
		})
		calls := 0
		set.SetApprover(func(_ context.Context, call perm.Call) bool {
			calls++
			if call.Tool != "auto_verify" || call.Action != perm.Shell || call.Resource != "go vet ./..." {
				t.Errorf("approval call = %+v", call)
			}
			return true
		})
		if refused := set.AuthorizeShell(t.Context(), "auto_verify", "go vet ./..."); refused != nil {
			t.Errorf("an approved command was refused: %v", refused)
		}
		if calls != 1 || set.Denials() != 0 {
			t.Errorf("calls=%d denials=%d, want 1 and 0", calls, set.Denials())
		}
		set.SetApprover(func(context.Context, perm.Call) bool { return false })
		refused := set.AuthorizeShell(t.Context(), "auto_verify", "go vet ./...")
		if refused == nil || !strings.Contains(refused["denied"].(string), "refused by the user") {
			t.Errorf("a user refusal did not produce the refusal map: %v", refused)
		}
		if set.Denials() != 1 {
			t.Errorf("denials = %d, want 1", set.Denials())
		}
	})

	t.Run("posture asks and headless refuses", func(t *testing.T) {
		set, err := perm.Load(t.TempDir())
		if err != nil {
			t.Fatal(err)
		}
		set.SetPosture(perm.PostureAutoEdit)
		refused := set.AuthorizeShell(t.Context(), "verify", "go test ./...")
		if refused == nil || !strings.Contains(refused["denied"].(string), "no interface") {
			t.Errorf("auto-edit without an approver did not refuse: %v", refused)
		}
		if set.Denials() != 1 {
			t.Errorf("denials = %d, want 1", set.Denials())
		}
		set.SetApprover(func(context.Context, perm.Call) bool { return true })
		if refused := set.AuthorizeShell(t.Context(), "verify", "go test ./..."); refused != nil {
			t.Errorf("an approved auto-edit check was refused: %v", refused)
		}
	})
}

func TestThePostureIsReadAtCallTime(t *testing.T) {
	dir := t.TempDir()
	// A workspace-relative path, so the rule and the argument normalise the
	// same way the real tools do.
	path := filepath.Join(dir, "p.json")
	if err := os.WriteFile(path, []byte(`{"rules":[]}`), 0o644); err != nil {
		t.Fatal(err)
	}
	set, err := perm.Load(dir, path)
	if err != nil {
		t.Fatal(err)
	}
	run, inner := guardedShell(t, set)

	run("run_command", map[string]any{"command": "go test ./..."})
	if inner.runs != 1 {
		t.Fatal("an autonomous call did not reach the tool")
	}

	asked := 0
	set.SetApprover(func(context.Context, perm.Call) bool { asked++; return false })
	set.SetPosture(perm.PostureAutoEdit)
	run("run_command", map[string]any{"command": "go test ./..."})
	if asked != 1 || inner.runs != 1 {
		t.Errorf("after the switch: asked=%d runs=%d, want asked once and no second run", asked, inner.runs)
	}

	set.SetPosture(perm.PostureAutonomous)
	run("run_command", map[string]any{"command": "go test ./..."})
	if asked != 1 || inner.runs != 2 {
		t.Errorf("after switching back: asked=%d runs=%d, want no new question and a run", asked, inner.runs)
	}
}
