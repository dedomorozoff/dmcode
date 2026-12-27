package tools

// Shared root hygiene for this package's tests.
//
// SetRoot is a global, and a test that changes it without restoring it hands
// its temporary directory to whichever test runs next. In file order that is
// mostly invisible; under `go test -shuffle=on` (make test-repeat) it made a
// dozen unrelated tests fail with "outside the working directory". Every test
// that sets a root goes through setTestRoot, which puts the previous one back.

import "testing"

// setTestRoot scopes the tools to dir for the duration of t and restores the
// previous boundary afterwards. A t.Cleanup rather than a defer so it still
// runs if the test calls t.Fatal.
func setTestRoot(t *testing.T, dir string) {
	t.Helper()
	prev := Root()
	if err := SetRoot(dir); err != nil {
		t.Fatalf("SetRoot(%q): %v", dir, err)
	}
	t.Cleanup(func() { restoreRoot(prev) })
}

// restoreRoot puts back a boundary that may have been "". SetRoot("") resolves
// to the process directory rather than clearing the boundary, so an empty
// previous root is restored directly.
func restoreRoot(prev string) {
	if prev != "" {
		_ = SetRoot(prev)
		return
	}
	rootMu.Lock()
	root = ""
	rootMu.Unlock()
}
