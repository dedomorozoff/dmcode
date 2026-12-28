package export

// export turns a stored conversation into one Markdown document.
//
// The whole point is that the tool traffic is *kept and folded*, not dropped:
// a session whose value was a series of edits reads as the edits, with the
// forty tool calls that produced them one click away in a <details> block. An
// export that kept only the prose would be a transcript of a conversation about
// code rather than the work on it.
//
// It is a separate package from the UI for the same reason the session store
// is: rendering is a pure function of what the store holds, and a pure function
// can be asserted line by line without a terminal.

import (
	"encoding/json"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"google.golang.org/genai"

	"github.com/dedomorozoff/dmcode/internal/memsession"
	"github.com/dedomorozoff/dmcode/internal/redact"
)

// Options are what the document says about itself.
type Options struct {
	// Model is the endpoint that served the session, when it is known.
	Model string
	// Now is the export time; a value rather than time.Now so a test's
	// document is stable.
	Now time.Time
}

const (
	// argChars caps a tool call's arguments in the document. A write_file call
	// carries the whole file, and a hundred lines of escaped JSON in a summary
	// line is not a summary.
	argChars = 300
	// bodyChars caps a result that is not a diff.
	bodyChars = 1500
	// diffChars caps a diff. The diff is the interesting part, so the cap is
	// generous; past it the document says where to look instead.
	diffChars = 8000
)

// Markdown renders the document.
func Markdown(tr memsession.Transcript, opts Options) string {
	var b strings.Builder
	title := strings.TrimSpace(tr.Title)
	if title == "" {
		title = "dmcode session"
	}
	fmt.Fprintf(&b, "# %s\n\n", title)

	now := opts.Now
	if now.IsZero() {
		now = time.Now()
	}
	fmt.Fprintf(&b, "> Exported from dmcode on %s.", now.Format("2006-01-02 15:04"))
	if tr.ID != "" {
		fmt.Fprintf(&b, " Session `%s`.", tr.ID)
	}
	fmt.Fprintf(&b, " %d %s.", len(tr.Turns), plural(len(tr.Turns), "turn", "turns"))
	if opts.Model != "" {
		fmt.Fprintf(&b, " Served by `%s`.", opts.Model)
	}
	b.WriteString("\n")
	if tr.Truncated {
		// The store loads a bounded number of events; an export that quietly
		// began in the middle of a conversation would be a document claiming to
		// be the whole session.
		b.WriteString(">\n> The session file held more events than dmcode loads at once, so the oldest part is not in this document.\n")
	}
	b.WriteString("\n")

	for i, t := range tr.Turns {
		b.WriteString("---\n\n")
		b.WriteString("### You\n\n")
		b.WriteString(strings.TrimRight(t.User, "\n"))
		b.WriteString("\n\n")
		b.WriteString("### dmcode\n\n")
		writeEntries(&b, t.Entries)
		if t.Broken {
			b.WriteString("_(no answer — that turn was cut short)_\n")
		}
		if i == len(tr.Turns)-1 {
			b.WriteString("\n")
		}
	}
	// The export is a file someone will paste or attach somewhere. Secrets the
	// session knew — the provider key, a Bearer token from a tool result — are
	// replaced here even if an older session stored them before redaction was
	// applied at the tool boundary.
	return redact.Text(b.String())
}

// writeEntries draws the prose and folds the tool traffic.
//
// Consecutive tool entries become one block. Grouping rather than one block per
// call keeps a turn with twenty reads readable: twenty summaries stacked on top
// of each other is a wall, and one summary line saying "20 tool calls" is a
// door.
func writeEntries(b *strings.Builder, entries []memsession.Entry) {
	var block []memsession.Entry
	flush := func() {
		if len(block) == 0 {
			return
		}
		writeToolBlock(b, block)
		block = nil
	}
	for _, e := range entries {
		switch e.Kind {
		case memsession.EntryAgent:
			flush()
			text := strings.TrimSpace(e.Text)
			if text == "" {
				continue
			}
			b.WriteString(text)
			b.WriteString("\n\n")
		case memsession.EntryTool, memsession.EntryToolResult:
			block = append(block, e)
		}
	}
	flush()
}

func writeToolBlock(b *strings.Builder, entries []memsession.Entry) {
	calls := 0
	for _, e := range entries {
		if e.Kind == memsession.EntryTool {
			calls++
		}
	}
	if calls == 0 && len(entries) == 0 {
		return
	}
	label := fmt.Sprintf("%d tool %s", calls, plural(calls, "call", "calls"))
	fmt.Fprintf(b, "<details><summary>%s</summary>\n\n", label)
	lastCall := ""
	for _, e := range entries {
		switch e.Kind {
		case memsession.EntryTool:
			if e.Call == nil {
				continue
			}
			lastCall = e.Call.Name
			args := renderArgs(e.Call.Args)
			fmt.Fprintf(b, "**`%s`**", e.Call.Name)
			if args != "" {
				fmt.Fprintf(b, " `%s`", args)
			}
			b.WriteString("\n\n")
		case memsession.EntryToolResult:
			if e.Result == nil {
				continue
			}
			// A result belongs to the call above it when the names agree; when
			// they do not, the document says which tool answered rather than
			// leaving the reader to guess.
			if e.Result.Name != lastCall {
				fmt.Fprintf(b, "**`%s`** ", e.Result.Name)
			}
			lastCall = ""
			writeResult(b, e.Result)
			b.WriteString("\n")
		}
	}
	b.WriteString("</details>\n\n")
}

// renderArgs is a tool call's arguments on one line.
//
// Backticks are replaced because the line sits inside an inline code span, and
// a backtick in a file's content — which is exactly what write_file carries —
// would end the span and turn the rest of the line into prose.
func renderArgs(args map[string]any) string {
	if len(args) == 0 {
		return ""
	}
	data, err := json.Marshal(args)
	if err != nil {
		return ""
	}
	s := strings.ReplaceAll(string(data), "`", "'")
	return clamp(s, argChars)
}

func writeResult(b *strings.Builder, res *genai.FunctionResponse) {
	resp := res.Response
	if diff, ok := resp["diff"].(string); ok && strings.TrimSpace(diff) != "" {
		b.WriteString("```diff\n")
		b.WriteString(clamp(strings.TrimRight(diff, "\n"), diffChars))
		b.WriteString("\n```\n")
		return
	}
	data, err := json.Marshal(resp)
	if err != nil {
		b.WriteString("_(the result could not be rendered)_\n")
		return
	}
	b.WriteString("```json\n")
	b.WriteString(clamp(string(data), bodyChars))
	b.WriteString("\n```\n")
}

// clamp shortens s to at most n bytes, on a rune boundary, and says so.
func clamp(s string, n int) string {
	if len(s) <= n {
		return s
	}
	cut := s[:n]
	// ValidString is the whole test: a cut that ends in the middle of a
	// multi-byte rune — including one that stops right after its first byte —
	// is not valid, and dropping the last byte until it is removes exactly the
	// incomplete sequence. A broken rune makes the whole document invalid in
	// the editors that care, and one emoji in a prompt is enough.
	for len(cut) > 0 && !utf8.ValidString(cut) {
		cut = cut[:len(cut)-1]
	}
	return cut + "… (truncated)"
}

func plural(n int, one, many string) string {
	if n == 1 {
		return one
	}
	return many
}
