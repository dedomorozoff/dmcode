package ui

import (
	"os"
	"path/filepath"
	"testing"
)

// TestMain keeps the file journal and the settings file out of the user's home.
//
// Every test that starts or switches a session binds a checkpoint directory,
// and every test that switches the theme saves a preference. A suite that used
// the real ones leaves a folder per test run under ~/.dmcode/checkpoints and
// rewrites ~/.dmcode/settings.json — the "a test that reaches a shared
// resource" trap in AGENTS.md §5, one package over. One temp dir for the whole
// package is enough: each test opens and closes its own journal inside it, and
// the settings file is only ever read back by the test that wrote it.
func TestMain(m *testing.M) {
	dir, err := os.MkdirTemp("", "dmcode-ui-checkpoints-")
	if err != nil {
		panic(err)
	}
	if err := os.Setenv("DMCODE_CHECKPOINTS_DIR", dir); err != nil {
		panic(err)
	}
	if err := os.Setenv("DMCODE_SETTINGS_PATH", filepath.Join(dir, "settings.json")); err != nil {
		panic(err)
	}
	code := m.Run()
	_ = os.RemoveAll(dir)
	os.Exit(code)
}
