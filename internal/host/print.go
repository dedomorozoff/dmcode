package host

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"

	"google.golang.org/genai"

	"github.com/dedomorozoff/dmcode/internal/redact"
	"github.com/dedomorozoff/dmcode/internal/textround"
)

// Format is what a headless run writes.
type Format string

const (
	// FormatText is the answer alone: the prose, on stdout, with tool traffic
	// kept off it so a pipe carries what the model said and nothing else.
	FormatText Format = "text"
	// FormatJSON is one object at the end: the result, the usage and the
	// session id. It is the shape a shell script parses.
	FormatJSON Format = "json"
	// FormatStreamJSON is one object per line, as the turn happens. It is the
	// shape a program watches.
	FormatStreamJSON Format = "stream-json"
)

// ParseFormat turns a flag value into a Format.
func ParseFormat(s string) (Format, error) {
	switch Format(s) {
	case FormatText, FormatJSON, FormatStreamJSON:
		return Format(s), nil
	}
	return "", fmt.Errorf("unknown output format %q (text, json or stream-json)", s)
}

// ErrMaxTurns is a run stopped by --max-turns rather than by the model
// finishing. It is an error because the work is not done, and a script that
// treats it as success would report a half-finished task as complete.
var ErrMaxTurns = errors.New("stopped at --max-turns")

// PrintOptions is one headless run.
type PrintOptions struct {
	Prompt string
	// Out carries the answer. Err carries progress and errors, so a caller can
	// pipe the answer without also capturing the diagnostics.
	Out, Err io.Writer
	Format   Format
	// MaxTurns bounds the model calls a turn may make. Zero is no bound.
	MaxTurns int
	// Window and Model are report metadata. Window is the context size the
	// session is running against; zero means it is not known.
	Window int
	Model  string
	// Mode is the agent mode the run used, for the report. It is a label, not a
	// decision: the caller already chose the instruction and the tool set.
	Mode string
	// Verbose puts tool calls and results on Err. Without it a headless run is
	// silent until it answers, which is what a pipe wants and what a person
	// watching a long job does not.
	Verbose bool
}

// Result is what a headless run produced.
type Result struct {
	Text             string
	SessionID        string
	Calls            int
	PromptTokens     int
	CompletionTokens int
	Err              error
}

// Print runs one prompt and writes the result in the requested format.
//
// The turn is the same turn the TUI runs: same agent, same tools, same store,
// same SSE stream. What differs is where the events go. Text mode buffers one
// round before writing it, because a stream cannot be un-written: when a
// provider's closing response contradicts its own deltas, the only correct
// output is the corrected text, and that decision needs the whole round.
// stream-json carries the deltas themselves, including the correction, so a
// consumer that draws incrementally can apply the same rules.
func Print(ctx context.Context, s *Session, opts PrintOptions) Result {
	res := Result{SessionID: s.SessionID}
	if opts.Out == nil {
		opts.Out = io.Discard
	}
	if opts.Err == nil {
		opts.Err = io.Discard
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()

	// The turn's journal group is opened by Session.Run, which is the one place
	// a turn starts: a mark laid here as well would put two groups on one turn,
	// and the first rewind would take back an empty one.

	var answer strings.Builder
	var round textround.Round
	var buf strings.Builder
	enc := json.NewEncoder(opts.Out)
	enc.SetEscapeHTML(false)

	writeDone := func() {
		switch opts.Format {
		case FormatJSON:
			payload := map[string]any{
				"result":         redact.Text(answer.String()),
				"session_id":     res.SessionID,
				"model":          opts.Model,
				"mode":           opts.Mode,
				"calls":          res.Calls,
				"context_window": opts.Window,
				"usage": map[string]int{
					"prompt_tokens":     res.PromptTokens,
					"completion_tokens": res.CompletionTokens,
				},
			}
			if res.Err != nil {
				payload["error"] = res.Err.Error()
			}
			_ = enc.Encode(payload)
		case FormatStreamJSON:
			done := map[string]any{
				"type":       "done",
				"result":     redact.Text(answer.String()),
				"session_id": res.SessionID,
				"mode":       opts.Mode,
				"calls":      res.Calls,
			}
			if res.Err != nil {
				done["error"] = res.Err.Error()
			}
			_ = enc.Encode(done)
		case FormatText:
			// flushRound has already written every round; this only closes the
			// last line, so a shell prompt does not end up glued to the answer.
			// The error itself goes to stderr from the caller, once, whatever
			// the format: a JSON run must not also print a plain line to stdout.
			if answer.Len() > 0 && !strings.HasSuffix(answer.String(), "\n") {
				fmt.Fprintln(opts.Out)
			}
		}
	}
	defer writeDone()

	content := genai.NewContentFromText(opts.Prompt, genai.RoleUser)
	for ev, err := range s.Run(ctx, content) {
		if err != nil {
			res.Err = err
			break
		}
		resp := ev.LLMResponse
		if resp.Content == nil {
			continue
		}
		// One call is one round trip, not one event. A streamed answer arrives
		// as a partial per delta and is closed by one aggregated response that
		// sets TurnComplete, and a tool's own result arrives as a non-partial
		// event of its own — counting events therefore reported a tool round
		// trip as two model calls, and would have made --max-turns stop at half
		// the number the user asked for.
		if !resp.Partial && resp.TurnComplete && resp.Content.Role == genai.RoleModel {
			res.Calls++
		}
		// Usage is read from every response and the largest count kept: a
		// streaming endpoint reports the running total on the final chunk, but
		// some report it only on an intermediate one and leave the last empty.
		if u := resp.UsageMetadata; u != nil {
			if int(u.PromptTokenCount) > res.PromptTokens {
				res.PromptTokens = int(u.PromptTokenCount)
			}
			if int(u.CandidatesTokenCount) > res.CompletionTokens {
				res.CompletionTokens = int(u.CandidatesTokenCount)
			}
			if opts.Format == FormatStreamJSON {
				_ = enc.Encode(map[string]any{
					"type":              "usage",
					"prompt_tokens":     res.PromptTokens,
					"completion_tokens": res.CompletionTokens,
				})
			}
		}

		var said strings.Builder
		var calls []*genai.FunctionCall
		var results []*genai.FunctionResponse
		for _, part := range resp.Content.Parts {
			switch {
			case part.Text != "":
				said.WriteString(part.Text)
			case part.FunctionCall != nil:
				calls = append(calls, part.FunctionCall)
			case part.FunctionResponse != nil:
				results = append(results, part.FunctionResponse)
			}
		}

		// The accumulator is asked about every response, including a tool-only
		// one: its empty closing text is what ends the round, and skipping that
		// call would leave the next round compared against this one's prose.
		delta, replace := round.Add(said.String(), resp.Partial)
		if delta != "" || replace {
			if replace {
				buf.Reset()
			}
			buf.WriteString(delta)
			if opts.Format == FormatStreamJSON {
				ev := map[string]any{"type": "text", "text": redact.Text(delta)}
				if replace {
					ev["replace"] = true
				}
				_ = enc.Encode(ev)
			}
		}
		if !resp.Partial {
			flushRound(&answer, opts.Out, buf.String(), opts.Format)
			buf.Reset()
		}

		for _, call := range calls {
			cleanArgs := redact.Value(call.Args)
			if opts.Format == FormatStreamJSON {
				_ = enc.Encode(map[string]any{"type": "tool_call", "name": call.Name, "input": cleanArgs})
			}
			if opts.Verbose {
				fmt.Fprintf(opts.Err, "→ %s %s\n", call.Name, oneLineJSON(cleanArgs, 200))
			}
		}
		for _, result := range results {
			ok := responseOK(result.Response)
			if opts.Format == FormatStreamJSON {
				_ = enc.Encode(map[string]any{
					"type":   "tool_result",
					"name":   result.Name,
					"ok":     ok,
					"output": oneLineJSON(redact.Value(result.Response), 2000),
				})
			}
			if opts.Verbose {
				state := "ok"
				if !ok {
					state = "error"
				}
				fmt.Fprintf(opts.Err, "← %s: %s\n", result.Name, state)
			}
		}

		// A tool call is the model asking for another round. Stopping here
		// stops before the tool runs, which is the point of the bound: it is a
		// limit on work, not a report on work already done.
		if opts.MaxTurns > 0 && res.Calls >= opts.MaxTurns && len(calls) > 0 {
			res.Err = fmt.Errorf("%w: %d model calls", ErrMaxTurns, res.Calls)
			cancel()
			break
		}
	}
	// A stream that ended without a finalised response still has the text its
	// deltas carried; dropping it would lose the answer to a provider that
	// never closes a round.
	flushRound(&answer, opts.Out, buf.String(), opts.Format)
	buf.Reset()
	// Result.Text is the answer for a caller that does not read Out: a program
	// embedding the printer should not have to capture the stream to know what
	// the model said. It was declared and never filled, so every caller reading
	// it got an empty string that looked like a silent model.
	res.Text = answer.String()
	return res
}

// flushRound appends one round's text to the answer and, in text mode, to the
// output. Rounds are separated by a newline when the previous one did not end
// with one: a tool call sits between them, and two sentences glued together
// read as one answer that changed its mind.
func flushRound(answer *strings.Builder, out io.Writer, text string, format Format) {
	if text == "" {
		return
	}
	text = redact.Text(text)
	sep := ""
	if answer.Len() > 0 && !strings.HasSuffix(answer.String(), "\n") {
		sep = "\n"
	}
	answer.WriteString(sep)
	answer.WriteString(text)
	if format == FormatText {
		if sep != "" {
			fmt.Fprint(out, sep)
		}
		fmt.Fprint(out, text)
	}
}

// responseOK answers whether a tool result is a success. The tool contract puts
// a failure in the response's "error" key; anything else is a result the model
// can read.
func responseOK(m map[string]any) bool {
	v, found := m["error"]
	if !found {
		return true
	}
	if v == nil {
		return true
	}
	if s, ok := v.(string); ok {
		return s == ""
	}
	return false
}

// oneLineJSON renders a tool's arguments or result on one line, capped. A
// read_file result can be 256 KB; a progress line that size is not progress.
func oneLineJSON(v any, limit int) string {
	b, err := json.Marshal(v)
	if err != nil {
		return ""
	}
	s := strings.ReplaceAll(string(b), "\n", " ")
	r := []rune(s)
	if len(r) > limit {
		return string(r[:limit]) + "…"
	}
	return s
}
