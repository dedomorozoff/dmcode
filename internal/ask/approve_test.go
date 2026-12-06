package ask

// approve_test.go — the adapter between the policy's "ask" verdict and the
// overlay. The policy's own three-way decision is tested in internal/perm; what
// is checked here is that a question is put, and that every way of not getting
// an answer is a refusal.

import (
	"context"
	"strings"
	"testing"

	"github.com/dedomorozoff/dmcode/internal/i18n"
	"github.com/dedomorozoff/dmcode/internal/perm"
)

func TestTheApproverPutsTheCallAndTakesTheAnswer(t *testing.T) {
	cases := []struct {
		name string
		row  string
		yes  bool
	}{
		{"allow", i18n.T("allow"), true},
		{"refuse", i18n.T("refuse"), false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			b := NewBroker(0)
			var seen Request
			b.SetPromptFunc(func(req Request) <-chan Answer {
				seen = req
				ch := make(chan Answer, 1)
				ch <- Answer{Selected: []string{c.row}}
				return ch
			})
			got := b.Approver()(context.Background(), perm.Call{
				Action:   perm.Shell,
				Tool:     "run_command",
				Resource: "git push --force",
			})
			if got != c.yes {
				t.Fatalf("the answer %q became %v", c.row, got)
			}
			// The question has to name the command, not just the tool: "allow
			// run_command?" is not something a person can decide.
			if !strings.Contains(seen.Question, "git push --force") {
				t.Errorf("the question does not name the call: %q", seen.Question)
			}
			if len(seen.Options) != 2 {
				t.Fatalf("the question offers %d answers", len(seen.Options))
			}
			// The timeout, if a user turns one on, has to land on the safe
			// answer — a deadline that granted permission would be a deadline
			// nobody could leave on.
			if !seen.Options[1].Recommended {
				t.Error("the refusal is not the recommended answer")
			}
		})
	}
}

// A broker with no interface, and a cancelled turn, are both "nobody agreed" —
// not "no objection". This is the same rule the decorator applies when no
// approver is registered at all.
func TestEveryWayOfNotAnsweringIsARefusal(t *testing.T) {
	detached := NewBroker(0)
	if detached.Approver()(context.Background(), perm.Call{Tool: "run_command", Resource: "ls"}) {
		t.Error("a detached broker approved a call")
	}

	attached := NewBroker(0)
	attached.SetPromptFunc(func(Request) <-chan Answer { return nil })
	if attached.Approver()(context.Background(), perm.Call{Tool: "run_command", Resource: "ls"}) {
		t.Error("a closed channel approved a call")
	}

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	waiting := NewBroker(0)
	waiting.SetPromptFunc(func(Request) <-chan Answer { return make(chan Answer) })
	if waiting.Approver()(ctx, perm.Call{Tool: "run_command", Resource: "ls"}) {
		t.Error("a cancelled turn approved a call")
	}
}

// The question is a docked strip, so a multi-line command is shown by its first
// line: a command that names itself on line one and dumps a heredoc after it is
// read as what it does, not as twenty rows of noise.
func TestTheQuestionShowsTheFirstLineOfALongCommand(t *testing.T) {
	got := describedCall(perm.Call{Tool: "run_command", Resource: "rm -rf build \\\n  && echo done"})
	if strings.Contains(got, "\n") {
		t.Errorf("the question carries a line break: %q", got)
	}
	if !strings.HasPrefix(got, "run_command: rm -rf build") {
		t.Errorf("the question reads %q", got)
	}
	empty := describedCall(perm.Call{Tool: "apply_patch"})
	if !strings.Contains(empty, i18n.T("(no argument)")) {
		t.Errorf("a call with no resource reads %q", empty)
	}
}
