package host

import (
	"google.golang.org/adk/v2/agent"
	"google.golang.org/adk/v2/runner"
	"google.golang.org/adk/v2/session"
	"google.golang.org/adk/v2/session/compaction"
)

// AppName and UserID are the store keys dmcode has always used. They live here
// because the headless host and the TUI must write to the same conversation: a
// second pair of names would put a headless turn in a session the TUI cannot
// open, which is the resume bug with a different spelling.
const (
	AppName = "dmcode"
	UserID  = "user"
)

// RunnerConfig is the one place an in-place runner's settings are assembled.
//
// Startup, a mode switch, a provider swap, a GGUF model finishing its load and
// the headless printer all come through it. Compaction was once passed by the
// startup path alone, so a model that arrived later was served by a runner that
// could not compact at all; a headless runner built without it would be the same
// bug with no panel to show it.
func RunnerConfig(a agent.Agent, svc session.Service, exactWindow int) runner.Config {
	return runner.Config{
		AppName:           AppName,
		Agent:             a,
		SessionService:    svc,
		AutoCreateSession: true,
		Compaction:        CompactionConfig(exactWindow),
	}
}

// CompactionConfig decides when the conversation is summarized instead of
// running the model out of window.
//
// Tail retention only, with no sliding window beside it. The window summarises
// whole invocations on a fixed interval, which bounds nothing on its own — it
// divides prompt growth by a constant and then keeps growing — and, worse, it
// eats the events the tail would have summarised.
//
// The threshold is a fraction of the window rather than a fixed number, because
// a threshold that is right for a 200k model is catastrophic for an 8k one. A
// model with no exact window gets compaction switched off rather than given a
// guess: an invented threshold could compact a conversation that was never near
// full, or fail to compact one that was. The exact size, never the display
// fallback — a threshold decides when the user's own conversation gets
// rewritten, and that is not a decision to make from an assumed number.
func CompactionConfig(exactWindow int) *compaction.Config {
	if exactWindow <= 0 {
		return nil
	}
	// 70% rather than 90%: the summary itself has to fit in what is left, and
	// the turn that triggered compaction still has to fit its own answer.
	threshold := exactWindow * 7 / 10
	if threshold < 1000 {
		return nil
	}
	return &compaction.Config{
		TokenThreshold: threshold,
		// The raw tail. Large enough to hold the turn in progress and the tool
		// result it is waiting on — the question being answered is summarised
		// away otherwise, which is the one failure this setting exists to
		// prevent — and small enough that the summary is the bulk of the
		// prompt rather than a decoration on top of it.
		EventRetentionSize: 8,
	}
}
