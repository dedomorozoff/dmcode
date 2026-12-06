// Package winterm decides whether a Windows session should move itself into
// Windows Terminal before it draws anything.
//
// The classic console is not a terminal this interface fits. It decodes the
// program's UTF-8 bytes by the console code page — 866 on a Russian Windows — so
// `█` arrives as three letters and every border is garbage, and its default font
// has neither `▸` nor `⌘`. A double-clicked dmcode.exe therefore opened a window
// in which the logo was a row of boxes. Windows Terminal is Unicode-native, comes
// with Windows 11, and needs no code page at all.
//
// The decision is separated from the act so it can be a table: what the
// environment says, not what the syscalls return, is the whole of it. `Relaunch`
// is the dozen lines of syscall around it, in winterm_windows.go.
package winterm

// Options is everything the decision is allowed to look at.
type Options struct {
	// Interactive is false for a command line that prints and exits (`-p`,
	// `--version`): a window that opens and closes by itself is worse than the
	// console the user asked from.
	Interactive bool
	// Console is true when both standard input and output are a Windows console.
	// A pipe, a file or a pty (mintty, MSYS) is not one — and a pty already
	// handles UTF-8 better than Windows Terminal would.
	Console bool
	// Getenv reads the environment.
	Getenv func(string) string
	// Wt is the path to Windows Terminal, or "" when it is not installed.
	Wt string
	// Self is the running executable's own path.
	Self string
	// Cwd is the directory the session should start in.
	Cwd string
	// Args is the command line to carry over, argv[0] included. It is the one
	// the user typed, before any flag was taken out of it, so `-s` and `-C`
	// mean the same thing in the new window.
	Args []string
}

// Decision is the answer, with the reason kept so a test can say which rule
// answered and a future debug line can print it.
type Decision struct {
	Relaunch bool
	Why      string
	Argv     []string
}

// terminalsThatSpeakUTF8 are the markers set by terminals that already decode
// UTF-8 themselves. Windows Terminal sets WT_SESSION; VS Code, iTerm2 and
// friends set TERM_PROGRAM; ConEmu and ANSICON announce themselves. Relaunching
// out of one of these would take a working window away from the user.
var terminalsThatSpeakUTF8 = []string{"TERM_PROGRAM", "WT_SESSION", "ConEmuANSI", "ANSICON"}

// Decide answers whether to hand the session to Windows Terminal.
//
// The order of the rules is the order of the reasons a user is likely to be in:
// the command line first (it may not want a terminal at all), then the console
// it was started from, then the opt-outs, because an explicit `DMCODE_NO_WT` is
// an instruction and not a fallback.
func Decide(o Options) Decision {
	no := func(why string) Decision { return Decision{Why: why} }
	if !o.Interactive {
		return no("the command line prints its answer and exits")
	}
	if !o.Console {
		return no("standard input and output are not a Windows console")
	}
	if o.Getenv("DMCODE_NO_WT") != "" {
		return no("DMCODE_NO_WT is set")
	}
	for _, name := range terminalsThatSpeakUTF8 {
		if o.Getenv(name) != "" {
			return no("already in a terminal that speaks UTF-8 (" + name + ")")
		}
	}
	if o.Getenv("DMCODE_RELAUNCHED") != "" {
		// The marker is set on the child. Without this rule a Windows Terminal
		// that fails to set WT_SESSION — an older build, a stripped environment —
		// would be handed the session again, and again.
		return no("this session was already moved once")
	}
	if o.Wt == "" {
		return no("Windows Terminal is not installed")
	}
	if o.Self == "" || o.Cwd == "" || len(o.Args) == 0 {
		return no("the executable or the working directory is unknown")
	}
	// wt takes its own options up to the first token that is not one, and that
	// token is the command line to run — so the executable comes first and the
	// user's arguments follow it untouched, `-C ~/app` included.
	argv := []string{o.Wt, "-d", o.Cwd, o.Self}
	argv = append(argv, o.Args[1:]...)
	return Decision{Relaunch: true, Argv: argv, Why: "the classic console cannot draw this interface"}
}
