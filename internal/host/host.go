// Package host runs a dmcode turn without a terminal.
//
// It is the seam the TUI is one consumer of and the headless printer is
// another. Everything that decides *what the agent is* — the provider pool, the
// instruction for the mode, the instrument set, the compaction threshold, the
// session store — is assembled here, so a headless turn and a TUI turn cannot
// disagree about the model they are talking to.
package host

import (
	"context"
	"fmt"
	"iter"

	adkagent "google.golang.org/adk/v2/agent"
	"google.golang.org/adk/v2/runner"
	adksession "google.golang.org/adk/v2/session"
	"google.golang.org/adk/v2/tool"
	"google.golang.org/genai"

	dmagent "github.com/dedomorozoff/dmcode/internal/agent"
	"github.com/dedomorozoff/dmcode/internal/audit"
	"github.com/dedomorozoff/dmcode/internal/config"
	"github.com/dedomorozoff/dmcode/internal/llm"
	"github.com/dedomorozoff/dmcode/internal/memsession"
	dmtools "github.com/dedomorozoff/dmcode/internal/tools"
)

// Config is everything a session needs to exist.
type Config struct {
	// Pool is the failover order. The first member answers; the rest are asked
	// only after it has failed.
	Pool []config.Provider
	// Tools is the instrument set for Mode. The caller chooses it, because the
	// same runner can be rebuilt around a different set and the policy of which
	// set a mode gets belongs with the modes.
	Tools []tool.Tool
	// Toolsets are external MCP servers, resolved lazily per turn.
	Toolsets []tool.Toolset
	// Mode decides the instruction the agent runs under.
	Mode dmagent.Mode
	// ExactWindow is the context size compaction is computed from. Zero means
	// the model's window is unknown, which switches compaction off rather than
	// guessing a threshold.
	ExactWindow int
	// SessionID opens an existing conversation; empty starts a new one and
	// reports the id it minted.
	SessionID string
	// SessionsDir is where conversations are stored; empty means the default
	// under ~/.dmcode.
	SessionsDir string
	// OnSwitch and OnRetry are progress reports. Either may be nil: a headless
	// run prints them only when asked, and a TUI that is not up yet cannot have
	// one.
	OnSwitch func(llm.SwitchEvent)
	OnRetry  func(llm.RetryEvent)
}

// Session is one conversation and the runner that continues it.
type Session struct {
	Runner    *runner.Runner
	Store     *memsession.Service
	UserID    string
	SessionID string
}

// Open builds the agent, the runner and the store for a conversation.
//
// The store is created before the agent because the id it settles is what the
// runner is pointed at. A session id chosen after the runner exists would leave
// it pointed at a different conversation, which is how a resume silently starts
// empty.
func Open(ctx context.Context, cfg Config) (*Session, error) {
	if len(cfg.Pool) == 0 {
		return nil, fmt.Errorf("no provider to run on")
	}
	dir := cfg.SessionsDir
	if dir == "" {
		dir = config.SessionsDir()
	}
	store := memsession.NewPersistent(dir)
	store.SetIdentity(AppName, UserID)
	// Registering what earlier runs left behind is what makes a conversation
	// resumable by id. Only headers are read, so this is a short read per saved
	// conversation rather than its events.
	store.Discover(ctx, AppName, UserID)
	id, err := store.Ensure(ctx, AppName, UserID, cfg.SessionID)
	if err != nil {
		return nil, fmt.Errorf("could not open the session: %w", err)
	}
	a, err := dmagent.BuildPooledAgent(ctx, cfg.Pool, cfg.Tools, cfg.OnSwitch, cfg.OnRetry, cfg.Mode, cfg.Toolsets...)
	if err != nil {
		return nil, fmt.Errorf("could not build the agent: %w", err)
	}
	r, err := runner.New(RunnerConfig(a, store, cfg.ExactWindow))
	if err != nil {
		return nil, fmt.Errorf("could not build the runner: %w", err)
	}
	// The file journal follows the session here as well, so a headless turn
	// that wrote files is rewindable when the same conversation is resumed in
	// the interface. A journal directory that cannot be opened leaves the run
	// working with a memory-only journal: an unwritable checkpoint is not a
	// reason to refuse a turn.
	if dir := dmtools.JournalDirFor(id); dir != "" {
		_ = dmtools.OpenJournal(dir)
	}
	audit.SetSession(id)
	return &Session{Runner: r, Store: store, UserID: UserID, SessionID: id}, nil
}

// Run sends one user turn and yields the events it produces.
//
// Streaming is the same SSE mode the TUI uses: a headless run must see the same
// events in the same order, or the two would be different products that happen
// to share an agent.
func (s *Session) Run(ctx context.Context, content *genai.Content) iter.Seq2[*adksession.Event, error] {
	// A group per turn, the same mark the interface lays when a prompt is sent.
	// Without it every write of a multi-turn headless run would land in one
	// group, and a rewind would take all of them back at once.
	dmtools.BeginTurn()
	return s.Runner.Run(ctx, s.UserID, s.SessionID, content, adkagent.RunConfig{
		StreamingMode: adkagent.StreamingModeSSE,
	})
}
