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
	"strings"

	adkagent "google.golang.org/adk/v2/agent"
	"google.golang.org/adk/v2/runner"
	adksession "google.golang.org/adk/v2/session"
	"google.golang.org/adk/v2/tool"
	"google.golang.org/genai"

	dmagent "github.com/dedomorozoff/dmcode/internal/agent"
	"github.com/dedomorozoff/dmcode/internal/audit"
	"github.com/dedomorozoff/dmcode/internal/config"
	"github.com/dedomorozoff/dmcode/internal/hooks"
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
	// Hooks are the lifecycle hooks the tool decorators cannot see:
	// SessionStart, UserPromptSubmit and Stop. A headless run obeys the same
	// refusals and reports the same notes as the TUI, or a script would get
	// answers a person at a terminal would have been refused.
	Hooks *hooks.Set
	// OnHook receives each lifecycle hook outcome (its notes, a refusal, the
	// context it added). The caller decides where it goes: the TUI puts it in
	// the transcript, a headless run writes it to stderr. Nil still runs the
	// hooks - only the report is dropped.
	OnHook func(event string, out hooks.Outcome)
}

// Session is one conversation and the runner that continues it.
type Session struct {
	Runner    *runner.Runner
	Store     *memsession.Service
	UserID    string
	SessionID string
	hooks     *hooks.Set
	onHook    func(event string, out hooks.Outcome)
}

// reportHook hands a lifecycle outcome to the caller, if it asked for one.
func (s *Session) reportHook(event string, out hooks.Outcome) {
	if s.onHook != nil {
		s.onHook(event, out)
	}
}

// HookRefusedError is a prompt the user's own UserPromptSubmit hook refused
// before the turn started. It is a policy refusal rather than a failed turn, so
// a caller can map it to the same exit code as a refused tool call.
type HookRefusedError struct {
	Reason string
}

func (e *HookRefusedError) Error() string {
	return "refused by a UserPromptSubmit hook: " + e.Reason
}

// HookLines renders a lifecycle hook outcome as the plain lines a headless
// caller can print. It mirrors the TUI's appendHookOutcome: a refusal, every
// note, and the extra context are all visible facts, because a hook that
// silently spoke to the model would be indistinguishable from nothing.
func HookLines(event string, out hooks.Outcome) []string {
	var lines []string
	if out.Deny {
		reason := strings.TrimSpace(out.Reason)
		if reason == "" {
			reason = "a hook refused"
		}
		lines = append(lines, event+": hook blocked: "+reason)
	}
	for _, n := range out.Notes {
		lines = append(lines, event+": hook: "+n)
	}
	if c := strings.TrimSpace(out.Context); c != "" {
		lines = append(lines, event+": hook context: "+c)
	}
	return lines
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
	s := &Session{Runner: r, Store: store, UserID: UserID, SessionID: id, hooks: cfg.Hooks, onHook: cfg.OnHook}
	// SessionStart runs once the session is settled, the same moment the TUI
	// runs it. A resumed conversation says "resume"; a new one says "startup".
	if cfg.Hooks != nil {
		cfg.Hooks.SetSessionID(id)
		source := "startup"
		if cfg.SessionID != "" {
			source = "resume"
		}
		s.reportHook("SessionStart", cfg.Hooks.SessionStart(ctx, source))
	}
	return s, nil
}

// Run sends one user turn and yields the events it produces.
//
// Streaming is the same SSE mode the TUI uses: a headless run must see the same
// events in the same order, or the two would be different products that happen
// to share an agent.
func (s *Session) Run(ctx context.Context, content *genai.Content) iter.Seq2[*adksession.Event, error] {
	// UserPromptSubmit runs before the turn starts. A denial keeps the prompt
	// out of the conversation entirely; the context it returns is appended to
	// what the model receives. This is the same order the TUI uses.
	if s.hooks != nil {
		out := s.hooks.UserPromptSubmit(ctx, contentText(content))
		s.reportHook("UserPromptSubmit", out)
		if out.Deny {
			reason := strings.TrimSpace(out.Reason)
			if reason == "" {
				reason = "a hook refused"
			}
			err := &HookRefusedError{Reason: reason}
			return func(yield func(*adksession.Event, error) bool) {
				yield(nil, err)
			}
		}
		if extra := strings.TrimSpace(out.Context); extra != "" {
			content = withHookContext(content, extra)
		}
	}
	// A group per turn, the same mark the interface lays when a prompt is sent.
	// Without it every write of a multi-turn headless run would land in one
	// group, and a rewind would take all of them back at once.
	dmtools.BeginTurn()
	return s.runTurn(ctx, content)
}

// runTurn wraps the runner's event stream so Stop runs once the turn has
// ended. Its notes go to the same place as every other lifecycle outcome, and
// its refusal is only a note: an answer already streamed cannot be un-said.
func (s *Session) runTurn(ctx context.Context, content *genai.Content) iter.Seq2[*adksession.Event, error] {
	return func(yield func(*adksession.Event, error) bool) {
		lastText := ""
		completed := false
		for ev, err := range s.Runner.Run(ctx, s.UserID, s.SessionID, content, adkagent.RunConfig{
			StreamingMode: adkagent.StreamingModeSSE,
		}) {
			if err != nil {
				if !yield(ev, err) {
					return
				}
				return
			}
			if ev != nil && ev.LLMResponse.Content != nil {
				resp := ev.LLMResponse
				if !resp.Partial && resp.Content.Role == genai.RoleModel {
					if t := contentText(resp.Content); t != "" {
						lastText = t
					}
					if resp.TurnComplete {
						completed = true
					}
				}
			}
			if !yield(ev, err) {
				return
			}
		}
		if s.hooks != nil && completed && ctx.Err() == nil {
			s.reportHook("Stop", s.hooks.Stop(ctx, lastText))
		}
	}
}

// contentText joins the text parts of a content, which is what a lifecycle
// hook is shown as the prompt or the answer.
func contentText(c *genai.Content) string {
	if c == nil {
		return ""
	}
	var b strings.Builder
	for _, p := range c.Parts {
		if p != nil && p.Text != "" {
			if b.Len() > 0 {
				b.WriteByte('\n')
			}
			b.WriteString(p.Text)
		}
	}
	return b.String()
}

// withHookContext returns a copy of content with the hook's context appended
// to its first text part. Copying matters: the caller's content is not ours to
// rewrite, and a retry would otherwise get the context twice.
func withHookContext(c *genai.Content, extra string) *genai.Content {
	if c == nil {
		return genai.NewContentFromText(extra, genai.RoleUser)
	}
	clone := *c
	clone.Parts = make([]*genai.Part, len(c.Parts))
	for i, p := range c.Parts {
		if p == nil {
			continue
		}
		cp := *p
		clone.Parts[i] = &cp
	}
	for _, p := range clone.Parts {
		if p != nil && p.Text != "" {
			p.Text = p.Text + "\n\n" + extra
			return &clone
		}
	}
	clone.Parts = append(clone.Parts, &genai.Part{Text: extra})
	return &clone
}
