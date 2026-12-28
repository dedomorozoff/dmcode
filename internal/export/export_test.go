package export

// The document is the deliverable, so the tests read it the way a person would:
// the prose is there, the tool traffic is folded and not lost, and a diff did
// not turn into a hundred-character JSON string.

import (
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"google.golang.org/genai"

	"github.com/dedomorozoff/dmcode/internal/memsession"
	"github.com/dedomorozoff/dmcode/internal/redact"
)

func TestTheExportNeverCarriesASecret(t *testing.T) {
	redact.Reset()
	t.Cleanup(redact.Reset)
	redact.Register("settings-key-123456")
	tr := memsession.Transcript{
		ID: "s-secret",
		Turns: []memsession.Turn{{
			User: "print the key",
			Entries: []memsession.Entry{
				{Kind: memsession.EntryAgent, Text: "The key is settings-key-123456 and Bearer abcdef1234567890."},
				{Kind: memsession.EntryToolResult, Result: &genai.FunctionResponse{
					Name:     "run_command",
					Response: map[string]any{"output": "token settings-key-123456 sk-abcdefghijklmnop"},
				}},
			},
		}},
	}
	doc := Markdown(tr, Options{Now: time.Date(2026, 12, 28, 10, 0, 0, 0, time.UTC)})
	for _, leak := range []string{"settings-key-123456", "abcdef1234567890", "sk-abcdefghijklmnop"} {
		if strings.Contains(doc, leak) {
			t.Errorf("the export leaked %q:\n%s", leak, doc)
		}
	}
	if !strings.Contains(doc, redact.Marker) {
		t.Errorf("the export has no redaction marker:\n%s", doc)
	}
}

func testDoc(t *testing.T) string {
	t.Helper()
	tr := memsession.Transcript{
		ID:    "s-1",
		Title: "Fix the parser",
		Turns: []memsession.Turn{
			{
				User: "make the parser handle CRLF",
				Entries: []memsession.Entry{
					{Kind: memsession.EntryAgent, Text: "Let me look at the parser first."},
					{Kind: memsession.EntryTool, Call: &genai.FunctionCall{
						ID: "1", Name: "read_file", Args: map[string]any{"path": "parser.go"},
					}},
					{Kind: memsession.EntryToolResult, Result: &genai.FunctionResponse{
						ID: "1", Name: "read_file",
						Response: map[string]any{"content": "package parse\n", "total_lines": float64(1)},
					}},
					{Kind: memsession.EntryTool, Call: &genai.FunctionCall{
						ID: "2", Name: "edit_file", Args: map[string]any{"path": "parser.go", "old_string": "a", "new_string": "b"},
					}},
					{Kind: memsession.EntryToolResult, Result: &genai.FunctionResponse{
						ID: "2", Name: "edit_file",
						Response: map[string]any{"replacements": float64(1), "diff": "--- a/parser.go\n+++ b/parser.go\n-old\n+new"},
					}},
					{Kind: memsession.EntryAgent, Text: "Done — the scanner now keeps the CR."},
				},
			},
			{
				User:   "and the tests?",
				Broken: true,
			},
		},
	}
	return Markdown(tr, Options{Model: "qwen3", Now: time.Date(2026, 12, 3, 19, 30, 0, 0, time.UTC)})
}

func TestTheDocumentKeepsTheProseAndFoldsTheTools(t *testing.T) {
	doc := testDoc(t)
	for _, want := range []string{
		"# Fix the parser",
		"Session `s-1`",
		"2 turns",
		"Served by `qwen3`",
		"### You",
		"make the parser handle CRLF",
		"Let me look at the parser first.",
		"Done — the scanner now keeps the CR.",
	} {
		if !strings.Contains(doc, want) {
			t.Errorf("the document does not contain %q:\n%s", want, doc)
		}
	}
	if !strings.Contains(doc, "<details><summary>2 tool calls</summary>") {
		t.Errorf("the tool traffic is not folded into one block:\n%s", doc)
	}
	if !strings.Contains(doc, "**`read_file`** `{\"path\":\"parser.go\"}`") {
		t.Errorf("a call is not named with its arguments:\n%s", doc)
	}
	if !strings.Contains(doc, "```diff\n--- a/parser.go") {
		t.Errorf("the diff is not a diff block:\n%s", doc)
	}
}

// TestTheAnswerComesBeforeTheToolsOfTheSameRound: entries are ordered, and the
// document has to keep that order or the reader loses which sentence produced
// which edit.
func TestTheOrderOfATurnIsKept(t *testing.T) {
	doc := testDoc(t)
	first := strings.Index(doc, "Let me look at the parser first.")
	open := strings.Index(doc, "<details>")
	closeTag := strings.Index(doc, "</details>")
	last := strings.Index(doc, "Done — the scanner now keeps the CR.")
	if !(first < open && open < closeTag && closeTag < last) {
		t.Errorf("order in the document is text=%d open=%d close=%d text=%d:\n%s", first, open, closeTag, last, doc)
	}
}

func TestABrokenTurnSaysSo(t *testing.T) {
	doc := testDoc(t)
	if !strings.Contains(doc, "no answer — that turn was cut short") {
		t.Errorf("a turn with no answer is silent in the document:\n%s", doc)
	}
}

func TestATruncatedSessionSaysSo(t *testing.T) {
	doc := Markdown(memsession.Transcript{ID: "s", Truncated: true}, Options{})
	if !strings.Contains(doc, "the oldest part is not in this document") {
		t.Errorf("a truncated session reads as a whole one:\n%s", doc)
	}
}

func TestTheTitleFallsBackToTheProduct(t *testing.T) {
	doc := Markdown(memsession.Transcript{ID: "s"}, Options{})
	if !strings.HasPrefix(doc, "# dmcode session") {
		t.Errorf("document starts with %q", doc[:min(40, len(doc))])
	}
}

// TestABacktickCannotEndTheCodeSpan: write_file carries a file's text, and a
// file may contain a backtick. Inside an inline code span that backtick would
// end the span and turn the rest of the arguments into prose.
func TestABacktickCannotEndTheCodeSpan(t *testing.T) {
	tr := memsession.Transcript{
		ID: "s",
		Turns: []memsession.Turn{{
			User: "write it",
			Entries: []memsession.Entry{
				{Kind: memsession.EntryTool, Call: &genai.FunctionCall{
					Name: "write_file",
					Args: map[string]any{"path": "a.go", "content": "x := `raw`"},
				}},
			},
		}},
	}
	doc := Markdown(tr, Options{})
	line := ""
	for _, l := range strings.Split(doc, "\n") {
		if strings.Contains(l, "write_file") {
			line = l
		}
	}
	if strings.Count(line, "`")%2 != 0 {
		t.Errorf("the arguments line has an unclosed code span: %q", line)
	}
	if strings.Contains(line, "`raw`") {
		t.Errorf("a backtick was left in the inline span: %q", line)
	}
}

// TestALargeResultIsClamped: a 6 MB file read into a document is not an export,
// it is a copy.
func TestALargeResultIsClamped(t *testing.T) {
	huge := strings.Repeat("x", bodyChars*3)
	tr := memsession.Transcript{
		ID: "s",
		Turns: []memsession.Turn{{
			User: "read it",
			Entries: []memsession.Entry{
				{Kind: memsession.EntryTool, Call: &genai.FunctionCall{Name: "read_file", Args: map[string]any{"path": "big"}}},
				{Kind: memsession.EntryToolResult, Result: &genai.FunctionResponse{
					Name: "read_file", Response: map[string]any{"content": huge},
				}},
			},
		}},
	}
	doc := Markdown(tr, Options{})
	if len(doc) > 2*bodyChars {
		t.Errorf("the document is %d bytes for one clamped result", len(doc))
	}
	if !strings.Contains(doc, "(truncated)") {
		t.Errorf("the cut is silent, which reads as a short file")
	}
}

// TestAClampedRuneIsNotCutInHalf: clamp counts bytes, and a cut that lands
// inside a multi-byte rune used to leave its first byte behind — valid-looking
// to a byte test, invalid to an editor. Every cut of every string here must
// still be valid UTF-8.
func TestAClampedRuneIsNotCutInHalf(t *testing.T) {
	for _, s := range []string{
		strings.Repeat("a", 9) + "ё" + strings.Repeat("b", 20),
		strings.Repeat("a", 8) + "🙂" + strings.Repeat("b", 20),
		"🙂" + strings.Repeat("b", 20),
	} {
		for n := 1; n < len(s); n++ {
			if got := clamp(s, n); !utf8.ValidString(got) {
				t.Fatalf("clamp(%q, %d) = %q, which is not valid UTF-8", s, n, got)
			}
		}
	}
}

func min(a, b int) int {
	if a < b {
		return a
	}
	return b
}
