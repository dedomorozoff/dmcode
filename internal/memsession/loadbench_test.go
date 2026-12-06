package memsession

// loadbench_test.go — how long a long session takes to open.
//
// The number F3 asks for, measured rather than argued. A resumed conversation
// is read whole before it is cut to its tail: `readLines` decodes every line and
// keeps the last `maxLoadEvents`. That is O(file) for a job that needs O(tail),
// and whether it matters is a question about milliseconds on a real file, not
// about the shape of the loop — which is why this is a benchmark and not a
// rewrite.
//
// The file is written here rather than through AppendEvent: 20,000 appends are
// 20,000 syscalls and the benchmark would be measuring the writer. The shape is
// the store's own — a meta header line, then one event per line — and the tests
// beside this file prove a file written that way is the file the store reads.

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"google.golang.org/adk/v2/session"
	"google.golang.org/genai"
)

// writeSessionFile puts n events into a session file in dir, in the store's own
// layout, and returns its id.
func writeSessionFile(tb testing.TB, dir string, n int) string {
	tb.Helper()
	return writeSessionFileN(tb, dir, "bench-"+fmt.Sprint(n), n)
}

// writeSessionFileN is writeSessionFile with the id spelled out, so a directory
// can hold more than one.
func writeSessionFileN(tb testing.TB, dir, id string, n int) string {
	tb.Helper()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		tb.Fatal(err)
	}
	path := filepath.Join(dir, id+".jsonl")
	fh, err := os.Create(path)
	if err != nil {
		tb.Fatal(err)
	}
	defer fh.Close()

	now := time.Now()
	meta := Meta{Kind: metaKind, ID: id, Title: "a long conversation", Created: now, Updated: now}
	line, err := json.Marshal(meta)
	if err != nil {
		tb.Fatal(err)
	}
	if _, err := fh.Write(append(line, '\n')); err != nil {
		tb.Fatal(err)
	}

	// The payload is a realistic size: a user prompt or a paragraph of reply,
	// and every fourth event a tool result, which is the big one.
	for i := 0; i < n; i++ {
		ev := session.NewEvent(context.Background(), "inv")
		ev.Author = "user"
		switch i % 4 {
		case 3:
			ev.Content = genai.NewContentFromText(
				fmt.Sprintf("event %d: a tool result carrying a page of output, which is the large shape a session file holds\n%s",
					i, repeatLine("  internal/ui/render.go:412: a row of a compiler message\n", 12)), genai.RoleUser)
		default:
			ev.Content = genai.NewContentFromText(
				fmt.Sprintf("event %d: a paragraph of conversation, long enough to be a sentence worth keeping and short enough to be one", i),
				genai.RoleUser)
		}
		line, err := json.Marshal(ev)
		if err != nil {
			tb.Fatal(err)
		}
		if _, err := fh.Write(append(line, '\n')); err != nil {
			tb.Fatal(err)
		}
	}
	return id
}

func repeatLine(s string, n int) string {
	out := ""
	for i := 0; i < n; i++ {
		out += s
	}
	return out
}

// BenchmarkOpenSession measures one open: read the file, decode every line, keep
// the tail. Sizes are the ones a real session reaches — 2,000 events is the
// cap itself, 20,000 is a long day of work.
func BenchmarkOpenSession(b *testing.B) {
	for _, n := range []int{maxLoadEvents, 20 * maxLoadEvents / 2, 20 * maxLoadEvents} {
		n := n
		b.Run(fmt.Sprintf("%d_events", n), func(b *testing.B) {
			dir := b.TempDir()
			id := writeSessionFile(b, dir, n)
			if st, err := os.Stat(filepath.Join(dir, id+".jsonl")); err == nil {
				b.Logf("%d events, %.1f MiB", n, float64(st.Size())/(1<<20))
			}
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				s := NewPersistent(dir)
				s.SetIdentity(testApp, testUser)
				// The startup path, in the order host.Open takes it: a session file
				// is not readable before it has been listed. Discover reads headers
				// only, so what is timed below is the read of the conversation.
				s.Discover(context.Background(), testApp, testUser)
				evs := getEventsB(b, s, id)
				if len(evs) == 0 {
					b.Fatal("no events")
				}
				if len(evs) != maxLoadEvents {
					b.Fatalf("read %d events, want the %d-event tail", len(evs), maxLoadEvents)
				}
			}
		})
	}
}

// getEventsB is getEvents for a benchmark, which has no *testing.T.
func getEventsB(b *testing.B, s *Service, id string) []*session.Event {
	b.Helper()
	sess, err := s.Get(context.Background(), &session.GetRequest{AppName: testApp, UserID: testUser, SessionID: id})
	if err != nil {
		b.Fatal(err)
	}
	var out []*session.Event
	for ev := range sess.Session.Events().All() {
		out = append(out, ev)
	}
	return out
}

// BenchmarkListSessions measures the other read the interface makes: opening
// the session list, which counts the events in every file it lists.
//
// It is the same O(file) shape the open had, times the number of sessions — and
// the count is only ever printed, which is why it is measured separately.
func BenchmarkListSessions(b *testing.B) {
	dir := b.TempDir()
	const sessions, events = 5, 20000
	for i := 0; i < sessions; i++ {
		writeSessionFileN(b, dir, fmt.Sprintf("bench-%d", i), events)
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		b.Fatal(err)
	}
	b.Logf("%d sessions, %d events each, %d files", sessions, events, len(entries))
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		s := NewPersistent(dir)
		s.SetIdentity(testApp, testUser)
		s.Discover(context.Background(), testApp, testUser)
		sums := s.Summaries()
		if len(sums) != sessions {
			b.Fatalf("listed %d sessions, want %d", len(sums), sessions)
		}
		if sums[0].Events != events {
			b.Fatalf("counted %d events, want %d", sums[0].Events, events)
		}
	}
}
