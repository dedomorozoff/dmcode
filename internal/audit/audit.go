// Package audit keeps a local record of what the agent's tools did.
//
// One JSONL file per session under ~/.dmcode/audit (DMCODE_AUDIT_DIR
// overrides): when a tool was called, with which (masked) arguments, whether
// policy or a hook refused it, how long it took and the exit code when there
// was one. Nothing in this file leaves the machine, and secrets never enter it:
// arguments and reasons pass through internal/redact before they are written.
package audit

import (
	"bufio"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

// EnvDir overrides the audit directory (tests and unusual installs).
const EnvDir = "DMCODE_AUDIT_DIR"

// Record is one line of the audit file.
type Record struct {
	Time       string         `json:"time"`
	Session    string         `json:"session,omitempty"`
	Tool       string         `json:"tool"`
	Args       map[string]any `json:"args,omitempty"`
	Decision   string         `json:"decision"` // allow, deny or error
	Reason     string         `json:"reason,omitempty"`
	DurationMS int64          `json:"duration_ms"`
	ExitCode   *int           `json:"exit_code,omitempty"`
}

// Dir is the directory the audit files live in.
func Dir() string {
	if d := strings.TrimSpace(os.Getenv(EnvDir)); d != "" {
		return d
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return filepath.Join(".dmcode", "audit")
	}
	return filepath.Join(home, ".dmcode", "audit")
}

// sessionName makes a session id safe to use as a file name. A session id
// comes from the store and normally looks like a UUID; anything that could
// step outside the audit directory is neutralised anyway.
func sessionName(session string) string {
	s := strings.TrimSpace(session)
	if s == "" {
		return "default"
	}
	s = strings.Map(func(r rune) rune {
		switch r {
		case '/', '\\', ':', '*', '?', '"', '<', '>', '|', 0:
			return '_'
		}
		return r
	}, s)
	s = strings.ReplaceAll(s, "..", "_")
	if s == "" || s == "." {
		return "default"
	}
	return s
}

// File is the audit file for a session.
func File(session string) string {
	return filepath.Join(Dir(), sessionName(session)+".jsonl")
}

// Append writes one record as a line. The file is created with 0600 and the
// directory with 0700: the record masks secrets, but a log of what an agent did
// is still the user's business.
func Append(session string, rec Record) error {
	if rec.Time == "" {
		rec.Time = time.Now().UTC().Format(time.RFC3339Nano)
	}
	rec.Session = sessionName(session)
	if rec.Decision == "" {
		rec.Decision = "allow"
	}
	if err := os.MkdirAll(Dir(), 0o700); err != nil {
		return err
	}
	line, err := json.Marshal(rec)
	if err != nil {
		return err
	}
	f, err := os.OpenFile(File(session), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	defer f.Close()
	_, err = f.Write(append(line, '\n'))
	return err
}

// Tail returns at most the last n records of a session, oldest first. A
// missing file is an empty journal, not an error: a session that has not
// called a tool yet has nothing to show.
func Tail(session string, n int) ([]Record, error) {
	if n <= 0 {
		n = 20
	}
	f, err := os.Open(File(session))
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	defer f.Close()
	var out []Record
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 0, 64*1024), 4*1024*1024)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" {
			continue
		}
		var rec Record
		if err := json.Unmarshal([]byte(line), &rec); err != nil {
			// A line that cannot be decoded costs one entry, not the journal.
			continue
		}
		out = append(out, rec)
	}
	if err := sc.Err(); err != nil {
		return nil, err
	}
	if len(out) > n {
		out = out[len(out)-n:]
	}
	return out, nil
}

var (
	sessionMu sync.RWMutex
	current   string
)

// SetSession names the session the wrappers record under. The UI and the
// headless host call it whenever a session is opened or switched.
func SetSession(id string) {
	sessionMu.Lock()
	current = id
	sessionMu.Unlock()
}

// Session is the current session id, or "default" before one is set.
func Session() string {
	sessionMu.RLock()
	defer sessionMu.RUnlock()
	if current == "" {
		return "default"
	}
	return current
}
