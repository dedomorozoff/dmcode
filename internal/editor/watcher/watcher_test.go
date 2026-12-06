package watcher

import (
	"errors"
	"os"
	"path/filepath"
	"syscall"
	"testing"
	"time"
)

func TestWatcherFileChange(t *testing.T) {
	dir := t.TempDir()
	f := filepath.Join(dir, "test.txt")
	if err := os.WriteFile(f, []byte("initial\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	notified := make(chan string, 1)
	w, err := New(func(path string) {
		notified <- path
	})
	if err != nil {
		skipIfNoInotify(t, err)
		t.Fatal(err)
	}
	defer w.Close()

	if err := w.Watch(f); err != nil {
		skipIfNoInotify(t, err)
		t.Fatal(err)
	}

	// Modify file
	time.Sleep(20 * time.Millisecond)
	if err := os.WriteFile(f, []byte("modified\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	select {
	case p := <-notified:
		absF, _ := filepath.Abs(f)
		if p != absF {
			t.Fatalf("expected path %s, got %s", absF, p)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for file modification event")
	}
}

// skipIfNoInotify separates "this machine has no inotify to give" from "the
// watcher is broken", because the two arrive as the same error.
//
// inotify_init reports EMFILE for both conditions behind it — this process is out
// of descriptors, or the machine is out of inotify instances — and a CI runner
// shares that budget with every other test binary running at the same moment, so
// the failure depends on what else was scheduled rather than on this package. It
// failed exactly once in a race run, on a package whose test binary holds three
// files open.
//
// Skipping is only honest because it names the resource: a silent pass would hide
// a watcher that never starts, and a failure would send someone to read code that
// is fine. The real error is printed either way.
func skipIfNoInotify(t *testing.T, err error) {
	t.Helper()
	if errors.Is(err, syscall.EMFILE) || errors.Is(err, syscall.ENOSPC) {
		t.Skipf("no inotify available here (%v): this machine is out of descriptors or watcher instances; "+
			"elsewhere the watcher is covered by this test", err)
	}
}
