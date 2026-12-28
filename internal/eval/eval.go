package eval

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/dedomorozoff/dmcode/internal/tools"
)

// AgentInput is one headless turn the harness asks a runner to perform.
type AgentInput struct {
	Task    Task
	WorkDir string
	// StateDir is a scratch directory for the runner's own dmcode state
	// (sessions, audit log, checkpoints, trust). It is outside WorkDir so the
	// diff never sees it, and it is thrown away with the task.
	StateDir string
	Budget   Budget
}

// AgentOutcome is what the runner reports about the turn. Err is a failed,
// timed-out or unparseable run; the checks still run so the result shows how
// far the fixture is from passing.
type AgentOutcome struct {
	Model            string
	Calls            int
	PromptTokens     int
	CompletionTokens int
	Answer           string
	Err              error
}

// RunnerFunc executes one task's prompt in WorkDir. Tests inject a fake here;
// the CLI injects BinaryRunner so the real built binary is what gets graded.
type RunnerFunc func(ctx context.Context, in AgentInput) AgentOutcome

// Options configures one suite run.
type Options struct {
	Runner RunnerFunc
	// Binary is the dmcode executable BinaryRunner invokes. Empty means the
	// running executable.
	Binary string
	// Env is the environment the binary runner starts from. Nil means the
	// current process environment.
	Env []string
	// ResultDir receives one JSON result file when non-empty.
	ResultDir string
	// Commit is recorded in the result. Empty is recorded as "unknown".
	Commit string
	// TaskID filters the suite to one task. Empty runs every task.
	TaskID string
	// KeepWork leaves the temporary workspaces behind (for debugging) instead
	// of removing them at the end.
	KeepWork bool
	// Delay pauses between tasks. Endpoints with a requests-per-minute limit
	// reject a suite that sends every task back to back; the pause keeps a
	// baseline honest instead of turning a rate limit into missing answers.
	Delay time.Duration
	// Now is the timestamp recorded in the result. Zero means time.Now().
	Now time.Time
}

// CheckResult is the outcome of one grader command.
type CheckResult struct {
	Name       string `json:"name"`
	Command    string `json:"command"`
	Pass       bool   `json:"pass"`
	ExitCode   int    `json:"exit_code"`
	DurationMS int64  `json:"duration_ms"`
	Output     string `json:"output,omitempty"`
}

// DiffStats summarizes what the agent changed in its workspace.
type DiffStats struct {
	Files   int `json:"files"`
	Added   int `json:"added"`
	Removed int `json:"removed"`
}

// TaskResult is one graded task.
type TaskResult struct {
	ID               string        `json:"id"`
	Title            string        `json:"title,omitempty"`
	Pass             bool          `json:"pass"`
	Model            string        `json:"model,omitempty"`
	Calls            int           `json:"calls"`
	PromptTokens     int           `json:"prompt_tokens"`
	CompletionTokens int           `json:"completion_tokens"`
	TotalTokens      int           `json:"total_tokens"`
	DurationMS       int64         `json:"duration_ms"`
	AgentDurationMS  int64         `json:"agent_duration_ms"`
	Diff             DiffStats     `json:"diff"`
	ChecksRun        int           `json:"checks_run"`
	ChecksPassed     int           `json:"checks_passed"`
	Checks           []CheckResult `json:"checks"`
	Error            string        `json:"error,omitempty"`
	Output           string        `json:"output,omitempty"`
}

// SuiteResult is the JSON record of one eval run.
type SuiteResult struct {
	Suite      string       `json:"suite"`
	Date       string       `json:"date"`
	Model      string       `json:"model"`
	Commit     string       `json:"commit"`
	Total      int          `json:"total"`
	Passed     int          `json:"passed"`
	Failed     int          `json:"failed"`
	Pass       bool         `json:"pass"`
	Tasks      []TaskResult `json:"tasks"`
	ResultFile string       `json:"-"`
}

// RunSuite discovers the suite, runs each selected task and optionally writes
// the result JSON under Options.ResultDir.
func RunSuite(ctx context.Context, suiteDir string, opts Options) (SuiteResult, error) {
	tasks, err := Discover(suiteDir)
	if err != nil {
		return SuiteResult{}, err
	}
	if opts.TaskID != "" {
		filtered := make([]Task, 0, 1)
		for _, t := range tasks {
			if t.ID == opts.TaskID {
				filtered = append(filtered, t)
			}
		}
		if len(filtered) == 0 {
			return SuiteResult{}, fmt.Errorf("task %q not found in %s", opts.TaskID, suiteDir)
		}
		tasks = filtered
	}
	now := opts.Now
	if now.IsZero() {
		now = time.Now()
	}
	now = now.UTC()
	runner := opts.Runner
	if runner == nil {
		runner = BinaryRunner(opts.Binary, opts.Env)
	}
	commit := strings.TrimSpace(opts.Commit)
	if commit == "" {
		commit = "unknown"
	}
	base, err := os.MkdirTemp("", "dmcode-eval-*")
	if err != nil {
		return SuiteResult{}, fmt.Errorf("create eval workspace: %w", err)
	}
	if !opts.KeepWork {
		defer os.RemoveAll(base)
	}

	result := SuiteResult{
		Suite:  filepath.Base(filepath.Clean(suiteDir)),
		Date:   now.Format(time.RFC3339),
		Commit: commit,
		Total:  len(tasks),
	}
	for i, task := range tasks {
		if err := ctx.Err(); err != nil {
			return SuiteResult{}, err
		}
		if i > 0 && opts.Delay > 0 {
			timer := time.NewTimer(opts.Delay)
			select {
			case <-ctx.Done():
				timer.Stop()
				return SuiteResult{}, ctx.Err()
			case <-timer.C:
			}
		}
		tr, model := runTask(ctx, runner, task, base)
		if result.Model == "" && model != "" {
			result.Model = model
		}
		if tr.Pass {
			result.Passed++
		} else {
			result.Failed++
		}
		result.Tasks = append(result.Tasks, tr)
	}
	result.Pass = result.Failed == 0
	if opts.ResultDir != "" {
		path, err := WriteResult(result, opts.ResultDir, now)
		if err != nil {
			return result, err
		}
		result.ResultFile = path
	}
	return result, nil
}

func runTask(ctx context.Context, runner RunnerFunc, task Task, base string) (TaskResult, string) {
	taskDir := filepath.Join(base, safeName(task.ID))
	workDir := filepath.Join(taskDir, "work")
	stateDir := filepath.Join(taskDir, "state")
	tr := TaskResult{ID: task.ID, Title: task.Title}
	if err := os.MkdirAll(stateDir, 0o755); err != nil {
		tr.Error = "prepare state dir: " + err.Error()
		return tr, ""
	}
	if err := copyTree(task.FixtureDir(), workDir); err != nil {
		tr.Error = "copy fixture: " + err.Error()
		return tr, ""
	}
	before, err := snapshot(workDir)
	if err != nil {
		tr.Error = "snapshot fixture: " + err.Error()
		return tr, ""
	}

	start := time.Now()
	agentCtx, cancel := context.WithTimeout(ctx, time.Duration(task.Budget.TimeoutSeconds)*time.Second)
	outcome := runner(agentCtx, AgentInput{Task: task, WorkDir: workDir, StateDir: stateDir, Budget: task.Budget})
	if outcome.Err == nil && agentCtx.Err() != nil {
		outcome.Err = fmt.Errorf("budget exceeded: %w", agentCtx.Err())
	}
	cancel()
	tr.AgentDurationMS = time.Since(start).Milliseconds()
	tr.Model = outcome.Model
	tr.Calls = outcome.Calls
	tr.PromptTokens = outcome.PromptTokens
	tr.CompletionTokens = outcome.CompletionTokens
	tr.TotalTokens = outcome.PromptTokens + outcome.CompletionTokens

	after, err := snapshot(workDir)
	if err != nil {
		tr.Error = appendError(tr.Error, "snapshot workspace: "+err.Error())
	} else {
		tr.Diff = diffSnapshots(before, after)
	}

	tr.Checks = make([]CheckResult, 0, len(task.Checks))
	tr.ChecksRun = len(task.Checks)
	for _, check := range task.Checks {
		cr := runCheck(ctx, workDir, check)
		tr.Checks = append(tr.Checks, cr)
		if cr.Pass {
			tr.ChecksPassed++
		}
	}
	tr.DurationMS = time.Since(start).Milliseconds()

	if outcome.Err != nil {
		tr.Error = appendError(tr.Error, outcome.Err.Error())
	}
	tr.Pass = outcome.Err == nil && tr.ChecksPassed == len(task.Checks)
	if !tr.Pass && strings.TrimSpace(outcome.Answer) != "" {
		tr.Output = truncateText(outcome.Answer, 2000)
	}
	return tr, outcome.Model
}

func appendError(existing, msg string) string {
	if existing == "" {
		return msg
	}
	return existing + "; " + msg
}

func runCheck(ctx context.Context, workDir string, check Check) CheckResult {
	cr := CheckResult{Name: check.Name, Command: check.Command}
	timeout := time.Duration(check.TimeoutSeconds) * time.Second
	cctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	start := time.Now()
	out, err := tools.RunShell(cctx, check.Command, workDir)
	cr.DurationMS = time.Since(start).Milliseconds()
	if err != nil {
		var ee interface{ ExitCode() int }
		if errors.As(err, &ee) {
			cr.ExitCode = ee.ExitCode()
		} else {
			cr.ExitCode = 1
		}
		cr.Pass = false
		msg := truncateText(strings.TrimSpace(out), 2000)
		if msg == "" {
			msg = err.Error()
		} else if !strings.Contains(msg, err.Error()) {
			msg += "\n" + err.Error()
		}
		cr.Output = msg
		return cr
	}
	cr.Pass = true
	cr.ExitCode = 0
	return cr
}

func safeName(s string) string {
	var b strings.Builder
	for _, r := range s {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '-', r == '_', r == '.':
			b.WriteRune(r)
		default:
			b.WriteByte('-')
		}
	}
	out := strings.Trim(b.String(), "-.")
	if out == "" {
		out = "task"
	}
	if len(out) > 48 {
		out = out[:48]
	}
	return out
}

// ResultFilename names one result file with the date, commit and model the
// plan asks to keep beside the numbers.
func ResultFilename(now time.Time, commit, model string) string {
	c := safeName(commit)
	m := safeName(model)
	if strings.TrimSpace(model) == "" {
		m = "unknown"
	}
	return now.UTC().Format("2006-01-02-150405Z") + "-" + c + "-" + m + ".json"
}

// WriteResult writes result as pretty JSON under dir and returns the file path.
func WriteResult(result SuiteResult, dir string, now time.Time) (string, error) {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", err
	}
	path := filepath.Join(dir, ResultFilename(now, result.Commit, result.Model))
	data, err := json.MarshalIndent(result, "", "  ")
	if err != nil {
		return "", err
	}
	data = append(data, '\n')
	if err := os.WriteFile(path, data, 0o644); err != nil {
		return "", err
	}
	return path, nil
}

type fileSnap struct {
	data   []byte
	binary bool
}

func snapshot(root string) (map[string]fileSnap, error) {
	out := map[string]fileSnap{}
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			if d.Name() == ".git" {
				return filepath.SkipDir
			}
			return nil
		}
		if !d.Type().IsRegular() {
			return nil
		}
		rel, err := filepath.Rel(root, path)
		if err != nil {
			return err
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		out[filepath.ToSlash(rel)] = fileSnap{
			data:   data,
			binary: bytes.IndexByte(data, 0) >= 0,
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

func diffSnapshots(before, after map[string]fileSnap) DiffStats {
	keys := map[string]bool{}
	for k := range before {
		keys[k] = true
	}
	for k := range after {
		keys[k] = true
	}
	names := make([]string, 0, len(keys))
	for k := range keys {
		names = append(names, k)
	}
	sort.Strings(names)
	var stats DiffStats
	for _, name := range names {
		b, hasB := before[name]
		a, hasA := after[name]
		switch {
		case hasB && !hasA:
			stats.Files++
			if b.binary {
				stats.Removed++
			} else {
				stats.Removed += len(linesOf(b.data))
			}
		case !hasB && hasA:
			stats.Files++
			if a.binary {
				stats.Added++
			} else {
				stats.Added += len(linesOf(a.data))
			}
		case hasB && hasA:
			if bytes.Equal(b.data, a.data) {
				continue
			}
			stats.Files++
			if b.binary || a.binary {
				stats.Added++
				stats.Removed++
				continue
			}
			added, removed := lineDelta(string(b.data), string(a.data))
			stats.Added += added
			stats.Removed += removed
		}
	}
	return stats
}

func linesOf(data []byte) []string {
	s := strings.ReplaceAll(string(data), "\r\n", "\n")
	if s == "" {
		return nil
	}
	return strings.Split(strings.TrimSuffix(s, "\n"), "\n")
}

func lineDelta(before, after string) (added, removed int) {
	a := linesOf([]byte(before))
	b := linesOf([]byte(after))
	common := lcsLen(a, b)
	return len(b) - common, len(a) - common
}

func lcsLen(a, b []string) int {
	if len(a) == 0 || len(b) == 0 {
		return 0
	}
	// The fixtures this harness grades are small. A huge generated file should
	// not turn diffing into an O(n*m) hang; report it as fully changed instead.
	if len(a)*len(b) > 4_000_000 {
		return 0
	}
	prev := make([]int, len(b)+1)
	cur := make([]int, len(b)+1)
	for i := 1; i <= len(a); i++ {
		for j := 1; j <= len(b); j++ {
			switch {
			case a[i-1] == b[j-1]:
				cur[j] = prev[j-1] + 1
			case prev[j] >= cur[j-1]:
				cur[j] = prev[j]
			default:
				cur[j] = cur[j-1]
			}
		}
		prev, cur = cur, prev
	}
	return prev[len(b)]
}

func copyTree(src, dst string) error {
	info, err := os.Stat(src)
	if err != nil {
		return err
	}
	if !info.IsDir() {
		return fmt.Errorf("%s is not a directory", src)
	}
	return filepath.WalkDir(src, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(src, path)
		if err != nil {
			return err
		}
		target := filepath.Join(dst, rel)
		if d.IsDir() {
			return os.MkdirAll(target, 0o755)
		}
		if !d.Type().IsRegular() {
			return nil
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
			return err
		}
		return os.WriteFile(target, data, info.Mode().Perm())
	})
}

func truncateText(s string, limit int) string {
	r := []rune(s)
	if len(r) <= limit {
		return s
	}
	return string(r[:limit]) + "..."
}
