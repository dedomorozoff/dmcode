package commands

import (
	"context"
	"fmt"
	"strings"
)

// MaxFile is how much of an `@path` is inlined. A command that pulls a whole
// log into the prompt is a command that spends the context window it was meant
// to save, and the limit is the same 256 KB a page of read_file is capped at.
const MaxFile = 256 * 1024

// Env is what an expansion needs from the world. Both halves are injected
// because both touch the disk or a process: a test expands a command with a
// map, and the real caller passes the workspace boundary and the permission
// check the tools already use.
type Env struct {
	// ReadFile resolves and reads a path for `@path`. It is the caller's
	// boundary, not this package's: a command must not be a way out of the
	// workspace.
	ReadFile func(path string) ([]byte, error)
	// Run executes `!`cmd``. It is only called when the command's frontmatter
	// named run_command, and it is the caller's job to put the permission rules
	// in front of it.
	Run func(ctx context.Context, command string) (string, error)
}

// Expand fills a command's body in and returns the prompt plus notes about what
// was cut short.
//
// The order is deliberate: the shell and file substitutions run over the body
// **before** the arguments are inserted, so that a word the user typed can
// never become a command to execute. `$ARGUMENTS` is the user's text; `!`cmd“
// is the author's.
func (c Command) Expand(ctx context.Context, args string, env Env) (string, []string, error) {
	body, notes, err := expandShell(ctx, c, env)
	if err != nil {
		return "", nil, err
	}
	body, fileNotes, err := expandFiles(body, env)
	if err != nil {
		return "", nil, err
	}
	notes = append(notes, fileNotes...)
	return expandArgs(body, args), notes, nil
}

// expandShell replaces every !`cmd`.
func expandShell(ctx context.Context, c Command, env Env) (string, []string, error) {
	if !strings.Contains(c.Body, "!`") {
		return c.Body, nil, nil
	}
	// The gate is the whole safety story of this feature: a command file is
	// shared, and a substitution that executes has to be something its author
	// asked for by name — in the same list Claude's commands use.
	if !c.Allows("run_command") {
		return "", nil, fmt.Errorf("the command uses !`…`, but its frontmatter does not list run_command in allowed-tools — add `allowed-tools: run_command` if you mean it")
	}
	if env.Run == nil {
		return "", nil, fmt.Errorf("the command uses !`…`, and this session cannot run commands for it")
	}
	var notes []string
	var out strings.Builder
	rest := c.Body
	for {
		start := strings.Index(rest, "!`")
		if start < 0 {
			out.WriteString(rest)
			break
		}
		end := strings.Index(rest[start+2:], "`")
		if end < 0 {
			// An unclosed backtick is prose, not a broken command: a prompt
			// that says "!`" and never closes it must not fail the whole file.
			out.WriteString(rest)
			break
		}
		cmd := rest[start+2 : start+2+end]
		out.WriteString(rest[:start])
		text, err := env.Run(ctx, cmd)
		if err != nil {
			return "", nil, fmt.Errorf("!`%s`: %w", cmd, err)
		}
		text = strings.TrimRight(text, "\n")
		out.WriteString(text)
		notes = append(notes, fmt.Sprintf("ran %q", strings.TrimSpace(cmd)))
		rest = rest[start+2+end+1:]
	}
	return out.String(), notes, nil
}

// expandFiles replaces every @path that starts a word.
//
// A word is what follows a space or the start of a line, so `user@example.com`
// is an address and not a file, and a path with a space in it is written
// `@'my file.txt'` — the quoted form is stripped, because the alternative is a
// rule nobody remembers.
func expandFiles(body string, env Env) (string, []string, error) {
	if !strings.Contains(body, "@") {
		return body, nil, nil
	}
	if env.ReadFile == nil {
		return body, nil, nil
	}
	var notes []string
	var out strings.Builder
	for _, line := range strings.Split(body, "\n") {
		if out.Len() > 0 {
			out.WriteString("\n")
		}
		fields := strings.Fields(line)
		if len(fields) == 0 {
			out.WriteString(line)
			continue
		}
		replaced := line
		for _, f := range fields {
			if !strings.HasPrefix(f, "@") || len(f) < 2 {
				continue
			}
			path := strings.TrimSuffix(strings.TrimPrefix(f, "@"), ",")
			path = strings.Trim(path, `'"`)
			if path == "" || strings.Contains(path, "@") {
				continue
			}
			data, err := env.ReadFile(path)
			if err != nil {
				notes = append(notes, fmt.Sprintf("@%s: %v", path, err))
				continue
			}
			text := string(data)
			if len(text) > MaxFile {
				text = text[:MaxFile]
				notes = append(notes, fmt.Sprintf("@%s: cut at %d KB", path, MaxFile/1024))
			}
			replaced = strings.Replace(replaced, f, text, 1)
		}
		out.WriteString(replaced)
	}
	return out.String(), notes, nil
}

// expandArgs is the last step: the user's words go in, and nothing in them is
// interpreted.
func expandArgs(body, args string) string {
	args = strings.TrimSpace(args)
	out := strings.ReplaceAll(body, "$ARGUMENTS", args)
	words := strings.Fields(args)
	for i := 9; i >= 1; i-- {
		token := fmt.Sprintf("$%d", i)
		value := ""
		if i <= len(words) {
			value = words[i-1]
		}
		out = strings.ReplaceAll(out, token, value)
	}
	return strings.TrimSpace(out) + "\n"
}
