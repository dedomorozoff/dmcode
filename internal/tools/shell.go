package tools

import (
	"context"
	"fmt"
	"strings"
)

// RunShell runs one command line in the workspace's own shell and returns what
// it printed, output and error together.
//
// It exists so that a caller which is not the agent's tool — a hook from
// .dmcode/hooks.json is the first one — runs its command the same way
// `run_command` does: the same detected shell, the same process tree attached,
// the same kill on cancel. A second copy of that table would be a second answer
// to "what shell does this machine have", and the two would drift exactly on
// the platform nobody tests.
//
// What it deliberately does not do: the guard that refuses dangerous agent
// commands, and the file watcher that records a shell's changes for a rewind.
// A hook is the user's own line in the user's own file, not a model asking for
// something, and a hook that formats a file should not be journaled as an edit
// the agent made.
func RunShell(ctx context.Context, command, dir string) (string, error) {
	return RunShellInput(ctx, command, dir, nil)
}

// RunShellInput is RunShell with something to read on standard input: a hook's
// payload arrives that way, because a command line built out of a model's tool
// arguments is a quoting bug waiting for a filename with a space in it.
func RunShellInput(ctx context.Context, command, dir string, stdin []byte) (string, error) {
	if strings.TrimSpace(command) == "" {
		return "", fmt.Errorf("no command to run")
	}
	if dir == "" {
		dir = Root()
	}
	cmd := shellCommand(ctx, command, dir)
	if stdin != nil {
		cmd.Stdin = strings.NewReader(string(stdin))
	}
	out, err := collectOutput(cmd)
	text := string(out)
	if err != nil {
		// The output is the useful half: a hook that exits 2 to block a tool
		// says why on stderr, and the caller needs the words, not the exit
		// status alone.
		return text, err
	}
	return text, nil
}
