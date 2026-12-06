// Package budget is the soft limit on a run of reading.
//
// The complaint it answers is specific: the agent lists a tree, reads four
// files, greps for something it has already seen, and answers with a summary of
// what it found — having changed nothing. Nothing in the protocol stops that
// except the context window, which is a limit that arrives after the money is
// spent.
//
// So the twelfth call in a row that reads and does not change anything comes
// back with a note: make the edit or answer. Not a refusal — the model may
// genuinely need the thirteenth read, and a hard cap would turn a thorough agent
// into one that guesses — and not a hidden nudge either, because the note is
// part of the tool result the user can see.
//
// Four decisions:
//
//   - **A streak, not a turn.** The counter resets when something is edited,
//     which is the property that matters: "has anything changed recently". A
//     turn boundary would be a second fact to plumb through every entry point,
//     and the two agree in practice — a turn that changed nothing is a turn
//     whose whole tail is one streak.
//   - **The class decides what counts.** What is a read is `perm.Classify`'s
//     answer, the same table the policy uses; a second list of tools here would
//     answer the same question differently the first time a tool was added.
//     Shell, web and delegation neither count nor reset: a build is not a read,
//     and it is not an edit either.
//   - **Said once per streak.** A note on every call past the twelfth is noise
//     the model learns to skip, and it would grow the transcript for a model
//     that has already decided to ignore it.
//   - **The note is a result field, not a refusal.** A refusal would be the
//     agent arguing about budget with the user's task; a note is advice the
//     model can weigh, and the turn carries on either way.
package budget

import (
	"fmt"
	"sync"

	"github.com/dedomorozoff/dmcode/internal/perm"
)

// Reads is how many calls in a row the agent may make without changing
// anything. Twelve is deliberately generous: a real investigation reads a
// handful of files and then writes, and the point is to catch the loop where
// nothing is being decided, not to hurry a careful reader.
const Reads = 12

// Guard counts the streak, and remembers whether it has already said so.
type Guard struct {
	mu    sync.Mutex
	reads int
	said  bool
}

// New returns a guard with an empty streak.
func New() *Guard { return &Guard{} }

// Note records one call and returns the reminder to attach to its result, or ""
// when there is nothing to say.
//
// A call the class table does not know neither counts nor resets: an unclassified
// tool is a startup failure elsewhere, and guessing here would make this package
// a second place that has to know the whole tool set.
func (g *Guard) Note(tool string) string {
	if g == nil {
		return ""
	}
	c, ok := perm.Classify(tool)
	if !ok {
		return ""
	}
	switch c.Action {
	case perm.Read:
		g.mu.Lock()
		defer g.mu.Unlock()
		g.reads++
		if g.reads < Reads || g.said {
			return ""
		}
		// Said once: a new streak starts only after something is edited.
		g.said = true
		// Short on purpose: the same string is the model's instruction and the
		// line the user reads under the result. A paragraph of advice would be
		// noise in a transcript and would be skimmed by a model.
		return fmt.Sprintf(
			"%d calls in a row have only read. Reading stops paying once you know what to "+
				"change: make the edit (write_file, edit_file, apply_patch) or answer with what "+
				"you found.", g.reads)
	case perm.Edit:
		g.mu.Lock()
		g.reads = 0
		g.said = false
		g.mu.Unlock()
	}
	return ""
}

// Streak is how many reads in a row have happened without an edit, for a report
// or a test. It is the number the note is about.
func (g *Guard) Streak() int {
	if g == nil {
		return 0
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.reads
}

// Reset starts a new streak, for the one event that makes the old one
// meaningless: a new conversation. A streak that survived /new would count reads
// the user has forgotten about, and the first note would arrive three calls in.
func (g *Guard) Reset() {
	if g == nil {
		return
	}
	g.mu.Lock()
	g.reads, g.said = 0, false
	g.mu.Unlock()
}
