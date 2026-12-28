package llm

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"google.golang.org/adk/v2/model"
	"google.golang.org/genai"
)

func TestPayloadCapIsReadFromTheBody(t *testing.T) {
	for _, tc := range []struct {
		body string
		want int
	}{
		{"Prompt too long for the free Classic API: 16,000 characters max (about 4,000 tokens), counting messages and tools.", 16000},
		{"maximum of 8000 characters", 8000},
		{"this endpoint allows 12,500 chars maximum", 12500},
		{"Request Entity Too Large", 0},
		{"maximum context length is 8192 tokens", 0},
	} {
		if got := payloadCap(tc.body); got != tc.want {
			t.Errorf("payloadCap(%q) = %d, want %d", tc.body, got, tc.want)
		}
	}
}

// chatBody builds a request whose tools are named after the real ones and whose
// size a test can steer with descLen.
func chatBody(tools []string, descLen int) chatRequest {
	body := chatRequest{
		Model:    "openai-fast",
		Messages: []chatMessage{{Role: "user", Content: "hi"}},
	}
	for _, name := range tools {
		var ct chatTool
		ct.Type = "function"
		ct.Function.Name = name
		ct.Function.Description = strings.Repeat("d", descLen)
		body.Tools = append(body.Tools, ct)
	}
	return body
}

// TestFitPayloadDropsTheLeastUsefulToolFirst: the invariant is a rank, not a
// count. Every kept tool must be at least as useful as every dropped one, so a
// change to the sizes can change how many survive without changing what the
// choice means.
func TestFitPayloadDropsTheLeastUsefulToolFirst(t *testing.T) {
	body := chatBody(payloadPriority, 400)
	fit := fitPayload(body, 12000)
	if !fit.ok {
		t.Fatalf("fit reported failure for a request it shrank: kept %d", fit.kept)
	}
	if len(fit.dropped) == 0 {
		t.Fatal("nothing was dropped, so the test never exercised the choice")
	}
	worstKept := -1
	for _, tool := range fit.body.Tools {
		if r := toolPriority(tool.Function.Name); r > worstKept {
			worstKept = r
		}
	}
	for _, name := range fit.dropped {
		if r := toolPriority(name); r < worstKept {
			t.Errorf("%s (rank %d) was dropped while a rank-%d tool was kept", name, r, worstKept)
		}
	}
	if fit.kept+len(fit.dropped) != fit.total {
		t.Errorf("kept %d + dropped %d != total %d", fit.kept, len(fit.dropped), fit.total)
	}
	if got := marshalLen(fit.body); got > 12000-payloadMargin {
		t.Errorf("the fitted body is %d characters, over the %d limit", got, 12000-payloadMargin)
	}
}

// TestFitPayloadKeepsTheCodingCore: when the choice is between a shell and a
// directory listing, the shell is what a coding turn needs.
func TestFitPayloadKeepsTheCodingCore(t *testing.T) {
	body := chatBody([]string{"read_file", "write_file", "edit_file", "grep", "glob", "run_command"}, 400)
	// Small enough for five of the six, not all six.
	fit := fitPayload(body, 3000)
	kept := map[string]bool{}
	for _, tool := range fit.body.Tools {
		kept[tool.Function.Name] = true
	}
	if !kept["read_file"] || !kept["write_file"] || !kept["edit_file"] {
		t.Fatalf("the core was lost: %v", kept)
	}
	if !kept["run_command"] {
		t.Errorf("run_command was dropped while %v were kept", kept)
	}
	if kept["glob"] {
		t.Errorf("glob was kept ahead of run_command: %v", kept)
	}
}

// TestFitPayloadKeepsTheShellInAFiveToolRequest is the Pollinations free-tier
// case: only five declarations fit, and a turn that can edit but cannot run the
// tests loops instead of finishing. The shell must survive before the optional
// directory readers do.
func TestFitPayloadKeepsTheShellInAFiveToolRequest(t *testing.T) {
	names := []string{"read_file", "write_file", "edit_file", "list_dir", "grep", "glob", "run_command"}
	body := chatBody(names, 400)
	// The same cap and declaration size as TestFitPayloadKeepsTheCodingCore:
	// five of these fit, which is what the Pollinations baseline carried.
	fit := fitPayload(body, 3000)
	if !fit.ok {
		t.Fatalf("fit failed: kept %d of %d", fit.kept, fit.total)
	}
	if fit.kept != 5 {
		t.Fatalf("fit kept %d tools, want the five-tool case", fit.kept)
	}
	kept := map[string]bool{}
	for _, tool := range fit.body.Tools {
		kept[tool.Function.Name] = true
	}
	if !kept["read_file"] || !kept["write_file"] || !kept["edit_file"] {
		t.Fatalf("the edit core was lost: %v", kept)
	}
	if !kept["run_command"] {
		t.Errorf("run_command was dropped while %v were kept", kept)
	}
	if kept["glob"] {
		t.Errorf("glob outlived the shell: %v", kept)
	}
}

// TestFitPayloadTrimsHistoryBeforeDroppingTools: old conversation is the first
// thing to go, because the tools are what the turn can still do.
func TestFitPayloadTrimsHistoryBeforeDroppingTools(t *testing.T) {
	body := chatBody([]string{"read_file", "write_file", "edit_file"}, 50)
	body.Messages = []chatMessage{
		{Role: "system", Content: "sys"},
		{Role: "user", Content: strings.Repeat("old", 6000)},
		{Role: "assistant", Content: "a"},
		{Role: "user", Content: "new"},
		{Role: "assistant", Content: "a"},
		{Role: "tool", Content: "r"},
	}
	fit := fitPayload(body, 12000)
	if !fit.ok {
		t.Fatal("fit reported failure")
	}
	if len(fit.dropped) != 0 {
		t.Errorf("tools were dropped (%v) before the history was trimmed", fit.dropped)
	}
	if fit.trimmed != 2 {
		t.Errorf("trimmed %d messages, want 2", fit.trimmed)
	}
	if len(fit.body.Messages) != 4 || fit.body.Messages[0].Role != "system" || fit.body.Messages[1].Content != "new" {
		t.Fatalf("the kept messages are not system + the last turn: %#v", fit.body.Messages)
	}
}

func TestFitPayloadIsImpossibleWhenEvenTheLastTurnIsTooBig(t *testing.T) {
	body := chatBody(nil, 0)
	body.Messages = []chatMessage{{Role: "user", Content: strings.Repeat("x", 20000)}}
	fit := fitPayload(body, 16000)
	if fit.ok {
		t.Fatal("a request larger than the cap was reported as fitting")
	}
}

// TestATooLargeRequestIsResentWithFewerTools drives the whole path: a 413 with a
// figure, a shrunk resend, and a real answer.
func TestATooLargeRequestIsResentWithFewerTools(t *testing.T) {
	var mu sync.Mutex
	var sizes, counts []int
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		var body struct {
			Tools []json.RawMessage `json:"tools"`
		}
		json.Unmarshal(raw, &body)
		mu.Lock()
		sizes = append(sizes, len(raw))
		counts = append(counts, len(body.Tools))
		mu.Unlock()
		if len(raw) > 16000 {
			w.WriteHeader(http.StatusRequestEntityTooLarge)
			fmt.Fprint(w, `{"error":{"message":"Prompt too long for the free Classic API: 16,000 characters max (about 4,000 tokens), counting messages and tools."}}`)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, `{"choices":[{"message":{"role":"assistant","content":"hi"},"finish_reason":"stop"}]}`)
	}))
	t.Cleanup(srv.Close)

	m := NewChatModel(srv.URL, "", "openai-fast")
	var notes []RetryEvent
	m.setRetryNotifier(func(ev RetryEvent) { notes = append(notes, ev) })

	decls := make([]*genai.FunctionDeclaration, 0, len(payloadPriority))
	for _, name := range payloadPriority {
		decls = append(decls, &genai.FunctionDeclaration{
			Name:        name,
			Description: strings.Repeat("d", 800),
		})
	}
	req := &model.LLMRequest{
		Contents: []*genai.Content{{Role: genai.RoleUser, Parts: []*genai.Part{{Text: "hi"}}}},
		Config:   &genai.GenerateContentConfig{Tools: []*genai.Tool{{FunctionDeclarations: decls}}},
	}

	var errs []error
	var got string
	for resp, err := range m.GenerateContent(context.Background(), req, false) {
		if err != nil {
			errs = append(errs, err)
			continue
		}
		if resp != nil && resp.Content != nil && len(resp.Content.Parts) > 0 {
			got += resp.Content.Parts[0].Text
		}
	}
	if len(errs) > 0 {
		t.Fatalf("the shrunk retry failed: %v", errs)
	}
	if got != "hi" {
		t.Fatalf("the answer was %q", got)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(sizes) != 2 {
		t.Fatalf("the endpoint was called %d times, want 2", len(sizes))
	}
	if sizes[0] <= 16000 {
		t.Fatalf("the first request was %d characters, so it never triggered the cap", sizes[0])
	}
	if sizes[1] > 16000 {
		t.Errorf("the resent request is %d characters, still over 16000", sizes[1])
	}
	if counts[1] >= counts[0] {
		t.Errorf("the resend carries %d tools, not fewer than the first attempt's %d", counts[1], counts[0])
	}
	if len(notes) != 1 || notes[0].Shrink == nil {
		t.Fatalf("the shrink was not announced once: %#v", notes)
	}
	s := notes[0].Shrink
	if s.Cap != 16000 || s.Kept != counts[1] || s.Total != counts[0] {
		t.Errorf("the note says cap=%d kept=%d total=%d, want 16000/%d/%d", s.Cap, s.Kept, s.Total, counts[1], counts[0])
	}
}

// TestTheLearnedCapIsAppliedBeforeTheFirstAttempt: the second turn must not pay
// the 413 again.
func TestTheLearnedCapIsAppliedBeforeTheFirstAttempt(t *testing.T) {
	var mu sync.Mutex
	var sizes []int
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		mu.Lock()
		sizes = append(sizes, len(raw))
		mu.Unlock()
		if len(raw) > 16000 {
			w.WriteHeader(http.StatusRequestEntityTooLarge)
			fmt.Fprint(w, `{"error":{"message":"16,000 characters max, counting messages and tools"}}`)
			return
		}
		fmt.Fprint(w, `{"choices":[{"message":{"role":"assistant","content":"hi"},"finish_reason":"stop"}]}`)
	}))
	t.Cleanup(srv.Close)

	m := NewChatModel(srv.URL, "", "openai-fast")
	decls := make([]*genai.FunctionDeclaration, 0, len(payloadPriority))
	for _, name := range payloadPriority {
		decls = append(decls, &genai.FunctionDeclaration{Name: name, Description: strings.Repeat("d", 800)})
	}
	req := &model.LLMRequest{
		Contents: []*genai.Content{{Role: genai.RoleUser, Parts: []*genai.Part{{Text: "hi"}}}},
		Config:   &genai.GenerateContentConfig{Tools: []*genai.Tool{{FunctionDeclarations: decls}}},
	}
	for i := 0; i < 2; i++ {
		for _, err := range m.GenerateContent(context.Background(), req, false) {
			_ = err
		}
	}
	mu.Lock()
	defer mu.Unlock()
	if len(sizes) != 3 {
		t.Fatalf("two turns cost %d requests, want 3 (413 + retry, then one fitted request): %v", len(sizes), sizes)
	}
	if sizes[2] > 16000 {
		t.Errorf("the second turn's first request is %d characters, over the cap", sizes[2])
	}
}

func TestA413WithNoFigureIsNotGuessed(t *testing.T) {
	var calls int
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		w.WriteHeader(http.StatusRequestEntityTooLarge)
		fmt.Fprint(w, `{"error":{"message":"Request Entity Too Large"}}`)
	}))
	t.Cleanup(srv.Close)

	m := NewChatModel(srv.URL, "", "m")
	req := &model.LLMRequest{
		Contents: []*genai.Content{{Role: genai.RoleUser, Parts: []*genai.Part{{Text: "hi"}}}},
		Config: &genai.GenerateContentConfig{Tools: []*genai.Tool{{FunctionDeclarations: []*genai.FunctionDeclaration{
			{Name: "read_file", Description: "d"},
		}}}},
	}
	var got error
	for _, err := range m.GenerateContent(context.Background(), req, false) {
		if err != nil {
			got = err
		}
	}
	if calls != 1 {
		t.Errorf("a 413 with no figure was retried %d times", calls)
	}
	var tooBig *PayloadTooLargeError
	if errors.As(got, &tooBig) {
		t.Errorf("a cap was invented: %#v", tooBig)
	}
	var pe *providerError
	if !errors.As(got, &pe) || pe.status != http.StatusRequestEntityTooLarge {
		t.Errorf("the error is not the 413 itself: %v", got)
	}
}

// TestAPayloadCapIsRetryableOnAnotherHost: the cap belongs to the host that
// stated it, so the pool should still try the next member.
func TestAPayloadCapIsRetryableOnAnotherHost(t *testing.T) {
	err := &PayloadTooLargeError{
		providerError: providerError{err: fmt.Errorf("413"), status: http.StatusRequestEntityTooLarge, reason: failHTTP},
		Cap:           16000,
	}
	if !retryable(err) {
		t.Error("a character cap stopped the pool from trying another host")
	}
	if sameEndpointRetryable(err) {
		t.Error("a character cap asked the same host again")
	}
}
