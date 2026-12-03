package lspmgr

// The acceptance the plan asked for: gopls on a test module, diagnostics with
// real line numbers. Skipped where gopls is not installed, because the point is
// not that this machine has it — it is that the wire between the manager and a
// real server works, and a fake cannot prove gopls's own shapes.

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestGoplsReportsTheErrorAndItsLine(t *testing.T) {
	if _, err := exec.LookPath("gopls"); err != nil {
		t.Skip("gopls is not installed")
	}
	dir := t.TempDir()
	// A minimal module: gopls needs one, and the error is on a line whose
	// number the test knows by construction.
	files := map[string]string{
		"go.mod": "module example.com/goplscheck\n\ngo 1.21\n",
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
	SetRoot(dir)
	t.Cleanup(CloseAll)

	file := filepath.Join(dir, "main.go")
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	diags, settled, err := Diagnostics(ctx, file, 60*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	if !settled {
		t.Fatalf("gopls did not settle in 60s; %d diagnostics so far", len(diags))
	}
	var found *lspDiag
	for i := range diags {
		d := diags[i]
		if d.Severity == 1 && d.Line == 5 {
			found = &lspDiag{line: d.Line, msg: d.Message}
		}
	}
	if found == nil {
		t.Fatalf("no error on line 6 (0-based 5); got %v", diags)
	}
	if !strings.Contains(found.msg, "not a number") && !strings.Contains(found.msg, "string") {
		t.Errorf("message = %q, want it to name the wrong value", found.msg)
	}

	// And the definition of Println resolves into the standard library — the
	// call is on 1-based line 7, at column 14 ("Println").
	loc, err := Definition(ctx, file, 6, 6, 60*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	if loc == nil || !strings.HasSuffix(filepath.ToSlash(loc.Path), "/fmt/print.go") {
		t.Errorf("definition of Println = %+v, want a location in fmt", loc)
	}
}

// lspDiag is a tiny carrier so the assertion above can fail with a useful
// message without importing the client's type into a test's signature.
type lspDiag struct {
	line int
	msg  string
}
