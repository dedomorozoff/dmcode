package lspmgr

// These tests drive the manager against the fake server in fake_test.go: a real
// child process over real pipes, so the handshake, the didOpen/didChange sync
// and the diagnostics settle are all exercised. The one thing that is not real
// is the answers — which is the point, and the reason a gopls test sits beside
// them.

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestMain(m *testing.M) {
	if os.Getenv("DMCODE_FAKE_LSP") == "1" {
		serveFake()
		return
	}
	code := m.Run()
	CloseAll()
	os.Exit(code)
}

// fakeWorkspace starts the fake server for ext and returns a workspace with one
// file in it.
func fakeWorkspace(t *testing.T, ext, content string) (dir, file string) {
	t.Helper()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("DMCODE_FAKE_LSP", "1")
	register(ext, Server{Language: "fake" + ext, Command: exe, Args: []string{"-test.run=TestMain"}})
	dir = t.TempDir()
	SetRoot(dir)
	t.Cleanup(CloseAll)
	file = filepath.Join(dir, "a"+ext)
	if err := os.WriteFile(file, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	return dir, file
}

func TestDiagnosticsWaitsForTheRealSetNotTheEmptyOne(t *testing.T) {
	_, file := fakeWorkspace(t, ".fake", "package a\nBROKEN\n")
	diags, settled, err := Diagnostics(context.Background(), file, 5*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	if !settled {
		t.Error("the answer was not settled, so the test proved nothing about the wait")
	}
	if len(diags) != 1 {
		t.Fatalf("got %d diagnostics, want the one on line 2: %v", len(diags), diags)
	}
	if diags[0].Line != 1 || diags[0].Severity != 1 {
		t.Errorf("diagnostic = %+v, want an error on line 2 (0-based line 1)", diags[0])
	}
}

// TestTheEmptyFirstPublishIsNotTheAnswer is the same bug in its own test: a
// server that says "clean" and then "not clean" must not have its first word
// taken.
func TestTheEmptyFirstPublishIsNotTheAnswer(t *testing.T) {
	_, file := fakeWorkspace(t, ".fake2", "package a\nBROKEN TWO\n")
	diags, _, err := Diagnostics(context.Background(), file, 5*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	if len(diags) != 1 {
		t.Fatalf("got %d diagnostics; the empty publish was returned as the answer", len(diags))
	}
}

// TestACleanFileIsSettledEmpty: the other side of the same rule. An empty set
// that has settled *is* an answer, and it has to be distinguishable from a
// server that never spoke.
func TestACleanFileIsSettledEmpty(t *testing.T) {
	_, file := fakeWorkspace(t, ".fake3", "package a\n")
	diags, settled, err := Diagnostics(context.Background(), file, 5*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	if len(diags) != 0 {
		t.Fatalf("got %d diagnostics for a clean file", len(diags))
	}
	if !settled {
		t.Error("a clean file came back unsettled: the server answered and the answer was ignored")
	}
}

// TestASilentServerIsNotACleanOne: nothing is published at all, so nothing can
// be concluded, and settled says so. This is the shape of a server that has
// taken the document and is still indexing.
func TestASilentServerIsNotACleanOne(t *testing.T) {
	t.Setenv("DMCODE_FAKE_LSP_SILENT", "1")
	_, file := fakeWorkspace(t, ".fake4", "package a\nBROKEN\n")
	diags, settled, err := Diagnostics(context.Background(), file, 500*time.Millisecond)
	if err != nil {
		t.Fatal(err)
	}
	if len(diags) != 0 {
		t.Fatalf("got %d diagnostics from a server that never spoke", len(diags))
	}
	if settled {
		t.Error("settled is true for an answer that never arrived")
	}
}

// TestAWrittenFileIsResyncedNotReopened: the agent writes a file, then asks
// about it. The server must be told the new text, or the diagnostics describe a
// file that no longer exists.
func TestAWrittenFileIsResyncedNotReopened(t *testing.T) {
	dir, file := fakeWorkspace(t, ".fake5", "package a\n")
	if _, _, err := Diagnostics(context.Background(), file, 5*time.Second); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(file, []byte("package a\nBROKEN\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	diags, settled, err := Diagnostics(context.Background(), file, 5*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	if !settled || len(diags) != 1 {
		t.Fatalf("after the write: %d diagnostics, settled=%v; the server kept the old text", len(diags), settled)
	}
	_ = dir
}

func TestDefinitionAndReferencesAnswerWithZeroBasedPositions(t *testing.T) {
	_, file := fakeWorkspace(t, ".fake6", "package a\n")
	ctx := context.Background()
	def, err := Definition(ctx, file, 1, 0, 5*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	if def == nil || def.Line != 4 || def.Col != 5 {
		t.Fatalf("definition = %+v, want line 4 col 5 as the server sent it", def)
	}
	refs, err := References(ctx, file, 1, 0, false, 5*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	if len(refs) != 2 {
		t.Fatalf("references = %v, want the two the server sent", refs)
	}
	if refs[1].Line != 7 || refs[1].Col != 3 {
		t.Errorf("second reference = %+v, want line 7 col 3", refs[1])
	}
}

// TestWarmNeverStartsAServer is the write path's contract: a write must not pay
// for a language server it did not ask for.
func TestWarmNeverStartsAServer(t *testing.T) {
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("DMCODE_FAKE_LSP", "1")
	register(".fake7", Server{Language: "fake7", Command: exe, Args: []string{"-test.run=TestMain"}})
	SetRoot(t.TempDir())
	t.Cleanup(CloseAll)
	file := filepath.Join(t.TempDir(), "a.fake7")
	if err := os.WriteFile(file, []byte("package a\nBROKEN\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	start := time.Now()
	diags, settled := Warm(context.Background(), file, 700*time.Millisecond)
	if len(diags) != 0 || settled {
		t.Errorf("Warm answered %v without a server running", diags)
	}
	if elapsed := time.Since(start); elapsed > 200*time.Millisecond {
		t.Errorf("Warm took %v with no server; it must return at once", elapsed)
	}
	// And after a real question, the same file's diagnostics are there.
	if _, _, err := Diagnostics(context.Background(), file, 5*time.Second); err != nil {
		t.Fatal(err)
	}
	diags, _ = Warm(context.Background(), file, 2*time.Second)
	if len(diags) != 1 {
		t.Fatalf("after a warm server exists, Warm got %d diagnostics", len(diags))
	}
}

// TestTheBudgetIsCounted bounds the count, not the memory: three languages are
// three module graphs.
func TestTheBudgetIsCounted(t *testing.T) {
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("DMCODE_FAKE_LSP", "1")
	register(".fake8", Server{Language: "fake8", Command: exe, Args: []string{"-test.run=TestMain"}})
	register(".fake9", Server{Language: "fake9", Command: exe, Args: []string{"-test.run=TestMain"}})
	dir := t.TempDir()
	SetRoot(dir)
	t.Cleanup(CloseAll)
	ForTest(1)
	t.Cleanup(func() { ForTest(0) })

	a := filepath.Join(dir, "a.fake8")
	b := filepath.Join(dir, "b.fake9")
	for _, f := range []string{a, b} {
		if err := os.WriteFile(f, []byte("package a\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := Definition(context.Background(), a, 0, 0, 5*time.Second); err != nil {
		t.Fatal(err)
	}
	if _, err := Definition(context.Background(), b, 0, 0, 5*time.Second); err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	n := len(running)
	mu.Unlock()
	if n != 1 {
		t.Errorf("%d servers are running with a budget of 1", n)
	}
}

// TestNoServerForThisFile names the extension it does know about, because the
// model's next move is to ask about a different file, not to give up.
func TestNoServerForThisFile(t *testing.T) {
	_, err := Definition(context.Background(), filepath.Join(t.TempDir(), "a.rb"), 0, 0, time.Second)
	if err == nil {
		t.Fatal("a file with no server was accepted")
	}
	if !strings.Contains(err.Error(), ".go") {
		t.Errorf("error = %q, want it to list the extensions it knows", err)
	}
}
