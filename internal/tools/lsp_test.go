package tools

// The tools' half of stage 3.2: the shape a model reads, and the note a write
// carries. The manager's own tests (internal/lspmgr) prove the wire; these
// prove the two things a model actually sees — one-based numbers and the
// diagnostics attached to the result of the write that caused them.

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/dedomorozoff/dmcode/internal/lspmgr"
)

// brokenModule writes a Go module whose error is on a line the test knows.
func brokenModule(t *testing.T) (dir, file string) {
	t.Helper()
	dir = t.TempDir()
	files := map[string]string{
		"go.mod": "module example.com/broken\n\ngo 1.21\n",
		"main.go": `package main

import "fmt"

func main() {
	var n int = "not a number"
	fmt.Println(n)
}
`,
	}
	for name, body := range files {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if err := SetRoot(dir); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		lspmgr.CloseAll()
		_ = SetRoot("")
	})
	return dir, filepath.Join(dir, "main.go")
}

// TestTheDiagnosticsToolCountsFromOne is the off-by-one in its own test: LSP
// says line 5, the user and the compiler say line 6.
func TestTheDiagnosticsToolCountsFromOne(t *testing.T) {
	if _, err := exec.LookPath("gopls"); err != nil {
		t.Skip("gopls is not installed")
	}
	_, _ = brokenModule(t)
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	res, err := lspDiagnosticsCtx(ctx, lspDiagnosticsArgs{Path: "main.go"})
	if err != nil {
		t.Fatal(err)
	}
	if !res.Settled {
		t.Fatalf("gopls did not settle: %q", res.Text)
	}
	if res.Count == 0 || res.Errors == 0 {
		t.Fatalf("count=%d errors=%d, want the type error: %q", res.Count, res.Errors, res.Text)
	}
	if !strings.Contains(res.Text, "main.go:6:") {
		t.Errorf("text = %q, want the error on line 6 as a reader counts it", res.Text)
	}
	if !strings.Contains(res.Text, "error:") {
		t.Errorf("text = %q, want the severity spelled out", res.Text)
	}
}

// TestAWriteCarriesTheDiagnosticsItCaused is the acceptance line: a write that
// breaks the file returns the breakage in its own result, so the model does not
// need a second call to find out.
func TestAWriteCarriesTheDiagnosticsItCaused(t *testing.T) {
	if _, err := exec.LookPath("gopls"); err != nil {
		t.Skip("gopls is not installed")
	}
	t.Setenv("DMCODE_LSP", "1")
	_, file := brokenModule(t)
	// A warm server is what the note requires, and a question is what makes it
	// warm. Without this the write would have nothing to ask, which is the
	// designed behaviour for the first write of a session.
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	if _, err := lspDiagnosticsCtx(ctx, lspDiagnosticsArgs{Path: "main.go"}); err != nil {
		t.Fatal(err)
	}

	// The write itself keeps the file legal; the error comes from the second
	// function, so the note is about what this write introduced.
	body := `package main

import "fmt"

func main() {
	fmt.Println("fine")
}

func broken() {
	var n int = "still not a number"
	_ = n
}
`
	res, err := writeFileCtx(ctx, writeFileArgs{Path: "main.go", Content: body})
	if err != nil {
		t.Fatal(err)
	}
	if res.Diagnostics == "" {
		t.Fatal("the write result carries no diagnostics although the file it wrote has an error")
	}
	if !strings.Contains(res.Diagnostics, "error:") {
		t.Errorf("diagnostics = %q, want the error line", res.Diagnostics)
	}
	if !strings.Contains(res.Diagnostics, "main.go:") {
		t.Errorf("diagnostics = %q, want a path:line a reader can click", res.Diagnostics)
	}
	if _, err := os.Stat(file); err != nil {
		t.Fatal(err)
	}
}

// TestAWriteWithoutTheOptInCarriesNothing: the note is a switch the user
// throws, not a cost every write pays.
func TestAWriteWithoutTheOptInCarriesNothing(t *testing.T) {
	t.Setenv("DMCODE_LSP", "")
	if _, err := exec.LookPath("gopls"); err != nil {
		t.Skip("gopls is not installed")
	}
	_, _ = brokenModule(t)
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	if _, err := lspDiagnosticsCtx(ctx, lspDiagnosticsArgs{Path: "main.go"}); err != nil {
		t.Fatal(err)
	}
	res, err := writeFileCtx(ctx, writeFileArgs{Path: "main.go", Content: "package main\n\nfunc main() {}\n"})
	if err != nil {
		t.Fatal(err)
	}
	if res.Diagnostics != "" {
		t.Errorf("diagnostics = %q with DMCODE_LSP unset, want none", res.Diagnostics)
	}
}

// TestTheUnsupportedFileSaysWhatItKnows: the model's next move after "no server
// for this file" is another file, so the tool names the ones it can answer for.
func TestTheUnsupportedFileSaysWhatItKnows(t *testing.T) {
	dir := t.TempDir()
	if err := SetRoot(dir); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = SetRoot("") })
	if err := os.WriteFile(filepath.Join(dir, "a.rb"), []byte("puts 1\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	_, err := lspDiagnosticsCtx(context.Background(), lspDiagnosticsArgs{Path: "a.rb"})
	if err == nil {
		t.Fatal("a file with no configured server was accepted")
	}
	if !strings.Contains(err.Error(), ".go") {
		t.Errorf("error = %q, want it to list the extensions it knows", err)
	}
}

// TestThePositionToolsRejectLineZero: line 0 is the zero-based habit showing
// through, and accepting it silently would answer about the previous line.
func TestThePositionToolsRejectLineZero(t *testing.T) {
	dir := t.TempDir()
	if err := SetRoot(dir); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = SetRoot("") })
	if err := os.WriteFile(filepath.Join(dir, "a.go"), []byte("package a\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := lspDefinitionCtx(context.Background(), lspPositionArgs{Path: "a.go", Line: 0}); err == nil {
		t.Error("definition accepted line 0")
	}
	if _, err := lspReferencesCtx(context.Background(), lspPositionArgs{Path: "a.go", Line: 0}); err == nil {
		t.Error("references accepted line 0")
	}
}
