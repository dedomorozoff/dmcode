package ui

import (
	"os"
	"testing"
)

// TestMain keeps the file journal out of the user's home.
//
// Every test that starts or switches a session binds a checkpoint directory. A
// suite that binds the real one leaves a folder per test run under
// ~/.dmcode/checkpoints — the "a test that reaches a shared resource" trap in
// AGENTS.md §5, one package over. One temp dir for the whole package is enough:
// each test opens and closes its own journal inside it.
func TestMain(m *testing.M) {
	dir, err := os.MkdirTemp("", "dmcode-ui-checkpoints-")
	if err != nil {
		panic(err)
	}
	if err := os.Setenv("DMCODE_CHECKPOINTS_DIR", dir); err != nil {
		panic(err)
	}
	code := m.Run()
	_ = os.RemoveAll(dir)
	os.Exit(code)
}
