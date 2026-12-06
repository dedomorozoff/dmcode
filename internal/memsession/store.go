package memsession

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"google.golang.org/adk/v2/session"
)

// maxLoadEvents caps how many events a session file contributes when it is read
// back. A very long session is a real thing — a day of work is thousands of
// events — and deciding what fits a prompt is the model's job, not the store's.
// The tail is what a resumed conversation needs, and the cut is reported rather
// than applied silently.
const maxLoadEvents = 2000

// maxLineBytes bounds one line of a session file. A tool result can be large
// and an event holding it is one line, so the default 64 KiB scanner buffer is
// too small; the ceiling keeps a runaway line from being read into memory whole.
const maxLineBytes = 8 * 1024 * 1024

// readTailBlock is how much of the end of a session file is read first.
//
// A resume needs the tail and nothing else, and the tail of a long session is a
// few hundred kilobytes; a block this size holds it in one read on any disk and
// is small enough that reading it costs nothing noticeable. The window grows by
// doubling, so a file whose lines are unusually long pays a couple of extra
// reads rather than a wrong answer.
const readTailBlock = 256 * 1024

// metaKind marks the header line of a session file.
const metaKind = "meta"

// Meta is the header a session file starts with.
//
// It is stored separately from the events so the session list can be built
// without reading a single conversation: one short line per file instead of
// megabytes. Everything in it is also derivable from the events, which is why a
// file with a damaged header is still readable.
type Meta struct {
	Kind    string    `json:"kind"`
	ID      string    `json:"id"`
	Title   string    `json:"title,omitempty"`
	Created time.Time `json:"created"`
	Updated time.Time `json:"updated"`
}

// store is the persistence behind a Service. It is an interface so the
// memory-only case is a nil store rather than a directory nobody touches, and
// so a test can count what was written.
type store interface {
	// writeMeta creates or refreshes the header of a session file.
	writeMeta(st *stored) error
	// appendEvent adds one event line to an existing file.
	appendEvent(id string, ev *session.Event) error
	// rewrite replaces a whole file: the header plus the events that survived a
	// rewind. It must be atomic, so a crash mid-write cannot leave a session
	// that parses as a shorter conversation.
	rewrite(st *stored) error
	// read returns a whole session: metadata, events, and whether the tail was
	// cut by maxLoadEvents.
	read(id string) (Meta, []*session.Event, bool, error)
	// readMeta reads just the header.
	readMeta(id string) (Meta, error)
	// listMeta reads the headers of every session in the store.
	listMeta() ([]Meta, error)
	// countEvents counts the event lines in a session file without decoding
	// them, so a list can say how long a conversation is without reading one.
	countEvents(id string) (n int, truncated bool, err error)
	// remove deletes a session file.
	remove(id string) error
}

// fileStore keeps one JSONL file per session under dir.
type fileStore struct {
	dir string
}

// path maps a session id to its file. Ids come from the session key, which
// dmcode generates but the user may also type into /resume, so the name is
// sanitised rather than trusted: a session id is not a filename until it has
// been reduced to characters that cannot walk out of the directory.
func (f *fileStore) path(id string) string {
	return filepath.Join(f.dir, safeName(id)+".jsonl")
}

// safeName reduces an arbitrary string to something that can only ever name a
// file inside the store directory.
//
// Separators and dots are both replaced: a separator would walk out of the
// directory, and a run of dots is the other half of that trick — ".." names the
// parent, so no id may contain one. An empty result becomes "session" rather
// than "", which would name the directory itself.
func safeName(s string) string {
	var b strings.Builder
	for _, r := range s {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9':
			b.WriteRune(r)
		case r == '-' || r == '_':
			b.WriteRune(r)
		default:
			b.WriteRune('_')
		}
	}
	out := b.String()
	if out == "" {
		return "session"
	}
	if len(out) > 80 {
		out = out[:80]
	}
	return out
}

func (f *fileStore) ensureDir() error {
	// 0700: a session file holds everything the user typed and everything the
	// agent read. The prompt history next to it is already 0600 for the
	// same reason.
	return os.MkdirAll(f.dir, 0o700)
}

func metaLine(st *stored) string {
	b, err := json.Marshal(Meta{
		Kind:    metaKind,
		ID:      st.id,
		Title:   st.title,
		Created: st.created,
		Updated: st.updated,
	})
	if err != nil {
		// Meta is five plain fields; a failure here is a programming error, and
		// a header line is still better than a panic in a write path.
		return `{"kind":"meta"}` + "\n"
	}
	return string(b) + "\n"
}

func (f *fileStore) writeMeta(st *stored) error {
	if err := f.ensureDir(); err != nil {
		return err
	}
	p := f.path(st.id)
	// The header is swapped in place rather than by replacing the file: a
	// rename would empty the session, and the header is refreshed on every
	// rename of a session that already has events.
	return f.replaceFirstLine(p, metaLine(st))
}

func (f *fileStore) appendEvent(id string, ev *session.Event) error {
	if err := f.ensureDir(); err != nil {
		return err
	}
	line, err := json.Marshal(ev)
	if err != nil {
		return fmt.Errorf("cannot encode event: %w", err)
	}
	fh, err := os.OpenFile(f.path(id), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	defer fh.Close()
	// The event and its newline go out in one Write: a session is a list of
	// lines, and a line split across two writes is a line nobody can parse.
	if _, err := fh.Write(append(line, '\n')); err != nil {
		return err
	}
	// Synced rather than left to the OS: a session file that is a little
	// behind the conversation in it is a session that rewinds to the wrong
	// place after a crash, and the cost is one fsync per event.
	return fh.Sync()
}

func (f *fileStore) rewrite(st *stored) error {
	if err := f.ensureDir(); err != nil {
		return err
	}
	path := f.path(st.id)
	tmp := path + ".tmp"
	fh, err := os.OpenFile(tmp, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	// os.Create would ask for 0666, and on Windows the umask that would trim
	// it is not applied — the file would come out world-writable whatever the
	// process umask says. The mode is asked for explicitly, and a filesystem
	// that refuses to narrow it is not worth failing a turn over.
	_ = fh.Chmod(0o600)
	w := bufio.NewWriter(fh)
	if _, err := w.WriteString(metaLine(st)); err != nil {
		return f.abort(fh, tmp, err)
	}
	enc := json.NewEncoder(w)
	for _, ev := range st.events {
		if err := enc.Encode(ev); err != nil {
			return f.abort(fh, tmp, fmt.Errorf("cannot encode event: %w", err))
		}
	}
	if err := w.Flush(); err != nil {
		return f.abort(fh, tmp, err)
	}
	if err := fh.Sync(); err != nil {
		return f.abort(fh, tmp, err)
	}
	if err := fh.Close(); err != nil {
		os.Remove(tmp)
		return err
	}
	// Rename is the atomic step: before it the session is the old one, after it
	// the new one, and there is no moment in between where a crash leaves a
	// file that parses as a conversation with a hole in it.
	if err := os.Rename(tmp, path); err != nil {
		os.Remove(tmp)
		return err
	}
	return nil
}

// abort closes a half-written temp file and removes it, so a failed rewrite
// leaves the previous session exactly as it was.
func (f *fileStore) abort(fh *os.File, tmp string, err error) error {
	fh.Close()
	os.Remove(tmp)
	return err
}

// replaceFirstLine swaps the header of a file, keeping everything after it.
func (f *fileStore) replaceFirstLine(path, line string) error {
	data, err := os.ReadFile(path)
	rest := ""
	switch {
	case err == nil:
		if i := strings.IndexByte(string(data), '\n'); i >= 0 {
			rest = string(data[i+1:])
		}
	case !os.IsNotExist(err):
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, []byte(line+rest), 0o600); err != nil {
		return err
	}
	if err := os.Rename(tmp, path); err != nil {
		os.Remove(tmp)
		return err
	}
	return nil
}

func (f *fileStore) read(id string) (Meta, []*session.Event, bool, error) {
	fh, err := os.Open(f.path(id))
	if err != nil {
		return Meta{}, nil, false, err
	}
	defer fh.Close()
	info, err := fh.Stat()
	if err != nil {
		return Meta{}, nil, false, err
	}
	// The header is read on its own, from the front, because the events are read
	// from the back: one short line either way, and never the conversation
	// between them.
	meta, err := readMetaLine(fh)
	if err != nil {
		return Meta{}, nil, false, err
	}
	events, truncated, err := readEventsTail(fh, info.Size())
	if err != nil {
		return Meta{}, nil, false, err
	}
	return meta, events, truncated, nil
}

func (f *fileStore) readMeta(id string) (Meta, error) {
	fh, err := os.Open(f.path(id))
	if err != nil {
		return Meta{}, err
	}
	defer fh.Close()
	m, err := readMetaLine(fh)
	if err != nil {
		return Meta{}, err
	}
	if m.ID == "" {
		return Meta{}, errors.New("session file is empty")
	}
	return m, nil
}

// readMetaLine reads the header of an open session file and reports nothing for
// a file that has none: an empty file, or one that starts mid-way through a
// line. The header is what the caller *may* get, not what it must have.
func readMetaLine(fh *os.File) (Meta, error) {
	if _, err := fh.Seek(0, io.SeekStart); err != nil {
		return Meta{}, err
	}
	// Only the first line is wanted, and reading it through a Scanner stops
	// there — the rest of a long conversation is never touched.
	sc := newScanner(fh)
	if !sc.Scan() {
		if err := sc.Err(); err != nil && !errors.Is(err, bufio.ErrTooLong) {
			return Meta{}, err
		}
		return Meta{}, nil
	}
	if m, err := decodeMeta(sc.Bytes()); err == nil {
		return m, nil
	}
	return Meta{}, nil
}

func (f *fileStore) listMeta() ([]Meta, error) {
	entries, err := os.ReadDir(f.dir)
	if err != nil {
		if os.IsNotExist(err) {
			// No directory yet simply means no sessions yet; that is not a
			// failure, and the first session will create it.
			return nil, nil
		}
		return nil, err
	}
	var out []Meta
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".jsonl") {
			continue
		}
		id := strings.TrimSuffix(e.Name(), ".jsonl")
		m, err := f.readMeta(id)
		if err != nil || m.ID == "" {
			// A file whose header will not parse is skipped rather than fatal:
			// one damaged session must not hide every other one.
			continue
		}
		// The file's own mtime is when the session was last touched, which is
		// what the list sorts by. Rewriting the header on every event to keep
		// it fresh would double the writes of a streaming turn for one number
		// the filesystem already tracks.
		if info, err := os.Stat(f.path(id)); err == nil {
			m.Updated = info.ModTime()
		}
		out = append(out, m)
	}
	return out, nil
}

// countBlock is the block countEvents reads a file in. It only counts lines, so
// the block is large: the fewer reads for a file that is read whole, the better,
// and a line longer than it is carried rather than dropped.
const countBlock = 1 << 20

// countEvents counts the event lines in a session file without decoding them,
// so a list can say how long a conversation is without reading one.
//
// It used to be a Scanner, which copied every line into a buffer and turned it
// into a string: 83 ms for five 20,000-event sessions, on the event loop, opening
// the session list. Splitting blocks on newlines in place is the same answer for
// a fraction of the work — and it cannot fail on a line longer than the buffer,
// which a Scanner does, taking a whole session out of the list over one large
// tool result.
func (f *fileStore) countEvents(id string) (int, bool, error) {
	fh, err := os.Open(f.path(id))
	if err != nil {
		return 0, false, err
	}
	defer fh.Close()

	var (
		n       int
		hasMeta bool
		carry   []byte // the start of a line that the last block ended in the middle of
	)
	handle := func(line []byte) {
		line = bytes.TrimSpace(line)
		if len(line) == 0 {
			return
		}
		if !hasMeta {
			if _, err := decodeMeta(line); err == nil {
				hasMeta = true
				return
			}
		}
		n++
	}
	buf := make([]byte, countBlock)
	for {
		got, err := fh.Read(buf)
		if got > 0 {
			data := buf[:got]
			for {
				i := bytes.IndexByte(data, '\n')
				if i < 0 {
					break
				}
				line := data[:i]
				if len(carry) > 0 {
					carry = append(carry, line...)
					handle(carry)
					carry = carry[:0]
				} else {
					handle(line)
				}
				data = data[i+1:]
			}
			if len(data) > 0 {
				carry = append(carry, data...)
			}
		}
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return n, false, err
		}
	}
	if len(carry) > 0 {
		handle(carry)
	}
	return n, n > maxLoadEvents, nil
}

func (f *fileStore) remove(id string) error {
	err := os.Remove(f.path(id))
	if os.IsNotExist(err) {
		return nil
	}
	return err
}

func newScanner(r *os.File) *bufio.Scanner {
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 0, 64*1024), maxLineBytes)
	return sc
}

// decodeMeta reads a header line, accepting a line that is not a header at all.
//
// A session file is append-only and its header is rewritten on a rename, so a
// file can legitimately begin with an event — an older layout, or a header
// write that lost a race. Decoding an event into a Meta yields an empty id,
// which the caller treats as "no header" and derives from the events instead.
func decodeMeta(line []byte) (Meta, error) {
	trimmed := strings.TrimSpace(string(line))
	if trimmed == "" {
		return Meta{}, errors.New("empty header")
	}
	if strings.HasPrefix(trimmed, "{") {
		var m Meta
		if err := json.Unmarshal([]byte(trimmed), &m); err == nil && m.Kind == metaKind {
			return m, nil
		}
	}
	return Meta{}, errors.New("not a session header")
}

// wholeEvents parses every event of a session file — the way a session was
// always read, and still is by the one caller that cannot use the tail.
func wholeEvents(fh *os.File) ([]*session.Event, bool, error) {
	if _, err := fh.Seek(0, io.SeekStart); err != nil {
		return nil, false, err
	}
	data, err := io.ReadAll(fh)
	if err != nil {
		return nil, false, err
	}
	events := decodeEvents(data, true)
	truncated := len(events) > maxLoadEvents
	if truncated {
		events = events[len(events)-maxLoadEvents:]
	}
	return events, truncated, nil
}

// readEventsTail returns the last maxLoadEvents events of an open session file
// and whether anything was left behind them.
//
// It used to be `readLines`: decode every line, keep the tail. That is O(file)
// for a job that needs O(tail), and it was measured at 437 ms for a 40,000-event
// session (19 MiB) — on the keystroke that resumes a conversation, with the
// interface waiting. The window here starts at readTailBlock and doubles until
// it holds more lines than the cap, so a resume pays for what it shows.
func readEventsTail(fh *os.File, size int64) ([]*session.Event, bool, error) {
	data, off, err := tailBytes(fh, size, maxLoadEvents+1)
	if err != nil {
		return nil, false, err
	}
	events := decodeEvents(data, off == 0)
	if len(events) > maxLoadEvents {
		return events[len(events)-maxLoadEvents:], true, nil
	}
	if off == 0 {
		return events, false, nil
	}
	// The window reached the cap in lines but not in events, so some of its
	// lines were blank or would not parse and the events this session has begin
	// before it. Rare enough to pay the old price for: read the file whole.
	return wholeEvents(fh)
}

// tailBytes returns the last complete lines of a file, at least want of them
// when the file holds that many, and the offset where they begin. An offset of
// zero means the whole file is in the slice.
//
// The first line of a window that does not start at zero is almost always cut
// in half, so it is dropped: half a line is not a line, and parsing it would
// either lose an event or, worse, decode a fragment as one.
func tailBytes(fh *os.File, size int64, want int) ([]byte, int64, error) {
	if size <= 0 {
		return nil, 0, nil
	}
	window := int64(readTailBlock)
	for {
		if window > size {
			window = size
		}
		off := size - window
		buf := make([]byte, window)
		n, err := fh.ReadAt(buf, off)
		if err != nil && !errors.Is(err, io.EOF) {
			return nil, 0, err
		}
		data := buf[:n]
		if off > 0 {
			i := bytes.IndexByte(data, '\n')
			if i < 0 {
				// One line longer than the window: widen rather than guess.
				window *= 2
				continue
			}
			data = data[i+1:]
			off += int64(i + 1)
		}
		if off > 0 && countLines(data) < want {
			window *= 2
			continue
		}
		return data, off, nil
	}
}

// countLines counts the lines in a block: a trailing fragment with no newline
// is the file's last line, not nothing.
func countLines(data []byte) int {
	n := bytes.Count(data, []byte{'\n'})
	if len(data) > 0 && data[len(data)-1] != '\n' {
		n++
	}
	return n
}

// decodeEvents parses the event lines of a block, skipping what will not parse.
//
// fromStart says the block begins where the file does, so a header line may be
// its first line; a window taken from the end never holds one.
func decodeEvents(data []byte, fromStart bool) []*session.Event {
	var events []*session.Event
	haveMeta := !fromStart
	for len(data) > 0 {
		var line []byte
		if i := bytes.IndexByte(data, '\n'); i >= 0 {
			line, data = data[:i], data[i+1:]
		} else {
			line, data = data, nil
		}
		line = bytes.TrimSpace(line)
		if len(line) == 0 {
			continue
		}
		if !haveMeta {
			if _, err := decodeMeta(line); err == nil {
				haveMeta = true
				continue
			}
		}
		var ev session.Event
		if err := json.Unmarshal(line, &ev); err != nil {
			continue
		}
		events = append(events, &ev)
	}
	return events
}

var _ store = (*fileStore)(nil)
