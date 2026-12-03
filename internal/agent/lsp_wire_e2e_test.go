package agent_test

// The language server tools through a whole turn: the model asks, the real tool
// set answers, and the answer comes back on the wire. The tools' own tests
// prove the shape; this proves the wire accepts the call and returns the text,
// which is the step where a schema bug shows up as a result the model cannot
// act on.

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	dmtools "github.com/dedomorozoff/dmcode/internal/tools"
)

func TestADiagnosticsCallRoundTripsThroughATurn(t *testing.T) {
	if _, err := exec.LookPath("gopls"); err != nil {
		t.Skip("gopls is not installed")
	}
	dir := t.TempDir()
	files := map[string]string{
		"go.mod": "module example.com/wire\n\ngo 1.21\n",
		"main.go": `package main

func main() {
	var n int = "not a number"
	_ = n
}
`,
	}
	for name, body := range files {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if err := dmtools.SetRoot(dir); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = dmtools.SetRoot("") })

	ep := newEndpoint(t,
		// The payload a model sends: a path, and nothing else.
		toolCall("lsp_diagnostics", `{"path":"main.go"}`),
		prose("the file does not compile"),
	)
	answer := runTurn(t, ep, "what is wrong with main.go?")
	if !strings.Contains(answer, "does not compile") {
		t.Fatalf("the turn ended with %q, want the model's answer", answer)
	}

	result := toolMessage(t, ep.request(t, 1))
	// The declaration is on the fourth line of the file the test wrote; the
	// server says line 3, and the number here is the one a reader counts.
	if !strings.Contains(result, "main.go:4:") {
		t.Errorf("the tool result on the wire is %q, want the error on line 4", result)
	}
	if !strings.Contains(result, "error") {
		t.Errorf("the tool result on the wire is %q, want the severity", result)
	}
	if strings.Contains(result, "no problems") {
		t.Errorf("the tool result on the wire is %q, but the file does not compile", result)
	}
}
