package tools

import (
	"context"
	"errors"
	"fmt"
	"os/exec"
	"strings"
	"time"

	"google.golang.org/adk/v2/agent"

	"github.com/dedomorozoff/dmcode/internal/verify"
)

type verifyArgs struct {
	// Command names one check to run. Empty means the project's detected
	// checks, run in order.
	Command        string `json:"command,omitempty" jsonschema:"One check to run, or leave it out to run the project's detected tests, in order. Prefer leaving it out first: the project knows its own build files."`
	TimeoutSeconds int    `json:"timeout_seconds,omitempty" jsonschema:"How long to let each check run, in seconds. Default 120, at most 600."`
}

type verifyCommandResult struct {
	Command      string `json:"command"`
	Kind         string `json:"kind,omitempty"`
	OK           bool   `json:"ok"`
	ExitCode     int    `json:"exit_code,omitempty"`
	DurationMS   int64  `json:"duration_ms"`
	ErrorExcerpt string `json:"error_excerpt,omitempty"`
	Output       string `json:"output,omitempty"`
	Note         string `json:"note,omitempty"`
}

type verifyResult struct {
	OK       bool                  `json:"ok"`
	Passed   int                   `json:"passed"`
	Failed   int                   `json:"failed"`
	Commands []verifyCommandResult `json:"commands,omitempty"`
	Note     string                `json:"note,omitempty"`
}

// verifyTool runs the checks the project declares — or one command the agent
// names — and reports what happened in the shape the transcript draws: passed,
// failed, exit code, duration and an error excerpt. It is not a second shell:
// the command runs through the same sandbox, the same refusal gate and the
// same deadline as run_command.
func verifyTool(_ agent.Context, in verifyArgs) (verifyResult, error) {
	timeout := time.Duration(in.TimeoutSeconds) * time.Second
	if timeout <= 0 {
		timeout = 120 * time.Second
	}
	if timeout > 10*time.Minute {
		timeout = 10 * time.Minute
	}
	var cmds []verify.Command
	if c := strings.TrimSpace(in.Command); c != "" {
		cmds = []verify.Command{{Command: c, Kind: "explicit"}}
	} else {
		cmds = verify.Detect(Root())
		if len(cmds) == 0 {
			return verifyResult{
				OK:   true,
				Note: "no test or build-check command was detected in this project (looked for go.mod, package.json, Cargo.toml, pytest, Makefile). If the project checks itself another way, pass command explicitly.",
			}, nil
		}
	}
	res := verifyResult{OK: true}
	for _, c := range cmds {
		if r, ok := refuseCommand(c.Command); ok {
			res.OK = false
			res.Failed++
			res.Commands = append(res.Commands, verifyCommandResult{
				Command: c.Command, Kind: c.Kind,
				Note: fmt.Sprintf("dmcode will not run this: %s - %s", r.what, r.instead),
			})
			continue
		}
		r := runVerifyCommand(c, timeout)
		res.Commands = append(res.Commands, r)
		if r.OK {
			res.Passed++
		} else {
			res.Failed++
			res.OK = false
		}
	}
	return res, nil
}

func runVerifyCommand(c verify.Command, timeout time.Duration) verifyCommandResult {
	out := verifyCommandResult{Command: c.Command, Kind: c.Kind}
	start := time.Now()
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	cmd, sbStatus := shellCommandWithStatus(ctx, c.Command, Root())
	raw, err := collectOutput(cmd)
	out.DurationMS = time.Since(start).Milliseconds()
	out.Output = truncate(string(raw), 6000)
	if note := sbStatus.Note(); note != "" {
		out.Note = note
	}
	switch {
	case ctx.Err() == context.DeadlineExceeded:
		out.Note = strings.TrimSpace(out.Note + " check timed out after " + timeout.String())
		out.ErrorExcerpt = verify.Excerpt(string(raw)+"\n[timed out]", 1200)
	case err != nil:
		var ee *exec.ExitError
		if errors.As(err, &ee) {
			out.ExitCode = ee.ExitCode()
		} else {
			out.ExitCode = 1
		}
		out.ErrorExcerpt = verify.Excerpt(string(raw), 1200)
		if strings.TrimSpace(out.ErrorExcerpt) == "" {
			out.ErrorExcerpt = err.Error()
		}
	default:
		out.OK = true
	}
	return out
}
