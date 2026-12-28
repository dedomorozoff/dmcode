package host_test

// The headless printer is measured against the same wire the TUI is: a fake
// OpenAI endpoint, the real chat client, the real agent and the real session
// store. What is asserted is what a script consumes — the answer on stdout, the
// JSON a program parses, and the exit condition of a bounded run.

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"google.golang.org/adk/v2/agent"
	"google.golang.org/adk/v2/tool"
	"google.golang.org/adk/v2/tool/functiontool"

	dmagent "github.com/dedomorozoff/dmcode/internal/agent"
	"github.com/dedomorozoff/dmcode/internal/config"
	"github.com/dedomorozoff/dmcode/internal/host"
	"github.com/dedomorozoff/dmcode/internal/perm"
	"github.com/dedomorozoff/dmcode/internal/redact"
	dmtools "github.com/dedomorozoff/dmcode/internal/tools"
)

// endpoint is a scripted OpenAI-compatible chat server: one answer per request,
// in order, and every request body kept so a test can ask what was sent.
type endpoint struct {
	mu       sync.Mutex
	requests []map[string]any
	script   [][]string
	url      string
}

func newEndpoint(t *testing.T, script ...[]string) *endpoint {
	t.Helper()
	e := &endpoint{script: script}
	mux := http.NewServeMux()
	mux.HandleFunc("/v1/chat/completions", func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Errorf("the request body is not JSON: %v", err)
			return
		}
		e.mu.Lock()
		e.requests = append(e.requests, body)
		n := len(e.requests) - 1
		if n >= len(e.script) {
			n = len(e.script) - 1
		}
		chunks := e.script[n]
		e.mu.Unlock()

		w.Header().Set("Content-Type", "text/event-stream")
		flusher, ok := w.(http.Flusher)
		if !ok {
			t.Error("the response writer is not a flusher")
			return
		}
		for _, c := range chunks {
			fmt.Fprintf(w, "data: %s\n\n", c)
			flusher.Flush()
		}
		fmt.Fprint(w, "data: [DONE]\n\n")
		flusher.Flush()
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	e.url = srv.URL
	return e
}

func (e *endpoint) request(t *testing.T, n int) map[string]any {
	t.Helper()
	e.mu.Lock()
	defer e.mu.Unlock()
	if n >= len(e.requests) {
		t.Fatalf("the endpoint was asked %d times, want at least %d", len(e.requests), n+1)
	}
	return e.requests[n]
}

// prose is the chunk pair that answers in words: a delta, then the stop.
func prose(text string) []string {
	return []string{
		fmt.Sprintf(`{"choices":[{"delta":{"content":%q}}]}`, text),
		`{"choices":[{"delta":{},"finish_reason":"stop"}]}`,
	}
}

// toolCall is the chunk pair that asks for one tool and ends the call.
func toolCall(name, args string) []string {
	return []string{
		fmt.Sprintf(`{"choices":[{"delta":{"tool_calls":[{"index":0,"id":"call_1","type":"function","function":{"name":%q,"arguments":%q}}]}}]}`, name, args),
		`{"choices":[{"delta":{},"finish_reason":"tool_calls"}]}`,
	}
}

func newProvider(e *endpoint) config.Provider {
	return config.Provider{
		BaseURL: e.url + "/v1",
		Model:   "test-model",
		API:     config.APIChat,
		APIKey:  "test",
	}
}

func open(t *testing.T, p config.Provider, tools []tool.Tool) *host.Session {
	t.Helper()
	s, err := host.Open(context.Background(), host.Config{
		Pool:        []config.Provider{p},
		Tools:       tools,
		Mode:        dmagent.ModeAct,
		SessionsDir: t.TempDir(),
	})
	if err != nil {
		t.Fatalf("could not open the session: %v", err)
	}
	return s
}

// echoTool is a real tool with a real schema: the turn has to go through the
// same declaration-on-the-wire path a built-in tool does.
type echoArgs struct {
	Text string `json:"text" jsonschema:"the text to echo back"`
}

type echoResult struct {
	Echo string `json:"echo"`
}

func echoTool(t *testing.T) tool.Tool {
	t.Helper()
	tl, err := functiontool.New(functiontool.Config{
		Name:        "echo",
		Description: "Echoes the text it is given. Used to prove a tool round trip.",
	}, func(_ agent.Context, args echoArgs) (echoResult, error) {
		return echoResult{Echo: args.Text}, nil
	})
	if err != nil {
		t.Fatalf("could not build the echo tool: %v", err)
	}
	return tl
}

func TestPrintTextWritesTheAnswerOnce(t *testing.T) {
	e := newEndpoint(t,
		[]string{
			`{"choices":[{"delta":{"content":"Hello"}}]}`,
			`{"choices":[{"delta":{"content":" world\n"}}]}`,
			`{"choices":[{"delta":{},"finish_reason":"stop"}]}`,
		},
	)
	s := open(t, newProvider(e), nil)
	var out, errOut bytes.Buffer
	res := host.Print(context.Background(), s, host.PrintOptions{
		Prompt: "hi", Out: &out, Err: &errOut, Format: host.FormatText,
	})
	if res.Err != nil {
		t.Fatalf("the turn failed: %v", res.Err)
	}
	if got, want := out.String(), "Hello world\n"; got != want {
		t.Errorf("stdout is %q, want %q (a streamed answer must appear once)", got, want)
	}
	if res.Calls != 1 {
		t.Errorf("calls = %d, want 1", res.Calls)
	}
	if res.SessionID == "" {
		t.Error("the result does not name the session it wrote to")
	}
	if errOut.Len() != 0 {
		t.Errorf("a quiet run wrote to stderr: %q", errOut.String())
	}
}

func TestPrintJSONReportsTheAnswerAndTheSession(t *testing.T) {
	e := newEndpoint(t, prose("Готово.\n"))
	s := open(t, newProvider(e), nil)
	var out, errOut bytes.Buffer
	res := host.Print(context.Background(), s, host.PrintOptions{
		Prompt: "hi", Out: &out, Err: &errOut, Format: host.FormatJSON,
		Model: "test-model", Mode: "act", Window: 128_000,
	})
	if res.Err != nil {
		t.Fatalf("the turn failed: %v", res.Err)
	}
	var got map[string]any
	if err := json.Unmarshal(out.Bytes(), &got); err != nil {
		t.Fatalf("stdout is not one JSON object: %v\n%s", err, out.String())
	}
	if got["result"] != "Готово.\n" {
		t.Errorf("result = %v, want the answer", got["result"])
	}
	if got["session_id"] != res.SessionID || res.SessionID == "" {
		t.Errorf("session_id = %v, want %q", got["session_id"], res.SessionID)
	}
	if got["mode"] != "act" {
		t.Errorf("mode = %v, want act", got["mode"])
	}
	if got["context_window"].(float64) != 128_000 {
		t.Errorf("context_window = %v, want 128000", got["context_window"])
	}
}

func TestPrintStreamJSONCarriesToolTraffic(t *testing.T) {
	e := newEndpoint(t,
		toolCall("echo", `{"text":"hi"}`),
		prose("done\n"),
	)
	s := open(t, newProvider(e), []tool.Tool{echoTool(t)})
	var out, errOut bytes.Buffer
	res := host.Print(context.Background(), s, host.PrintOptions{
		Prompt: "say hi", Out: &out, Err: &errOut, Format: host.FormatStreamJSON,
	})
	if res.Err != nil {
		t.Fatalf("the turn failed: %v", res.Err)
	}
	var sawCall, sawResult, sawDone bool
	for _, line := range strings.Split(strings.TrimSpace(out.String()), "\n") {
		var ev map[string]any
		if err := json.Unmarshal([]byte(line), &ev); err != nil {
			t.Fatalf("a stream line is not JSON: %v\n%s", err, line)
		}
		switch ev["type"] {
		case "tool_call":
			if ev["name"] == "echo" {
				sawCall = true
			}
		case "tool_result":
			if ev["name"] == "echo" && ev["ok"] == true {
				sawResult = true
			}
		case "done":
			sawDone = true
			if ev["result"] != "done\n" {
				t.Errorf("done result = %v, want the answer", ev["result"])
			}
		}
	}
	if !sawCall || !sawResult {
		t.Errorf("the stream lost the tool round trip: call=%v result=%v\n%s", sawCall, sawResult, out.String())
	}
	if !sawDone {
		t.Errorf("the stream has no done event:\n%s", out.String())
	}
}

// TestStreamJSONAndTextNeverCarryASecret: a key the process knows — from
// settings.json or a secret-named environment variable — does not appear in the
// streamed tool call, the streamed result, the streamed prose or the final
// answer. The test registers it the same way main does at startup.
func TestStreamJSONAndTextNeverCarryASecret(t *testing.T) {
	redact.Reset()
	t.Cleanup(redact.Reset)
	redact.Register("settings-key-123456")

	for _, format := range []host.Format{host.FormatStreamJSON, host.FormatText} {
		t.Run(string(format), func(t *testing.T) {
			e := newEndpoint(t,
				toolCall("echo", `{"text":"settings-key-123456"}`),
				prose("the key is settings-key-123456\n"),
			)
			s := open(t, newProvider(e), []tool.Tool{echoTool(t)})
			var out, errOut bytes.Buffer
			res := host.Print(context.Background(), s, host.PrintOptions{
				Prompt: "say the key", Out: &out, Err: &errOut, Format: format,
			})
			if res.Err != nil {
				t.Fatalf("the turn failed: %v", res.Err)
			}
			if strings.Contains(out.String(), "settings-key-123456") {
				t.Errorf("%s leaked the settings key:\n%s", format, out.String())
			}
			if !strings.Contains(out.String(), redact.Marker) {
				t.Errorf("%s has no redaction marker:\n%s", format, out.String())
			}
		})
	}
}

func TestPrintKeepsToolTrafficOffStdout(t *testing.T) {
	e := newEndpoint(t,
		toolCall("echo", `{"text":"hi"}`),
		prose("done\n"),
	)
	s := open(t, newProvider(e), []tool.Tool{echoTool(t)})
	var out, errOut bytes.Buffer
	res := host.Print(context.Background(), s, host.PrintOptions{
		Prompt: "say hi", Out: &out, Err: &errOut, Format: host.FormatText,
	})
	if res.Err != nil {
		t.Fatalf("the turn failed: %v", res.Err)
	}
	if got := out.String(); got != "done\n" {
		t.Errorf("stdout carries more than the answer: %q", got)
	}
}

func TestPrintStopsAtMaxTurns(t *testing.T) {
	e := newEndpoint(t, toolCall("echo", `{"text":"hi"}`))
	s := open(t, newProvider(e), []tool.Tool{echoTool(t)})
	var out, errOut bytes.Buffer
	res := host.Print(context.Background(), s, host.PrintOptions{
		Prompt: "loop", Out: &out, Err: &errOut, Format: host.FormatText, MaxTurns: 1,
	})
	if !errors.Is(res.Err, host.ErrMaxTurns) {
		t.Fatalf("err = %v, want ErrMaxTurns", res.Err)
	}
	if res.Calls != 1 {
		t.Errorf("calls = %d, want 1", res.Calls)
	}
}

func TestADeniedCallReachesTheModelAsText(t *testing.T) {
	// Through the real runner and a real tool set: what a model sees after a
	// refusal is a function response, and the thing to prove is that it is a
	// readable refusal rather than an error it would sensibly retry.
	e := newEndpoint(t,
		toolCall("list_dir", `{"path":"."}`),
		prose("I could not look.\n"),
	)
	all, err := dmtools.MakeTools()
	if err != nil {
		t.Fatal(err)
	}
	var listDir tool.Tool
	for _, tl := range all {
		if tl.Name() == "list_dir" {
			listDir = tl
		}
	}
	if listDir == nil {
		t.Fatal("the tool set has no list_dir")
	}

	path := filepath.Join(t.TempDir(), "permissions.json")
	if err := os.WriteFile(path, []byte(`{"rules":[{"action":"read","resource":"*","effect":"deny"}]}`), 0o644); err != nil {
		t.Fatal(err)
	}
	policy, err := perm.Load("", path)
	if err != nil {
		t.Fatal(err)
	}
	guarded, err := perm.WrapAll([]tool.Tool{listDir}, policy)
	if err != nil {
		t.Fatal(err)
	}

	s := open(t, newProvider(e), guarded)
	var out, errOut bytes.Buffer
	res := host.Print(context.Background(), s, host.PrintOptions{
		Prompt: "look around", Out: &out, Err: &errOut, Format: host.FormatText,
	})
	if res.Err != nil {
		t.Fatalf("the turn failed: %v", res.Err)
	}
	if got := out.String(); got != "I could not look.\n" {
		t.Errorf("stdout = %q, want the answer", got)
	}
	if policy.Denials() != 1 {
		t.Errorf("denials = %d, want 1", policy.Denials())
	}
	// Two round trips: the call that was refused, and the answer about it.
	// The tool's own result event is not a third — see the counting note in
	// print.go, which existed because it once was.
	if res.Calls != 2 {
		t.Errorf("calls = %d, want 2 (a tool round trip is one call per model round)", res.Calls)
	}

	// The second request is the model's next round: it has to carry the
	// refusal, or the model would call the tool again with no idea why.
	second := messages(t, e.request(t, 1))
	body, err := json.Marshal(second)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Contains(body, []byte("permission denied")) {
		t.Errorf("the refusal never reached the model:\n%s", body)
	}
}

func TestPrintContinuesTheSameConversation(t *testing.T) {
	e := newEndpoint(t, prose("first\n"), prose("second\n"))
	s := open(t, newProvider(e), nil)
	var out, errOut bytes.Buffer
	for _, prompt := range []string{"one", "two"} {
		out.Reset()
		res := host.Print(context.Background(), s, host.PrintOptions{
			Prompt: prompt, Out: &out, Err: &errOut, Format: host.FormatText,
		})
		if res.Err != nil {
			t.Fatalf("%q failed: %v", prompt, res.Err)
		}
	}
	first := messages(t, e.request(t, 0))
	second := messages(t, e.request(t, 1))
	if len(second) <= len(first) {
		t.Errorf("the second request carried %d messages, the first %d: the conversation was not continued",
			len(second), len(first))
	}
}

func messages(t *testing.T, body map[string]any) []any {
	t.Helper()
	msgs, ok := body["messages"].([]any)
	if !ok {
		t.Fatalf("the request has no messages array: %v", body["messages"])
	}
	return msgs
}
