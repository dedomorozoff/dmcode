package host_test

// The acceptance for checkpoints is "kill the process, -s, /rewind brings the
// file back". A test cannot kill its own process and carry on, but it can do
// the equivalent: drive a real turn through the real agent and the shipped
// write_file, close the session, open the same session id again — which
// reloads the journal from disk and nothing else — and undo. Nothing is faked
// except the model.

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"google.golang.org/adk/v2/tool"
	"google.golang.org/genai"

	dmagent "github.com/dedomorozoff/dmcode/internal/agent"
	"github.com/dedomorozoff/dmcode/internal/config"
	"github.com/dedomorozoff/dmcode/internal/host"
	dmtools "github.com/dedomorozoff/dmcode/internal/tools"
)

// oneTool is the shipped tool with this name, and nothing else, so a turn can
// only do the one thing the test is about.
func oneTool(t *testing.T, name string) []tool.Tool {
	t.Helper()
	all, err := dmtools.MakeTools()
	if err != nil {
		t.Fatal(err)
	}
	for _, tl := range all {
		if tl.Name() == name {
			return []tool.Tool{tl}
		}
	}
	t.Fatalf("the tool set has no %q", name)
	return nil
}

// TestAFileWrittenByATurnComesBackAfterARestart is the whole feature: a turn
// writes a file, the process it ran in is gone, and the same session reopened
// from disk can put the file back.
func TestAFileWrittenByATurnComesBackAfterARestart(t *testing.T) {
	root := t.TempDir()
	if err := dmtools.SetRoot(root); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = dmtools.SetRoot("") })

	ep := newEndpoint(t,
		toolCall("write_file", `{"path":"note.txt","content":"hello from a turn"}`),
		prose("done"),
	)
	cfg := host.Config{
		Pool:        []config.Provider{newProvider(ep)},
		Tools:       oneTool(t, "write_file"),
		Mode:        dmagent.ModeAct,
		SessionsDir: t.TempDir(),
	}

	first, err := host.Open(context.Background(), cfg)
	if err != nil {
		t.Fatal(err)
	}
	id := first.SessionID
	for range first.Run(context.Background(), genai.NewContentFromText("write a note", genai.RoleUser)) {
		// Draining the turn is what makes the tool call happen at all.
	}
	target := filepath.Join(root, "note.txt")
	if _, err := os.Stat(target); err != nil {
		t.Fatalf("the turn did not write the file: %v", err)
	}

	// The restart: a new session object over the same id. Everything the first
	// process held in memory is gone; the checkpoint directory is all there is.
	second, err := host.Open(context.Background(), host.Config{
		Pool:        cfg.Pool,
		Tools:       cfg.Tools,
		Mode:        cfg.Mode,
		SessionsDir: cfg.SessionsDir,
		SessionID:   id,
	})
	if err != nil {
		t.Fatal(err)
	}
	if second.SessionID != id {
		t.Fatalf("reopened session %q, want %q", second.SessionID, id)
	}
	if !dmtools.HasJournal() {
		t.Fatal("the reopened session has no journal: the turn's file would not be rewindable")
	}
	rep := dmtools.UndoTurn()
	if len(rep.Errors) > 0 {
		t.Fatalf("undo: %v", rep.Errors)
	}
	if _, err := os.Stat(target); !os.IsNotExist(err) {
		t.Errorf("the file the turn created is still there: %v", err)
	}
}
