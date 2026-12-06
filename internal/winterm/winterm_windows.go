//go:build windows

package winterm

import (
	"fmt"
	"os"
	"os/exec"
	"syscall"

	"golang.org/x/sys/windows"
)

// utf8CP is CP_UTF8. x/sys/windows names the console functions but not this
// value.
const utf8CP = 65001

// Relaunch hands this session to Windows Terminal, and reports whether it did.
//
// The parent leaves immediately: the console it was started from is either a
// shell that gets its prompt back, or the window Explorer opened for a
// double-click, which closes with the process. Nothing is printed on the way
// out — the interface is about to appear in another window, and a line that
// flashes for a millisecond in a closing console is noise, not information.
//
// A failure to start Windows Terminal is not fatal: the session stays in the
// console it has, which is the old behaviour plus a note about why.
func Relaunch(args []string, interactive bool) bool {
	d := Decide(Options{
		Interactive: interactive,
		Console:     isConsole(),
		Getenv:      os.Getenv,
		Wt:          findWt(),
		Self:        selfPath(),
		Cwd:         cwd(),
		Args:        args,
	})
	if !d.Relaunch {
		return false
	}
	if err := spawn(d.Argv); err != nil {
		fmt.Fprintf(os.Stderr, "dmcode: cannot open Windows Terminal (%v); staying in this console\n", err)
		return false
	}
	return true
}

// UTF8Console tells the console to read this program's output as UTF-8, and
// returns the function that puts back the code page it found.
//
// This is the fallback path — Windows Terminal, and a pty, are UTF-8 already.
// A classic console decodes each byte by its code page (866 on a Russian
// Windows, 437 on an English one), so the block glyphs of the logo arrive as two
// or three letters each. The code page belongs to the window and not to the
// process, so it is restored: a session that leaves the shell behind in cp65001
// would garble the next legacy program the user runs there.
func UTF8Console() func() {
	out, err := windows.GetConsoleOutputCP()
	if err != nil || out == utf8CP {
		return func() {}
	}
	in, err := windows.GetConsoleCP()
	if err != nil {
		in = out
	}
	// Both halves: output is what the glyphs need, input is what a pasted
	// non-ASCII prompt needs, and `chcp 65001` sets both for the same reason.
	_ = windows.SetConsoleOutputCP(utf8CP)
	_ = windows.SetConsoleCP(utf8CP)
	return func() {
		_ = windows.SetConsoleOutputCP(out)
		_ = windows.SetConsoleCP(in)
	}
}

// isConsole reports whether standard input and output are both a console.
//
// ConPTY counts: it is a console, only its host is a terminal. That is what
// makes WT_SESSION, and not this check, the thing that says "already there".
func isConsole() bool {
	var mode uint32
	if err := windows.GetConsoleMode(windows.Handle(os.Stdin.Fd()), &mode); err != nil {
		return false
	}
	if err := windows.GetConsoleMode(windows.Handle(os.Stdout.Fd()), &mode); err != nil {
		return false
	}
	return true
}

// findWt locates Windows Terminal.
//
// The app-execution alias is on PATH on every normal install, which is why the
// lookup is a LookPath and not a search of WindowsApps: the package directory's
// name carries a version and a hash.
func findWt() string {
	if p, err := exec.LookPath("wt.exe"); err == nil {
		return p
	}
	return ""
}

func selfPath() string {
	p, err := os.Executable()
	if err != nil {
		return ""
	}
	return p
}

func cwd() string {
	p, err := os.Getwd()
	if err != nil {
		return ""
	}
	return p
}

// spawn starts Windows Terminal detached from this process, so it outlives the
// console the session was started from.
// launchAttr is the creation attributes the launcher is started with, and it is
// a named function because one field in it is a trap: HideWindow must stay
// false, and the reason is measured rather than stylistic.
//
// HideWindow sets STARTF_USESHOWWINDOW with SW_HIDE, and the first ShowWindow
// call of a process ignores its own argument in favour of that value. Windows
// Terminal is one of the processes we may be *starting* — the first launch of a
// session is the terminal itself, not a hand-off to an existing one — so its
// window is created hidden and never shown. Because Windows Terminal is
// single-instance, every later launch then forwards its tab into that invisible
// window: the user double-clicks dmcode, the old console closes as designed, and
// nothing appears. Measured on 1.25: with HideWindow every top-level window of
// the process reported IsWindowVisible == false, and dropping it made the same
// spawn produce a window with a handle and a title.
//
// Nothing is flashed by leaving it false: Windows Terminal is a GUI application,
// so it draws no console of its own, and DETACHED_PROCESS already severs the
// child from this console.
func launchAttr() *syscall.SysProcAttr {
	return &syscall.SysProcAttr{CreationFlags: windows.DETACHED_PROCESS}
}

func spawn(argv []string) error {
	cmd := exec.Command(argv[0], argv[1:]...)
	cmd.Env = append(os.Environ(), "DMCODE_RELAUNCHED=1")
	cmd.SysProcAttr = launchAttr()
	if err := cmd.Start(); err != nil {
		return err
	}
	return cmd.Process.Release()
}
