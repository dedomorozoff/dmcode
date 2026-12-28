// dmcode — coding agent built on google/adk-go.
//
// The wiring lives in the internal packages: config owns the endpoint and the
// .env file, discover finds the providers the session can run on, llm speaks
// the OpenAI chat wire and pools endpoints for failover, agent assembles the
// coding agent, tools implements its instruments, and ui is the terminal
// interface. This file only chains them together.
package main

import (
	"bufio"
	"context"
	"errors"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"slices"
	"strings"
	"sync"

	tea "charm.land/bubbletea/v2"

	dmagent "github.com/dedomorozoff/dmcode/internal/agent"
	"github.com/dedomorozoff/dmcode/internal/ask"
	"github.com/dedomorozoff/dmcode/internal/audit"
	"github.com/dedomorozoff/dmcode/internal/budget"
	"github.com/dedomorozoff/dmcode/internal/commands"
	"github.com/dedomorozoff/dmcode/internal/config"
	"github.com/dedomorozoff/dmcode/internal/discover"
	"github.com/dedomorozoff/dmcode/internal/editor/editor"
	"github.com/dedomorozoff/dmcode/internal/hooks"
	"github.com/dedomorozoff/dmcode/internal/host"
	"github.com/dedomorozoff/dmcode/internal/i18n"
	"github.com/dedomorozoff/dmcode/internal/llm"
	"github.com/dedomorozoff/dmcode/internal/lspmgr"
	dmmcp "github.com/dedomorozoff/dmcode/internal/mcp"
	"github.com/dedomorozoff/dmcode/internal/memsession"
	"github.com/dedomorozoff/dmcode/internal/perm"
	"github.com/dedomorozoff/dmcode/internal/redact"
	"github.com/dedomorozoff/dmcode/internal/sandbox"
	"github.com/dedomorozoff/dmcode/internal/skills"
	"github.com/dedomorozoff/dmcode/internal/subagents"
	"github.com/dedomorozoff/dmcode/internal/theme"
	"github.com/dedomorozoff/dmcode/internal/toolerr"
	"github.com/dedomorozoff/dmcode/internal/tools"
	dmtools "github.com/dedomorozoff/dmcode/internal/tools"
	"github.com/dedomorozoff/dmcode/internal/trust"
	"github.com/dedomorozoff/dmcode/internal/ui"
	"github.com/dedomorozoff/dmcode/internal/winterm"
	"google.golang.org/adk/v2/tool"
)

// version is stamped at build time via -ldflags "-X main.version=..." (see the
// Makefile). Release tags set it; a plain "go build" leaves it as "dev".
//
// dev is the honest default: it says the binary was not stamped by a release,
// which is what a build someone made to try a change should say about itself.
var version = "dev"

// subSend is how a delegation reaches the event loop. The tool is built before
// the program exists, so the sender is attached afterwards; a turn cannot start
// before that, so the nil is never seen by a running delegation.
var (
	subSendMu sync.RWMutex
	subSend   func(dmagent.SubEvent)
)

// bindSubNotifier records the sender the UI offers once its program is up.
func bindSubNotifier(send func(dmagent.SubEvent)) {
	subSendMu.Lock()
	defer subSendMu.Unlock()
	subSend = send
}

// subNotifier is what the delegation tool calls. It is nil-safe for the same
// reason the other notifiers are.
func subNotifier(ev dmagent.SubEvent) {
	subSendMu.RLock()
	send := subSend
	subSendMu.RUnlock()
	if send != nil {
		send(ev)
	}
}

func main() {
	// The arguments as the user typed them, before `-s` is taken out of
	// os.Args further down: a session that moves itself into another terminal
	// must carry the same command line, or `-s` would be lost on the way.
	args := os.Args
	// "dmcode editor [dir | files...]" is the same door as -e, spelled the way
	// dmed spelled it, so old muscle memory and old scripts keep working.
	if len(args) > 1 && args[1] == "editor" {
		if winterm.Relaunch(args, true) {
			return
		}
		restoreConsole := winterm.UTF8Console()
		defer restoreConsole()
		if err := runEditor(args[2:]); err != nil {
			fail(err)
		}
		return
	}
	showVersion := flag.Bool("version", false, "print the dmcode version and exit")
	dir := flag.String("C", "", "work as if dmcode was started in this directory")
	flag.StringVar(dir, "dir", "", "alias for -C")
	edit := flag.Bool("e", false, "open the file editor instead of the agent session")
	printPrompt := flag.String("p", "", "run one prompt without the interface and print the answer")
	outputFormat := flag.String("output-format", "text", "with -p: text, json or stream-json")
	printMode := flag.String("mode", "act", "with -p: act, plan or yolo")
	maxTurns := flag.Int("max-turns", 0, "with -p: stop after this many model calls (0: no limit)")
	verbose := flag.Bool("verbose", false, "with -p: print tool calls and results to stderr")
	explicitTrust := flag.Bool("trust", false, "trust this workspace's executable project configuration")
	noProjectConfig := flag.Bool("no-project-config", false, "ignore executable project configuration (hooks, MCP, commands)")
	sandboxProfile := flag.String("sandbox", "", "shell sandbox profile: off, workspace or read-only (default off)")
	sandboxNet := flag.Bool("sandbox-net", false, "allow network access inside the shell sandbox")
	flag.Usage = usage
	// -s takes an *optional* value, which Go's flag package cannot express: a
	// string flag demands an argument and a bool flag refuses one. So it is taken
	// out of the arguments here and handed to run, the same door "dmcode editor"
	// gets.
	rest, want := takeResumeFlag(os.Args[1:])
	os.Args = append([]string{os.Args[0]}, rest...)
	flag.Parse()
	if *showVersion {
		fmt.Println("dmcode", version)
		return
	}
	// A flag that does nothing without -p is a flag whose effect a user is
	// entitled to see refused rather than ignored: --mode plan in an
	// interactive session would otherwise look like it set the mode.
	explicit := map[string]bool{}
	flag.Visit(func(f *flag.Flag) { explicit[f.Name] = true })
	if *edit && *printPrompt != "" {
		fmt.Fprintln(os.Stderr, "dmcode: -e and -p cannot be used together")
		os.Exit(1)
	}
	if *printPrompt == "" {
		for _, name := range []string{"output-format", "mode", "max-turns", "verbose"} {
			if explicit[name] {
				fmt.Fprintf(os.Stderr, "dmcode: -%s only means something with -p\n", name)
				os.Exit(1)
			}
		}
	}
	if *edit {
		if winterm.Relaunch(args, true) {
			return
		}
		restoreConsole := winterm.UTF8Console()
		defer restoreConsole()
		if err := runEditor(flag.Args()); err != nil {
			fail(err)
		}
		return
	}
	// A session is about to draw, and the console it was started from may not be
	// able to: see internal/winterm. The relaunch is asked for only after the
	// flags have parsed, so `-h` and a typo print where the user is looking.
	if winterm.Relaunch(args, *printPrompt == "" && !*showVersion) {
		return
	}
	// A classic console reads this program's UTF-8 as its own code page until it
	// is told otherwise; Windows Terminal does not need telling.
	restoreConsole := winterm.UTF8Console()
	defer restoreConsole()
	if err := run(runOptions{
		dir:             *dir,
		resume:          want,
		print:           *printPrompt,
		format:          *outputFormat,
		mode:            *printMode,
		maxTurns:        *maxTurns,
		verbose:         *verbose,
		trust:           *explicitTrust,
		noProjectConfig: *noProjectConfig,
		sandbox:         *sandboxProfile,
		sandboxNet:      *sandboxNet,
	}); err != nil {
		fail(err)
	}
}

// fail reports a start-up failure and exits. It is a function rather than
// log.Fatal so the line has no timestamp: a shell that prints "dmcode: ..." is
// more useful than one that prints when it happened.
func fail(err error) {
	fmt.Fprintln(os.Stderr, "dmcode: "+err.Error())
	os.Exit(exitCode(err))
}

// exitCode is the contract a script reads, kept separate from fail so it can be
// tested without exiting the test process.
//
// Exit 2 is the policy's code and only its code: a script that checks for it is
// asking "did something I asked for not happen because of a rule", and a turn
// that failed for any other reason is a plain 1.
func exitCode(err error) int {
	var blocked *blockedRun
	if errors.As(err, &blocked) {
		return 2
	}
	return 1
}

// usage prints the flags flag.Parse knows about plus -s, which takeResumeFlag
// removes before the parser ever sees it. A flag that works but is absent from
// the only help a shell user gets is a flag nobody learns to use — and the
// optional id is the part worth spelling out, since a bare -s means the newest
// session rather than an error.
func usage() {
	fs := flag.CommandLine
	w := fs.Output()
	fmt.Fprintf(w, "Usage of %s:\n", os.Args[0])
	fs.PrintDefaults()
	fmt.Fprint(w, "  -s [id]\n    \tresume a saved session (no id: the newest one); --session is an alias\n")
}

// resumeFlag is what -s asked for. Asked and ID are separate because the two
// cases are different requests: "this session" names one, and a bare -s means
// "wherever I was", which only becomes an id once the store has been read.
type resumeFlag struct {
	Asked bool
	ID    string
}

// takeResumeFlag removes -s / --session from args and reports what it wanted.
//
// Bare, it asks for the newest session; given an id, that one. A following
// argument that looks like a flag is left alone, so "dmcode -s -C ~/project"
// resumes the newest session *and* changes directory rather than reading "-C" as
// a session id.
func takeResumeFlag(args []string) (rest []string, want resumeFlag) {
	rest = make([]string, 0, len(args))
	for i := 0; i < len(args); i++ {
		a := args[i]
		switch {
		case a == "-s" || a == "--session":
			want.Asked = true
			if i+1 < len(args) && !strings.HasPrefix(args[i+1], "-") {
				want.ID = args[i+1]
				i++
			}
		case strings.HasPrefix(a, "--session="):
			want.Asked, want.ID = true, strings.TrimPrefix(a, "--session=")
		case strings.HasPrefix(a, "-s="):
			want.Asked, want.ID = true, strings.TrimPrefix(a, "-s=")
		default:
			rest = append(rest, a)
		}
	}
	return rest, want
}

// runEditor starts the merged dmed editor on the given paths. The editor is
// a full Bubble Tea program of its own, so it never shares a process with the
// agent TUI: one runs, the other does not exist.
func runEditor(args []string) error {
	model := editor.New(args...)
	model.ApplyTerminalCompat()
	p := tea.NewProgram(model)
	_, err := p.Run()
	return err
}

// runOptions is what the command line asked for, gathered in one place so the
// interactive and headless paths take their arguments from the same struct.
type runOptions struct {
	dir             string
	resume          resumeFlag
	print           string
	format          string
	mode            string
	maxTurns        int
	verbose         bool
	trust           bool
	noProjectConfig bool
	sandbox         string
	sandboxNet      bool
}

// run starts the session, optionally relocated to dir.
//
// The move has to happen before LoadDotEnv: the provider lives in the .env of
// the directory the user pointed us at, and reading the old one first would
// configure the session against the wrong project. Chdir also keeps the tools —
// which address files relative to the process directory — in step with what the
// user asked for, instead of leaving the two disagreeing.
func run(opts runOptions) error {
	dir, want := opts.dir, opts.resume
	if dir != "" {
		if err := os.Chdir(dir); err != nil {
			return fmt.Errorf("cannot start in %s: %w", dir, err)
		}
	}
	if want.Asked && want.ID == "" {
		// Settled here rather than inside the UI, because the runner is built
		// around a session id and a session opened after that would be pointed at
		// the wrong one. A store with nothing in it is not a failure to open a
		// fresh conversation, so an empty answer just means the start is a new
		// session.
		want.ID = memsession.NewestSessionID(config.SessionsDir())
	}
	// Confines every tool path to the session's directory. A failure here is not
	// fatal: the agent still works, it simply is not fenced in.
	if err := tools.SetRoot(mustGetwd()); err != nil {
		fmt.Fprintln(os.Stderr, "dmcode: "+err.Error())
	}
	config.LoadDotEnv()
	// Apply global user preferences (proxy, model) from ~/.dmcode/settings.json.
	// This runs after LoadDotEnv so that settings.json wins over any stale
	// DMCODE_MODEL or proxy variables left in a project's .env.
	config.LoadSettings()
	// Secrets the process already knows — the configured provider key and
	// environment variables whose names say they hold a token — are masked in
	// tool results, exports and JSON streams from this point on.
	redact.LoadConfigured()
	// The sandbox profile comes from the flag, the environment or settings.json
	// (the latter two already mapped onto DMCODE_SANDBOX* by LoadSettings). It is
	// configured before any turn can run a shell.
	sbProfile, sbNet := sandbox.FromEnv()
	if opts.sandbox != "" {
		p, perr := sandbox.Parse(opts.sandbox)
		if perr != nil {
			return perr
		}
		sbProfile = p
	}
	if opts.sandboxNet {
		sbNet = true
	}
	sandbox.Configure(sbProfile, sbNet)
	if sbProfile.Active() {
		st := sandbox.ActiveStatus()
		if !st.Enforced {
			fmt.Fprintf(os.Stderr, "dmcode: sandbox %s requested but NOT enforced on this machine: %s\n", sbProfile, st.Reason)
		}
	}
	// The sidebar's brand block shows the version; it lives in config because
	// the UI cannot reach into package main, and main is the only place the
	// linker-stamped value exists.
	config.Version = version
	// Before anything renders, so even the setup wizard speaks the saved language.
	i18n.Init()
	// The colour mode is read before the first frame for the same reason: the
	// palette it selects is baked into every style at load, and a later read
	// would paint the first screen in the wrong one. Under auto the terminal
	// has not been asked yet — the dark palette shows until it answers.
	theme.Init()
	ctx := context.Background()
	root := mustGetwd()
	trustDecision, err := resolveTrust(root, opts)
	if err != nil {
		return err
	}
	// An untrusted workspace never gets its project-supplied executable
	// configuration: hooks, MCP servers and executable commands are left out
	// before any of them are loaded, and the user is told what was skipped.
	allowExec := trustDecision.AllowExecutable()
	allowProject := trustDecision.AllowProject()
	projectRoot := ""
	if allowExec {
		projectRoot = root
	}
	var trustNotes []string
	if len(trustDecision.Findings) > 0 && !allowExec {
		trustNotes = append(trustNotes, "trust: project hooks, MCP servers and executable commands were skipped — run /trust or restart with --trust")
		for _, note := range trustNotes {
			fmt.Fprintln(os.Stderr, "dmcode: "+note)
		}
	}

	session, err := discover.DetectProviders()
	if err != nil {
		return err
	}
	pool := session.Pool
	// A GGUF session runs its own llama-server; it must not outlive the TUI. The
	// deferred call covers quitting during the load as well as after it, which is
	// the case that used to leave an orphan holding a large model in memory.
	defer discover.StopGGUF()
	// A command the agent started in the background must not outlive the
	// session that started it: a build nobody is waiting for is a process
	// holding a machine's worth of CPU, and on Windows a child does not die
	// with its parent.
	defer tools.StopBackground()
	// A language server started by a tool call is a child that does not die with
	// its parent on Windows, and it holds a module graph in memory. Closing on
	// the way out is the difference between a helpful process and an orphan.
	defer lspmgr.CloseAll()

	agentTools, err := tools.MakeTools()
	if err != nil {
		return err
	}
	// The read-only set is built once up front so switching into plan mode is
	// instant and cannot fail halfway through a turn.
	readOnlyTools, err := tools.MakeReadOnlyTools()
	if err != nil {
		return err
	}

	// The policy sits between the agent and its instruments, and it is loaded
	// here — before the sub-agent is built, because a delegation that receives
	// an unguarded set would be the one path around the rules. Rules only
	// narrow: with no file the session is as autonomous as it has always been.
	policy, err := perm.Load(root, perm.DefaultPaths(root)...)
	if err != nil {
		return err
	}
	readOnlyTools, err = perm.WrapAll(readOnlyTools, policy)
	if err != nil {
		return err
	}

	// The user's hooks, loaded once and installed on the workspace's own shell:
	// a hook runs exactly the way run_command does, tree kill included, so a
	// hook that sleeps costs its deadline and not the session. They are applied
	// outside the permission decorator (see the wrap below), which is the order
	// the plan asks for: a hook never sees a call the rules already refused.
	hookSet := hooks.Load(projectRoot, nil, hooks.Paths(projectRoot)...)
	for _, note := range append(append([]string{}, hookSet.Broken...), hookSet.Notes...) {
		// A hook file with a syntax error is reported at startup rather than
		// skipped in silence: the user would otherwise believe a formatter is
		// running when nothing is.
		fmt.Fprintln(os.Stderr, "dmcode: hooks: "+note)
	}
	if hookSet.Len() > 0 {
		hooks.SetExec(func(ctx context.Context, command string, stdin []byte) (string, int, error) {
			out, rerr := dmtools.RunShellInput(ctx, command, root, stdin)
			return out, hooks.ExitCode(rerr), rerr
		})
		if readOnlyTools, err = hooks.WrapAll(readOnlyTools, hookSet); err != nil {
			return err
		}
	}

	// The question tool is built here and in both sets: a decision is not an
	// edit, so plan mode may ask as well. The broker is handed to the UI, which
	// registers the side that shows the overlay.
	broker := ask.NewBroker(config.AskTimeout())
	askTool, err := broker.MakeTool()
	if err != nil {
		return err
	}
	agentTools = append(agentTools, askTool)
	readOnlyTools = append(readOnlyTools, askTool)

	// A permission rule with effect "ask" — and auto-edit mode, which asks about
	// the shell without a rule — puts the call to the user through the same
	// broker the agent's own questions use: an approval is a question with two
	// answers, and it wants the same overlay and the same Esc.
	policy.SetApprover(broker.Approver())

	// Skills are instructions, not instruments: the tool only reads a file the
	// user installed. It belongs in both sets for the same reason the question
	// tool does — loading a skill is not an edit, and plan mode is exactly
	// where a release checklist or a review rubric is wanted.
	catalog := skills.Discover(mustGetwd())
	skillTool, err := skills.MakeTool(catalog)
	if err != nil {
		return err
	}
	agentTools = append(agentTools, skillTool)
	readOnlyTools = append(readOnlyTools, skillTool)
	skillNotes := append([]string(nil), catalog.Notes...)

	// The workspace's own agent definitions. Discovered here because the
	// delegation tool's description is the only place a model learns the ids,
	// and because /agents shows the same list: two discoveries would be two
	// answers to "what agents does this workspace have".
	agentCatalog := subagents.Discover(mustGetwd())
	for _, note := range agentCatalog.Notes {
		fmt.Fprintln(os.Stderr, "dmcode: "+note)
	}
	// A definition that names a tool the session does not have is reported at
	// startup as well as in the delegation's result: the first is where it can
	// still be fixed, the second is where it matters.
	for _, a := range agentCatalog.Agents {
		if len(a.Tools) == 0 {
			continue
		}
		if _, unknown := subagents.Restrict(readOnlyTools, a.Tools); len(unknown) > 0 {
			fmt.Fprintf(os.Stderr, "dmcode: agent %s names tools this session does not have: %s\n", a.ID, strings.Join(unknown, ", "))
		}
	}

	// The delegation tool is built against the read-only set: a sub-agent that
	// could write would be a second agent editing the workspace while the user
	// watches one turn. It goes in both sets because delegating research is
	// exactly what plan mode needs.
	// The delegation gets its own audited/redacted view of the read-only set:
	// a sub-agent's tool calls are real calls and its results reach the parent
	// agent, so they must pass the same barrier and appear in the same journal.
	subReadOnlyTools, err := audit.WrapAll(readOnlyTools)
	if err != nil {
		return err
	}
	subTool, err := dmagent.SubAgentTool(pool, subReadOnlyTools, agentCatalog, subNotifier)
	if err != nil {
		return err
	}
	// SubagentStop fires when a delegation reports back, with the agent id as
	// the matcher subject and the report as the message.
	if subTool, err = hooks.WrapSubagentStop(subTool, hookSet); err != nil {
		return err
	}
	agentTools = append(agentTools, subTool)
	readOnlyTools = append(readOnlyTools, subTool)

	// MCP servers join both sets the way the delegation tool does: they are
	// configured explicitly, in the user's or the project's own file, and a
	// server's tools are resolved lazily per turn rather than frozen in here.
	// The listing is eager only to put names in the sidebar and to be able to
	// tell the user which server did not come up.
	// Yolo is act's reach with the question tool taken away, so a long job is
	// never punctuated by a question. It is built here rather than filtered in
	// the UI because main is the only place that still knows which tool in the
	// set is the question tool — the same reason the delegation tool is built
	// here. It is a separate slice rather than a view onto agentTools so that a
	// later append to one cannot quietly hand the question back to yolo.
	yoloTools := make([]tool.Tool, 0, len(agentTools))
	for _, t := range agentTools {
		if t.Name() == ask.Name {
			continue
		}
		yoloTools = append(yoloTools, t)
	}
	// The reading budget sits inside both other wrappers, so a call that a rule
	// refused or a hook blocked never reaches it: the count is about what the
	// agent actually did. One guard for all three sets — a streak is a fact about
	// the session, not about which tool set the call came from.
	guard := budget.New()
	if agentTools, err = budget.WrapAll(agentTools, guard); err != nil {
		return err
	}
	if readOnlyTools, err = budget.WrapAll(readOnlyTools, guard); err != nil {
		return err
	}
	if yoloTools, err = budget.WrapAll(yoloTools, guard); err != nil {
		return err
	}

	// Guarded last and all three at once, so no set can be forgotten: the yolo
	// set is wrapped like the rest, and "no questions asked" does not lift a
	// deny a user wrote down. Wrapping is idempotent, so the read-only set,
	// already guarded before the sub-agent was built, is left as it is.
	if agentTools, err = perm.WrapAll(agentTools, policy); err != nil {
		return err
	}
	if readOnlyTools, err = perm.WrapAll(readOnlyTools, policy); err != nil {
		return err
	}
	if yoloTools, err = perm.WrapAll(yoloTools, policy); err != nil {
		return err
	}
	if agentTools, err = hooks.WrapAll(agentTools, hookSet); err != nil {
		return err
	}
	if readOnlyTools, err = hooks.WrapAll(readOnlyTools, hookSet); err != nil {
		return err
	}
	if yoloTools, err = hooks.WrapAll(yoloTools, hookSet); err != nil {
		return err
	}
	// A raw Go error from a tool reaches the model as a bare string with no hint
	// what to do next. The classifier turns it into a result carrying a category
	// (fix_arguments, retry, do_not_retry, permission) and what_to_do, so the
	// model fixes its call instead of repeating it. It sits inside the audit
	// layer, so the explanatory fields are redacted and logged like any result.
	if agentTools, err = toolerr.WrapAll(agentTools); err != nil {
		return err
	}
	if readOnlyTools, err = toolerr.WrapAll(readOnlyTools); err != nil {
		return err
	}
	if yoloTools, err = toolerr.WrapAll(yoloTools); err != nil {
		return err
	}
	// The audit and redaction layer sits outermost, after every set has been
	// built and wrapped: it must see the final decision (a policy denial, a
	// hook block) and must redact the result before it leaves the tool set.
	if agentTools, err = audit.WrapAll(agentTools); err != nil {
		return err
	}
	if readOnlyTools, err = audit.WrapAll(readOnlyTools); err != nil {
		return err
	}
	if yoloTools, err = audit.WrapAll(yoloTools); err != nil {
		return err
	}

	mcpServers, mcpNotes := dmmcp.Load(projectRoot)
	mcpNotes = append(mcpNotes, skillNotes...)
	mcpNotes = append(mcpNotes, trustNotes...)
	mcpToolsets := dmmcp.Toolsets(mcpServers, dmmcp.Policy{
		Perm:   policy,
		Hooks:  hookSet,
		Budget: guard,
	})
	// One eager pass per server, and the sidebar's MCP section is built from the
	// same result the tool names come from: a second listing would be a second
	// answer to "what does this server offer", and the two could disagree — a
	// server that came up between the passes would appear in the panel and not
	// in the agent's instrument set.
	var mcpStates []dmmcp.ServerState
	if len(mcpServers) > 0 {
		mcpStates = dmmcp.States(ctx, mcpServers)
	}
	for _, st := range mcpStates {
		if st.Err != nil {
			mcpNotes = append(mcpNotes, fmt.Sprintf("mcp: %s: %v", st.Name, st.Err))
			continue
		}
		if st.CloseErr != nil {
			mcpNotes = append(mcpNotes, fmt.Sprintf("mcp: %s: could not close the listing session: %v", st.Name, st.CloseErr))
		}
	}

	toolNames := tools.ToolNames(agentTools)
	for _, st := range mcpStates {
		toolNames = append(toolNames, st.Tools...)
	}
	skillLines := make([]string, 0, len(catalog.Skills))
	for _, s := range catalog.Skills {
		line := s.ID
		if s.Name != "" && s.Name != s.ID {
			line += " — " + s.Name
		}
		if desc := strings.Join(strings.Fields(s.Description), " "); desc != "" {
			line += ": " + desc
		}
		if !s.AutoInvoke {
			line += " (manual)"
		}
		skillLines = append(skillLines, line)
	}
	// One row per definition, in the order the file says it: what it is, how it
	// is meant to be used, which model and which tools it narrows to.
	agentLines := make([]string, 0, len(agentCatalog.Agents))
	for _, a := range agentCatalog.Agents {
		line := a.ID
		if a.Name != "" && a.Name != a.ID {
			line += " — " + a.Name
		}
		line += " · " + string(a.Mode)
		if a.Model != "" {
			line += " · model " + a.Model
		}
		if len(a.Tools) > 0 {
			line += " · " + strings.Join(a.Tools, ", ")
		}
		if a.Description != "" {
			line += " — " + a.Description
		}
		agentLines = append(agentLines, line)
	}
	// The workspace's own slash commands. Both capabilities they need are built
	// here, and both are the ones the agent's tools already use: a file is read
	// through the workspace boundary, and a !`cmd` goes through the permission
	// rules before the same shell run_command runs.
	cmdCatalog := commands.Discover(root)
	if !allowProject {
		cmdCatalog.Commands = slices.DeleteFunc(cmdCatalog.Commands, func(c commands.Command) bool { return c.Project })
	} else if !allowExec {
		cmdCatalog.Commands = slices.DeleteFunc(cmdCatalog.Commands, func(c commands.Command) bool { return c.Project && c.Executable() })
	}
	commandEnv := commands.Env{
		ReadFile: func(path string) ([]byte, error) {
			full, rerr := tools.ResolveExisting(path, false)
			if rerr != nil {
				return nil, rerr
			}
			return os.ReadFile(full)
		},
		Run: func(ctx context.Context, line string) (string, error) {
			if d := policy.Check(perm.Shell, line); d != nil {
				policy.Refuse()
				return "", d
			}
			return dmtools.RunShell(ctx, line, mustGetwd())
		},
	}
	for _, note := range cmdCatalog.Notes {
		fmt.Fprintln(os.Stderr, "dmcode: "+note)
	}

	// A headless run is the same session without the interface: the pool, the
	// tools, the store and the compaction threshold are already assembled, so
	// what changes is who consumes the events.
	if opts.print != "" {
		return runPrint(ctx, opts, pool, session.Loading, agentTools, readOnlyTools, yoloTools, mcpToolsets, policy, hookSet)
	}
	// When the user configured an endpoint the pool holds just that one: the
	// free endpoints join it later, and only if it fails, so a working key
	// never pays for a probe of candidates it does not need.
	// A GGUF load is still running when the interface appears; the UI shows it
	// loading and swaps the provider in when it answers.
	tuiTrust := ui.Trust{
		Status:   trustDecision.Status,
		Findings: trustDecision.Findings,
		Root:     root,
		Approve: func() (trust.Decision, error) {
			snap, err := trust.Scan(root)
			if err != nil {
				return trust.Decision{}, err
			}
			d := trust.Decision{Status: trust.Trusted, Root: root, Findings: snap.Findings, Hashes: snap.Hashes}
			return d, trust.Approve(root, d)
		},
		Revoke: func() error { return trust.Revoke(root) },
	}
	return ui.RunTUI(ctx, pool[0], pool, agentTools, readOnlyTools, toolNames, skillLines, agentLines, mcpToolsets, mcpStates, mcpNotes, broker, bindSubNotifier, yoloTools, ui.CustomCommands{Catalog: cmdCatalog, Env: commandEnv}, ui.Resume{Asked: want.Asked, ID: want.ID}, session.Loading, policy, guard, tuiTrust, hookSet)
}

// headlessMode maps --mode onto the agent mode and the label the result
// reports. An unknown value is refused rather than defaulted: a run that asked
// for plan mode and silently got act could edit the tree.
func headlessMode(s string) (dmagent.Mode, string, error) {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "", "act":
		return dmagent.ModeAct, "act", nil
	case "plan":
		return dmagent.ModePlan, "plan", nil
	case "yolo":
		return dmagent.ModeYolo, "yolo", nil
	}
	return 0, "", fmt.Errorf("unknown mode %q (act, plan or yolo)", s)
}

// runPrint runs one prompt without the interface.
//
// It shares every decision with the TUI up to the turn: the same pool, the same
// tools, the same store, the same compaction threshold. What differs is the
// instrument set for the mode — the TUI adds switch_mode itself, because it
// owns the pending-mode bookkeeping — and who consumes the events.
func runPrint(ctx context.Context, opts runOptions, pool []config.Provider, loading *discover.Launch, actTools, planTools, yoloTools []tool.Tool, toolsets []tool.Toolset, policy *perm.Set, hookSet *hooks.Set) error {
	format, err := host.ParseFormat(opts.format)
	if err != nil {
		return err
	}
	mode, label, err := headlessMode(opts.mode)
	if err != nil {
		return err
	}
	if len(pool) == 0 {
		return fmt.Errorf("no provider to run on")
	}

	// A call the policy puts to the user has nobody to put it to here. The
	// approver is detached rather than left to fail: the guarded tool then says
	// "this session has no interface to ask you with", which is what happened,
	// instead of "the user refused", which would blame a person who was never
	// asked. Either way the call does not run — silence is not consent.
	policy.SetApprover(nil)

	// Ctrl+C has to reach the turn, the model load and the session read. A
	// headless process has no event loop to translate the key, so the signal
	// becomes the context.
	ctx, stop := signal.NotifyContext(ctx, os.Interrupt)
	defer stop()

	if loading != nil {
		fmt.Fprintln(os.Stderr, "dmcode: waiting for the local model to load — "+loading.Provider().Model)
		done := make(chan error, 1)
		go func() { done <- loading.Wait() }()
		select {
		case werr := <-done:
			if werr != nil {
				return fmt.Errorf("the local model did not start: %w", werr)
			}
			p := loading.Provider()
			pool = append([]config.Provider{p}, pool[1:]...)
		case <-ctx.Done():
			// Wait is waiting on the child; stopping the child is what makes it
			// return, and a cancelled load is not a failed one.
			discover.StopGGUF()
			<-done
			return ctx.Err()
		}
	}

	ts := actTools
	switch mode {
	case dmagent.ModePlan:
		// The TUI adds this tool because it owns the pending-mode bookkeeping.
		// Headless has nowhere to apply a switch, so the tool is built with no
		// request: the model gets a refusal it can read and ends its plan.
		sw, serr := dmagent.SwitchModeTool(dmagent.ModePlan, nil)
		if serr != nil {
			return serr
		}
		ts = append(slices.Clone(planTools), sw)
	case dmagent.ModeYolo:
		ts = yoloTools
	}

	exact := config.WindowFor(pool[0])
	sess, err := host.Open(ctx, host.Config{
		Pool:        pool,
		Tools:       ts,
		Toolsets:    toolsets,
		Mode:        mode,
		ExactWindow: exact,
		SessionID:   opts.resume.ID,
		SessionsDir: config.SessionsDir(),
		// A headless turn has no transcript to put a note in, so a shrink that
		// silently took twenty tools away would be invisible. stderr is where
		// -p already says what it is doing.
		OnRetry: func(ev llm.RetryEvent) {
			if ev.Shrink == nil {
				return
			}
			s := ev.Shrink
			fmt.Fprintf(os.Stderr, "dmcode: %s caps a request at %d characters — sending %d of %d tools",
				ev.Provider.Model, s.Cap, s.Kept, s.Total)
			if s.Trimmed > 0 {
				fmt.Fprintf(os.Stderr, ", %d earlier messages dropped", s.Trimmed)
			}
			fmt.Fprintln(os.Stderr)
		},
		Hooks: hookSet,
		// A headless turn has no transcript, so the lifecycle hooks report to
		// stderr: the same session-start context, prompt refusal and stop notes
		// the TUI writes as transcript rows.
		OnHook: func(event string, out hooks.Outcome) {
			for _, line := range host.HookLines(event, out) {
				fmt.Fprintln(os.Stderr, "dmcode: "+line)
			}
		},
	})
	if err != nil {
		return err
	}

	res := host.Print(ctx, sess, host.PrintOptions{
		Prompt:   opts.print,
		Out:      os.Stdout,
		Err:      os.Stderr,
		Format:   format,
		MaxTurns: opts.maxTurns,
		Verbose:  opts.verbose,
		Window:   exact,
		Model:    pool[0].Model,
		Mode:     label,
	})
	if res.Err != nil {
		// A failed turn is exit 1 whatever the policy did: the failure is what
		// the run was about. The refusals are still reported, because a script
		// whose turn failed partly because a rule took a tool away should be
		// able to see that without reading the transcript.
		reportRefusals(policy, hookSet)
		// A prompt refused by a UserPromptSubmit hook is a policy refusal, not
		// a failed turn: the same exit 2 a refused tool call produces.
		var refused *host.HookRefusedError
		if errors.As(res.Err, &refused) {
			return &blockedRun{Calls: 1}
		}
		return res.Err
	}
	if n := refusedBy(policy) + blockedByHooks(hookSet); n > 0 {
		return &blockedRun{Calls: n}
	}
	return nil
}

// refusedBy is a nil-safe read of the refusal count: main builds a Set always,
// but a caller with no policy is not an error worth a special case.
func refusedBy(policy *perm.Set) int {
	if policy == nil {
		return 0
	}
	return policy.Denials()
}

func blockedByHooks(s *hooks.Set) int { return s.Blocked() }

func reportRefusals(policy *perm.Set, hookSet *hooks.Set) {
	if n := refusedBy(policy) + blockedByHooks(hookSet); n > 0 {
		fmt.Fprintf(os.Stderr, "dmcode: %d call(s) were refused by the permission rules or a hook\n", n)
	}
}

// blockedRun is the error a headless run returns when something it asked for
// was refused — by a permission rule or by the user's own hook. It is the whole
// of the exit-2 condition, and it is one type because to a script the two are
// the same answer: the run did not get what it asked for, and a human wrote the
// reason.
type blockedRun struct {
	Calls int
}

func (b *blockedRun) Error() string {
	if b.Calls == 1 {
		return "1 call was refused by the permission rules or a hook"
	}
	return fmt.Sprintf("%d calls were refused by the permission rules or a hook", b.Calls)
}

// resolveTrust decides whether the workspace's executable project
// configuration may be loaded, before any hook, MCP server or command is read
// or started. A headless run has nobody to ask, so it fails closed whenever the
// repository actually offers something executable; an interactive run shows one
// question naming every file and command, and treats anything but an explicit
// yes as "no".
func resolveTrust(root string, opts runOptions) (trust.Decision, error) {
	tOpts := trust.FromEnv()
	if opts.trust {
		tOpts.Trust = true
	}
	if opts.noProjectConfig {
		tOpts.NoProjectConfig = true
	}
	d, err := trust.Check(root, tOpts)
	if err != nil {
		return d, err
	}
	if opts.print != "" {
		if !d.AllowExecutable() && len(d.Findings) > 0 {
			return d, fmt.Errorf("workspace %s offers executable project configuration (%s); pass --trust or set DMCODE_TRUST=1 to allow it, or --no-project-config to skip it", root, trustSummary(d.Findings))
		}
		return d, nil
	}
	if !d.NeedsPrompt() {
		return d, nil
	}
	verb := "Trust"
	if d.Status == trust.Changed {
		verb = "Trust the changed"
	}
	fmt.Fprintf(os.Stderr, "\ndmcode: %s project configuration in %s?\n", verb, root)
	for _, f := range d.Findings {
		fmt.Fprintf(os.Stderr, "  [%s] %s — %s\n", f.Kind, f.Path, f.Detail)
	}
	fmt.Fprint(os.Stderr, "dmcode: trust [y/N]? ")
	answer, _ := bufio.NewReader(os.Stdin).ReadString('\n')
	answer = strings.ToLower(strings.TrimSpace(answer))
	if answer == "y" || answer == "yes" {
		if err := trust.Approve(root, d); err != nil {
			return d, err
		}
		d.Status = trust.Trusted
	} else {
		d.Status = trust.Disabled
	}
	return d, nil
}

func trustSummary(findings []trust.Finding) string {
	parts := make([]string, 0, len(findings))
	for _, f := range findings {
		parts = append(parts, f.Path)
	}
	return strings.Join(parts, ", ")
}

// mustGetwd returns the current directory, or "." when the platform refuses to
// say — SetRoot then resolves it against the same directory the tools use.
func mustGetwd() string {
	wd, err := os.Getwd()
	if err != nil || wd == "" {
		return "."
	}
	return wd
}
