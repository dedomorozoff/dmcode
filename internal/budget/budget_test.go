package budget

import (
	"strings"
	"testing"

	"google.golang.org/adk/v2/agent"
	"google.golang.org/adk/v2/model"
	"google.golang.org/adk/v2/tool"
	"google.golang.org/genai"
)

type fakeTool struct {
	name string
	runs int
}

func (f *fakeTool) Name() string        { return f.name }
func (f *fakeTool) Description() string { return "" }
func (f *fakeTool) IsLongRunning() bool { return false }
func (f *fakeTool) Declaration() *genai.FunctionDeclaration {
	return &genai.FunctionDeclaration{Name: f.name}
}
func (f *fakeTool) Run(agent.Context, any) (map[string]any, error) {
	f.runs++
	return map[string]any{"output": "read"}, nil
}

type runner interface {
	Run(agent.Context, any) (map[string]any, error)
}

func wrap(t *testing.T, g *Guard, inner *fakeTool) runner {
	t.Helper()
	out, err := WrapAll([]tool.Tool{inner}, g)
	if err != nil {
		t.Fatal(err)
	}
	return out[0].(runner)
}

// The note arrives on the twelfth read, not before: eleven reads are a
// reasonable investigation, and a reminder at the fourth would be a program
// nagging the agent off the task.
func TestTheNoteArrivesAfterTwelveReads(t *testing.T) {
	g := New()
	read := wrap(t, g, &fakeTool{name: "read_file"})

	for i := 1; i < Reads; i++ {
		got, _ := read.Run(nil, map[string]any{"path": "a.go"})
		if _, ok := got["note"]; ok {
			t.Fatalf("the note arrived on read %d", i)
		}
	}
	got, _ := read.Run(nil, map[string]any{"path": "a.go"})
	note, _ := got["note"].(string)
	if note == "" {
		t.Fatal("the twelfth read carried no note")
	}
	if !strings.Contains(note, "twelve") && !strings.Contains(note, "12") {
		t.Errorf("the note does not say how far the agent has read: %q", note)
	}
	// The result is still the result: the note rides beside it, it does not
	// replace what the agent asked for.
	if got["output"] != "read" {
		t.Errorf("the read's own result was lost: %v", got)
	}
}

// Said once. A note on every read past the twelfth is noise the model learns to
// skip, and it grows the transcript for a model that has already decided.
func TestTheNoteIsSaidOncePerStreak(t *testing.T) {
	g := New()
	read := wrap(t, g, &fakeTool{name: "read_file"})
	for i := 0; i < Reads+5; i++ {
		read.Run(nil, map[string]any{"path": "a.go"})
	}
	said := 0
	for i := 0; i < 3; i++ {
		got, _ := read.Run(nil, map[string]any{"path": "a.go"})
		if _, ok := got["note"]; ok {
			said++
		}
	}
	if said != 0 {
		t.Errorf("the note was repeated %d times after being said", said)
	}
	if g.Streak() != Reads+8 {
		t.Errorf("the streak is %d after %d reads", g.Streak(), Reads+8)
	}
}

// An edit starts a new streak, which is the whole point: the budget is about
// reading without changing anything, not about reading at all.
func TestAnEditStartsANewStreak(t *testing.T) {
	g := New()
	read := wrap(t, g, &fakeTool{name: "read_file"})
	write := wrap(t, g, &fakeTool{name: "write_file"})

	for i := 0; i < Reads+2; i++ {
		read.Run(nil, map[string]any{"path": "a.go"})
	}
	if g.Streak() < Reads {
		t.Fatal("the fixture did not reach the budget")
	}
	write.Run(nil, map[string]any{"path": "a.go", "content": "x"})
	if g.Streak() != 0 {
		t.Fatalf("an edit left the streak at %d", g.Streak())
	}
	// The reminder is available again for the next streak.
	for i := 0; i < Reads; i++ {
		got, _ := read.Run(nil, map[string]any{"path": "a.go"})
		if i == Reads-1 {
			if _, ok := got["note"]; !ok {
				t.Error("the new streak did not produce a note of its own")
			}
		}
	}
}

// Shell, web and delegation are neither reads nor edits: a build is work, and a
// turn that runs ten commands and then one read has not been reading in a loop.
func TestOnlyReadsAreCounted(t *testing.T) {
	g := New()
	shell := wrap(t, g, &fakeTool{name: "run_command"})
	for i := 0; i < Reads+4; i++ {
		shell.Run(nil, map[string]any{"command": "go build ./..."})
	}
	if g.Streak() != 0 {
		t.Fatalf("shell calls counted as reads: streak %d", g.Streak())
	}
}

// The decorator has to be the tool the request carries, or the count never
// happens: a wrapper that delegated ProcessRequest would put the bare tool on
// the wire and every test that calls Run directly would still pass.
func TestTheCountedToolIsWhatTheRequestCarries(t *testing.T) {
	inner := &fakeTool{name: "read_file"}
	out, err := WrapAll([]tool.Tool{inner}, New())
	if err != nil {
		t.Fatal(err)
	}
	rp, ok := out[0].(interface {
		ProcessRequest(agent.Context, *model.LLMRequest) error
	})
	if !ok {
		t.Fatal("the wrapper has no ProcessRequest, so the framework cannot call it")
	}
	req := &model.LLMRequest{}
	if err := rp.ProcessRequest(nil, req); err != nil {
		t.Fatal(err)
	}
	if len(req.Tools) != 1 {
		t.Fatalf("the request carries %d tools", len(req.Tools))
	}
	// The declaration is the inner tool's own: a rebuilt schema would be a
	// different contract on the wire than the one the tool answers to.
	packed, ok := req.Tools["read_file"]
	if !ok {
		t.Fatalf("the request carries %v", req.Tools)
	}
	if packed != out[0] {
		t.Error("the request carries the bare tool, not the counted one")
	}
}

// A failing call is not a read that succeeded, and the error is the answer the
// model needs — a note on top of it would be the program talking over a failure.
func TestAFailedCallIsNotCounted(t *testing.T) {
	g := New()
	failing := &failingTool{}
	out, err := WrapAll([]tool.Tool{failing}, g)
	if err != nil {
		t.Fatal(err)
	}
	if _, runErr := out[0].(runner).Run(nil, nil); runErr == nil {
		t.Fatal("the fixture did not fail")
	}
	if g.Streak() != 0 {
		t.Errorf("a failed read counted: streak %d", g.Streak())
	}
}

type failingTool struct{}

func (f *failingTool) Name() string        { return "read_file" }
func (f *failingTool) Description() string { return "" }
func (f *failingTool) IsLongRunning() bool { return false }
func (f *failingTool) Declaration() *genai.FunctionDeclaration {
	return &genai.FunctionDeclaration{Name: "read_file"}
}
func (f *failingTool) Run(agent.Context, any) (map[string]any, error) {
	return nil, errFixture
}

var errFixture = &fixtureError{}

type fixtureError struct{}

func (*fixtureError) Error() string { return "no such file" }

// A new conversation starts a new streak. The count is about the run of work in
// front of the user, and /new puts different work there.
func TestResetStartsOver(t *testing.T) {
	g := New()
	read := wrap(t, g, &fakeTool{name: "read_file"})
	for i := 0; i < Reads+1; i++ {
		read.Run(nil, map[string]any{"path": "a.go"})
	}
	g.Reset()
	if g.Streak() != 0 {
		t.Fatalf("reset left the streak at %d", g.Streak())
	}
	got, _ := read.Run(nil, map[string]any{"path": "a.go"})
	if _, ok := got["note"]; ok {
		t.Error("the note arrived one call after a reset")
	}
}
