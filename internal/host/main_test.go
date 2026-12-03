package host_test

import (
	"os"
	"testing"
)

// TestMain keeps the file journal out of the user's home: Open binds a
// checkpoint directory for the session it opens, and a headless test run must
// not leave one behind for the user to find.
func TestMain(m *testing.M) {
	dir, err := os.MkdirTemp("", "dmcode-host-checkpoints-")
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
