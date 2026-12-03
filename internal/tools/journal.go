package tools

// journal disk persistence.
//
// The turn journal in undo.go lives in memory, so a rewind only reaches back as
// far as the current process. This file gives it a file per session:
//
//	~/.dmcode/checkpoints/<session>/journal.jsonl
//	~/.dmcode/checkpoints/<session>/blobs/<sha256>
//
// Two shapes, and both are answers to a limit that was already hit:
//
//   - The journal is one JSON object per line, appended as the turn runs.
//     Appending matters because the process may be killed mid-turn — the
//     acceptance for this feature is a rewind after a crash, and a journal
//     written at the end of the turn would be empty in exactly that case.
//   - The *content* of a replaced file is never in the journal line. It goes
//     into a blob named by its hash. Inlining it would hit memsession's 8 MB
//     line limit (the same trap that loses a 6 MB screenshot's event: the
//     scanner skips a line it cannot read), and the file a rewind most wants
//     back is often the big one.
//
// A write that cannot be journaled does not fail the turn. The tool's job is
// to write; the journal records a `lost` entry instead, and a rewind after a
// restart says so rather than restoring a guess.
//
// The unit on disk is the group, numbered by the turn that produced it. Undo
// pops a group, so the file is rewritten without it — the journal is a stack,
// and a stack that cannot be popped is a rewind that undoes the same turn
// twice.

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"time"
)

const (
	// checkpointKeepDays is how long a session's journal is kept. A checkpoint
	// is a safety net, not history: a month of turns is more than a rewind is
	// ever asked for, and the blobs are the part that grows.
	checkpointKeepDays = 30
	// checkpointMaxGroups bounds one session's journal, so a long-running
	// session cannot grow without limit. The oldest groups go first; the
	// newest are the ones a rewind reaches.
	checkpointMaxGroups = 64
)

// nowFunc is the clock the age GC reads. It is a variable for the test that
// has to age a directory without waiting a month.
var nowFunc = time.Now

// checkpointsRoot is where journals live: ~/.dmcode/checkpoints, or
// DMCODE_CHECKPOINTS_DIR when set — the same override pattern the session
// store and the RAG index use, and the one the tests need.
func checkpointsRoot() string {
	if d := os.Getenv("DMCODE_CHECKPOINTS_DIR"); d != "" {
		return d
	}
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return ""
	}
	return filepath.Join(home, ".dmcode", "checkpoints")
}

// JournalDirFor is the directory one session's journal lives in.
func JournalDirFor(sessionID string) string {
	root := checkpointsRoot()
	if root == "" || sessionID == "" {
		return ""
	}
	// The id is minted by dmcode, but it arrives here from a flag as well
	// (--resume), so it is cleaned before it is used as a path component: a
	// session id is never a way out of the checkpoints folder.
	return filepath.Join(root, filepath.Base(filepath.Clean(sessionID)))
}

// OpenJournal binds the journal to a session's directory and loads what is
// there.
//
// An empty directory name — no home directory, no session id — leaves the
// journal memory-only, which is what every test and every unsaved session gets.
func OpenJournal(dir string) error {
	undoJournal.mu.Lock()
	defer undoJournal.mu.Unlock()
	undoJournal.reset(dir)
	if dir == "" {
		return nil
	}
	if err := os.MkdirAll(filepath.Join(dir, "blobs"), 0o755); err != nil {
		undoJournal.err = err
		return err
	}
	groups, err := loadJournal(dir)
	if err != nil {
		// A journal that cannot be read is not a reason to refuse writes: the
		// turn still has to work, and the next rewind says it has nothing.
		undoJournal.err = err
	}
	undoJournal.groups = groups
	undoJournal.nextGroup = 1
	for _, g := range groups {
		if g.num >= undoJournal.nextGroup {
			undoJournal.nextGroup = g.num + 1
		}
	}
	undoJournal.collectBlobs()
	undoJournal.trimTo(checkpointMaxGroups)
	gcOldCheckpoints(dir)
	return err
}

// CloseJournal detaches the journal from its directory: what is there stays
// there, and nothing more is written. /new calls it before the new session id
// has a directory of its own, so a write in between cannot land in the old
// conversation's journal under a colliding group number.
func CloseJournal() {
	undoJournal.mu.Lock()
	defer undoJournal.mu.Unlock()
	undoJournal.reset("")
}

// JournalProblem is the first thing that went wrong with the journal since it
// was opened. A rewind says it instead of claiming the turn is not recorded
// when the truth is that it could not be.
func JournalProblem() error {
	undoJournal.mu.Lock()
	defer undoJournal.mu.Unlock()
	return undoJournal.err
}

// HasJournal reports whether this session's journal has anything to undo.
func HasJournal() bool {
	undoJournal.mu.Lock()
	defer undoJournal.mu.Unlock()
	return len(undoJournal.groups) > 0
}

// journalLine is one entry as it is stored.
//
// The field names are short because the file is written once per tool call and
// read back whole; the comment is the documentation.
type journalLine struct {
	Group   int    `json:"g"`              // the turn this belongs to
	Kind    string `json:"k"`              // write, move, delete, shell
	Path    string `json:"p,omitempty"`    // the target, or a move's source
	Dest    string `json:"d,omitempty"`    // a move's destination
	Blob    string `json:"b,omitempty"`    // sha256 of the pre-turn content
	Existed bool   `json:"e,omitempty"`    // did the file exist before
	Lost    bool   `json:"lost,omitempty"` // the content could not be saved
}

func kindName(k undoKind) string {
	switch k {
	case undoWrite:
		return "write"
	case undoMove:
		return "move"
	case undoDelete:
		return "delete"
	case undoShell:
		return "shell"
	}
	return "unknown"
}

func kindFromName(s string) (undoKind, bool) {
	switch s {
	case "write":
		return undoWrite, true
	case "move":
		return undoMove, true
	case "delete":
		return undoDelete, true
	case "shell":
		return undoShell, true
	}
	return 0, false
}

// appendEntry writes one entry to the disk journal, if there is one. The
// caller holds the mutex.
//
// The blob goes first: a line that names a blob which was never written is a
// promise a rewind cannot keep, and the other order costs a few bytes of an
// orphan the GC will take.
func (j *undoState) appendEntry(group int, e undoEntry) {
	if j.dir == "" {
		return
	}
	line := journalLine{
		Group:   group,
		Kind:    kindName(e.kind),
		Path:    e.path,
		Dest:    e.dest,
		Existed: e.existed,
	}
	if e.kind != undoShell && e.before != "" {
		name, err := writeBlob(j.dir, e.before)
		if err != nil {
			// The turn goes on; the entry says why it cannot be restored.
			line.Lost = true
			j.noteErr(err)
		} else {
			line.Blob = name
		}
	}
	if err := appendJournalLine(j.dir, line); err != nil {
		j.noteErr(err)
	}
}

// rewrite writes the whole stack back, dropping whatever is no longer in
// memory. It is how an undo pops: the file is the stack, so a group taken back
// has to leave it.
func (j *undoState) rewrite() {
	if j.dir == "" {
		return
	}
	if err := rewriteJournal(j.dir, j.groups); err != nil {
		j.noteErr(err)
	}
}

// trimTo drops the oldest groups until at most n remain.
func (j *undoState) trimTo(n int) {
	if len(j.groups) <= n {
		return
	}
	j.groups = append([]undoGroup(nil), j.groups[len(j.groups)-n:]...)
	j.rewrite()
	j.collectBlobs()
}

// collectBlobs removes blob files no surviving entry names. The caller holds
// the mutex.
func (j *undoState) collectBlobs() {
	if j.dir == "" {
		return
	}
	keep := map[string]bool{}
	for _, g := range j.groups {
		for _, e := range g.entries {
			if e.blob != "" {
				keep[e.blob] = true
			}
		}
	}
	dir := filepath.Join(j.dir, "blobs")
	entries, err := os.ReadDir(dir)
	if err != nil {
		return
	}
	for _, ent := range entries {
		if ent.IsDir() || keep[ent.Name()] {
			continue
		}
		// A failed GC is not a problem the user has to hear about: the file it
		// could not remove is one the next GC will try again.
		_ = os.Remove(filepath.Join(dir, ent.Name()))
	}
}

// noteErr remembers the first disk problem. The first, not the last: it is the
// one that explains the others.
func (j *undoState) noteErr(err error) {
	if err != nil && j.err == nil {
		j.err = err
	}
}

// reset clears the in-memory journal and points it at dir.
func (j *undoState) reset(dir string) {
	j.dir = dir
	j.groups = nil
	j.nextGroup = 1
	j.err = nil
}

func writeBlob(dir, content string) (string, error) {
	sum := sha256.Sum256([]byte(content))
	name := hex.EncodeToString(sum[:])
	path := filepath.Join(dir, "blobs", name)
	if _, err := os.Stat(path); err == nil {
		return name, nil
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return "", err
	}
	// Temp + rename for the same reason every other write in this package does
	// it: a half-written blob would be read back as content that never existed.
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, []byte(content), 0o644); err != nil {
		return "", err
	}
	if err := os.Rename(tmp, path); err != nil {
		_ = os.Remove(tmp)
		return "", err
	}
	return name, nil
}

func readBlob(dir, name string) (string, error) {
	if name == "" {
		return "", errors.New("no content was saved for this file")
	}
	data, err := os.ReadFile(filepath.Join(dir, "blobs", name))
	if err != nil {
		return "", fmt.Errorf("the saved content is missing: %w", err)
	}
	return string(data), nil
}

func appendJournalLine(dir string, line journalLine) error {
	data, err := json.Marshal(line)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	f, err := os.OpenFile(filepath.Join(dir, "journal.jsonl"), os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
	if err != nil {
		return err
	}
	defer f.Close()
	_, err = f.Write(append(data, '\n'))
	return err
}

func loadJournal(dir string) ([]undoGroup, error) {
	data, err := os.ReadFile(filepath.Join(dir, "journal.jsonl"))
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, err
	}
	var out []undoGroup
	byNum := map[int]int{}
	for _, raw := range splitLines(string(data)) {
		if len(raw) == 0 {
			continue
		}
		var line journalLine
		if err := json.Unmarshal([]byte(raw), &line); err != nil {
			// One unreadable line is one lost entry, not a lost journal: the
			// rest of the file is still the truth about the turns it holds.
			continue
		}
		kind, ok := kindFromName(line.Kind)
		if !ok {
			continue
		}
		e := undoEntry{kind: kind, path: line.Path, existed: line.Existed, dest: line.Dest, blob: line.Blob}
		if line.Lost {
			e.lost = true
		}
		idx, ok := byNum[line.Group]
		if !ok {
			idx = len(out)
			byNum[line.Group] = idx
			out = append(out, undoGroup{num: line.Group})
		}
		out[idx].entries = append(out[idx].entries, e)
	}
	// The file is appended in turn order, but sorting makes the stack's order
	// a property of the numbers rather than of the file's bytes.
	sort.SliceStable(out, func(i, j int) bool { return out[i].num < out[j].num })
	return out, nil
}

func rewriteJournal(dir string, groups []undoGroup) error {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	var b []byte
	for _, g := range groups {
		for _, e := range g.entries {
			line := journalLine{
				Group:   g.num,
				Kind:    kindName(e.kind),
				Path:    e.path,
				Dest:    e.dest,
				Existed: e.existed,
				Blob:    e.blob,
				Lost:    e.lost,
			}
			data, err := json.Marshal(line)
			if err != nil {
				return err
			}
			b = append(b, data...)
			b = append(b, '\n')
		}
	}
	tmp := filepath.Join(dir, "journal.jsonl.tmp")
	if err := os.WriteFile(tmp, b, 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, filepath.Join(dir, "journal.jsonl"))
}

// gcOldCheckpoints removes session journals older than the keep window.
//
// It runs when a journal is opened rather than on a timer: dmcode has no
// daemon, and the only moment a checkpoint directory is certainly not in use by
// this process is before it is opened. A failure is ignored — a directory that
// cannot be removed is one the next start will try again.
func gcOldCheckpoints(dir string) {
	root := filepath.Dir(dir)
	cutoff := nowFunc().Add(-checkpointKeepDays * 24 * time.Hour)
	entries, err := os.ReadDir(root)
	if err != nil {
		return
	}
	for _, ent := range entries {
		if !ent.IsDir() {
			continue
		}
		full := filepath.Join(root, ent.Name())
		if filepath.Clean(full) == filepath.Clean(dir) {
			continue
		}
		info, err := os.Stat(filepath.Join(full, "journal.jsonl"))
		if err != nil {
			continue
		}
		if info.ModTime().Before(cutoff) {
			_ = os.RemoveAll(full)
		}
	}
}
