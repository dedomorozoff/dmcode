package ask

// approve.go — the permission policy's "ask" verdict, answered by the same
// broker that answers the agent's questions.
//
// It lives here because an approval *is* a question with two answers: it wants
// the same overlay, the same Esc, the same timeout, and the same rule about
// nobody replying. A second dialog would be a second answer to "does this
// program stop and ask", and the two would drift — one of them would eventually
// be the one that forgot that silence is not consent.

import (
	"context"
	"strings"

	"github.com/dedomorozoff/dmcode/internal/i18n"
	"github.com/dedomorozoff/dmcode/internal/perm"
)

// Approver is the function perm asks when a rule — or auto-edit mode — puts a
// call to the user. The answer is a plain yes or no, and every way of not
// getting one is a no: a cancelled turn, a detached interface, a question the
// broker refused to put.
func (b *Broker) Approver() perm.Approver {
	return func(ctx context.Context, c perm.Call) bool {
		ans, err := b.Ask(ctx, Request{
			Question: i18n.T("allow this call?") + "\n\n" + describedCall(c),
			Options: []Option{
				{Label: i18n.T("allow")},
				// Refuse is the recommendation, so a timeout — if the user turned
				// one on — refuses rather than agreeing. A deadline that grants
				// permission would be a deadline nobody could safely leave on.
				{Label: i18n.T("refuse"), Recommended: true},
			},
		})
		if err != nil {
			return false
		}
		return len(ans.Selected) == 1 && ans.Selected[0] == i18n.T("allow")
	}
}

// describedCall is what the question shows: the tool and the exact thing it
// would do. "allow run_command?" is not a decision; the command is.
func describedCall(c perm.Call) string {
	res := strings.TrimSpace(c.Resource)
	if res == "" {
		res = i18n.T("(no argument)")
	}
	// A command may be long and multi-line, and the overlay is a docked strip
	// rather than a pager: the first line says what it does.
	if i := strings.IndexByte(res, '\n'); i >= 0 {
		res = res[:i] + " …"
	}
	return c.Tool + ": " + res
}
