// Package textround decides what one text part of a model response adds to a
// reply that may already have been streamed.
//
// A streamed answer arrives twice: once as deltas and once, finalised, as a
// whole response. The second copy may repeat the first exactly, extend it, or
// contradict it outright — and all three happen on real endpoints. Appending
// the closing response unconditionally is what turned "## Done" into
// "## Done## Done" and left a table without its delimiter row; replacing the
// round whenever the two disagree is what keeps a rewritten answer from
// appearing twice.
//
// The accumulator is per round, not per turn. A turn that uses a tool makes
// several round trips, and a closing response must be compared against its own
// round's deltas, not the previous round's prose.
//
// It lives in its own package because two callers need the same answer: the
// TUI, which draws the result, and the headless printer, which writes it to a
// pipe. A second copy of these rules would drift, and the drift would show up
// as a duplicated reply in one of them only.
package textround

import "strings"

// Round is the text accumulated in one round trip.
type Round struct {
	streamed string
}

// Add reports what to do with one text part: the delta to append, or — when
// replace is true — the whole of the round as it now stands.
//
// A partial is always new. A finalised response closes the round: it adds
// nothing when the deltas already carried the text, adds the missing suffix
// when the provider appended something at the end, and asks for a replacement
// when the two disagree. The round is reset even when the closing response
// carries no text at all, which is what a round that was nothing but a tool
// call looks like; skipping the reset would leave the next round comparing
// itself against this one's prose.
func (r *Round) Add(text string, partial bool) (delta string, replace bool) {
	if partial {
		if text == "" {
			return "", false
		}
		r.streamed += text
		return text, false
	}
	streamed := r.streamed
	r.streamed = ""
	if text == "" {
		return "", false
	}
	switch {
	case streamed == text:
		return "", false
	case streamed == "":
		// Nothing was streamed, so this is the only copy there will be.
		return text, false
	case strings.HasPrefix(text, streamed):
		return text[len(streamed):], false
	default:
		return text, true
	}
}
