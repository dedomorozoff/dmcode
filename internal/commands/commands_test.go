package commands_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/dedomorozoff/dmcode/internal/commands"
)

func write(t *testing.T, path, body string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestTheIDIsTheFileName(t *testing.T) {
	root := t.TempDir()
	write(t, filepath.Join(root, ".dmcode", "commands", "review.md"), "---\ndescription: Review\n---\nReview it.\n")
	c := commands.DiscoverIn(root, t.TempDir(), t.TempDir())
	if got := c.IDs(); len(got) != 1 || got[0] != "review" {
		t.Fatalf("ids = %v, want [review]", got)
	}
	if c.Commands[0].Description != "Review" {
		t.Errorf("description = %q", c.Commands[0].Description)
	}
}

func TestTheProjectOverridesTheGlobalFolder(t *testing.T) {
	root, home := t.TempDir(), t.TempDir()
	write(t, filepath.Join(home, ".claude", "commands", "review.md"), "Global body.\n")
	write(t, filepath.Join(root, ".dmcode", "commands", "review.md"), "Project body.\n")
	c := commands.DiscoverIn(root, home, t.TempDir())
	if len(c.Commands) != 1 {
		t.Fatalf("commands = %v, want one (the project's)", c.IDs())
	}
	if !strings.Contains(c.Commands[0].Body, "Project") {
		t.Errorf("body = %q, want the project's", c.Commands[0].Body)
	}
}

func TestTheOtherLayoutsAreRead(t *testing.T) {
	root := t.TempDir()
	write(t, filepath.Join(root, ".opencode", "commands", "ship.md"), "Ship it.\n")
	write(t, filepath.Join(root, ".claude", "commands", "triage.md"), "Triage it.\n")
	c := commands.DiscoverIn(root, t.TempDir(), t.TempDir())
	got := strings.Join(c.IDs(), ",")
	if got != "ship,triage" {
		t.Errorf("ids = %s, want ship,triage", got)
	}
}

func TestACommandWithNoBodyIsReported(t *testing.T) {
	root := t.TempDir()
	p := filepath.Join(root, ".dmcode", "commands", "empty.md")
	write(t, p, "---\ndescription: nothing\n---\n")
	c := commands.DiscoverIn(root, t.TempDir(), t.TempDir())
	if len(c.Commands) != 0 {
		t.Errorf("a command with no prompt loaded: %v", c.IDs())
	}
	if len(c.Notes) != 1 || !strings.Contains(c.Notes[0], "empty.md") {
		t.Errorf("notes = %v, want one naming the file", c.Notes)
	}
}

// ---------------------------------------------------------------------------
// Expansion
// ---------------------------------------------------------------------------

func TestArguments(t *testing.T) {
	c := commands.Command{ID: "r", Body: "Check $1 and $2, then $ARGUMENTS."}
	got, _, err := c.Expand(context.Background(), "a.go b.go the rest", commands.Env{})
	if err != nil {
		t.Fatal(err)
	}
	want := "Check a.go and b.go, then a.go b.go the rest."
	if strings.TrimSpace(got) != want {
		t.Errorf("expanded = %q, want %q", got, want)
	}
}

func TestAMissingPositionalIsEmpty(t *testing.T) {
	c := commands.Command{Body: "[$3]"}
	got, _, err := c.Expand(context.Background(), "only", commands.Env{})
	if err != nil {
		t.Fatal(err)
	}
	if strings.TrimSpace(got) != "[]" {
		t.Errorf("expanded = %q, want []", got)
	}
}

func TestADollarThatIsNotAnArgumentIsLeftAlone(t *testing.T) {
	c := commands.Command{Body: "cost is $HOME and $PATH, not a variable here"}
	got, _, err := c.Expand(context.Background(), "", commands.Env{})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(got, "$HOME") || !strings.Contains(got, "$PATH") {
		t.Errorf("expanded = %q, a prompt's own dollars were eaten", got)
	}
}

func TestAFileIsInlinedThroughTheCallersReader(t *testing.T) {
	c := commands.Command{Body: "Read @src/a.go and say."}
	var asked string
	got, notes, err := c.Expand(context.Background(), "", commands.Env{
		ReadFile: func(p string) ([]byte, error) {
			asked = p
			return []byte("package a\n"), nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if asked != "src/a.go" {
		t.Errorf("read %q, want src/a.go", asked)
	}
	if !strings.Contains(got, "package a") {
		t.Errorf("expanded = %q, the file did not arrive", got)
	}
	if len(notes) != 0 {
		t.Errorf("notes = %v, want none", notes)
	}
}

func TestAnAddressIsNotAFile(t *testing.T) {
	c := commands.Command{Body: "mail user@example.com about @real.txt"}
	env := commands.Env{ReadFile: func(p string) ([]byte, error) { return []byte("[" + p + "]"), nil }}
	got, _, err := c.Expand(context.Background(), "", env)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(got, "user@example.com") {
		t.Errorf("an email address was treated as a file: %q", got)
	}
	if !strings.Contains(got, "[real.txt]") {
		t.Errorf("the file was not inlined: %q", got)
	}
}

func TestAFileThatCannotBeReadIsANote(t *testing.T) {
	// One missing path must not lose the whole command: the prompt still has
	// the instruction, and the note says what was not there.
	c := commands.Command{Body: "Read @gone.txt and answer."}
	got, notes, err := c.Expand(context.Background(), "", commands.Env{
		ReadFile: func(string) ([]byte, error) { return nil, errors.New("no such file") },
	})
	if err != nil {
		t.Fatalf("a missing file failed the whole command: %v", err)
	}
	if len(notes) != 1 || !strings.Contains(notes[0], "gone.txt") {
		t.Errorf("notes = %v, want one naming the file", notes)
	}
	if !strings.Contains(got, "Read") {
		t.Errorf("the prompt was lost: %q", got)
	}
}

func TestShellRunsOnlyWhenTheAuthorSaidSo(t *testing.T) {
	// The acceptance from the plan, and the whole safety story: a command file
	// is shared, so a substitution that executes has to be asked for by name.
	c := commands.Command{Body: "Diff: !`git diff`"}
	_, _, err := c.Expand(context.Background(), "", commands.Env{
		Run: func(context.Context, string) (string, error) { return "SHOULD NOT RUN", nil },
	})
	if err == nil {
		t.Fatal("a shell substitution ran without allowed-tools")
	}
	if !strings.Contains(err.Error(), "allowed-tools") {
		t.Errorf("err = %v, want one saying what to add", err)
	}
}

func TestShellRunsWhenAllowed(t *testing.T) {
	c := commands.Command{Body: "Diff: !`git diff`!", AllowedTools: []string{"run_command"}}
	var ran string
	got, notes, err := c.Expand(context.Background(), "", commands.Env{
		Run: func(_ context.Context, cmd string) (string, error) {
			ran = cmd
			return "a.go | 2 +-", nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if ran != "git diff" {
		t.Errorf("ran %q, want git diff", ran)
	}
	if !strings.Contains(got, "a.go | 2 +-") {
		t.Errorf("the output did not arrive: %q", got)
	}
	if len(notes) != 1 {
		t.Errorf("notes = %v, want one saying what ran", notes)
	}
}

func TestTheArgumentsCannotExecuteAnything(t *testing.T) {
	// The order of substitution is the defence: the shell and file passes run
	// over the body, and only then do the user's words go in. A prompt that
	// types a backtick must stay text.
	c := commands.Command{Body: "Ask about $ARGUMENTS", AllowedTools: []string{"run_command"}}
	var ran []string
	got, _, err := c.Expand(context.Background(), "please !`rm -rf /` now", commands.Env{
		Run: func(_ context.Context, cmd string) (string, error) {
			ran = append(ran, cmd)
			return "", nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(ran) != 0 {
		t.Fatalf("the user's words were executed: %v", ran)
	}
	if !strings.Contains(got, "rm -rf") {
		t.Errorf("the words were not passed through: %q", got)
	}
}

func TestAllowedToolsAcceptsBothShapes(t *testing.T) {
	root := t.TempDir()
	write(t, filepath.Join(root, ".dmcode", "commands", "a.md"), "---\nallowed-tools: read_file, grep\n---\nbody\n")
	write(t, filepath.Join(root, ".dmcode", "commands", "b.md"), "---\nallowed-tools:\n  - read_file\n  - run_command\n---\nbody\n")
	c := commands.DiscoverIn(root, t.TempDir(), t.TempDir())
	a, _ := c.ByID("a")
	if !a.Allows("grep") || a.Allows("run_command") {
		t.Errorf("a: tools = %v", a.AllowedTools)
	}
	b, _ := c.ByID("b")
	if !b.Allows("run_command") {
		t.Errorf("b: tools = %v", b.AllowedTools)
	}
}
