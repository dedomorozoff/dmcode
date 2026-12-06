package winterm

// winterm_test.go — the decision, as a table.
//
// The syscalls are not tested here and do not need to be: isConsole, findWt and
// spawn are one call each, and what decides a user's session is the combination
// of what the environment says. That combination is what this file pins, because
// every one of the rules exists for a case somebody will hit: a pipe, an alias
// that is not installed, a terminal that is already good, and the loop that
// would happen if the child were handed the session again.

import (
	"reflect"
	"strings"
	"testing"
)

const (
	wt   = `C:\Users\alex\AppData\Local\Microsoft\WindowsApps\wt.exe`
	self = `C:\Tools\dmcode\dmcode.exe`
	work = `C:\work\myapp`
)

// env is a Getenv over a map, with the markers the tests do not set left empty.
func env(m map[string]string) func(string) string {
	return func(k string) string { return m[k] }
}

func ready() Options {
	return Options{
		Interactive: true,
		Console:     true,
		Getenv:      env(nil),
		Wt:          wt,
		Self:        self,
		Cwd:         work,
		Args:        []string{self, "-C", work},
	}
}

// TestAClassicConsoleIsHandedToWindowsTerminal is the feature: a console that
// cannot draw this interface is left for one that can, and the command line is
// carried over whole.
func TestAClassicConsoleIsHandedToWindowsTerminal(t *testing.T) {
	d := Decide(ready())
	if !d.Relaunch {
		t.Fatalf("no relaunch in a classic console: %s", d.Why)
	}
	want := []string{wt, "-d", work, self, "-C", work}
	if !reflect.DeepEqual(d.Argv, want) {
		t.Errorf("argv = %q, want %q", d.Argv, want)
	}
	if !strings.Contains(d.Why, "classic console") {
		t.Errorf("why = %q, want it to name the reason", d.Why)
	}
}

// TestTheArgumentsTheUserTypedAreTheArgumentsThatArrive: the session moves
// itself, so `-s`, `-C` and a prompt with spaces in it must land in the new
// window exactly as they were typed. A relaunch that re-serialised them through
// a shell would need quoting rules, and a quoting bug is a session that starts
// somewhere else.
func TestTheArgumentsTheUserTypedAreTheArgumentsThatArrive(t *testing.T) {
	o := ready()
	o.Args = []string{self, "-s", "-C", `C:\my projects\app`, "editor"}
	d := Decide(o)
	if !d.Relaunch {
		t.Fatalf("no relaunch: %s", d.Why)
	}
	tail := d.Argv[4:]
	if !reflect.DeepEqual(tail, o.Args[1:]) {
		t.Errorf("carried %q, want %q", tail, o.Args[1:])
	}
}

// TestOnlyAConsoleIsRelaunched: a pipe is not a terminal, and a pty (mintty,
// MSYS) is a better one than Windows Terminal would be. Either way the program
// stays where it is.
func TestOnlyAConsoleIsRelaunched(t *testing.T) {
	o := ready()
	o.Console = false
	if d := Decide(o); d.Relaunch {
		t.Errorf("relaunched out of a pipe or a pty: %q", d.Argv)
	}
}

// TestACommandThatPrintsAndExitsStaysPut: `-p` writes its answer to stdout and
// may be piped; `--version` prints a line. A window that opens and closes by
// itself would eat the answer and the exit code would come from the launcher.
func TestACommandThatPrintsAndExitsStaysPut(t *testing.T) {
	o := ready()
	o.Interactive = false
	if d := Decide(o); d.Relaunch {
		t.Errorf("relaunched a headless run: %q", d.Argv)
	}
}

// TestATerminalThatAlreadySpeaksUTF8IsLeftAlone: relaunching out of Windows
// Terminal, VS Code, ConEmu or an ANSICON console would take a working window
// away from the user — and out of Windows Terminal it would open a second one
// on every start.
func TestATerminalThatAlreadySpeaksUTF8IsLeftAlone(t *testing.T) {
	for _, name := range terminalsThatSpeakUTF8 {
		o := ready()
		o.Getenv = env(map[string]string{name: "1"})
		d := Decide(o)
		if d.Relaunch {
			t.Errorf("relaunched despite %s", name)
			continue
		}
		if !strings.Contains(d.Why, name) {
			t.Errorf("why = %q, want it to name %s", d.Why, name)
		}
	}
}

// TestTheOptOutIsObeyed: whoever set DMCODE_NO_WT asked for the console it has,
// and a rule that only applied inside Windows Terminal would be no rule at all.
func TestTheOptOutIsObeyed(t *testing.T) {
	o := ready()
	o.Getenv = env(map[string]string{"DMCODE_NO_WT": "1"})
	d := Decide(o)
	if d.Relaunch {
		t.Fatalf("relaunched despite DMCODE_NO_WT: %q", d.Argv)
	}
	if !strings.Contains(d.Why, "DMCODE_NO_WT") {
		t.Errorf("why = %q, want it to name the opt-out", d.Why)
	}
}

// TestAMoveHappensOnce is the loop guard: the marker is set on the child, and a
// Windows Terminal that did not set WT_SESSION — an older build, a stripped
// environment — must not be handed the session again.
func TestAMoveHappensOnce(t *testing.T) {
	o := ready()
	o.Getenv = env(map[string]string{"DMCODE_RELAUNCHED": "1"})
	if d := Decide(o); d.Relaunch {
		t.Errorf("moved a session that had already been moved: %q", d.Argv)
	}
}

// TestWithoutWindowsTerminalTheConsoleIsKept: `wt.exe` is an app-execution alias
// and it is possible to have none — Windows 10 before the install, an LTSC
// image, a machine where the alias was removed. Then the session runs where it
// is, with the code page as its only fix.
func TestWithoutWindowsTerminalTheConsoleIsKept(t *testing.T) {
	o := ready()
	o.Wt = ""
	d := Decide(o)
	if d.Relaunch {
		t.Fatalf("relaunched without Windows Terminal: %q", d.Argv)
	}
	if !strings.Contains(d.Why, "not installed") {
		t.Errorf("why = %q, want it to name the missing installer", d.Why)
	}
}

// TestAnUnknownExecutableIsNotRelaunched: os.Executable can fail, and `go run`
// hands out a temp path that is deleted under it. A relaunch with either would
// open a window that reports the failure to nobody.
func TestAnUnknownExecutableIsNotRelaunched(t *testing.T) {
	o := ready()
	o.Self = ""
	if d := Decide(o); d.Relaunch {
		t.Errorf("relaunched an unknown executable: %q", d.Argv)
	}
}

// TestEveryRefusalSaysWhy keeps the reasons readable: the field is what a debug
// line or a future status message will print, and an empty string would make a
// refusal indistinguishable from a decision nobody made.
func TestEveryRefusalSaysWhy(t *testing.T) {
	cases := []Options{
		func() Options { o := ready(); o.Interactive = false; return o }(),
		func() Options { o := ready(); o.Console = false; return o }(),
		func() Options { o := ready(); o.Wt = ""; return o }(),
		func() Options { o := ready(); o.Self = ""; return o }(),
		func() Options { o := ready(); o.Cwd = ""; return o }(),
		func() Options { o := ready(); o.Args = nil; return o }(),
		func() Options { o := ready(); o.Getenv = env(map[string]string{"DMCODE_NO_WT": "1"}); return o }(),
		func() Options { o := ready(); o.Getenv = env(map[string]string{"WT_SESSION": "x"}); return o }(),
	}
	for i, o := range cases {
		d := Decide(o)
		if d.Relaunch {
			t.Errorf("case %d relaunched", i)
			continue
		}
		if strings.TrimSpace(d.Why) == "" {
			t.Errorf("case %d refused without a reason", i)
		}
	}
}
