package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/dedomorozoff/dmcode/internal/eval"
)

// runEval implements "dmcode eval": run the suite's fixture tasks through the
// headless binary, grade each one and record the numbers. It is a subcommand
// rather than flags on the main command so a script can ask for JSON without
// colliding with the interactive session flags.
func runEval(args []string) error {
	fs := flag.NewFlagSet("dmcode eval", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	suite := fs.String("suite", "evals", "suite directory containing tasks/")
	format := fs.String("output-format", "text", "text or json")
	taskID := fs.String("task", "", "run only this task id")
	resultDir := fs.String("result-dir", "", "directory for the result JSON (default <suite>/results)")
	noSave := fs.Bool("no-save", false, "do not write a result file")
	binary := fs.String("binary", "", "dmcode binary to run (default: this executable)")
	keep := fs.Bool("keep-work", false, "keep temporary task workspaces for inspection")
	delay := fs.Duration("delay", 0, "pause between tasks, e.g. 75s, for a rate-limited endpoint")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() > 0 {
		return fmt.Errorf("eval: unexpected arguments: %s", strings.Join(fs.Args(), " "))
	}
	switch *format {
	case "text", "json":
	default:
		return fmt.Errorf("eval: unknown output format %q (use text or json)", *format)
	}
	dir := *resultDir
	if *noSave {
		dir = ""
	} else if dir == "" {
		dir = filepath.Join(*suite, "results")
	}
	res, err := eval.RunSuite(context.Background(), *suite, eval.Options{
		Binary:    *binary,
		ResultDir: dir,
		Commit:    evalCommit(*suite),
		TaskID:    *taskID,
		KeepWork:  *keep,
		Delay:     *delay,
	})
	if err != nil {
		return err
	}
	if *format == "json" {
		enc := json.NewEncoder(os.Stdout)
		enc.SetIndent("", "  ")
		if err := enc.Encode(res); err != nil {
			return err
		}
	} else {
		printEvalText(os.Stdout, res)
	}
	if res.ResultFile != "" {
		fmt.Fprintf(os.Stderr, "dmcode: eval result saved to %s\n", res.ResultFile)
	}
	if res.Failed > 0 {
		return fmt.Errorf("%d of %d eval tasks failed", res.Failed, res.Total)
	}
	return nil
}

func evalCommit(suiteDir string) string {
	if c := strings.TrimSpace(os.Getenv("DMCODE_EVAL_COMMIT")); c != "" {
		return c
	}
	cmd := exec.Command("git", "-C", suiteDir, "rev-parse", "--short", "HEAD")
	out, err := cmd.Output()
	if err != nil {
		return "unknown"
	}
	if c := strings.TrimSpace(string(out)); c != "" {
		return c
	}
	return "unknown"
}

func printEvalText(w io.Writer, res eval.SuiteResult) {
	model := res.Model
	if model == "" {
		model = "unknown"
	}
	fmt.Fprintf(w, "suite %s  model %s  commit %s  %s\n", res.Suite, model, res.Commit, res.Date)
	for _, t := range res.Tasks {
		status := "FAIL"
		if t.Pass {
			status = "PASS"
		}
		fmt.Fprintf(w, "%s  %-28s calls=%d tokens=%d time=%.1fs diff=+%d/-%d (%d files) checks=%d/%d\n",
			status, t.ID, t.Calls, t.TotalTokens, float64(t.DurationMS)/1000.0,
			t.Diff.Added, t.Diff.Removed, t.Diff.Files, t.ChecksPassed, t.ChecksRun)
		if t.Error != "" {
			fmt.Fprintf(w, "      error: %s\n", oneLine(t.Error))
		}
		for _, c := range t.Checks {
			if c.Pass {
				continue
			}
			fmt.Fprintf(w, "      check %q failed (exit %d): %s\n", c.Name, c.ExitCode, oneLine(c.Output))
		}
	}
	fmt.Fprintf(w, "%d tasks: %d passed, %d failed\n", res.Total, res.Passed, res.Failed)
}

func oneLine(s string) string {
	s = strings.Join(strings.Fields(strings.TrimSpace(s)), " ")
	r := []rune(s)
	if len(r) > 300 {
		return string(r[:300]) + "..."
	}
	return s
}
