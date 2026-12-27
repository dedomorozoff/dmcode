// Package perm is the policy between the agent and its instruments.
//
// A rule says which action on which resource is refused, and the last rule that
// matches wins. That is the same semantics OpenCode uses, and it is written
// into a file the user owns:
//
//	{"rules": [
//	  {"action": "shell", "resource": "git push*", "effect": "deny"},
//	  {"action": "edit",  "resource": "*.env",      "effect": "deny"}
//	]}
//
// Four decisions hold this package together.
//
//   - **Last match wins, not first.** The file is read top to bottom and the
//     rule a user appended is the one they just wrote. Under first-match-wins,
//     adding a deny below an allow would do nothing, and the file would look
//     right while behaving as if the edit had not landed.
//   - **A wildcard crosses path separators.** `*` matches any run of
//     characters, `/` included. The two shapes people actually write are
//     `git push*` and `internal/*`, and a matcher that refused to cross the
//     separator would leave the second one matching nothing but the directory
//     itself.
//   - **Rules only narrow.** With no rule, everything is allowed: act mode is
//     autonomous by default, and that is dmcode's identity rather than an
//     oversight. A rule can therefore only take reach away — and the yolo set
//     is wrapped like every other one, so "no questions asked" does not lift a
//     deny.
//   - **A denial is text, not a tool error.** The model retries a tool error;
//     a retry of something the user refused is the one retry that must not
//     happen. The tool returns a result naming the rule instead, and the turn
//     carries on with the model knowing what it may not do.
package perm

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
)

// Action is the kind of reach a rule is about.
type Action string

const (
	Read     Action = "read"
	Edit     Action = "edit"
	Shell    Action = "shell"
	Web      Action = "web"
	Subagent Action = "subagent"
	// MCP is a tool supplied by an external server, named as "server/tool".
	// It got its own action because a rule for the shell does not reach an MCP
	// server that runs commands of its own, and the reverse is true too.
	MCP Action = "mcp"

	// UI is the sixth action, and it is an addition to the plan's five: the
	// tools that talk to the user rather than reach anywhere — a question, the
	// plan, the mode switch. They belong to no other action, and leaving them
	// unclassified would have meant either a hole in a blanket deny or a
	// special case in the decorator.
	UI = "ui"

	// Any matches every action, so a blanket rule is one line rather than six.
	Any Action = "*"
)

// Effect is what a matching rule does.
type Effect string

const (
	Allow Effect = "allow"
	Deny  Effect = "deny"
	// Ask neither allows nor refuses: the call is put to the user, and the
	// agent waits for the answer. It is how a policy says "this one is my
	// decision, not yours" without taking the tool away.
	//
	// A verdict this policy cannot reach a person for — a headless run, a pipe
	// with nothing reading — is a refusal, and says so. An allow that nobody
	// confirmed would be the policy quietly agreeing on the user's behalf.
	Ask Effect = "ask"
)

// Rule is one line of a permissions file.
type Rule struct {
	Action   Action `json:"action"`
	Resource string `json:"resource"`
	Effect   Effect `json:"effect"`
}

// Denied is a refusal, and it names the rule and the file that refused. A
// refusal that cannot say where it came from sends the user hunting through
// four files for the line they wrote a month ago.
type Denied struct {
	Action   Action
	Resource string
	Rule     Rule
	File     string
}

func (d *Denied) Error() string {
	from := d.File
	if from == "" {
		from = "the built-in rules"
	}
	rule := fmt.Sprintf("%s %q = %s", d.Rule.Action, d.Rule.Resource, d.Rule.Effect)
	return fmt.Sprintf("permission denied by %s: %s %q is refused by the rule %s",
		from, d.Action, d.Resource, rule)
}

// Set is the loaded policy.
type Set struct {
	root   string
	rules  []owned
	denied atomic.Int64
	// posture is what an unmentioned call gets, and approver is who is asked
	// when the answer is "ask". Both live here rather than in the decorator so
	// every guarded tool in the session is governed by one answer — a second
	// place to hold a posture is a second answer to "may this run". See ask.go.
	posture    atomicPosture
	approverMu sync.RWMutex
	approver   Approver
}

type owned struct {
	Rule
	file string
}

// DefaultPaths is the order the files are read in: the user's global file, then
// the project's, then the untracked local one. Later files win where they
// disagree, because the local file is the last thing a user edits before a run.
func DefaultPaths(root string) []string {
	var out []string
	if home, err := os.UserHomeDir(); err == nil && home != "" {
		out = append(out, filepath.Join(home, ".dmcode", "permissions.json"))
	}
	if root != "" {
		out = append(out, filepath.Join(root, ".dmcode", "permissions.json"))
		out = append(out, filepath.Join(root, ".dmcode", "permissions.local.json"))
	}
	return out
}

// Load reads the files that exist and skips the ones that do not: permissions
// are opt-in, and a missing file is the normal case, not an error. A malformed
// file is an error naming the file, because a policy that half-loaded is worse
// than one that refused to start.
func Load(root string, paths ...string) (*Set, error) {
	s := &Set{root: root}
	for _, p := range paths {
		rules, err := readRules(p)
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			return nil, err
		}
		for _, r := range rules {
			s.rules = append(s.rules, owned{Rule: r, file: p})
		}
	}
	return s, nil
}

func readRules(path string) ([]Rule, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	if len(strings.TrimSpace(string(data))) == 0 {
		return nil, nil
	}
	// Both shapes are accepted: the object with a "rules" array, which leaves
	// room for a version and a comment field later, and a bare array, which is
	// what a person writes when they are hand-editing one file.
	var wrapped struct {
		Rules []Rule `json:"rules"`
	}
	if err := json.Unmarshal(data, &wrapped); err != nil {
		var bare []Rule
		if err2 := json.Unmarshal(data, &bare); err2 != nil {
			return nil, fmt.Errorf("%s: %w", path, err)
		}
		wrapped.Rules = bare
	}
	for i, r := range wrapped.Rules {
		switch r.Effect {
		case Allow, Deny:
		case Ask:
			// A rule that asks needs somebody to ask, which the decorator decides
			// at call time: a session with no question overlay refuses such a call
			// rather than running it.
		default:
			return nil, fmt.Errorf("%s: rule %d has effect %q, want allow or deny", path, i+1, r.Effect)
		}
		if r.Action == "" {
			wrapped.Rules[i].Action = Any
		}
		if r.Resource == "" {
			wrapped.Rules[i].Resource = "*"
		}
	}
	return wrapped.Rules, nil
}

// Check answers whether a call may run. Every resource the call names is
// checked: a write that touches two files is refused if either one is refused,
// which is the only reading of a rule that a user would recognise.
//
// A nil Set allows everything, so a caller that has no policy does not need a
// special case — but a Set is cheap, and main always builds one.
func (s *Set) Check(a Action, resources ...string) *Denied {
	if s == nil || len(s.rules) == 0 {
		return nil
	}
	if len(resources) == 0 {
		resources = []string{""}
	}
	for _, res := range resources {
		r, ok := s.last(a, res)
		if !ok || r.Effect != Deny {
			continue
		}
		return &Denied{Action: a, Resource: res, Rule: r.Rule, File: r.file}
	}
	return nil
}

// last is the rule that decides, which is the last one that matches — see the
// package comment for why it is the last and not the first.
func (s *Set) last(a Action, resource string) (owned, bool) {
	value := s.normalise(a, resource)
	for i := len(s.rules) - 1; i >= 0; i-- {
		r := s.rules[i]
		if r.Action != a && r.Action != Any {
			continue
		}
		if match(s.normalise(a, r.Resource), value) {
			return r, true
		}
	}
	return owned{}, false
}

// normalise puts a path into the shape a rule is written in: relative to the
// workspace, with forward slashes. Without it the same file would have three
// spellings — `internal/x.go`, `./internal/x.go`, `C:\...\internal\x.go` — and
// a rule would match one of them.
//
// Only paths are folded for case, and only on Windows: the filesystem there is
// case-insensitive, so `Internal/*` and `internal/*` name the same directory
// and a policy that told them apart would be wrong. A URL keeps its case even
// on Windows, because the server it points at is not case-insensitive.
func (s *Set) normalise(a Action, p string) string {
	if a != Read && a != Edit {
		return p
	}
	p = strings.TrimSpace(p)
	if p == "" {
		return p
	}
	if s.root != "" && filepath.IsAbs(p) {
		if rel, err := filepath.Rel(s.root, p); err == nil && !strings.HasPrefix(rel, "..") {
			p = rel
		}
	}
	p = filepath.ToSlash(p)
	for strings.HasPrefix(p, "./") {
		p = p[2:]
	}
	if runtime.GOOS == "windows" {
		p = strings.ToLower(p)
	}
	return p
}

// match is a glob where `*` matches any run of characters — separators
// included — and `?` matches one. It is written out rather than compiled to a
// regular expression because it runs once per rule per call and a compile in
// that path is the kind of cost that shows up in a profile of a hot loop.
func match(pattern, s string) bool {
	if pattern == "" {
		pattern = "*"
	}
	pr, sr := []rune(pattern), []rune(s)
	pi, si := 0, 0
	star, mark := -1, 0
	for si < len(sr) {
		switch {
		case pi < len(pr) && (pr[pi] == '?' || pr[pi] == sr[si]):
			pi++
			si++
		case pi < len(pr) && pr[pi] == '*':
			star = pi
			mark = si
			pi++
		case star >= 0:
			pi = star + 1
			mark++
			si = mark
		default:
			return false
		}
	}
	for pi < len(pr) && pr[pi] == '*' {
		pi++
	}
	return pi == len(pr)
}

// Refuse records that a call was refused. Headless uses the count to tell a
// script that something it asked for did not happen, which is the difference
// between a turn that finished and a turn that finished with a hand tied.
func (s *Set) Refuse() {
	if s != nil {
		s.denied.Add(1)
	}
}

// Denials is how many calls have been refused since the set was loaded. It is
// atomic because a turn may be running tool calls concurrently, and a counter a
// script reads to decide an exit code must not race.
func (s *Set) Denials() int {
	if s == nil {
		return 0
	}
	return int(s.denied.Load())
}

// Rules is a copy of the loaded rules, in file order, for a report.
func (s *Set) Rules() []Rule {
	if s == nil {
		return nil
	}
	out := make([]Rule, 0, len(s.rules))
	for _, r := range s.rules {
		out = append(out, r.Rule)
	}
	return out
}
