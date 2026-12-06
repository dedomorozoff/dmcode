package perm

// ask.go — the one verdict that needs another person.
//
// The policy has three answers, not two: run it, refuse it, or put it to the
// user. Two things make the third one more than a fourth effect value.
//
//   - **A posture asks without a file.** Auto-edit mode is "files are edited
//     freely, the shell is my decision", and a user who has to write a rule to
//     get it has been handed the mechanism instead of the mode. So the posture
//     supplies a default for shell calls that no rule mentions, and a rule can
//     still override it in either direction — the same last-match-wins file the
//     rest of the policy uses.
//   - **No approver means no.** A headless run, a test, a pipe — anything with
//     nobody at the keyboard — refuses an asking call and says why. The
//     alternative is a policy that agrees on the user's behalf, which is the
//     one failure mode a confirmation exists to prevent.
//
// The approver is a function rather than an interface so the UI can hand in
// whatever it has: the broker, a script, a test double. What it does with the
// call is not the policy's business; whether the answer was "yes" is.

import (
	"context"
	"sync/atomic"
)

// Posture is what the policy does with a call no rule mentions.
type Posture int

const (
	// PostureAutonomous runs anything no rule refuses. It is act mode, and it
	// is dmcode's identity: an agent that asks before every command is an
	// agent nobody leaves alone with the work.
	PostureAutonomous Posture = iota
	// PostureAutoEdit edits freely and asks before the shell. The distinction
	// is the one that matters in practice: a file change is visible in a diff
	// and undoable with ctrl+z, and a command is neither.
	PostureAutoEdit
)

func (p Posture) String() string {
	if p == PostureAutoEdit {
		return "auto-edit"
	}
	return "autonomous"
}

// Call is what a user is asked about: which tool, what it would do, and the
// action it belongs to.
type Call struct {
	Action   Action
	Tool     string
	Resource string
}

// Approver answers yes or no. The context is the turn's, so Esc ends the wait
// exactly as it ends the turn.
type Approver func(ctx context.Context, c Call) bool

// SetPosture changes how unmentioned calls are treated. It is atomic because a
// mode switch lands on the event loop while a tool call may already be running
// on another goroutine — and a posture read that raced the switch could ask
// about a call the user has just taken responsibility for.
func (s *Set) SetPosture(p Posture) {
	if s != nil {
		s.posture.Store(int32(p))
	}
}

// Posture reports the current one.
func (s *Set) Posture() Posture {
	if s == nil {
		return PostureAutonomous
	}
	return Posture(s.posture.Load())
}

// SetApprover registers the person to ask. Nil detaches, which is what a
// headless run has and what a test of the refusal wants.
func (s *Set) SetApprover(f Approver) {
	if s == nil {
		return
	}
	s.approverMu.Lock()
	s.approver = f
	s.approverMu.Unlock()
}

// Approver reports the registered approver, or nil.
func (s *Set) Approver() Approver {
	if s == nil {
		return nil
	}
	s.approverMu.RLock()
	defer s.approverMu.RUnlock()
	return s.approver
}

// Asks reports whether this call has to be put to the user, and which resource
// made it so. It answers only about asking: a refusal is Check's, and a call
// that is refused is never asked about.
//
// The order is the file's: every resource the call names is looked at, and the
// *last* matching rule decides — so an `allow` appended below an `ask` is a user
// who has decided, and it is obeyed. When no rule mentions the resource, the
// posture has the last word.
func (s *Set) Asks(a Action, resources ...string) (string, bool) {
	if s == nil {
		return "", false
	}
	if len(resources) == 0 {
		resources = []string{""}
	}
	for _, res := range resources {
		r, ok := s.last(a, res)
		if ok {
			if r.Effect == Ask {
				return res, true
			}
			continue
		}
		if s.Posture() == PostureAutoEdit && a == Shell {
			return res, true
		}
	}
	return "", false
}

// atomicPosture is the field type, kept beside the code that reads it so the
// zero value is the autonomous default without an initialiser.
type atomicPosture = atomic.Int32
