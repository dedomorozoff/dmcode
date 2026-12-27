package llm

import (
	"bufio"
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"iter"
	"net"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"sync/atomic"

	"google.golang.org/adk/v2/model"
	"google.golang.org/genai"

	"github.com/dedomorozoff/dmcode/internal/config"
	"github.com/dedomorozoff/dmcode/internal/i18n"
)

// chatModel implements model.LLM on top of the classic OpenAI
// /chat/completions endpoint. google/adk-go's openaimodel package speaks only
// the Responses API (/v1/responses), which the endpoints people actually run for
// free do not expose: Ollama, LM Studio and llama.cpp answer on
// /chat/completions only. This adapter is what makes them usable without any key
// or configuration.
// genaiSchemaToJSON converts a genai.Schema into the plain JSON Schema map the
// chat/completions tool format expects. genai encodes the type as an uppercase
// enum name ("OBJECT"), while JSON Schema wants lowercase ("object"), and
// omits a schema with no type at all, so the type is normalised by hand rather
// than by marshalling the struct.
func genaiSchemaToJSON(s *genai.Schema) map[string]any {
	if s == nil {
		return map[string]any{"type": "object"}
	}
	out := map[string]any{}
	if t := strings.ToLower(strings.TrimSpace(string(s.Type))); t != "" && t != "type_unspecified" {
		out["type"] = t
	}
	if s.Description != "" {
		out["description"] = s.Description
	}
	if len(s.Enum) > 0 {
		out["enum"] = s.Enum
	}
	if len(s.Properties) > 0 {
		props := make(map[string]any, len(s.Properties))
		for name, ps := range s.Properties {
			props[name] = genaiSchemaToJSON(ps)
		}
		out["properties"] = props
	}
	if len(s.Required) > 0 {
		out["required"] = s.Required
	}
	if s.Items != nil {
		out["items"] = genaiSchemaToJSON(s.Items)
	}
	return out
}

func genaiToolsToChat(tools []*genai.Tool) []chatTool {
	var out []chatTool
	for _, t := range tools {
		if t == nil {
			continue
		}
		for _, fd := range t.FunctionDeclarations {
			if fd == nil || fd.Name == "" {
				continue
			}
			var ct chatTool
			ct.Type = "function"
			ct.Function.Name = fd.Name
			ct.Function.Description = fd.Description
			ct.Function.Parameters = declParams(fd)
			out = append(out, ct)
		}
	}
	return out
}

// declParams renders a tool's argument schema for the chat format.
//
// It has to look at ParametersJsonSchema as well as Parameters, because
// functiontool fills in the former and leaves the latter nil — the two fields
// are mutually exclusive in genai. Reading only Parameters sent every tool as
// {"type":"object"}, telling the model the instruments take no arguments at
// all. A model that cannot see a tool's contract cannot call it correctly: it
// invents argument names, a tool silently ignores the ones it does not know,
// the answer comes back unchanged, and the model tries the next guess — the
// same list_dir call over and over until the endpoint gives up.
func declParams(fd *genai.FunctionDeclaration) map[string]any {
	if fd.Parameters != nil {
		return genaiSchemaToJSON(fd.Parameters)
	}
	if fd.ParametersJsonSchema != nil {
		if m, ok := jsonSchemaToJSON(fd.ParametersJsonSchema); ok {
			return m
		}
	}
	// A tool with no declared arguments is still sent an object schema: the
	// chat format expects one, and an absent "parameters" is a rejected
	// request rather than a permissive one.
	return map[string]any{"type": "object"}
}

// jsonSchemaToJSON normalises an arbitrary JSON Schema value into the map the
// chat format wants: the type is lowercased, and the keys the format cares
// about are pulled out of a schema that arrived as untyped JSON.
//
// The value reaches us as `any` — jsonschema-go and hand-written declarations
// both land there — so it is walked rather than type-asserted. Anything that is
// not a schema object is reported as unusable and the caller falls back.
func jsonSchemaToJSON(v any) (map[string]any, bool) {
	switch s := v.(type) {
	case map[string]any:
		out := make(map[string]any, len(s))
		for k, val := range s {
			switch k {
			case "type":
				if t, ok := val.(string); ok {
					out["type"] = normalizeSchemaType(t)
					continue
				}
				out["type"] = val
			case "properties":
				if props, ok := val.(map[string]any); ok {
					conv := make(map[string]any, len(props))
					for name, pv := range props {
						if pm, ok := jsonSchemaToJSON(pv); ok {
							conv[name] = pm
						} else {
							conv[name] = map[string]any{}
						}
					}
					out["properties"] = conv
					continue
				}
			case "items", "additionalProperties":
				if m, ok := jsonSchemaToJSON(val); ok {
					out[k] = m
					continue
				}
			case "required":
				// A required list is []string on the typed path and []any on
				// the untyped one; the wire wants []any either way.
				out[k] = stringSliceToAny(val)
				continue
			}
			out[k] = val
		}
		if _, ok := out["type"]; !ok {
			out["type"] = "object"
		}
		return out, true
	case *genai.Schema:
		if s == nil {
			return nil, false
		}
		return genaiSchemaToJSON(s), true
	default:
		// functiontool hands over a *jsonschema.Schema, which is a typed struct
		// rather than a map. Round-tripping it through JSON is the honest way
		// to read it: the struct already marshals to exactly the JSON Schema
		// the wire wants, and handling its fields by hand here would be a
		// second, drifting copy of that type's marshaller.
		return marshalSchema(v)
	}
}

// marshalSchema converts an arbitrary JSON-marshallable schema into the map the
// chat format wants. A value that will not marshal as a schema object is
// reported as unusable so the caller can fall back rather than send garbage.
func marshalSchema(v any) (map[string]any, bool) {
	if v == nil {
		return nil, false
	}
	if b, ok := v.([]byte); ok {
		var m map[string]any
		if err := json.Unmarshal(b, &m); err != nil {
			return nil, false
		}
		return jsonSchemaToJSON(m)
	}
	b, err := json.Marshal(v)
	if err != nil {
		return nil, false
	}
	var m map[string]any
	if err := json.Unmarshal(b, &m); err != nil {
		return nil, false
	}
	return jsonSchemaToJSON(m)
}

// normalizeSchemaType lowercases a schema type and drops the placeholder genai
// uses for "no type". An empty type is left off the wire entirely rather than
// sent as "" or "type_unspecified", both of which endpoints reject.
func normalizeSchemaType(t string) string {
	v := strings.ToLower(strings.TrimSpace(t))
	if v == "type_unspecified" {
		return ""
	}
	return v
}

// stringSliceToAny renders any string-slice shape as []any, which is what
// json.Marshal needs and what the schema type check wants.
func stringSliceToAny(v any) any {
	switch s := v.(type) {
	case []string:
		out := make([]any, len(s))
		for i, e := range s {
			out[i] = e
		}
		return out
	case []any:
		return s
	default:
		return v
	}
}

// contentsToChat flattens genai contents into chat messages. Function calls and
// function responses arrive as separate model/user contents and become
// tool_calls / tool messages respectively, which is how the chat API expects
// the tool loop to be spelled.
func contentsToChat(contents []*genai.Content) ([]chatMessage, error) {
	var msgs []chatMessage
	for _, c := range contents {
		if c == nil {
			continue
		}
		role := "user"
		if c.Role == genai.RoleModel {
			role = "assistant"
		}
		var text strings.Builder
		var calls []chatToolCall
		var images []chatContentPart
		for _, p := range c.Parts {
			if p == nil {
				continue
			}
			switch {
			case p.FunctionCall != nil:
				args := "{}"
				if p.FunctionCall.Args != nil {
					if b, err := json.Marshal(p.FunctionCall.Args); err == nil {
						args = string(b)
					}
				}
				tc := chatToolCall{Type: "function"}
				tc.ID = p.FunctionCall.ID
				tc.Function.Name = p.FunctionCall.Name
				tc.Function.Arguments = args
				calls = append(calls, tc)
			case p.FunctionResponse != nil:
				// A tool result is its own message in the chat format, emitted
				// before any remaining text of this content.
				body := "{}"
				if p.FunctionResponse.Response != nil {
					if b, err := json.Marshal(p.FunctionResponse.Response); err == nil {
						body = string(b)
					}
				}
				msgs = append(msgs, chatMessage{
					Role:       "tool",
					Name:       p.FunctionResponse.Name,
					ToolCallID: p.FunctionResponse.ID,
					Content:    body,
				})
			case p.InlineData != nil:
				// The one part type that used to vanish here without a word. An
				// image dropped on the floor is the worst kind of bug in this
				// function: the turn succeeds, the model answers about something
				// else, and nothing on screen says a picture was involved.
				part, err := imagePart(p.InlineData)
				if err != nil {
					// A part that is neither text nor a call nor a response is
					// refused rather than passed over. Silence here would be the
					// same bug one level up.
					return nil, err
				}
				images = append(images, part)
			case p.Text != "":
				text.WriteString(p.Text)
			}
		}
		if text.Len() > 0 || len(calls) > 0 || len(images) > 0 {
			msgs = append(msgs, chatMessage{
				Role:      role,
				Content:   chatContent(text.String(), images),
				ToolCalls: calls,
			})
		}
	}
	return msgs, nil
}

// chatContent picks between the two shapes the API allows for `content`.
//
// The string form is used whenever there is no picture, which is every turn
// except the ones that attach one — so a request that never mentions an image is
// byte-identical to what it was before images were supported, and an endpoint
// that only ever implemented the string form keeps working.
func chatContent(text string, images []chatContentPart) any {
	if len(images) == 0 {
		return text
	}
	parts := make([]chatContentPart, 0, len(images)+1)
	// Text first, then the pictures: that is the order the APIs document, and a
	// model reads a question before it looks at what the question is about.
	if text != "" {
		parts = append(parts, chatContentPart{Type: "text", Text: text})
	}
	return append(parts, images...)
}

// imagePart turns an inline blob into a chat image part, as a data URL.
//
// The base64 is built here rather than by the caller so there is exactly one
// place a picture becomes a string, and no way for the transcript to claim one
// thing was sent while another went.
func imagePart(b *genai.Blob) (chatContentPart, error) {
	if b == nil || len(b.Data) == 0 {
		return chatContentPart{}, fmt.Errorf("dmcode: %s", i18n.T("the attached image is empty"))
	}
	mime := b.MIMEType
	if mime == "" {
		// The API rejects a data URL with no media type, and an absent one here
		// means the caller built the blob by hand. PNG is the safe assumption:
		// it is the format every endpoint accepts and none of them re-encode.
		mime = "image/png"
	}
	return chatContentPart{
		Type: "image_url",
		ImageURL: &chatImageURL{
			URL: "data:" + mime + ";base64," + base64.StdEncoding.EncodeToString(b.Data),
		},
	}, nil
}

func usageToGenai(u *chatUsage) *genai.GenerateContentResponseUsageMetadata {
	if u == nil {
		return nil
	}
	return &genai.GenerateContentResponseUsageMetadata{
		PromptTokenCount:     int32(u.PromptTokens),
		CandidatesTokenCount: int32(u.CompletionTokens),
		TotalTokenCount:      int32(u.TotalTokens),
	}
}

func chatFinishReason(s string) genai.FinishReason {
	switch s {
	case "length":
		return genai.FinishReasonMaxTokens
	case "content_filter":
		return genai.FinishReasonSafety
	case "tool_calls", "function_call", "stop", "":
		return genai.FinishReasonStop
	default:
		return genai.FinishReasonStop
	}
}

func singleErrorSequence(err error) iter.Seq2[*model.LLMResponse, error] {
	return func(yield func(*model.LLMResponse, error) bool) {
		yield(nil, err)
	}
}

// toolCallsToParts renders accumulated tool calls as genai parts. Arguments
// that are not valid JSON objects are reported rather than silently dropped, so
// a malformed call surfaces as a turn error instead of an empty function call.
// When the model ran out of output tokens the arguments are not malformed but
// cut short, and the error has to say that: "unexpected end of JSON input"
// alone sends the user hunting for a bug in dmcode that is not there. That case
// also carries a type, because it is the one malformed-looking failure the
// client may ask about again.
func toolCallsToParts(calls []chatToolCall, finish string, spent int) ([]*genai.Part, error) {
	var parts []*genai.Part
	for _, tc := range calls {
		if tc.Function.Name == "" {
			continue
		}
		raw := strings.TrimSpace(tc.Function.Arguments)
		if raw == "" {
			raw = "{}"
		}
		var args map[string]any
		if err := json.Unmarshal([]byte(raw), &args); err != nil {
			if finish == "length" {
				return nil, &truncatedCallError{tool: tc.Function.Name, spent: spent, err: err}
			}
			return nil, fmt.Errorf("dmcode: не удалось разобрать аргументы вызова %s: %w", tc.Function.Name, err)
		}
		if args == nil {
			args = map[string]any{}
		}
		parts = append(parts, &genai.Part{
			FunctionCall: &genai.FunctionCall{
				ID:   tc.ID,
				Name: tc.Function.Name,
				Args: args,
			},
		})
	}
	return parts, nil
}

type chatModel struct {
	BaseURL string
	APIKey  string
	name    string
	client  *http.Client
	// contextWindow is the window the endpoint reported for this model. Zero
	// means the endpoint was silent, and the name table is the fallback — the
	// table is only a guess, so the endpoint's own number must win whenever it
	// exists (a local llama-server's -c is often far below what the name says).
	contextWindow int
	// reasoningEffort is sent as the OpenAI `reasoning_effort` field when set.
	// Reasoning models burn the output budget on their analysis channel before
	// the tool call starts, which on a capped endpoint truncates the call's
	// arguments mid-JSON; "low" keeps that channel short.
	reasoningEffort string
	// onRetry reports a request about to be sent again. It is the same callback
	// the failover pool uses for its own retries, so a shrink rides the note the
	// transcript already knows how to draw. Nil is a silent shrink, which is
	// what a headless run gets.
	onRetry func(RetryEvent)
	// cap is the character cap this endpoint stated in a 413, learned once and
	// applied to every later request. Zero means nothing has been learned.
	cap atomic.Int64
	// told records that the user has been told about the cap, so a shrunk turn
	// announces itself once rather than on every request.
	told atomic.Bool
	// lastSize is the marshalled body size of the request in flight, read only
	// to make the 413 message say what was sent.
	lastSize atomic.Int64
}

func NewChatModel(BaseURL, APIKey, name string) *chatModel {
	return &chatModel{
		BaseURL: strings.TrimRight(BaseURL, "/"),
		APIKey:  APIKey,
		name:    name,
		client:  config.Client(0),
	}
}

// setReasoningEffort pins the reasoning level for this endpoint. Servers that
// do not know the field drop it silently, so it is only ever set where it has
// been seen to work.
func (m *chatModel) setReasoningEffort(e string) {
	m.reasoningEffort = e
}

// setContextWindow records the endpoint's own context size. A positive value
// overrides the name-to-tokens table for both the output budget and the
// pre-flight prompt check.
func (m *chatModel) setContextWindow(n int) {
	if n > 0 {
		m.contextWindow = n
	}
}

func (m *chatModel) Name() string { return m.name }

// buildChatRequest assembles the wire request from an ADK LLMRequest.
func (m *chatModel) buildChatRequest(req *model.LLMRequest, stream bool) (chatRequest, error) {
	if req == nil {
		return chatRequest{}, fmt.Errorf("dmcode: пустой запрос к модели")
	}
	name := m.name
	if req.Model != "" {
		name = req.Model
	}
	var msgs []chatMessage
	if req.Config != nil && req.Config.SystemInstruction != nil {
		var sys strings.Builder
		for _, p := range req.Config.SystemInstruction.Parts {
			if p != nil && p.Text != "" {
				sys.WriteString(p.Text)
			}
		}
		if sys.Len() > 0 {
			msgs = append(msgs, chatMessage{Role: "system", Content: sys.String()})
		}
	}
	turn, err := contentsToChat(req.Contents)
	if err != nil {
		return chatRequest{}, err
	}
	msgs = append(msgs, turn...)
	if len(msgs) == 0 {
		return chatRequest{}, fmt.Errorf("dmcode: в запросе нет ни одного сообщения")
	}
	out := chatRequest{Model: name, Messages: msgs, Stream: stream, ReasoningEffort: m.reasoningEffort}
	if stream {
		// Only on a streaming request, and only because a server that does not
		// implement the field rejects the request outright with a 400 — which
		// would break every turn against that endpoint to fix a counter. The
		// failure is caught by the ordinary error path: a server that ignores
		// the field costs the usage numbers, and nothing else.
		out.StreamOptions = &chatStreamOptions{IncludeUsage: true}
	}
	if cfg := req.Config; cfg != nil {
		if cfg.Temperature != nil {
			t := float32(*cfg.Temperature)
			out.Temperature = &t
		}
		if cfg.MaxOutputTokens > 0 {
			out.MaxOutputTokens = int(cfg.MaxOutputTokens)
		}
		out.Tools = genaiToolsToChat(cfg.Tools)
	}
	return out, nil
}

func (m *chatModel) doRequest(ctx context.Context, body chatRequest) (*http.Response, error) {
	requested := body.MaxOutputTokens
	body.MaxOutputTokens = m.outputBudget(requested)
	// The budget is ours to leave room for the prompt. Halving the window is
	// not enough: on a 16k local window the system prompt plus tool schemas can
	// easily take 6–10k, and a 8k answer would make the very first turn fail
	// with "exceeds the available context size" even though the conversation
	// is empty. A caller-chosen budget is left alone — the tool probe and the
	// truncation re-ask set theirs deliberately.
	if requested == 0 && body.MaxOutputTokens > 0 {
		if window := m.window(); window > 0 {
			// On a small local window the agent instruction plus twenty-nine
			// tool schemas can exceed the whole window before the user has
			// typed anything. Dropping the least useful instruments until
			// there is room for an answer is better than failing the first
			// message; the model only ever sees the tools it is given.
			const minAnswer = 1024
			for len(body.Tools) > 0 && estimateChatRequest(body)+minAnswer > window {
				i := leastUseful(body.Tools)
				body.Tools = append(body.Tools[:i:i], body.Tools[i+1:]...)
			}
			prompt := estimateChatRequest(body)
			if prompt+64 > window {
				msg := fmt.Sprintf("request (%d tokens) exceeds the available context size (%d tokens)", prompt, window)
				base := &providerError{err: errors.New(msg), status: http.StatusBadRequest, reason: failHTTP}
				return nil, &ContextExceededError{providerError: *base, Numbers: []int{prompt, window}}
			}
			room := window - prompt - 256
			if room < 1 {
				room = 1
			}
			if body.MaxOutputTokens > room {
				body.MaxOutputTokens = room
			}
		}
	}
	buf, err := json.Marshal(body)
	if err != nil {
		return nil, fmt.Errorf("dmcode: не удалось собрать тело запроса: %w", err)
	}
	m.lastSize.Store(int64(len(buf)))
	url := m.BaseURL + "/chat/completions"
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(buf))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	// A placeholder is sent even with no key. Pollinations' anonymous endpoint
	// used to ignore the header but reject a request without one, and an endpoint
	// that validates the header should not be handed a request carrying none.
	// The cost is nil: a bearer token is never consulted on the way out, only
	// by the server on the way back.
	if m.APIKey != "" {
		req.Header.Set("Authorization", "Bearer "+m.APIKey)
	} else {
		req.Header.Set("Authorization", "Bearer dmcode")
	}
	return m.client.Do(req)
}

// defaultOutputTokens is the answer budget dmcode asks for when the caller named
// none, which in a normal turn is every turn.
//
// It is not a taste decision. A request with no max_tokens leaves the wall
// entirely to the endpoint, and the endpoints disagree: a hosted provider
// defaults to the model's ceiling, a local server to whatever the GGUF's author
// set, and some gateways to 4096. A model that writes a long calculation or a
// long file then stops mid-sentence, reports finish_reason=length, and the user
// is told nothing — the only number on screen is the context meter, so a cut
// answer reads as a full context.
//
// DMCODE_MAX_OUTPUT overrides it for a model whose ceiling this overshoots.
const defaultOutputTokens = 16384

// outputBudget is the max_tokens that goes on the wire for one request.
//
// Four rules, each answering a case where the obvious version is wrong:
//
//   - A budget the caller chose is left alone. The tool probe asks for 64 on
//     purpose, and the truncation re-ask already computed one.
//   - It is applied here rather than in buildChatRequest because that function's
//     output is what reAskable inspects. Filling the budget in there would make
//     every request look deliberately budgeted and silently disable the re-ask.
//   - A model whose window is known has the budget halved at most, and then
//     works down to what is left after the prompt. Most endpoints count the
//     answer against the same window as the prompt, so a 16k answer on an 8k
//     model is a request that fails before it starts — the fix for a cut answer
//     must not introduce the length error it prevents.
//   - The endpoint's own reported window beats the name table. A local model
//     called "qwen…" may run with -c 8192 while the table guesses 32k; using
//     the guess is how the first prompt ends in "context exceeded".
//   - A model whose window is unknown gets no budget at all, and the endpoint's
//     default stands. Inventing a ceiling for a window we do not know is the
//     same guess compaction is refused for, and here it can fail the very first
//     request; DMCODE_CONTEXT is the escape hatch, since naming the window turns
//     it back on.
func (m *chatModel) outputBudget(requested int) int {
	if requested > 0 {
		return requested
	}
	window := m.window()
	if window <= 0 {
		return 0
	}
	budget := defaultOutputTokens
	if v, err := strconv.Atoi(strings.TrimSpace(os.Getenv("DMCODE_MAX_OUTPUT"))); err == nil && v > 0 {
		budget = v
	}
	if half := window / 2; budget > half {
		budget = half
	}
	if budget < 1 {
		budget = 1
	}
	return budget
}

// window is the context size this model will be judged against: the endpoint's
// own figure when one was reported, the name table otherwise.
func (m *chatModel) window() int {
	if m.contextWindow > 0 {
		return m.contextWindow
	}
	return config.ContextWindow(m.name)
}

// estimateChatRequest approximates the prompt size in tokens before the
// request is sent. It is deliberately conservative (ASCII at three characters
// per token, every non-ASCII rune as a token): JSON schemas tokenise worse than
// prose, and overestimating costs a little generation room while
// underestimating reproduces the first-turn context failure this exists to
// prevent. Images count as a fixed vision cost rather than the megabytes of
// base64 they occupy on the wire.
func estimateChatRequest(body chatRequest) int {
	tokens := 64
	for _, msg := range body.Messages {
		tokens += 8 + estimateText(msg.Text()) + estimateText(msg.ToolCallID) + estimateText(msg.Name)
		for _, tc := range msg.ToolCalls {
			tokens += 8 + estimateText(tc.Function.Name) + estimateText(tc.Function.Arguments)
		}
		if parts, ok := msg.Content.([]chatContentPart); ok {
			for _, p := range parts {
				if p.ImageURL != nil {
					tokens += 1600
				}
			}
		}
	}
	if len(body.Tools) > 0 {
		if raw, err := json.Marshal(body.Tools); err == nil {
			tokens += estimateText(string(raw))
		}
	}
	return tokens
}

func estimateText(s string) int {
	ascii, other := 0, 0
	for _, r := range s {
		if r < 128 {
			ascii++
		} else {
			other++
		}
	}
	return ascii/3 + other
}

// Why a call failed, in the terms the failover layer needs. The rendered
// message alone cannot tell a rate limit from a malformed request, and the two
// demand opposite reactions: the first is worth retrying on another host, the
// second would fail identically everywhere.
const (
	failTransport = "transport" // never reached the server
	failHTTP      = "http"      // the server answered with a non-2xx status
	failStream    = "stream"    // an error frame arrived mid-response
)

// providerError is a failed call to one endpoint, tagged with enough structure
// to tell a transient failure from a request the provider will never accept.
// The message is exactly what the previous plain error produced, so nothing
// user-visible changes; the type only adds what the classifier needs.
type providerError struct {
	err    error
	status int    // HTTP status, 0 when the failure was not a status reply
	reason string // failTransport, failHTTP or failStream
}

func (e *providerError) Error() string { return e.err.Error() }
func (e *providerError) Unwrap() error { return e.err }

// retryable reports whether another endpoint in the pool stands a chance of
// serving the same request.
//
// The conservative default is yes. Anything that is not clearly about the
// request itself — a 429, a 5xx, a 404 for a model this host does not carry, a
// dropped connection — is a property of the endpoint, not of the conversation,
// and the pool exists precisely to route around it.
//
// The exceptions are the statuses that mean the payload itself is wrong: a
// rejected tool schema or an oversized prompt produces them on every host, so
// walking the pool would only multiply the latency of a failure that is already
// decided.
func (e *providerError) retryable() bool {
	if e.reason == failHTTP {
		switch e.status {
		case http.StatusBadRequest, http.StatusRequestEntityTooLarge, http.StatusUnprocessableEntity:
			return false
		}
	}
	return true
}

// transportError reports an endpoint that could not be reached at all.
//
// A dead proxy is separated out of the generic transport error on purpose. Every
// other transport failure is a question about the endpoint, and this one is not:
// the address in the message belongs to a proxy out of the user's own settings,
// and Go buries the word "proxyconnect" in the middle of a wall of syscall
// detail. Left as-is, a turn behind a proxy that stopped running reads as the
// provider being down — and the provider is fine. The message therefore names
// the proxy and the way out, which is the only part of it that can be acted on.
func transportError(BaseURL string, err error) error {
	// A context window refused before the request ever left is a property of
	// the request, not a transport failure: wrapping it as one would ask the
	// failover pool to try the same oversized prompt on the next host.
	var ce *ContextExceededError
	if errors.As(err, &ce) {
		return ce
	}
	if addr, ok := proxyDialFailure(err); ok {
		return &providerError{
			err: fmt.Errorf("dmcode: the proxy %s is not answering (%v) — turn it off with /proxy off, or start it. %s itself may be fine",
				addr, dialCause(err), BaseURL),
			reason: failTransport,
		}
	}
	return &providerError{
		err:    fmt.Errorf("dmcode: %s: %w", BaseURL, err),
		reason: failTransport,
	}
}

// proxyDialFailure recognises the error a dead proxy produces and returns its
// address. Go wraps it as *url.Error → *net.OpError{"proxyconnect", …} →
// *os.SyscallError, and the address lives in the url.Error's URL, not in the
// op: by the time the dial failed the proxy has not yet been asked to connect
// to anything, so there is no request target in the message at all.
//
// The type walk rather than a substring is deliberate. "connection refused" is
// also what a provider on a dead port says, and treating that as a proxy problem
// would point the reader at the wrong line of their own settings.
func proxyDialFailure(err error) (string, bool) {
	var uerr *url.Error
	if !errors.As(err, &uerr) {
		return "", false
	}
	var opErr *net.OpError
	if !errors.As(err, &opErr) || opErr.Op != "proxyconnect" {
		return "", false
	}
	if uerr.URL == "" {
		return "", false
	}
	if u, perr := url.Parse(uerr.URL); perr == nil && u.Host != "" {
		return u.Host, true
	}
	return uerr.URL, true
}

// dialCause is the reason without the proxy connect wrapper, so the message
// carries "connection refused" rather than "proxyconnect tcp: dial tcp".
func dialCause(err error) error {
	var opErr *net.OpError
	if errors.As(err, &opErr) {
		return opErr.Err
	}
	return err
}

// httpError renders a non-2xx reply, including the server's own JSON message,
// because the bare status ("500 Internal Server Error") rarely says anything
// actionable.
func httpError(op string, resp *http.Response) error {
	snippet, _ := io.ReadAll(io.LimitReader(resp.Body, 400))
	msg := strings.TrimSpace(string(snippet))
	if msg != "" {
		var e chatResponse
		if json.Unmarshal(snippet, &e) == nil && e.Error != nil && e.Error.Message != "" {
			msg = e.Error.Message
		}
		base := &providerError{
			err:    fmt.Errorf("%s: %s: %s", op, resp.Status, truncate(msg, 200)),
			status: resp.StatusCode,
			reason: failHTTP,
		}
		// A 413 that names a character cap is a property of this host, not of
		// the model: the same conversation may fit another endpoint, and the
		// request can be shrunk to fit this one. Typed apart here, while the
		// body is in hand, so the retry below has a number to fit against.
		if resp.StatusCode == http.StatusRequestEntityTooLarge {
			if cap := payloadCap(msg); cap > 0 {
				return &PayloadTooLargeError{providerError: *base, Cap: cap}
			}
		}
		// A body that says the request outgrew the context window is typed
		// apart here, while the body is in hand: the diagnosis is in what the
		// server said, not in the status, and the restart a local model can
		// offer is only reachable through the type.
		return describeAsContextExceeded(base, msg)
	}
	return &providerError{
		err:    fmt.Errorf("%s: %s", op, resp.Status),
		status: resp.StatusCode,
		reason: failHTTP,
	}
}

// rejectsStreamOptions reports whether this response is a server refusing the
// body rather than failing to answer it.
//
// A 4xx is that refusal by definition. A 5xx is not — but a gateway that
// validates the payload itself and reports its own rejection through a
// different code is still describing the same thing, and Pollinations'
// text endpoint did exactly this: HTTP 500 with `{"error":"400 Bad Request"}`
// inside. Matching the status alone therefore breaks that provider outright,
// which is worse than never sending the field at all.
//
// The payload is read and put back, because the caller still has to report the
// error this describes; consuming it here would turn a readable diagnosis into
// a bare status line.
func rejectsStreamOptions(resp *http.Response) bool {
	switch {
	case resp.StatusCode == http.StatusBadRequest,
		resp.StatusCode == http.StatusUnprocessableEntity,
		resp.StatusCode == http.StatusNotImplemented:
		return true
	case resp.StatusCode < 500:
		return false
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, 1024))
	if err != nil {
		return false
	}
	resp.Body = io.NopCloser(bytes.NewReader(body))
	// Matched against a lowercase copy of a fixed handful of phrases, because
	// "bad request" is the portable one: a gateway that wrapped its own
	// validation complaint used that word in every case seen, while the
	// alternatives (a field-name list, an "unknown field") come in shapes
	// worth enumerating.
	msg := strings.ToLower(string(body))
	for _, phrase := range []string{"bad request", "unknown field", "unrecognized", "unsupported"} {
		if strings.Contains(msg, phrase) {
			return true
		}
	}
	return false
}

// toolCallBuffer accumulates streamed tool calls. The chat API splits one call
// across chunks: the first carries the id and name, later ones carry only
// argument fragments keyed by the call's `index`.
type toolCallBuffer struct {
	order []int
	calls map[int]*chatToolCall
	args  map[int]*strings.Builder
}

func newToolCallBuffer() *toolCallBuffer {
	return &toolCallBuffer{calls: map[int]*chatToolCall{}, args: map[int]*strings.Builder{}}
}

func (b *toolCallBuffer) add(idx int, tc chatToolCall) {
	cur, ok := b.calls[idx]
	if !ok {
		cur = &chatToolCall{Type: "function"}
		if tc.ID != "" {
			cur.ID = tc.ID
		}
		if tc.Function.Name != "" {
			cur.Function.Name = tc.Function.Name
		}
		b.calls[idx] = cur
		b.order = append(b.order, idx)
	} else {
		if tc.ID != "" && cur.ID == "" {
			cur.ID = tc.ID
		}
		if tc.Function.Name != "" && cur.Function.Name == "" {
			cur.Function.Name = tc.Function.Name
		}
	}
	if tc.Function.Arguments != "" {
		buf, ok := b.args[idx]
		if !ok {
			buf = &strings.Builder{}
			b.args[idx] = buf
		}
		buf.WriteString(tc.Function.Arguments)
	}
}

// snapshot returns the accumulated calls in the order they first appeared.
func (b *toolCallBuffer) snapshot() []chatToolCall {
	out := make([]chatToolCall, 0, len(b.order))
	for _, idx := range b.order {
		cur := b.calls[idx]
		tc := *cur
		if buf, ok := b.args[idx]; ok {
			tc.Function.Arguments = buf.String()
		}
		out = append(out, tc)
	}
	return out
}

func (m *chatModel) generateStream(ctx context.Context, body chatRequest) iter.Seq2[*model.LLMResponse, error] {
	return func(yield func(*model.LLMResponse, error) bool) {
		resp, err := m.doRequest(ctx, body)
		if err != nil {
			yield(nil, transportError(m.BaseURL, err))
			return
		}
		// Some OpenAI-compatible servers reject the whole request the moment
		// they meet a field they do not know, and stream_options is recent
		// enough that some do. Retried once without it: the turn then costs its
		// token counters, which is a far smaller loss than a provider that
		// refuses to answer at all.
		//
		// The status alone does not identify this failure, and getting that
		// wrong is worse than not trying: Pollinations' text endpoint answered a
		// rejected body with a 500 whose payload read "400 Bad Request", so a
		// retry keyed on 400 alone never fired and every turn against it failed
		// outright. rejectsStreamOptions therefore also reads the payload, and
		// restores the body so the caller can still report the error it describes.
		if body.StreamOptions != nil && rejectsStreamOptions(resp) {
			resp.Body.Close()
			body.StreamOptions = nil
			resp, err = m.doRequest(ctx, body)
			if err != nil {
				yield(nil, transportError(m.BaseURL, err))
				return
			}
		}
		defer resp.Body.Close()
		if resp.StatusCode < 200 || resp.StatusCode >= 300 {
			yield(nil, m.annotate(httpError(m.BaseURL, resp)))
			return
		}

		calls := newToolCallBuffer()
		var text strings.Builder
		var usage *chatUsage
		var modelVer, finish string
		// stopped records that the consumer walked away from the stream. A
		// yield that returns false means "no more", and yielding into it again
		// is not a no-op: a range-over-func panics when the body returns false
		// and the iterator keeps going. The deferred close below is exactly such
		// a later yield, so it has to know the stream was already abandoned.
		stopped := false

		// The turn is closed with one aggregated non-partial event, which is
		// what the ADK runner requires to persist the turn and dispatch tools.
		defer func() {
			if stopped {
				return
			}
			parts, err := toolCallsToParts(calls.snapshot(), finish, completionTokens(usage))
			if err != nil {
				yield(nil, err)
				return
			}
			if text.Len() > 0 {
				parts = append([]*genai.Part{{Text: text.String()}}, parts...)
			}
			yield(&model.LLMResponse{
				Content:       &genai.Content{Role: genai.RoleModel, Parts: parts},
				FinishReason:  chatFinishReason(finish),
				UsageMetadata: usageToGenai(usage),
				ModelVersion:  modelVer,
				TurnComplete:  true,
			}, nil)
		}()

		scanner := bufio.NewScanner(resp.Body)
		scanner.Buffer(make([]byte, 0, 64*1024), 4*1024*1024)
		for scanner.Scan() {
			line := strings.TrimSpace(scanner.Text())
			if line == "" || !strings.HasPrefix(line, "data:") {
				continue
			}
			payload := strings.TrimSpace(strings.TrimPrefix(line, "data:"))
			if payload == "[DONE]" {
				return
			}
			var chunk chatResponse
			if err := json.Unmarshal([]byte(payload), &chunk); err != nil {
				// A malformed frame is skipped rather than failing the turn:
				// some gateways interleave keep-alive or non-JSON comments.
				continue
			}
			if chunk.Error != nil && chunk.Error.Message != "" {
				stopped = !yield(nil, &providerError{
					err:    fmt.Errorf("%s: %s", m.BaseURL, chunk.Error.Message),
					reason: failStream,
				})
				return
			}
			if chunk.Model != "" {
				modelVer = chunk.Model
			}
			if chunk.Usage != nil {
				usage = chunk.Usage
			}
			if len(chunk.Choices) == 0 {
				continue
			}
			ch := chunk.Choices[0]
			if ch.FinishReason != "" {
				finish = ch.FinishReason
			}
			// Reasoning traces are not surfaced: the TUI has no place for
			// them and they would drown the actual answer.
			for i, tc := range ch.Delta.ToolCalls {
				idx := i
				if tc.Index != nil {
					idx = *tc.Index
				}
				calls.add(idx, tc)
			}
			if ch.Delta.Content != "" {
				text.WriteString(ch.Delta.Content)
				if !yield(&model.LLMResponse{
					Content: &genai.Content{
						Role:  genai.RoleModel,
						Parts: []*genai.Part{{Text: ch.Delta.Content}},
					},
					Partial: true,
				}, nil) {
					stopped = true
					return
				}
			}
		}
		if err := scanner.Err(); err != nil {
			if ctx.Err() != nil {
				return
			}
			yield(nil, transportError(m.BaseURL, fmt.Errorf("обрыв потока: %w", err)))
		}
	}
}

func (m *chatModel) GenerateContent(ctx context.Context, req *model.LLMRequest, stream bool) iter.Seq2[*model.LLMResponse, error] {
	if req == nil {
		return singleErrorSequence(fmt.Errorf("dmcode: пустой запрос к модели"))
	}
	body, err := m.buildChatRequest(req, stream)
	if err != nil {
		return singleErrorSequence(err)
	}
	var call chatCall = m.generate
	if stream {
		call = m.generateStream
	}
	// withPayloadFit sits inside withReAsk so the truncation re-ask is fitted
	// too: a second attempt at the full tool set would hit the same cap, and
	// the cap is known by then.
	return withReAsk(ctx, body, m.withPayloadFit(call))
}

// annotate fills the size into a 413 that was typed while the body was still in
// hand in httpError, which does not see the marshalled request.
func (m *chatModel) annotate(err error) error {
	var tooBig *PayloadTooLargeError
	if errors.As(err, &tooBig) && tooBig.Size == 0 {
		tooBig.Size = int(m.lastSize.Load())
	}
	return err
}

// withPayloadFit resends a request that a host rejected with a character cap,
// once, with the request shrunk to fit it.
//
// The cap is remembered on the model, so every later turn is fitted before the
// first attempt and pays no second round trip. The announcement is made once:
// a turn that quietly lost twenty-two tools and one that says so are different
// products, but repeating it on every request would be noise.
//
// Only one retry is made. If the smallest request dmcode can build still does
// not fit — a single tool result can be larger than the whole cap — the typed
// 413 is reported with the figure in it, because that is the part the user can
// act on.
func (m *chatModel) withPayloadFit(call chatCall) chatCall {
	return func(ctx context.Context, body chatRequest) iter.Seq2[*model.LLMResponse, error] {
		return func(yield func(*model.LLMResponse, error) bool) {
			if cap := m.cap.Load(); cap > 0 {
				body = fitPayload(body, int(cap)).body
			}
			for resp, err := range call(ctx, body) {
				if err != nil {
					var tooBig *PayloadTooLargeError
					if errors.As(err, &tooBig) && tooBig.Cap > 0 && ctx.Err() == nil {
						fit := fitPayload(body, tooBig.Cap)
						if fit.ok && (len(fit.dropped) > 0 || fit.trimmed > 0) {
							m.cap.Store(int64(tooBig.Cap))
							if !m.told.Swap(true) && m.onRetry != nil {
								m.onRetry(RetryEvent{
									Shrink: &Shrink{
										Cap:     tooBig.Cap,
										Kept:    fit.kept,
										Total:   fit.total,
										Dropped: fit.dropped,
										Trimmed: fit.trimmed,
									},
									Provider: config.Provider{BaseURL: m.BaseURL, Model: m.name},
								})
							}
							for r2, e2 := range call(ctx, fit.body) {
								if !yield(r2, e2) {
									return
								}
							}
							return
						}
					}
				}
				if !yield(resp, err) {
					return
				}
				if err != nil {
					return
				}
			}
		}
	}
}

// setRetryNotifier lets the failover pool route a shrink through the same note
// a retry uses. A bare chat model (no pool) keeps it nil and shrinks silently.
func (m *chatModel) setRetryNotifier(fn func(RetryEvent)) { m.onRetry = fn }

func (m *chatModel) generate(ctx context.Context, body chatRequest) iter.Seq2[*model.LLMResponse, error] {
	return func(yield func(*model.LLMResponse, error) bool) {
		resp, err := m.doRequest(ctx, body)
		if err != nil {
			yield(nil, transportError(m.BaseURL, err))
			return
		}
		defer resp.Body.Close()
		if resp.StatusCode < 200 || resp.StatusCode >= 300 {
			yield(nil, m.annotate(httpError(m.BaseURL, resp)))
			return
		}
		var parsed chatResponse
		if err := json.NewDecoder(resp.Body).Decode(&parsed); err != nil {
			yield(nil, fmt.Errorf("dmcode: не удалось разобрать ответ %s: %w", m.BaseURL, err))
			return
		}
		if parsed.Error != nil && parsed.Error.Message != "" {
			yield(nil, fmt.Errorf("%s: %s", m.BaseURL, parsed.Error.Message))
			return
		}
		if len(parsed.Choices) == 0 {
			yield(nil, fmt.Errorf("%s: провайдер вернул пустой ответ", m.BaseURL))
			return
		}
		ch := parsed.Choices[0]
		chunks, err := toolCallsToParts(ch.Message.ToolCalls, ch.FinishReason, completionTokens(parsed.Usage))
		if err != nil {
			yield(nil, err)
			return
		}
		if ch.Message.Content != "" {
			chunks = append([]*genai.Part{{Text: ch.Message.Content}}, chunks...)
		}
		if len(chunks) == 0 {
			// A model that answered only with reasoning still completed a turn.
			yield(&model.LLMResponse{
				Content:      &genai.Content{Role: genai.RoleModel, Parts: []*genai.Part{}},
				FinishReason: genai.FinishReasonStop,
				ModelVersion: parsed.Model,
			}, nil)
			return
		}
		yield(&model.LLMResponse{
			Content:       &genai.Content{Role: genai.RoleModel, Parts: chunks},
			FinishReason:  chatFinishReason(ch.FinishReason),
			UsageMetadata: usageToGenai(parsed.Usage),
			ModelVersion:  parsed.Model,
		}, nil)
	}
}

// chatMessage is one message on the wire.
//
// Content is `any` rather than a string because the chat API has two shapes for
// it: a bare string when a turn is text, and an array of parts when it carries a
// picture. The union is what every OpenAI-compatible endpoint accepts, and it is
// why the field cannot stay typed — a string here would either drop the image or
// smuggle it in as text.
//
// A turn with no parts still sends a string rather than an empty array, so the
// overwhelmingly common request is byte-identical to what it was before images
// existed.
type chatMessage struct {
	Role       string         `json:"role"`
	Content    any            `json:"content,omitempty"`
	ToolCalls  []chatToolCall `json:"tool_calls,omitempty"`
	ToolCallID string         `json:"tool_call_id,omitempty"`
	Name       string         `json:"name,omitempty"`
}

// Text is the message's text, whatever shape Content took.
//
// It exists because Content is a union and every reader wants the prose: the
// truncation re-ask appends to a message, the tests assert on what a turn said,
// and each of them would otherwise have to type-assert. A part array with no text
// element is not an error here — a picture-only turn is a real turn.
func (m chatMessage) Text() string {
	switch c := m.Content.(type) {
	case string:
		return c
	case []chatContentPart:
		var b strings.Builder
		for _, p := range c {
			if p.Type == "text" {
				b.WriteString(p.Text)
			}
		}
		return b.String()
	case nil:
		return ""
	}
	return fmt.Sprint(m.Content)
}

// chatContentPart is one element of a multi-part message. Only the two types the
// chat API defines for this position are modelled; audio and file parts are not
// something dmcode produces, and a struct that cannot express them is better
// than one that can.
type chatContentPart struct {
	Type     string        `json:"type"`
	Text     string        `json:"text,omitempty"`
	ImageURL *chatImageURL `json:"image_url,omitempty"`
}

type chatImageURL struct {
	URL    string `json:"url"`
	Detail string `json:"detail,omitempty"`
}

type chatToolCall struct {
	ID       string `json:"id,omitempty"`
	Type     string `json:"type"`
	Index    *int   `json:"index,omitempty"`
	Function struct {
		Name      string `json:"name"`
		Arguments string `json:"arguments"`
	} `json:"function"`
}

type chatTool struct {
	Type     string `json:"type"`
	Function struct {
		Name        string `json:"name"`
		Description string `json:"description,omitempty"`
		Parameters  any    `json:"parameters,omitempty"`
	} `json:"function"`
}

type chatRequest struct {
	Model           string        `json:"model"`
	Messages        []chatMessage `json:"messages"`
	Tools           []chatTool    `json:"tools,omitempty"`
	Stream          bool          `json:"stream,omitempty"`
	ReasoningEffort string        `json:"reasoning_effort,omitempty"`
	Temperature     *float32      `json:"temperature,omitempty"`
	MaxOutputTokens int           `json:"max_tokens,omitempty"`
	// StreamOptions asks for the usage block to arrive with the stream. Without
	// it an OpenAI-compatible server sends usage only on a non-streaming
	// request, so a streamed turn reports nothing and every token counter in
	// the UI stays at zero — the meter is not broken, it is never told.
	StreamOptions *chatStreamOptions `json:"stream_options,omitempty"`
}

type chatStreamOptions struct {
	IncludeUsage bool `json:"include_usage"`
}

type chatUsage struct {
	PromptTokens     int `json:"prompt_tokens"`
	CompletionTokens int `json:"completion_tokens"`
	TotalTokens      int `json:"total_tokens"`
}

type chatResponse struct {
	Model   string `json:"model"`
	Choices []struct {
		Index   int `json:"index"`
		Message struct {
			Role      string         `json:"role"`
			Content   string         `json:"content"`
			Reasoning string         `json:"reasoning"`
			ToolCalls []chatToolCall `json:"tool_calls"`
		} `json:"message"`
		Delta struct {
			Content   string         `json:"content"`
			Reasoning string         `json:"reasoning"`
			ToolCalls []chatToolCall `json:"tool_calls"`
		} `json:"delta"`
		FinishReason string `json:"finish_reason"`
	} `json:"choices"`
	Usage *chatUsage `json:"usage"`
	Error *struct {
		Message string `json:"message"`
		Type    string `json:"type"`
	} `json:"error"`
}

// truncate shortens s to at most n runes, marking the cut with an ellipsis.
func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n-1] + "…"
}
