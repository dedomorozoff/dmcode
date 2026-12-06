package memsession

// tail_test.go — the tail reader, and why it exists.
//
// A resume reads the end of a session file, not the whole of it. `readEventsTail`
// used to be "decode every line, keep the last maxLoadEvents", which is O(file)
// for a job that needs O(tail): measured at 437 ms for a 19 MiB session, on the
// keystroke that resumed it. These tests pin the two halves of the replacement —
// the right events, and the right amount of file — and the two boundaries that a
// "read the last N bytes" scheme gets wrong if nobody looks: a window that starts
// mid-line, and a line too long for a scanner.

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"google.golang.org/adk/v2/session"
	"google.golang.org/genai"
)

// tailEvent is one event line, named so a test can say which event came back.
func tailEvent(i int) *session.Event {
	ev := session.NewEvent(context.Background(), "inv")
	ev.Author = "user"
	ev.Content = genai.NewContentFromText(fmt.Sprintf("event %d", i), genai.RoleUser)
	return ev
}

func tailEventText(t *testing.T, ev *session.Event) string {
	t.Helper()
	return ev.Content.Parts[0].Text
}

// writeTailFile writes a header and the given event lines, and returns the path.
func writeTailFile(t *testing.T, dir, id string, lines []string) string {
	t.Helper()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, safeName(id)+".jsonl")
	var b strings.Builder
	meta, err := json.Marshal(Meta{Kind: metaKind, ID: id, Title: "tail"})
	if err != nil {
		t.Fatal(err)
	}
	b.Write(meta)
	b.WriteByte('\n')
	for _, line := range lines {
		b.WriteString(line)
		b.WriteByte('\n')
	}
	if err := os.WriteFile(path, []byte(b.String()), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

// TestTheTailIsTheLastEvents is the contract: a session longer than the cap
// comes back as its last maxLoadEvents events, in order, and says it was cut.
func TestTheTailIsTheLastEvents(t *testing.T) {
	dir := t.TempDir()
	const extra = 5
	var lines []string
	for i := 0; i < maxLoadEvents+extra; i++ {
		line, err := json.Marshal(tailEvent(i))
		if err != nil {
			t.Fatal(err)
		}
		lines = append(lines, string(line))
	}
	writeTailFile(t, dir, "tail", lines)

	s := NewPersistent(dir)
	s.SetIdentity(testApp, testUser)
	s.Discover(context.Background(), testApp, testUser)
	evs := getEvents(t, s, "tail")
	if len(evs) != maxLoadEvents {
		t.Fatalf("loaded %d events, want the %d-event cap", len(evs), maxLoadEvents)
	}
	if got, want := tailEventText(t, evs[0]), fmt.Sprintf("event %d", extra); got != want {
		t.Errorf("first loaded event = %q, want %q — the cap cuts from the front", got, want)
	}
	if got, want := tailEventText(t, evs[len(evs)-1]), fmt.Sprintf("event %d", maxLoadEvents+extra-1); got != want {
		t.Errorf("last loaded event = %q, want %q", got, want)
	}
	// The truncation has to be visible in the list, not only in the events:
	// a session shown as complete would claim a memory it does not have.
	var found bool
	for _, sum := range s.Summaries() {
		if sum.ID == "tail" {
			found = true
			if !sum.Truncated {
				t.Error("a cut session is listed as complete")
			}
		}
	}
	if !found {
		t.Fatal("the session is missing from the list")
	}
}

// TestASessionAtTheCapIsNotTruncated is the boundary: exactly maxLoadEvents is a
// whole session, one more is a cut one.
func TestASessionAtTheCapIsNotTruncated(t *testing.T) {
	for _, n := range []int{maxLoadEvents, maxLoadEvents + 1} {
		n := n
		t.Run(fmt.Sprintf("%d_events", n), func(t *testing.T) {
			dir := t.TempDir()
			var lines []string
			for i := 0; i < n; i++ {
				line, err := json.Marshal(tailEvent(i))
				if err != nil {
					t.Fatal(err)
				}
				lines = append(lines, string(line))
			}
			writeTailFile(t, dir, "boundary", lines)

			s := NewPersistent(dir)
			s.SetIdentity(testApp, testUser)
			s.Discover(context.Background(), testApp, testUser)
			evs := getEvents(t, s, "boundary")
			if n == maxLoadEvents {
				if len(evs) != n {
					t.Fatalf("loaded %d events, want %d", len(evs), n)
				}
				if got := tailEventText(t, evs[0]); got != "event 0" {
					t.Errorf("first event = %q, want event 0 — nothing was cut", got)
				}
			} else if len(evs) != maxLoadEvents {
				t.Fatalf("loaded %d events, want the %d-event cap", len(evs), maxLoadEvents)
			}
		})
	}
}

// TestTheWindowIsABlockNotTheFile is the point of the change, asserted without
// a clock: the window a resume takes must be a block of the tail, not the
// conversation.
//
// A timing assertion would pass on a fast disk and fail in CI; an offset says
// what the reader did, and it fails the moment someone goes back to reading
// every line. `read` → `readEventsTail` → `tailBytes` is the whole chain, so
// pinning the last link pins the behaviour.
func TestTheWindowIsABlockNotTheFile(t *testing.T) {
	dir := t.TempDir()
	var lines []string
	// Lines of a fixed size, so the arithmetic below is about the code and not
	// about the payload's shape.
	for i := 0; i < 6000; i++ {
		line, err := json.Marshal(tailEvent(i))
		if err != nil {
			t.Fatal(err)
		}
		lines = append(lines, string(line))
	}
	path := writeTailFile(t, dir, "long", lines)

	fh, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer fh.Close()
	info, err := fh.Stat()
	if err != nil {
		t.Fatal(err)
	}

	const want = 100
	data, off, err := tailBytes(fh, info.Size(), want)
	if err != nil {
		t.Fatal(err)
	}
	if off == 0 {
		t.Fatal("the window is the whole file: a resume reads what it does not show")
	}
	if got := countLines(data); got < want {
		t.Fatalf("window holds %d lines, want at least %d", got, want)
	}
	if tail := info.Size() - off; tail > int64(readTailBlock) {
		t.Errorf("window is %d bytes, want one block (%d) — the tail reader grew past what it was asked for", tail, readTailBlock)
	}
	if tail := info.Size() - off; tail >= info.Size()/4 {
		t.Errorf("window is %d bytes of %d — that is not a tail", tail, info.Size())
	}
	// And what it holds is whole lines, the last ones: half a line would decode
	// as nothing at best and as the wrong event at worst.
	if !strings.HasPrefix(string(data), "{") {
		t.Errorf("window starts mid-line: %q…", string(data[:min(24, len(data))]))
	}
	for _, line := range strings.Split(strings.TrimSuffix(string(data), "\n"), "\n") {
		var ev session.Event
		if err := json.Unmarshal([]byte(line), &ev); err != nil {
			t.Fatalf("window holds a line that is not an event: %v", err)
		}
	}
}

// TestALineTooLongForAScannerCostsOneEvent: a session holding one enormous line
// still loads, and the events around it survive.
//
// The scanner this replaced answered such a file with an error, which `load`
// turns into a session with no events at all — one 9 MB tool result would have
// erased a conversation from the resume. Splitting on newlines in a byte slice
// has no such ceiling; the over-long line simply will not parse and is skipped,
// which is what the file format already promised.
func TestALineTooLongForAScannerCostsOneEvent(t *testing.T) {
	dir := t.TempDir()
	first, err := json.Marshal(tailEvent(0))
	if err != nil {
		t.Fatal(err)
	}
	second, err := json.Marshal(tailEvent(1))
	if err != nil {
		t.Fatal(err)
	}
	// One line past the scanner's ceiling, and shaped like an event that lost
	// its tail: a JSON object that never closes.
	huge := `{"content":{"parts":[{"text":"` + strings.Repeat("x", maxLineBytes) + ``
	writeTailFile(t, dir, "huge", []string{string(first), huge, string(second)})

	s := NewPersistent(dir)
	s.SetIdentity(testApp, testUser)
	s.Discover(context.Background(), testApp, testUser)
	evs := getEvents(t, s, "huge")
	if len(evs) != 2 {
		t.Fatalf("loaded %d events, want the 2 around the long line", len(evs))
	}
	if got, want := tailEventText(t, evs[0]), "event 0"; got != want {
		t.Errorf("first event = %q, want %q", got, want)
	}
	if got, want := tailEventText(t, evs[1]), "event 1"; got != want {
		t.Errorf("second event = %q, want %q — a long line must cost one event, not the rest", got, want)
	}
}
