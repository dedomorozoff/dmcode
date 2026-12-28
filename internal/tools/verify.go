package tools

import (
	"context"
	"errors"
	"fmt"
	"os/exec"
	"strings"
	"time"

	"google.golang.org/adk/v2/agent"

	"github.com/dedomorozoff/dmcode/internal/settings"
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
// the command runs through the same sandbox, the same refusal gate, the same
// permission policy and the same deadline as run_command.
func verifyTool(ctx agent.Context, in verifyArgs) (verifyResult, error) {
	timeout := time.Duration(in.TimeoutSeconds) * time.Second
	if timeout <= 0 {
		timeout = 120 * time.Second
	}
	if timeout > 10*time.Minute {
		timeout = 10 * time.Minute
	}
	cctx := context.Background()
	if ctx != nil {
		cctx = ctx
	}
	var cmds []verify.Command
	explicit := strings.TrimSpace(in.Command) != ""
	if explicit {
		cmds = []verify.Command{{Command: strings.TrimSpace(in.Command), Kind: "explicit"}}
	} else {
		cmds = verify.Detect(Root())
		if len(cmds) == 0 {
			return verifyResult{
				OK:   true,
				Note: "no test or build-check command was detected in this project (looked for go.mod, package.json, Cargo.toml, pytest, Makefile). If the project checks itself another way, pass command explicitly.",
			}, nil
		}
	}
	// An explicit command was already checked by the permission decorator
	// around the verify tool: its class names the "command" argument. Detected
	// checks were not on the wire when the decorator ran, so they are checked
	// here through the same policy.
	return runVerifyCommands(cctx, cmds, timeout, !explicit, "verify"), nil
}

// runVerifyCommands runs each command through the same gate, sandbox, policy
// and deadline as verifyTool and totals the verdicts. Auto-verify reuses it so
// the checks after an edit and a manual verify call cannot disagree.
func runVerifyCommands(ctx context.Context, cmds []verify.Command, timeout time.Duration, checkPolicy bool, tool string) verifyResult {
	if ctx == nil {
		ctx = context.Background()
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
		if checkPolicy {
			if note := commandRefusal(ctx, tool, c.Command); note != "" {
				res.OK = false
				res.Failed++
				res.Commands = append(res.Commands, verifyCommandResult{
					Command: c.Command, Kind: c.Kind,
					Note: note,
				})
				continue
			}
		}
		r := runVerifyCommand(ctx, c, timeout)
		res.Commands = append(res.Commands, r)
		if r.OK {
			res.Passed++
		} else {
			res.Failed++
			res.OK = false
		}
	}
	return res
}

// autoVerifyAfterWrite applies the auto_verify setting after a successful
// edit. "always" runs the project's fast checks (the ones Detect marks Fast:
// go vet, lint and typecheck scripts) and returns their result; "ask" returns
// a hint naming the fast checks and tells the agent to run verify itself;
// "off", the default, and a project with no fast check return nothing. Heavy
// tests are never started here: they stay the agent's or the user's decision.
// Fast checks are not exempt from the shell policy: they are checked the same
// way a detected verify check is.
func autoVerifyAfterWrite(ctx context.Context) (*verifyResult, string) {
	st, err := settings.Load()
	if err != nil {
		return nil, ""
	}
	mode := settings.NormalizeAutoVerify(st.AutoVerify)
	if mode == settings.AutoVerifyOff {
		return nil, ""
	}
	var fast []verify.Command
	for _, c := range verify.Detect(Root()) {
		if c.Fast {
			fast = append(fast, c)
		}
	}
	if len(fast) == 0 {
		return nil, ""
	}
	if mode == settings.AutoVerifyAsk {
		names := make([]string, 0, len(fast))
		for _, c := range fast {
			names = append(names, c.Command)
		}
		return nil, "fast checks are available for this project (" + strings.Join(names, ", ") +
			"); run verify to check this edit before reporting it. Heavy tests are your call."
	}
	res := runVerifyCommands(ctx, fast, 60*time.Second, true, "auto_verify")
	return &res, ""
}

func runVerifyCommand(ctx context.Context, c verify.Command, timeout time.Duration) verifyCommandResult {
	out := verifyCommandResult{Command: c.Command, Kind: c.Kind}
	start := time.Now()
	if ctx == nil {
		ctx = context.Background()
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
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
