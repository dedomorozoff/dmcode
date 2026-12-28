package main

import (
	"bytes"
	"path/filepath"
	"strings"
	"testing"

	"github.com/dedomorozoff/dmcode/internal/eval"
)

func TestRunEvalRejectsBadArgumentsBeforeRunning(t *testing.T) {
	cases := [][]string{
		{"--output-format", "xml"},
		{"--delay", "nope"},
		{"--no-save", "extra"},
		{"--unknown-flag"},
	}
	for _, args := range cases {
		if err := runEval(args); err == nil {
			t.Errorf("runEval(%v) succeeded, want an error", args)
		}
	}
}

func TestEvalCommitPrefersExplicitCommit(t *testing.T) {
	t.Setenv("DMCODE_EVAL_COMMIT", "deadbeef")
	if got := evalCommit("evals"); got != "deadbeef" {
		t.Errorf("evalCommit = %q, want deadbeef", got)
	}
	t.Setenv("DMCODE_EVAL_COMMIT", "")
	// A directory that is not a git repo yields "unknown" rather than failing.
	if got := evalCommit(t.TempDir()); got != "unknown" {
		t.Errorf("evalCommit(non-repo) = %q, want unknown", got)
	}
}

func TestPrintEvalTextShowsMetricsAndFailures(t *testing.T) {
	res := eval.SuiteResult{
		Suite: "evals", Date: "2026-12-29T10:00:00Z", Model: "test-model", Commit: "abc1234",
		Total: 2, Passed: 1, Failed: 1,
		Tasks: []eval.TaskResult{
			{
				ID: "passing", Pass: true, Calls: 2, TotalTokens: 150, DurationMS: 1500,
				Diff: eval.DiffStats{Files: 1, Added: 3, Removed: 2}, ChecksRun: 1, ChecksPassed: 1,
			},
			{
				ID: "failing", Pass: false, Calls: 4, TotalTokens: 300, DurationMS: 2500,
				Diff: eval.DiffStats{Files: 2, Added: 10, Removed: 1}, ChecksRun: 2, ChecksPassed: 1,
				Error: "model stream failed\nsecond line",
				Checks: []eval.CheckResult{
					{Name: "go test", Command: "go test ./...", Pass: false, ExitCode: 1, Output: "FAIL\nboom"},
				},
			},
		},
	}
	var buf bytes.Buffer
	printEvalText(&buf, res)
	out := buf.String()
	for _, want := range []string{
		"suite evals  model test-model  commit abc1234  2026-12-29T10:00:00Z",
		"PASS  passing",
		"calls=2 tokens=150 time=1.5s diff=+3/-2 (1 files) checks=1/1",
		"FAIL  failing",
		"calls=4 tokens=300 time=2.5s diff=+10/-1 (2 files) checks=1/2",
		"error: model stream failed second line",
		`check "go test" failed (exit 1): FAIL boom`,
		"2 tasks: 1 passed, 1 failed",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("text output missing %q:\n%s", want, out)
		}
	}
}

func TestEvalSuiteInRepoIsDiscoverable(t *testing.T) {
	suite := filepath.Join(".", "evals")
	tasks, err := eval.Discover(suite)
	if err != nil {
		t.Fatal(err)
	}
	if len(tasks) < 3 {
		t.Fatalf("evals suite has %d tasks, want at least 3", len(tasks))
	}
	ids := map[string]bool{}
	for _, task := range tasks {
		if ids[task.ID] {
			t.Errorf("duplicate task id %q", task.ID)
		}
		ids[task.ID] = true
		if len(task.Checks) == 0 || task.Budget.MaxTurns <= 0 || task.Budget.TimeoutSeconds <= 0 {
			t.Errorf("task %s has an incomplete contract: %+v", task.ID, task)
		}
	}
}
