// Package hooks runs the user's own commands around a tool call.
//
// A hook is a line in `.dmcode/hooks.json` (or `~/.dmcode/hooks.json`, and both
// apply):
//
//	{"PostToolUse": [{"command": "gofmt -w *", "timeout_ms": 5000}],
//	 "PreToolUse":  [{"command": "check-push.sh"}]}
//
// The command is run in the workspace's own shell, with the call on stdin as
// JSON, and it answers in the way a shell command already does:
//
//   - exit 0 — the call goes ahead. JSON on stdout may carry
//     {"additionalContext": "…"}, which is appended to what the model sees.
//   - exit 2 — the call is blocked, and the output is the reason the model is
//     given. A hook that refuses is not an error in dmcode; it is the user
//     saying no through a script.
//   - any other failure — the call goes ahead and the failure is reported. A
//     broken hook that silently blocked everything would be a machine nobody
//     could work on, and the user would have no way to tell which of their
//     scripts did it.
//
// Three things are deliberate:
//
//   - **A hook is not a permission rule.** Permissions are declarative and
//     checked before anything runs; hooks are scripts and run in order. The
//     composition is permissions → PreToolUse → the tool → PostToolUse, so a
//     hook never sees a call the rules already refused, and a hook that blocks
//     is reported the same way a rule is: as text the model must not retry.
//   - **A hook is never allowed to hang a turn.** Every entry has a timeout
//     (10 s by default) and the command runs through the same process-tree
//     kill as `run_command`, so a `sleep 100` in a hook costs ten seconds and
//     not the session.
//   - **The payload is JSON on stdin, not arguments.** A command line built
//     from a model's tool arguments is a quoting bug waiting for a filename
//     with a space in it.
package hooks

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"strings"
	"sync/atomic"
	"time"
)

// Event is when a hook runs.
type Event string

const (
	PreToolUse       Event = "PreToolUse"
	PostToolUse      Event = "PostToolUse"
	UserPromptSubmit Event = "UserPromptSubmit"
	SessionStart     Event = "SessionStart"
	Stop             Event = "Stop"
	SubagentStop     Event = "SubagentStop"
	PreCompact       Event = "PreCompact"
)

// allEvents is the one list the loader's support note, knownEvent and the
// service-note in the README are built from.
var allEvents = []Event{
	PreToolUse, PostToolUse, UserPromptSubmit, SessionStart, Stop, SubagentStop, PreCompact,
}

// Entry is one hook.
type Entry struct {
	Command string `json:"command"`
	// TimeoutMS bounds the command. Zero means DefaultTimeout: a hook with no
	// deadline is the one thing that can turn a turn into a wait with no end.
	TimeoutMS int `json:"timeout_ms,omitempty"`
	// Matcher narrows a hook to one tool (or, for SubagentStop, one agent id).
	// Empty and "*" match everything; a pattern with "*" is matched with
	// path.Match against the name, so "mcp_*" selects every MCP tool. Events
	// with no name to match ignore it.
	Matcher string `json:"matcher,omitempty"`
}

// DefaultTimeout is how long a hook may take when its entry says nothing.
const DefaultTimeout = 10 * time.Second

// maxOutput caps what a hook can put into the conversation. A hook that prints
// a megabyte of log is a hook that eats the context window it was meant to
// protect.
const maxOutput = 64 * 1024

// Config is one file's worth of hooks.
type Config struct {
	PreToolUse       []Entry `json:"PreToolUse"`
	PostToolUse      []Entry `json:"PostToolUse"`
	UserPromptSubmit []Entry `json:"UserPromptSubmit"`
	SessionStart     []Entry `json:"SessionStart"`
	Stop             []Entry `json:"Stop"`
	SubagentStop     []Entry `json:"SubagentStop"`
	PreCompact       []Entry `json:"PreCompact"`
}

// Exec is how a hook's command is run. It returns what the command printed and
// its exit code; an error means it could not be run at all (no shell, no such
// directory), which is different from a command that ran and exited non-zero.
// The payload arrives as the command's standard input, which is what keeps a
// filename with a space in it from becoming two arguments.
type Exec func(ctx context.Context, command string, stdin []byte) (output string, code int, err error)

// Set is the loaded hooks plus what they need to run.
type Set struct {
	pre, post                    []Entry
	prompt, start, stop, subStop []Entry
	preCompact                   []Entry
	exec                         Exec
	cwd                          string
	session                      string
	// Broken is the files that could not be read. A hook file with a syntax
	// error must be reported, not skipped: the user would otherwise believe a
	// hook is running when nothing is.
	Broken []string
	// Notes are hook files that named an event this version does not wire. They
	// are not errors — the file is fine, the feature is not there yet — but a
	// file the user wrote that silently does nothing is the worst of the three
	// answers, so it is said out loud at startup.
	Notes []string
	// blocked counts the calls a PreToolUse hook refused, for the exit code of
	// a headless run. Atomic because tools may run concurrently.
	blocked atomic.Int64
}

// Paths is the order the files are read in. Both apply — hooks are additive,
// unlike permission rules where the last one wins.
func Paths(root string) []string {
	var out []string
	if home, err := os.UserHomeDir(); err == nil && home != "" {
		out = append(out, filepath.Join(home, ".dmcode", "hooks.json"))
	}
	if root != "" {
		out = append(out, filepath.Join(root, ".dmcode", "hooks.json"))
	}
	return out
}

// Load reads every file that exists and appends its entries to one set.
//
// A missing file is normal. A malformed one is recorded in Broken and skipped
// whole: half a file is not a policy the user wrote, and loading the entries
// before the syntax error would make the failure depend on where in the file it
// was.
func Load(root string, exec Exec, paths ...string) *Set {
	s := &Set{exec: exec, cwd: root}
	for _, p := range paths {
		data, err := os.ReadFile(p)
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			s.Broken = append(s.Broken, fmt.Sprintf("%s: %v", p, err))
			continue
		}
		if len(bytes.TrimSpace(data)) == 0 {
			continue
		}
		var c Config
		if err := json.Unmarshal(data, &c); err != nil {
			s.Broken = append(s.Broken, fmt.Sprintf("%s: %v", p, err))
			continue
		}
		var keys map[string]json.RawMessage
		if err := json.Unmarshal(data, &keys); err == nil {
			for k := range keys {
				if !knownEvent(k) {
					s.Notes = append(s.Notes, fmt.Sprintf("%s: %q is not wired in this version — supported events are %s", p, k, eventList()))
				}
			}
		}
		s.pre = append(s.pre, c.PreToolUse...)
		s.post = append(s.post, c.PostToolUse...)
		s.prompt = append(s.prompt, c.UserPromptSubmit...)
		s.start = append(s.start, c.SessionStart...)
		s.stop = append(s.stop, c.Stop...)
		s.subStop = append(s.subStop, c.SubagentStop...)
		s.preCompact = append(s.preCompact, c.PreCompact...)
	}
	return s
}

func eventList() string {
	names := make([]string, len(allEvents))
	for i, e := range allEvents {
		names[i] = string(e)
	}
	return strings.Join(names, ", ")
}

// Blocked is how many calls the hooks have refused since the set was loaded.
func (s *Set) Blocked() int {
	if s == nil {
		return 0
	}
	return int(s.blocked.Load())
}

func knownEvent(name string) bool {
	for _, e := range allEvents {
		if string(e) == name {
			return true
		}
	}
	return false
}

// Len is how many hooks are loaded, for a caller that wants to say so.
func (s *Set) Len() int {
	if s == nil {
		return 0
	}
	return len(s.pre) + len(s.post) + len(s.prompt) + len(s.start) + len(s.stop) + len(s.subStop) + len(s.preCompact)
}

// SetSessionID is what a hook sees as the session it is running for. It is set
// by whoever owns the session, which is not this package: the TUI mints an id
// after the hooks are built.
func (s *Set) SetSessionID(id string) {
	if s != nil {
		s.session = id
	}
}

// Outcome is what a run of hooks asked for.
type Outcome struct {
	// Deny stops the call, and Reason is what the model is told.
	Deny   bool
	Reason string
	// Context is text the hooks want the model to see alongside the call.
	Context string
	// Notes are failures the user should see but which did not block anything:
	// a hook that timed out, one that exited 1, one that could not be parsed.
	Notes []string
}

// Payload is what a hook finds on stdin.
type Payload struct {
	SessionID     string         `json:"session_id"`
	Cwd           string         `json:"cwd"`
	HookEventName string         `json:"hook_event_name"`
	ToolName      string         `json:"tool_name"`
	ToolInput     map[string]any `json:"tool_input,omitempty"`
	ToolResponse  map[string]any `json:"tool_response,omitempty"`
	// Prompt is the text the user is submitting (UserPromptSubmit).
	Prompt string `json:"prompt,omitempty"`
	// Message is the last assistant text (Stop, SubagentStop) or the text
	// about to be replaced (PreCompact).
	Message string `json:"message,omitempty"`
	// Source names why a session started ("startup" or "resume") and Agent
	// names the delegation whose stop is being reported.
	Source string `json:"source,omitempty"`
	Agent  string `json:"agent,omitempty"`
}

// Pre runs the PreToolUse hooks and merges their answers. The first denial wins
// and stops the rest: a hook that already said no does not need to be told
// again, and the ones after it were written for a call that will not happen.
func (s *Set) Pre(ctx context.Context, tool string, input map[string]any) Outcome {
	out := s.run(ctx, matching(s.pre, tool), Payload{
		SessionID: s.session, Cwd: s.cwd, HookEventName: string(PreToolUse),
		ToolName: tool, ToolInput: input,
	})
	// Counted here and not in run: a PostToolUse hook that says "deny" has not
	// blocked anything, because the tool has already run.
	if out.Deny {
		s.blocked.Add(1)
	}
	return out
}

// Post runs the PostToolUse hooks. A denial here cannot un-run the tool, so it
// is reported as a note with the word "blocked" — a hook written for the wrong
// event should be readable as that rather than silently doing nothing.
func (s *Set) Post(ctx context.Context, tool string, input, response map[string]any) Outcome {
	out := s.run(ctx, matching(s.post, tool), Payload{
		SessionID: s.session, Cwd: s.cwd, HookEventName: string(PostToolUse),
		ToolName: tool, ToolInput: input, ToolResponse: response,
	})
	if out.Deny {
		out.Notes = append(out.Notes, "a PostToolUse hook tried to block the call, which has already run: "+out.Reason)
		out.Deny = false
	}
	return out
}

// matching keeps the entries whose matcher (when one is set) names this
// subject. An entry with no matcher always runs.
func matching(entries []Entry, subject string) []Entry {
	if len(entries) == 0 {
		return nil
	}
	var out []Entry
	for _, e := range entries {
		m := strings.TrimSpace(e.Matcher)
		if m == "" || m == "*" {
			out = append(out, e)
			continue
		}
		if ok, err := path.Match(m, subject); err == nil && ok {
			out = append(out, e)
			continue
		}
		if m == subject {
			out = append(out, e)
		}
	}
	return out
}

// UserPromptSubmit runs before a prompt is sent. A denial stops the prompt —
// the UI shows Reason instead of starting the turn — and Context is appended
// to what the model receives with that prompt.
func (s *Set) UserPromptSubmit(ctx context.Context, prompt string) Outcome {
	if s == nil {
		return Outcome{}
	}
	return s.run(ctx, s.prompt, Payload{
		SessionID: s.session, Cwd: s.cwd, HookEventName: string(UserPromptSubmit),
		Prompt: prompt,
	})
}

// SessionStart runs once when a session opens. Source is "startup" or
// "resume". Context is shown to the user and may be put in the first prompt.
func (s *Set) SessionStart(ctx context.Context, source string) Outcome {
	if s == nil {
		return Outcome{}
	}
	return s.run(ctx, s.start, Payload{
		SessionID: s.session, Cwd: s.cwd, HookEventName: string(SessionStart),
		Source: source,
	})
}

// Stop runs after the assistant finishes a turn. A denial is reported as a
// note; it cannot un-say an answer that has already been given.
func (s *Set) Stop(ctx context.Context, message string) Outcome {
	if s == nil {
		return Outcome{}
	}
	out := s.run(ctx, s.stop, Payload{
		SessionID: s.session, Cwd: s.cwd, HookEventName: string(Stop),
		Message: message,
	})
	if out.Deny {
		out.Notes = append(out.Notes, "a Stop hook tried to block the turn, which has already ended: "+out.Reason)
		out.Deny = false
	}
	return out
}

// SubagentStop runs when a delegation reports back. Agent is the definition id
// (or the default research agent) and Message is the report. A matcher on the
// entries is tested against Agent.
func (s *Set) SubagentStop(ctx context.Context, agentName, message string) Outcome {
	if s == nil {
		return Outcome{}
	}
	out := s.run(ctx, matching(s.subStop, agentName), Payload{
		SessionID: s.session, Cwd: s.cwd, HookEventName: string(SubagentStop),
		Agent: agentName, Message: message,
	})
	if out.Deny {
		out.Notes = append(out.Notes, "a SubagentStop hook tried to block the report, which has already completed: "+out.Reason)
		out.Deny = false
	}
	return out
}

// PreCompact runs before a manual compaction. A denial cancels the compaction
// (the UI reports Reason); the conversation is left as it was.
func (s *Set) PreCompact(ctx context.Context, aboutToReplace string) Outcome {
	if s == nil {
		return Outcome{}
	}
	return s.run(ctx, s.preCompact, Payload{
		SessionID: s.session, Cwd: s.cwd, HookEventName: string(PreCompact),
		Message: aboutToReplace,
	})
}

func (s *Set) run(ctx context.Context, entries []Entry, p Payload) Outcome {
	var out Outcome
	if s == nil || len(entries) == 0 {
		return out
	}
	body, err := json.Marshal(p)
	if err != nil {
		out.Notes = append(out.Notes, "hooks: the payload could not be encoded: "+err.Error())
		return out
	}
	for _, e := range entries {
		if out.Deny {
			break
		}
		text, code, runErr := s.call(ctx, e, body)
		note := fmt.Sprintf("hook %q", e.Command)
		switch {
		case runErr != nil && code < 0:
			// Could not run at all, or was killed at the timeout.
			out.Notes = append(out.Notes, note+": "+runErr.Error())
			continue
		case runErr != nil && code != 0 && code != 2:
			out.Notes = append(out.Notes, fmt.Sprintf("%s exited %d: %s", note, code, firstLine(text)))
			continue
		}
		var answer decision
		if text != "" && json.Unmarshal([]byte(strings.TrimSpace(text)), &answer) == nil {
			// A hook that speaks JSON is listened to; one that prints prose is
			// read the way a shell reads it, by its exit code.
			switch strings.ToLower(answer.Decision) {
			case "deny", "block":
				out.Deny = true
				out.Reason = strings.TrimSpace(answer.Reason)
				if out.Reason == "" {
					out.Reason = firstLine(text)
				}
			}
			if answer.AdditionalContext != "" {
				out.Context = join(out.Context, answer.AdditionalContext)
			}
		}
		if code == 2 && !out.Deny {
			out.Deny = true
			out.Reason = strings.TrimSpace(text)
			if out.Reason == "" {
				out.Reason = "a hook refused the call without saying why"
			}
		}
		if code != 0 && code != 2 {
			out.Notes = append(out.Notes, fmt.Sprintf("%s exited %d: %s", note, code, firstLine(text)))
		}
	}
	return out
}

// call runs one entry with its timeout. A negative code means "did not run":
// the shell was never started, or the command was killed when the deadline
// passed, and the two are told apart by the error.
func (s *Set) call(ctx context.Context, e Entry, body []byte) (string, int, error) {
	if ctx == nil {
		// The framework always hands a real context to a tool. A caller that
		// calls Run directly — a test, or a future door — may not, and a nil
		// dereference in the middle of a turn is a worse answer than a hook with
		// no deadline to shorten.
		ctx = context.Background()
	}
	timeout := DefaultTimeout
	if e.TimeoutMS > 0 {
		timeout = time.Duration(e.TimeoutMS) * time.Millisecond
	}
	hctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	exec := s.exec
	if exec == nil {
		exec = shellExec
	}
	if exec == nil {
		return "", -1, errors.New("no hook runner installed")
	}
	text, code, err := exec(hctx, e.Command, body)
	if len(text) > maxOutput {
		text = text[:maxOutput] + "\n… (the hook printed more; the rest was dropped)"
	}
	if err != nil {
		if errors.Is(hctx.Err(), context.DeadlineExceeded) {
			return text, -1, fmt.Errorf("timed out after %s and was killed", timeout)
		}
		if code < 0 {
			return text, -1, err
		}
	}
	return text, code, err
}

// shellExec is the default and is installed by main, where the workspace shell
// already lives; a test may install its own through SetExec. A nil runner is
// reported as a note rather than a panic, so a caller that forgot to install one
// gets "the hooks did not run" instead of a stack trace in the middle of a turn.
var shellExec Exec

// SetExec installs the runner main builds on the workspace's own shell. It is a
// package variable because the alternative — threading it through every WrapAll
// call — would put the same function in five signatures for no benefit.
func SetExec(f Exec) { shellExec = f }

type decision struct {
	Decision          string `json:"decision"`
	Reason            string `json:"reason"`
	AdditionalContext string `json:"additionalContext"`
}

func firstLine(s string) string {
	s = strings.TrimSpace(s)
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		s = s[:i]
	}
	if len([]rune(s)) > 200 {
		s = string([]rune(s)[:200]) + "…"
	}
	return s
}

func join(a, b string) string {
	if a == "" {
		return strings.TrimSpace(b)
	}
	return a + "\n" + strings.TrimSpace(b)
}

// ExitCode reads the status out of an error from a shell command, and reports
// -1 when the command never ran. Exported because the caller that builds the
// Exec (main) is the one holding the *exec.ExitError.
func ExitCode(err error) int {
	if err == nil {
		return 0
	}
	var ee *exec.ExitError
	if errors.As(err, &ee) {
		return ee.ExitCode()
	}
	return -1
}
