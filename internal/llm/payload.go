package llm

// payload.go — an endpoint whose body says the whole request is larger than a
// character cap it enforces.
//
// This is not the context-window failure context.go types apart. A window is a
// property of the model: the same conversation overflows it on every host, and
// the answer is a bigger model or a compaction. A character cap is a property of
// the *host* — Pollinations' anonymous text host states 16,000 characters
// "counting messages and tools" — and dmcode's twenty-eight tool declarations
// alone are roughly thirty thousand. The request can never succeed unshrunk, so
// the only useful answers are to shrink it or to say plainly why it cannot be
// sent.

import (
	"encoding/json"
	"fmt"
	"regexp"
	"strconv"
	"strings"
)

// PayloadTooLargeError is a 413 whose body named the endpoint's own character
// cap. Cap is zero when the body said the request was too large without saying
// how large it may be; that is still worth typing apart, but nothing can be
// fitted against it.
//
// It embeds providerError so the failover pool still classifies the status the
// way it always did, and unwraps to it so `errors.As(err, **providerError)`
// keeps working for the retry policy.
type PayloadTooLargeError struct {
	providerError
	// Cap is the number of characters the endpoint said it accepts, 0 when the
	// body named no figure.
	Cap int
	// Size is what dmcode actually put on the wire, filled in by the caller that
	// still has the marshalled body. Zero when unknown.
	Size int
}

func (e *PayloadTooLargeError) Unwrap() error { return &e.providerError }

// Error names the cap and what dmcode sent, because "413 Request Entity Too
// Large" alone leaves the reader to guess whether the conversation, the tools or
// the whole agent is the problem.
func (e *PayloadTooLargeError) Error() string {
	if e.Cap <= 0 {
		return e.providerError.err.Error()
	}
	sent := ""
	if e.Size > 0 {
		sent = fmt.Sprintf(", dmcode sent %d", e.Size)
	}
	return fmt.Sprintf("%v — this endpoint caps a request at %d characters%s, and the request cannot be shrunk far enough. Use a model with a larger window (/setup) or a local model.",
		e.providerError.err, e.Cap, sent)
}

// payloadCapRe reads the figure out of the two phrasings the hosts seen so far
// use: "16,000 characters max" and "maximum of 8000 characters". Matched against
// the JSON `error.message` when there is one, and against the raw body otherwise.
var (
	capBeforeRe = regexp.MustCompile(`(?i)(\d[\d,]*)\s*(?:characters?|chars?)\s*(?:max(?:imum)?|limit)`)
	capAfterRe  = regexp.MustCompile(`(?i)(?:max(?:imum)?(?:\s+of)?|limit(?:\s+of)?)\s*(\d[\d,]*)\s*(?:characters?|chars?)`)
)

// payloadCap extracts the character cap a 413 body names, or 0. Commas are
// stripped because the hosts that spell a figure as "16,000" mean sixteen
// thousand, not sixteen.
func payloadCap(body string) int {
	for _, re := range []*regexp.Regexp{capBeforeRe, capAfterRe} {
		m := re.FindStringSubmatch(body)
		if m == nil {
			continue
		}
		n, err := strconv.Atoi(strings.ReplaceAll(m[1], ",", ""))
		if err == nil && n > 0 {
			return n
		}
	}
	return 0
}

// payloadMargin is headroom kept under the stated cap for the fields added after
// the body is measured (max_tokens, and the JSON shell around the parts). A
// request that fits to the last character on our side and not on the server's is
// the same failure one round trip later.
const payloadMargin = 512

// payloadPriority is the order tools are kept when a cap forces a choice: the
// instruments a coding turn cannot do without come first, and the ones that are
// conveniences — or that need a conversation worth delegating — go first.
//
// It is deliberately independent of the order MakeTools returns, because that
// order is about the full agent and this one is about a request that can carry
// five tools. `run_command` sits ahead of the directory readers
// (`list_dir`, `grep`, `glob`) for that reason: a free-tier turn that can read,
// edit and test is worth more than one that can also list. In a 16,000-character
// request the five that fit are the first five names in this list, and a
// baseline against Pollinations showed the model fixing the file and then
// looping because it had no way to run the tests.
var payloadPriority = []string{
	"read_file", "write_file", "edit_file", "run_command", "list_dir", "grep",
	"glob", "command_output", "apply_patch", "project_map", "read_files",
	"move_file", "delete_file", "git_status", "git_diff",
	"todo_write", "todo_set", "todo_read",
	"web_search", "fetch_url",
	"lsp_diagnostics", "lsp_definition", "lsp_references",
	"rag_index", "rag_search", "skill", "ask_user", "sub_agent",
}

// payloadFit is the outcome of fitting one request into one cap.
type payloadFit struct {
	body    chatRequest
	ok      bool
	kept    int
	total   int
	dropped []string
	trimmed int
}

// fitPayload shrinks a request until its marshalled form fits the cap. Two
// levers, in this order:
//
//  1. Older turns are dropped, keeping the system instruction and everything
//     from the last user message on. That is the only cut that cannot orphan a
//     tool result from the assistant call that asked for it.
//  2. Tools are dropped, least useful first.
//
// History goes first because the tools are what the turn *can do*: a model that
// remembers less but can still edit a file is more useful than one that
// remembers everything and can only talk. The caller is told what was lost
// either way.
func fitPayload(body chatRequest, cap int) payloadFit {
	total := len(body.Tools)
	fit := payloadFit{body: body, total: total, kept: total, ok: true}
	if cap <= 0 {
		return fit
	}
	limit := cap - payloadMargin
	if limit < 1 {
		limit = 1
	}
	if marshalLen(body) <= limit {
		return fit
	}

	if trimmed, n := trimToLastTurn(body); n > 0 {
		body = trimmed
		fit.trimmed = n
		if marshalLen(body) <= limit {
			fit.body = body
			return fit
		}
	}

	// Copy before filtering: fitPayload must not rewrite the caller's slice, or
	// the retry would be measured against a body the first attempt already
	// changed.
	tools := append([]chatTool(nil), body.Tools...)
	body.Tools = tools
	for len(body.Tools) > 0 && marshalLen(body) > limit {
		i := leastUseful(body.Tools)
		fit.dropped = append(fit.dropped, body.Tools[i].Function.Name)
		body.Tools = append(body.Tools[:i:i], body.Tools[i+1:]...)
	}
	fit.body = body
	fit.kept = len(body.Tools)
	fit.ok = marshalLen(body) <= limit
	return fit
}

// trimToLastTurn keeps the system instruction and the messages from the last
// user turn onward, dropping older conversation. The second return is how many
// messages went.
//
// The cut is at a user message rather than at an arbitrary index because a tool
// loop is a chain — assistant calls a tool, the tool answers — and a cut between
// the two is a request every OpenAI-compatible server rejects. A user message is
// always the head of such a chain.
func trimToLastTurn(body chatRequest) (chatRequest, int) {
	msgs := body.Messages
	start := 0
	var sys []chatMessage
	if len(msgs) > 0 && msgs[0].Role == "system" {
		sys = msgs[:1]
		start = 1
	}
	lastUser := -1
	for i := len(msgs) - 1; i >= start; i-- {
		if msgs[i].Role == "user" {
			lastUser = i
			break
		}
	}
	if lastUser <= start {
		return body, 0
	}
	keep := make([]chatMessage, 0, len(sys)+len(msgs)-lastUser)
	keep = append(keep, sys...)
	keep = append(keep, msgs[lastUser:]...)
	out := body
	out.Messages = keep
	return out, len(msgs) - len(keep)
}

// leastUseful is the index of the tool to drop next: the one furthest down
// payloadPriority, with a name the list does not know counting as least useful
// of all.
func leastUseful(tools []chatTool) int {
	worst, worstRank := 0, -1
	for i, t := range tools {
		r := toolPriority(t.Function.Name)
		if r > worstRank {
			worst, worstRank = i, r
		}
	}
	return worst
}

func toolPriority(name string) int {
	for i, n := range payloadPriority {
		if n == name {
			return i
		}
	}
	return len(payloadPriority)
}

// marshalLen is the size of the body as it will be sent. A marshal failure is
// not a size question — the chatRequest holds only strings, numbers and maps —
// and returning zero would read as "it fits", so the error is treated as an
// absurd size that forces every tool out and leaves the typed 413 to explain.
func marshalLen(body chatRequest) int {
	b, err := json.Marshal(body)
	if err != nil {
		return 1 << 30
	}
	return len(b)
}
