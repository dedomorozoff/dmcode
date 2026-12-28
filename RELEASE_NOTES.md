# dmCode v0.3.0

v0.3.0 closes the trust boundary around a workspace and makes the agent's work
measurable. Project hooks, MCP servers and executable slash commands now go
through a workspace trust gate; MCP tools run through the same permissions,
hooks, error classification and audit chain as the built-in tools; shell
commands can run under an OS sandbox profile; and every tool call leaves a local
audit record with secrets redacted. On the agent side, `verify` runs the project's
own checks, `/auto_verify` decides whether edits trigger them, tool errors carry
a category the model can act on, stale reads are refused on write, and the
editor's saves join the undo journal. A local context-detection fix keeps local
models inside the context they actually have, and an eval harness records the
first reproducible baseline.

## Install

```bash
# macOS / Linux / BSD
curl -fsSL https://raw.githubusercontent.com/dedomorozoff/dmcode/main/install.sh | bash
```

```powershell
# Windows (PowerShell)
irm https://raw.githubusercontent.com/dedomorozoff/dmcode/main/install.ps1 | iex
```

Or from a checkout:

```bash
make install       # -> $(go env GOBIN), or GOPATH/bin
```

Or with Go 1.26+:

```bash
go install github.com/dedomorozoff/dmcode@v0.3.0
```

## What's new since v0.2.6

### The local endpoint's context window wins

The output budget used to be computed from a model-name table (qwen = 32k) even
when the local endpoint enforced 8k or 16k, so the very first prompt plus
`max_tokens` could exceed the real window. The endpoint's own figure now wins:
`/v1/models` fields, llama.cpp `/props` and Ollama `/api/ps`, for explicit
endpoints, `/setup` and local free providers. The chat client estimates the
prompt and the tool schemas, trims the least useful tools on small windows,
reserves room for the answer, and reports a typed `ContextExceededError` before
sending when even the smallest request cannot fit. Images count as a fixed
vision cost rather than base64 text, and an explicit caller budget is left
untouched.

### Workspace trust

A cloned repository can ship `.dmcode/hooks.json`, `.mcp.json`, or a slash
command that executes commands. Before any of them is loaded, dmcode scans the
workspace for executable configuration:

- With nothing executable there is no prompt and no change.
- An interactive start lists every finding and asks `trust [y/N]?`; anything but
  an explicit yes skips the project's hooks, MCP servers and executable commands
  for that session. Global configuration (`~/.dmcode/hooks.json`,
  `~/.dmcode/mcp.json`, global commands) is yours and always loads.
- Headless `-p` fails closed and names the files unless you pass `--trust`
  (`DMCODE_TRUST=1`) or `--no-project-config` (`DMCODE_NO_PROJECT_CONFIG=1`).

The decision lives in `~/.dmcode/trust.json` (`DMCODE_TRUST_FILE` moves it),
keyed by workspace and by the SHA-256 of every trust-relevant file. Adding or
editing one of them — including a pull that drops a new hook into a previously
trusted repository — invalidates the decision and asks again. `/trust` prints
the status and findings, `/trust trust` stores the approval, `/trust revoke`
removes it; changes take effect on the next start because hooks, MCP servers and
commands are wired around the startup decision.

### MCP tools in the same chain as built-in tools

MCP tools were outside the permission decorator, because they arrive through
`llmagent.Config.Toolsets` rather than as flat tools. Each server's tools are now
wrapped in the same chain — budget, permissions (action `mcp`, resource
`server/tool`), hooks, error classification and audit — so a rule naming `*` or
`server/tool` reaches an MCP call, and every call and result lands in the audit
journal with secrets redacted. A rule naming only `shell` still does not imply
that an opaque MCP tool runs commands; the policy sees the `mcp` action and the
resource it was given.

### Shell sandbox profiles

By default the shell is still not a sandbox, and the short list of catastrophic
commands stays refused. For an OS-enforced boundary, `--sandbox workspace` or
`--sandbox read-only` (also `DMCODE_SANDBOX` or `sandbox` in `settings.json`)
wraps shell commands through the platform backend: `bwrap` (bubblewrap) on
Linux and `sandbox-exec` on macOS. `workspace` allows writes inside the
workspace and leaves the rest of the filesystem read-only; `read-only` refuses
filesystem writes altogether. Network is denied inside an active profile unless
allowed with `--sandbox-net` / `DMCODE_SANDBOX_NET=1`.

The status bar shows the active profile. A profile this machine cannot enforce —
Windows has no user-mode filesystem sandbox dmcode can install — is reported as
`UNSANDBOXED` and in the command result rather than silently trusted. Permission
rules and a sandbox are meant to be worn together.

### Audit log and redaction

Every tool call — built-in or MCP — is written to a local JSONL audit journal,
one file per session under `~/.dmcode/audit` (`DMCODE_AUDIT_DIR` moves the root):
time, session, tool, masked arguments, decision (`allow`, `deny`, `error`),
reason, duration and, for shell commands, the exit code. `/audit [n]` prints the
newest entries (default 20) of the current session in the transcript; the files
never leave the machine.

Secrets are replaced with `[REDACTED]` before they reach the journal, a
transcript, an export, a JSON stream or the model's result: values dmcode
already knows (the provider key from settings, and environment variables whose
names say `TOKEN`, `SECRET`, `PASSWORD`, `API_KEY` and the like) plus
recognizable `Bearer …` and `sk-…` shapes.

### Lifecycle hooks and visible output

Hooks now cover seven events — `PreToolUse`, `PostToolUse`, `UserPromptSubmit`,
`SessionStart`, `Stop`, `SubagentStop` and `PreCompact` — and an entry may carry
a `matcher` (a tool name or `*` pattern for tool events, an agent id for
`SubagentStop`); no matcher runs for every subject. `UserPromptSubmit` and
`PreCompact` can block, and their `additionalContext` reaches the model; `Stop`
and `SubagentStop` run after the answer exists, so a refusal there is a note and
cannot un-say it. A hook's output, block and context are drawn as their own
transcript rows rather than only being sent to the model. Headless `-p` fires
`SessionStart`, `UserPromptSubmit` and `Stop` and prints notes/context to stderr.

### Verification: `verify` and `/auto_verify`

`verify` runs the checks a project already declares — `go.mod` (`go test ./...`,
`go vet ./...`), `package.json` (`npm test`, lint and typecheck scripts),
`Cargo.toml`, pytest configuration and a Makefile `test` target — or one command
the agent names, through the same permission gate and sandbox as `run_command`.
The result is structured (pass/fail per check, exit code, duration, error
excerpt) and drawn as its own block. The agent instruction asks it to verify
before reporting a code change and say what verify said, or explain why no check
ran for a docs or trivial edit.

`/auto_verify off|ask|always` (in `settings.json` as `auto_verify`) decides what
follows a successful `write_file`, `edit_file` or `apply_patch`: `off` does
nothing (default), `ask` attaches a reminder naming the fast checks, `always`
runs the fast checks immediately and attaches their result to the edit. Heavy
test suites are never started automatically. Detected and auto-verify checks are
authorized through the shell permission policy, so a denied or unconfirmed check
is reported as a failed check and counts as a refusal.

### Safer edits and editor saves

Every `read_file` result carries a `hash` of the whole file. Passing it as
`expected_hash` to `edit_file` or `write_file` refuses the write when the file
changed since the read — naming both hashes and saying to read it again — instead
of silently overwriting a concurrent edit. A write whose result is
byte-identical to what is on disk touches nothing, reports no diff and stays out
of the change list and undo journal.

Editor saves now go through the shared atomic writer and undo journal
(`internal/atomicfile`), so a manual save is recorded in `CHANGES` and `ctrl+z`
puts the previous content back just as it does for a tool write.

### Tool errors that say what to do

A failing tool returns its error text plus a category the model can act on:
`fix_arguments` (the call was wrong), `retry` (may be transient; try at most once
more), `do_not_retry` (another call cannot help) or `permission` (the policy or
the OS refused it), with a `what_to_do` instruction. `do_not_retry` and
`permission` also set `do_not_retry: true`. The transcript shows the category
under the error, aiming to break the retry loop a bare error invites.

### The eval harness and first baseline

`dmcode eval --suite evals` (or `make eval`) copies each fixture task to a
temporary workspace, runs the built binary headless with isolated state, measures
the diff, executes the grader commands and writes a dated JSON result under
`evals/results/`. Options include `--task`, `--binary`, `--result-dir`,
`--no-save`, `--keep-work` and `--delay` for rate-limited endpoints. The first
committed baseline (`evals/results/2026-12-28-190349Z-1e17e60-deepseek-v4-1-flash-1017.json`)
ran three tasks end to end: 3/3 passed, 21 model calls, 30 406 tokens.

### Smaller things

- **Makefile gates:** `make smoke` builds the real binary and drives
  `--version` plus a headless turn against an in-process fake endpoint;
  `make test-repeat` repeats and shuffles the critical packages; `make cover`
  reports coverage.
- **Test hygiene:** a guard fails on debug prints left in tests, flaky
  background-command waits were removed, and tests no longer touch the real
  clipboard. `PARITY.md`, `README.md` and `ROADMAP.md` were brought back in line
  with the code.
- **`--version`**, `-e`, `--trust`, `--no-project-config`, `--sandbox` and
  `--sandbox-net` are documented in the README alongside the new environment
  variables.

## Known limitations

Shell sandbox profiles are only as strong as the platform backend: Linux needs
`bwrap` in `PATH`, macOS uses `sandbox-exec`, and Windows has no backend dmcode
can enforce, so an active profile there reports `UNSANDBOXED` and runs without
it. Redaction covers known configured secrets and recognizable `Bearer`/`sk-`
shapes, not every possible secret format, and the audit journal is a local log
rather than a tamper-proof record. Workspace trust changes via `/trust` take
effect on the next start. The eval baseline is three tasks on one hosted model;
a local-model and multi-model baseline is still to come. `AGENTS.md` keeps the
maintained list of behaviors covered by tests but not yet driven by a live
model.

# dmCode v0.2.6

v0.2.6 hands the shape of a turn to you. Permissions, hooks, slash commands and
sub-agent definitions are files in the workspace now, the agent can ask the
language server the same questions the editor asks, a turn can run without the
interface at all, and a rewind outlives the process that made it. On Windows the
session also stops trying to draw in a console that cannot, and opens in Windows
Terminal instead.

> ### ⚠️ Read this before trusting the new parts
>
> **No live model has been refused by any of it.** The permission decorator, the
> hooks, `-p`, the command files and the agent definitions are driven end to end
> against fake endpoints, real shells and real processes — the refusal reaches the
> model as text and the process exits `2`, a hook that exits `2` blocks and one
> that crashes does not — but no live model has been refused by a rule or a hook,
> run a command file, or named a specialist agent. Whether a model then carries
> on sensibly is a claim about the model.
>
> **MCP tools are outside the permission decorator.** They arrive through
> `llmagent.Config.Toolsets` rather than as flat tools, so no wrapper reaches
> them: a rule that names `shell` does not stop an MCP server whose own tools run
> commands. This is a known gap, written down in `AGENTS.md`, not an oversight.
>
> **The Windows handover is verified on one machine.** A real double-click on
> 2026-12-06 opened the session in Windows Terminal, and the first launch of a
> session starts the terminal itself, so that run also covered the positive half
> of the console check. Handing a session to an *already visible* Windows Terminal
> and any terminal older than 1.25 are unproven. The code-page fallback is
> measured only through its restore path.
>
> **The language-server tools are driven against a real `gopls`, not a live
> model.** Diagnostics, definition, references and the note a write carries are
> covered by tests against a real server, and the settle rules against a fake one.
> Only the Go entry of the server table has ever been run: the `.ts`, `.py`, `.rs`
> and `.c` commands come from each server's own documentation. Write-time
> diagnostics are opt-in (`DMCODE_LSP=1`) and the 700 ms budget was measured on a
> small module only.

## Install

```bash
# macOS / Linux / BSD
curl -fsSL https://raw.githubusercontent.com/dedomorozoff/dmcode/main/install.sh | bash
```

```powershell
# Windows (PowerShell)
irm https://raw.githubusercontent.com/dedomorozoff/dmcode/main/install.ps1 | iex
```

Or from a checkout:

```bash
make install       # -> $(go env GOBIN), or GOPATH/bin
```

Or with Go 1.26+:

```bash
go install github.com/dedomorozoff/dmcode@v0.2.6
```

## What's new since v0.2.5

### Your rules, between the model and its tools

`.dmcode/permissions.json`, `permissions.local.json` and a home copy, each a list
of `{action, resource, effect}`; the last matching rule wins. A denial is a
*result*, not an error — text that says `denied`, `do_not_retry` and what to do
instead, because a tool error invites the retry you just refused. The check runs
on every resource a call names, so a `move_file` is refused if either end is, and
paths are normalised (case-folded on Windows only, since a URL is not a file).

A rule can also say `effect: ask`: the turn stops, the question overlay asks, and
the model continues on your answer. `/mode auto` is that posture for a whole
session. `yolo` stays what it was — `shift+tab`, and nothing but the key reaches
it, because a mode whose cost is paid while it runs has to be something you
pressed for.

### Your own commands around a tool call

`.dmcode/hooks.json` and `~/.dmcode/hooks.json`, both applied, around
`PreToolUse` and `PostToolUse`. The order is the contract: permissions →
PreToolUse → the tool → PostToolUse. The payload is JSON on stdin, never an
argument line — a command built from a model's arguments is a quoting bug waiting
for a filename with a space. Exit `2` blocks with your text; any other non-zero
exit is a note naming the command, because blocking everything because a script
broke is a machine nobody can work on. Every hook has a deadline and the same
process-tree kill `run_command` gets.

On Windows there is a trap worth knowing: a *called* program's exit status
arrives as `1`, so a hook written as `bash script.sh` loses its `exit 2` and
becomes a note. Write `exit 2` in the hook itself, or answer
`{"decision":"deny"}`, which works everywhere.

`UserPromptSubmit`, `SessionStart` and `Stop` are not wired in this version; a
file that names one is reported at startup rather than silently ignored.

### Commands as files

A Markdown file with frontmatter in `.dmcode/commands`, `.opencode/commands` or
`.claude/commands`, global or per project, becomes a slash command. A command is
a prompt with holes, not a program: `$ARGUMENTS`, `$1`…`$9`, `@path` and
`` !`cmd` `` — and the last one only when the file lists `allowed-tools:
run_command` and your permission rules allow it. The order of substitution is the
safety property: the body is expanded first and your words are inserted after, so
a command that inlines `$ARGUMENTS` cannot be made to execute something by the
person typing the argument.

A built-in name wins, so a file cannot shadow `/quit`; `enter` on a command that
needs an argument completes it instead of running it empty; `agent` and `model` in
the frontmatter are parsed and not applied, because this version runs one model
per session.

### Agents as files

`.dmcode/agents`, `.opencode/agents`, `.claude/agents`, global or per project. A
definition names tools — which *narrow* the read-only set the delegation already
had, never widen it — and a `model:`, which moves that delegation to another
endpoint and says so if the pool lacks it. `sub_agent` and `ask_user` are dropped
however they are named: recursion, and a question whose context you cannot see.
`mode: primary` is refused rather than obeyed read-only, and a tool name the set
does not have is reported once at startup and once in the result, because an
agent that believes it has `grep` comes back with a thin report for a reason
nobody can see.

### One turn without the interface

```bash
dmcode -p "why does TestThing fail?" -mode plan -output-format json
```

`-p` runs the same session, the same store and the same runner without the TUI,
with `-output-format text|json|stream-json`, `-mode act|plan|yolo`, `-max-turns`
and `-verbose`. `ask_user` stays in the tool set and answers "skipped"
immediately, because withdrawing it would change the instruction for a reason
that is not the model's. Text mode buffers a round, so a provider that rewrites
its own deltas is not printed twice. A refused permission exits `2`.

### A rewind that outlives the process

The turn journal lives on disk now: `~/.dmcode/checkpoints/<session>/journal.jsonl`
with content addressed by sha256 in `blobs/`. The line is appended as the turn
runs, not at the end, because the turn a rewind is most needed for is the one that
was killed. Content never goes into the line — a 6 MB file still restores — and
the file is a stack, so an undone turn leaves it and is not undone twice after a
restart. A write that cannot be journaled does not fail the turn; it is recorded
as lost, and the rewind says so instead of restoring a guess.

`/rewind` takes both halves, `/rewind chat` and `/rewind files`. Bounds: 64 turn
groups, blobs collected with their group, session directories older than 30 days
removed when a journal opens.

### The agent can ask the language server

`lsp_diagnostics`, `lsp_definition` and `lsp_references`, on the same client the
editor uses. A server is started by a question, never by a write; "clean" and
"did not answer" are different answers, so the tools wait for the diagnostics to
settle (250 ms of quiet) and report `settled: false` as "ask again", never as
"fine". Every line number crossing the boundary is converted — LSP counts from
zero, the tools count from one. At most `DMCODE_LSP_MAX` servers (two) are kept,
least recently used closed first, and `/cd` closes the ones rooted in the old
tree. With `DMCODE_LSP=1` a write carries the diagnostics as a note under a
700 ms budget.

### Windows opens in Windows Terminal

A double-clicked `dmcode.exe` used to open in the classic console, where this
interface cannot be read: conhost decodes UTF-8 by its own code page (866 on a
Russian Windows), so the logo's block glyphs arrive as two or three letters each,
and its font was chosen for `cmd`. The session now hands itself to Windows
Terminal before it draws anything, carrying the command line over whole — so `-s`,
`-C` and a prompt with spaces arrive as typed. `DMCODE_NO_WT=1` keeps it in the
current console, which is then switched to UTF-8 and put back on exit; `-p`,
`--version`, a pipe and a terminal that already speaks UTF-8 are never relaunched.

The first version of this shipped a bug that only a double-click could find: the
launcher was started with `SW_HIDE`, and a process's first `ShowWindow` obeys
that value — so when the launch started Windows Terminal itself, its window was
born hidden, and the terminal being single-instance meant every later launch
forwarded a tab into that invisible window. The old console closed as designed and
nothing appeared. `HideWindow` is gone and a test holds the bit.

### A long session resumes from its tail

Opening a session reads its last 256 KiB instead of the whole file, doubling the
window until the newest 2 000 events are in it. Measured on this machine: 2 000
events (1.0 MiB) 27 ms before and 18 ms now; 20 000 (9.7 MiB) 232 → 25 ms; 40 000
(19.4 MiB) 437 → 20 ms — flat in the size of the file rather than linear in it.
The session list counts events in 1 MiB blocks without decoding them: 83 → 33 ms
on five long sessions, and a line too long for a scanner no longer drops a whole
session out of `/sessions`.

### A request larger than the endpoint's cap

Pollinations' anonymous text host caps a request at 16 000 characters counting
messages *and* tools, and dmcode's tool declarations are roughly thirty thousand,
so no turn could succeed unshrunk. A 413 that names a character cap is now a
type of its own, distinct from a token window: the figure is read out of the
error, remembered, and applied before the first attempt of every later request.
History is spent before tools, keeping the system instruction and everything from
the last user message on; the coding core is the last to go. A shrunk request
says so once per endpoint, in the transcript and on stderr.

### `/export`

`/export notes.md` writes the conversation as one Markdown document. Tool traffic
is folded into `<details>` rather than dropped, a diff stays a fenced diff, and a
session that was only partly loaded and a turn with no answer both say so.
Written plainly, inside the workspace, and never journaled: it is your copy of the
conversation, not an edit the agent made.

### The chat and the editor draw from one palette

The palette moved into `internal/theme`, above both halves, so opening the editor
no longer changes the hue family. There is a light palette as well as a dark one
(`/theme auto|dark|light`), and a switch repaints everything — a style captured
its colours when it was built, so both halves rebuild theirs through one hook, and
a test renders the transcript to prove the cached rows are gone too.

Measured on a 16-colour terminal rather than assumed: `ACT` and `PLAN` had merged,
and so had a tool call and a passing check; plan is cyan now and a tool call teal.
The editor has no colours of its own — a scan test fails on a 256-colour literal
in that package, which is how the second palette grew the first time.

### Smaller things

- **`@path`** in the prompt names a file, with completion as you type.
- **A turn that only reads** says something, instead of looking finished.
- **The first screen** says what the agent is for, with examples.
- **`/theme` without an argument** reports the mode and the syntax instead of
  guessing; a command is no longer its own prefix (`/newer` stays a prompt).

### Fixes

- **The tree was formatted by two `gofmt` versions.** 1.27 ends an alignment run
  at a key much longer than its neighbours and 1.26 aligns the whole run, so each
  rewrote the other's output and CI — which pins the version from `go.mod` — was
  permanently red on the Russian catalogue. The runs are explicit now.
- **`winterm.Relaunch`'s non-Windows stub** had drifted from its Windows twin,
  which no native build could see; every cross-compile was failing.
- **`lspmgr.Definition`** built a context with the budget it was handed and then
  ignored it: the tool advertised a deadline it never applied.
- **The watcher test** names an inotify shortage for what it is instead of
  failing as though the watcher were broken — the CI runner shares that budget
  with every other test binary running at the same moment.

## Known limitations

The MCP gap above is the one to know before relying on permissions. The workspace
boundary is lexical: the tools that open a file re-check after following symlinks
and `grep` skips them, but a symlink is still a place the boundary cannot see.
Sending a picture to a model remains unverified end to end, and the Linux and
macOS clipboard ladder is exercised through injected commands rather than a real
pasteboard. Skills, local retrieval and `/compact` have unit and wire-shape tests
but no live-model coverage. `-p` has only ever answered a fake server. `AGENTS.md`
keeps the full, maintained list — it is longer than this paragraph, and every
entry in it is a thing nobody has watched work.

# dmCode v0.2.5

v0.2.5 gives the agent a memory it can search, a way to load instructions on
demand, and commands that do not have to finish before the turn can move on.
It also makes the Linux and macOS clipboard work for pictures, makes citations
in a reply something you can click, and — the reason this tag exists at all —
unbreaks the cross-builds for every BSD in the release matrix.

> ### ⚠️ Read this before trusting the new parts
>
> **Skills, local retrieval and `/compact` are tested, not driven by a live
> model.** The tools, the index and the command have unit and wire-shape tests;
> no live model has called `skill` or `rag_search`, and `/compact` has not been
> driven through a real TUI turn against an endpoint.
>
> **The Linux and macOS clipboard ladder is unverified on real hardware.** The
> `wl-paste` / `xclip` / `osascript` path is exercised through injected commands
> and compiles for both platforms, but no real Wayland, X11 or macOS pasteboard
> has ever answered it on a machine anyone watched.
>
> **A cited `path:line` being clickable is tested; a live model writing one is
> not.** The click is driven end to end by tests that build a real frame and hit
> the row, but no live session has done it, and whether a model writes
> `path:line` when asked is a claim about the model, not about dmcode. The new
> `read_file` paging contract (`offset_line` counts from one, results carry
> `start_line` and `next_offset`) is the same story: tested, not measured against
> a model learning it in one session.

## Install

```bash
# macOS / Linux / BSD
curl -fsSL https://raw.githubusercontent.com/dedomorozoff/dmcode/main/install.sh | bash
```

```powershell
# Windows (PowerShell)
irm https://raw.githubusercontent.com/dedomorozoff/dmcode/main/install.ps1 | iex
```

Or from a checkout:

```bash
make install       # -> $(go env GOBIN), or GOPATH/bin
```

Or with Go 1.26+:

```bash
go install github.com/dedomorozoff/dmcode@v0.2.5
```

## What's new since v0.2.4

### Skills, local retrieval, and `/compact`

The agent can now load instructions when a task needs them, search its own
workspace by meaning rather than by guessing a grep, and compress a long
conversation on demand.

- **`skill`** loads an OpenCode-compatible skill by id. Skills are discovered
  from `.opencode/skills`, `.claude/skills`, `.agents/skills`, native
  `.dmcode/skills` (workspace and home) and `~/.config/opencode/skills`; a skill
  is a nested `SKILL.md` or a flat `.md`. The id is path-derived, project
  sources override global ones, and `metadata.opencode/autoinvoke: false` /
  `disable-model-invocation: true` keep a skill out of the advertised list while
  leaving it loadable by id. `/skills` lists what is available.
- **`rag_index` / `rag_search`** maintain a local BM25 index under
  `~/.dmcode/rag` (override with `DMCODE_RAG_DIR`), one per workspace. `rag_index`
  walks text files (and, with `include_sessions=true`, saved conversations);
  chunks keep start/end lines so a hit can be opened and cited. `rag_search`
  never rebuilds — a missing or stale index is reported with the instruction to
  index first.
- **`/compact`** summarizes all but the newest eight events and appends the
  summary as a compaction event in the store. It uses the same summarizer ADK's
  automatic path uses, needs no runner rebuild, and works even when automatic
  compaction is off; `esc` cancels it.

### A command can outlive the turn that started it

`run_command` with `background=true` returns a handle at once instead of
waiting. `command_output` answers whether it is still running, what it has
printed, and how it ended. The process is not tied to the turn's context — the
point is to start a build, do something else, and come back — but it is tied to
dmcode, and a closed session takes down what it started. Output kept is the
tail, with a count of what was dropped, because the failure in a long build is
usually the last thing printed. The catastrophic-command gate applies to
background commands too.

### A place in a reply is something you can open

A `path:line` in the agent's own prose is now marked in the transcript and
clickable: a click opens the file at that line, the same way a change-block row
already did. The citation is read out of the drawn row rather than the model's
raw text, and the extension is what tells a file from a domain or a URL. The
agent is asked for `path:line` in every mode.

`read_file` now speaks the same language: results carry `start_line` and
`next_offset`, and `offset_line` counts from one (like every other line number
in dmcode) instead of acting as a zero-based skip. The transcript shows the
range it is showing.

### Pictures from the clipboard on Linux and macOS

`ctrl+v` can now attach a clipboard picture on Linux (`wl-paste --type
image/png`, then `xclip -selection clipboard -t image/png -o`) and on macOS
(`osascript` writing PNG to a temp path this side chose). The first answer that
actually decodes wins; an absent tool or an empty/"no picture" answer falls
through to the text paste. WebP and BMP decode in the chat and in the editor
alike.

### Local models, compaction, and context that does not stop the session

llama-server reports the slot context it actually runs with under `meta.n_ctx`;
dmcode now reads it (falling back to `meta.n_ctx_train`), so a GGUF provider no
longer carries a zero window and lose automatic compaction. Provider swaps and
in-place runner rebuilds now apply the provider's window and compaction config,
and the sidebar tracks the summary ADK writes to the store. If a turn outgrows
the window, dmcode offers a context-bigger llama-server restart.

### The question, the terminal, and the workspace

- **`ask_user` is docked under the transcript** instead of replacing the frame,
  so the reply it is about stays readable while you answer. Its height is
  measured from the rendered box and comes out of the viewport.
- **Changed files no longer all open when the editor opens.** A change-block row
  in the transcript still opens its file at the line; a row in the sidebar's
  CHANGES list opens that file on click.
- **A cancelled turn kills the process tree it started.** `run_command` and the
  editor's PTY are on the same seam, and a sub-agent's in-flight model call is
  interrupted with the parent turn.
- **A rewound prompt is removed from `~/.dmcode/history.jsonl` too**, not only
  from the in-memory history.
- **`run_command` refuses the catastrophic cases** (recursive delete of a root,
  filesystem format, raw device write, force push, forced clean, hard reset, the
  fork bomb) and names what to use instead; the shell is not a sandbox and the
  gate reads the command word, not the text.

### Setup and the wizards

The `/setup` flow gained a model picker fed by what the endpoint actually
serves, pinned the Unsloth endpoint and its key name, fixed presets the live
audit caught (GitHub Models on chat-only, a retired Groq default, Cline's Claude
id spelling), and now asks for whatever a chosen option is missing instead of
skipping the URL/model stages. A key the endpoint already verified is not
re-probed by the picker fallbacks.

### Fixes

- **Linux clipboard:** a tool that exits with "image/png not available" (a
  text-only selection) is now treated as "no picture", so `ctrl+v` falls through
  to the text paste instead of reporting an error. A machine where every
  clipboard tool is broken still gets the tool's reason.
- **BSD cross-builds:** the clipboard ladder's build tag named only
  `linux || darwin`, leaving FreeBSD, OpenBSD and NetBSD (and every other GOOS)
  without `read()`; the fallback is back with the exact complement tag. This is
  what unblocked the release matrix.
- **Terminal PTY tests:** the editor's PTY tests pin `/bin/sh` (`%COMSPEC%` on
  Windows) instead of inheriting `$SHELL`, and skip only when a pseudo-terminal
  is genuinely unavailable; a shell that fails to start now leaves its reason on
  the status line.
- **`build-<os>`** defaults the arch to the machine's own `GOARCH` when none is
  given, so `make build-windows` on an amd64 host does the right thing.

## Known limitations

Unchanged from v0.2.4 unless noted: sending a picture to a model is still
unverified end to end. Cancellation now reaches the process tree a turn or the
editor's terminal started and interrupts a sub-agent's in-flight call, but other
long-lived work outside those paths may still finish on its own schedule. The
workspace boundary is lexical; the tools that open files re-check after following
symlinks, and `grep` skips symlinks rather than reading through them. A rewind
still does not rewrite the turn journal on disk across restarts (it is
memory-only), and the resumed-session/rewind round trips against a live runner
remain unverified. Skills, RAG and `/compact` have no live-model coverage; the
Linux/macOS clipboard ladder has no real-clipboard coverage. See `AGENTS.md` for
the full, maintained list.

# dmCode v0.2.4

v0.2.4 is a provider release. The agent gets better instruments — it can fetch a
page, edit several files in one call, move and delete — and the provider you end
up on is no longer chosen by accident: the free ones come first, in the list and
in the automatic search, and a test fails the build if that stops being true.

> ### ?? Read this before trusting a provider
>
> **Pollinations moved, and the two hosts are not the same.** The anonymous
> `text.pollinations.ai` host is still free and still serves tool calls; the newer
> `gen.pollinations.ai` host answers `401 A valid API key is required` the moment
> a request carries `tools`, and meters usage in pollen. Both are offered, on
> purpose, and they are separate rows in `/setup` for that reason.
>
> **Nothing has been driven by a person for hours on any platform.** The startup
> path changed the most in this release and is covered by tests that drive the
> wizard end to end, but a fresh machine going through setup by hand has not been
> watched.

## Install

```bash
# macOS / Linux / BSD
curl -fsSL https://raw.githubusercontent.com/dedomorozoff/dmcode/main/install.sh | bash
```

```powershell
# Windows (PowerShell)
irm https://raw.githubusercontent.com/dedomorozoff/dmcode/main/install.ps1 | iex
```

Or from a checkout:

```bash
make install       # -> $(go env GOBIN), or GOPATH/bin
```

Or with Go 1.26+:

```bash
go install github.com/dedomorozoff/dmcode@latest
```

## What's new since v0.2.3

### `ctrl+z` takes the files back too

A rewind used to cut the conversation and leave the disk exactly as the turn had
left it. It now undoes the writes as well. Every tool write passes through one
journal: two writes to one file undo to where the first one found it, and a file
that was written, moved and then edited lands exactly where the turn began. An
`mv` or `rm` issued through `run_command` is recorded as *not restored* and says
so on the rewind line, because no content was ever captured for it — better a
line that admits it than a file restored to a guess.

### The agent can fetch a page

`fetch_url` reads a URL and hands the page over as text. `web_search` was always
there for finding something; this is for reading what it found.

### One call edits several files, and it can move and delete

`move_file` and `delete_file` exist because the only route before them was
`mv`/`rm` through the shell, which could report that something changed but could
not be inverted by the rewind. `edit_file` takes several edits in one call, so a
refactor across four files does not cost four round trips.

### `/setup` is ordered free-first, and a test holds it there

This is the release's one rule: **every option whose whole cost is zero is listed
above every option that can bill you.** `TestNoFreeOptionIsRankedBelowAPaidOne`
fails the build if that ever stops being true, and it reads a model's own id for
cost as well as the `Free` flag — otherwise OpenRouter and Kilo, whose catalogue
is mixed but whose default model is `:free`, would be ranked as paid and a free
choice would sit below the line. Credits count as billable, because a credit that
runs out stops being free.

### Pollinations, twice

The anonymous host answers with tools and no key; the newer `gen.pollinations.ai`
host has the large catalogue and needs a key (`POLLINATIONS_API_KEY`, signed up at
[enter.pollinations.ai/keys](https://enter.pollinations.ai/keys)) before it will
carry a single tool call. Most of its catalogue runs on the free Quest Pollen tier
with no card attached, so it meters rather than bills. The newer host is kept out
of the automatic search on purpose: its `/models` is open, so probing it with no
key would pass startup and then fail every real turn with a 401 that points at
the provider rather than at the missing credential.

### Choosing a provider now starts

The startup wizard collected the whole configuration and then threw it away — the
provider was rebuilt from the environment, and the environment cannot carry two
things the wizard had just been told. A keyless option writes no
`OPENAI_API_KEY`, on purpose, so the key read back empty and every free option in
the list was answered with `no provider configured`. `DMCODE_MODEL` is kept out
of `.env` too, so the chosen model came back as a qwen default and was sent to
whichever host you had picked. The wizard now hands back the provider it
described. Picking a `.gguf` also starts llama-server instead of reporting that
nothing is configured.

### A dead proxy says so

The one failure that makes every endpoint look dead at once is a proxy that no
longer answers, and nothing said so: the search found nothing, the wizard listed
seventeen options, and all seventeen failed identically for a reason that is one
line in your own settings file. dmcode now names the proxy before the wizard,
because "no free provider is configured" is a claim about providers that a dead
proxy makes false.

### A proxy you typed is checked before it is remembered

`/proxy <addr>` used to save the address and apply it at once, which is how a
proxy that stopped running two weeks later ended up failing every turn with a
complaint about the provider. It is now verified first, and an address that does
not answer is put back to whatever was working before and named on screen. The
same goes for a failed request: instead of Go's own text — which mentions a proxy
once, in the middle of a wall of syscall detail — it says the proxy is not
answering and that the provider may be perfectly fine.

### Tool output is prose again

A tool call in the transcript read as `grep({"limit":20,"path":"","pattern":"..."})`
and its answer as `{"matches":"","next_offset":0,"offset":0,"returned":0,"total":0,
"truncated":false}` — the envelope, and none of the information. Both are now
written for a person: the line says what the call was about, and the result says
what came back. `grep "pattern" in path`, `no matches`, `3 of 17 — more from
offset 3`, `wrote 148213 bytes`, `moved a.go → b.go`, `failed` for a command that
did. A run_command verdict is pulled out of its output and given a line of its
own, because a bracketed marker twenty lines under build output is not a report.

### Settings moved out of `.env`

Everything dmcode saves now lives in `~/.dmcode/settings.json`. A `.env` in the
working directory is still read at start-up, so an older setup keeps working —
but nothing writes it any more.

### `/models` scrolls

A window that grows used to show nothing at all.

## Known limitations

Unchanged from v0.2.3 unless noted: sending a picture to a model is still
unverified end to end — attaching and previewing are confirmed on Windows against
a live session, but no picture has been through a real vision endpoint. The
editor's keys and the terminal panel are exercised by tests, not by a person over
a long session. A rewind does not rewrite `~/.dmcode/history.jsonl`; cancellation
reaches the context but not the process; the workspace boundary is lexical, so a
symlink can escape it. See `AGENTS.md` for the full list and for what each entry
is worth.
# dmCode v0.2.3

dmcode is a workspace now. The chat is still the agent you know; the same
window also holds a real code editor — project tree, git, a terminal, splits,
bookmarks and LSP — and switches between them with one key.

> ### ⚠️ Two things to read before trusting them
>
> **The editor's keys and the terminal panel have been exercised, but not
> driven for hours by a person.** The frames, the mouse arithmetic and the
> chat-mode composition are covered by tests that assert the row counts and
> the hit-testing, and the test suite runs on macOS and Windows as well as
> Linux. What is still unproven is how the editor feels over a long session,
> and nothing here has been driven by a person for hours on any platform.
> The picture view added in this release is covered by tests only for the
> same reason: nobody has watched an animated GIF play in a real terminal yet.
>
> **Sending a picture to a model is still unverified.** Attaching and
> previewing are confirmed working on Windows against a live session; no
> picture has been through a real vision endpoint, so whether the `image_url`
> data URL dmcode puts on the wire is one a live endpoint accepts is untested.
> Please report what breaks.

## Install

```bash
# macOS / Linux / BSD
curl -fsSL https://raw.githubusercontent.com/dedomorozoff/dmcode/main/install.sh | bash
```

```powershell
# Windows (PowerShell)
irm https://raw.githubusercontent.com/dedomorozoff/dmcode/main/install.ps1 | iex
```

Or from a checkout:

```bash
make install       # -> $(go env GOBIN), or GOPATH/bin
```

Or with Go 1.26+:

```bash
go install github.com/dedomorozoff/dmcode@latest
```

## What's new since v0.2.2

### The editor draws pictures instead of their bytes

Open a PNG and the editor used to show you the file's bytes as prose: a column
of `ÿØ` boxes, one per pixel row, that scrolled like source and — this is the
part that mattered — **saved back over the picture**. `ctrl+s` on a `.png` wrote
whatever was in the buffer into the file.

A picture is now a tab of its own kind. It is drawn where the lines would be,
at the pane's width, out of the same half-block renderer the chat's preview
uses — one picture, one drawing routine, rather than two that differ by which
half of dmcode opened it. There is no gutter: line numbers beside an image
describe a document that does not exist. The caption on the last row carries the
name, the dimensions, the format and — for an animation — which frame you are
looking at, because a GIF with no frame counter reads as a flicker.

**A picture tab is read-only, and that is enforced rather than promised.** Typing,
`enter`, `backspace`, paste and `ctrl+s` do not reach the buffer: the key
handler for a picture drops them before the editing switch every text tab falls
into, and a paste — which arrives as one message carrying the whole text, and
would walk straight past a check written for key presses — is refused where it
lands. The keys that are about the workspace rather than the file keep working:
switch tabs with `alt+←`/`alt+→`, scroll a tall picture with the wheel or
`pgup`/`pgdn`.

### Animated GIFs play

A GIF is not a still with a `.gif` extension — the motion is the content, and a
preview of frame zero is a preview of a video in the same sense. Every frame is
decoded and composited at open, then advanced on a timer.

Compositing is the part that is easy to leave out and obvious once you know: a
GIF frame is the rectangle that *changed*, drawn over the frame before it, and
the disposal method says whether the canvas is put back afterwards. Rendering
the frames as decoded shows an empty cell for every partial frame, which in a
real animation is most of them — so each frame is drawn onto the canvas the last
one left behind, with `DisposalBackground` and `DisposalPrevious` honoured.

The timer is one `tea.Tick` per frame, each scheduling the next, rather than a
goroutine with a clock of its own. That is what makes the animation stop by
itself: a closed tab, a switch to another file, or the chat screen covering the
editor all mean there is nothing to advance, and the chain ends with no cancel
path to get wrong. A flag keeps one animation from becoming two chains — every
message asks for a frame, and without it the picture would run at twice the
speed its own delays declare. A frame delay the file asks for is honoured, with
a floor and a ceiling: a GIF may declare zero, which is a strobe rather than a
picture, and a declared ten seconds is a picture that looks frozen.

Frames are capped at 240, and a file over 64 MB opens as text with the reason
on the status line — a worse view of a picture, and a far better outcome than
pulling an arbitrarily large file into memory.

### A file named `.png` that is not one opens as text, and says why

The extension is the cheap first question and the bytes are the real one, so a
`.png` that does not decode is not a tab that refuses to open: it is the text it
actually is, with one line in the status line naming the reason. The same is true
of the other direction — a picture overwritten with text reloads as text rather
than going on showing the frame of a file that no longer exists.

WebP is in the list of extensions worth trying and has no decoder in this build,
exactly as in the chat: you get a named refusal rather than a filename being
treated as prose.

### The status bar stops describing a document that is not there

`Ln 1, Col 1` under a rendered image is a cursor that is nowhere, and `LF UTF-8`
is a question nobody asks about a PNG. A picture tab reports its dimensions and
format instead, in the single pane and in each pane of a split alike.

### Everything else from v0.2.2 stands

The rest of what shipped in v0.2.2 is unchanged and still current. In brief: one
file arriving under two names and the code comparing them — which made the
workspace refuse its own files, made git operations fail on files that were
plainly in the tree, made the editor open a file twice, and made saving not
reload the tab, all fixed through `internal/pathnorm`; a closed terminal that
left its shell holding the project directory; a white picture that drew as a
field of dots because Go fuses multiply-add on arm64; Cline as a first-class
provider in `/setup`; and `/setup` no longer outgrows a 22-row terminal.

### One file has more than one name

CI grew macOS and Windows runners in that release, and on the first run eight
tests failed. All eight were the same thing: **the same file arrived under two
names, and the code compared the names.** On a developer's machine those names
are the same string — the temp directory, the checkout and the home directory
are all spelled the one way the process already spells them — so nothing here
was ever visible locally. Change where either side comes from, and it appears:

- `t.TempDir()` says `/var/folders/...`, `os.Getwd()` says
  `/private/var/folders/...`.
- A Windows runner's `%TEMP%` is `C:\Users\RUNNER~1`, and the repository it
  walks up into is `C:\Users\runneradmin`.
- A symlinked checkout is not the directory it points at.

What that cost, before this release:

- **The workspace refused its own files.** `write_file` into a path inside your
  project could be turned away as outside the working directory, naming a
  directory the file was in. On macOS and on a Windows runner, this was
  constant rather than occasional.
- **Git operations failed on files that were plainly in the tree.** Staging,
  unstaging, blame and the gutter's HEAD content all computed
  `/private/var/.../a.go` against a root of `/var/...`, got `../../..`, and go-git
  refused it: `invalid path "../../..": cannot use ".."`. The error arrives in
  plumbing vocabulary, several layers from the spelling that caused it. It now
  names both directories, in dmcode's words.
- **The editor opened the same file twice.** A path typed by hand, a restored
  session and a row clicked in the finder all spell it differently, so
  `ctrl+o` on a file already open gave you a second tab, and every "is this
  already open" question downstream was wrong along with it.
- **Saving a file did not reload its tab.** The watcher reports the name the
  operating system gave it; the tab holds the name the editor was opened with.

`internal/pathnorm` is the answer in two functions — `Canonical` puts a path in
the spelling this machine agrees on (links followed, 8.3 short name and letter
case on Windows, missing tail appended for a file that does not exist yet), and
`Same` is the comparison. The workspace boundary, the git layer, and the
editor's tab list and file watcher all ask it now, and the boundary still refuses
a symlink that leaves the tree — the retry is a fix for the spelling, not a way
out of the check.

### Closing a terminal now ends the shell

`ClosePseudoConsole` signals the console and returns; it does not terminate the
attached process. Closing the process handle straight afterwards only drops our
reference to something still running. The shell lives on, a shell holds its
working directory open, and a directory with a live handle in it cannot be
deleted — so quitting the editor could leave a `cmd.exe` behind holding your
project directory. The child is now terminated by pid and waited for, with a
bounded wait: a shell that somehow refuses to die must not hang the UI on
shutdown.

### A white picture stopped drawing as a field of dots

The ASCII preview picked its cell with three float multiplies, and Go fuses
multiply-add on arm64 — one rounding where an x86 build does three. For pure
white the fused sum lands a hair under 255, `int()` truncates rather than
rounds, and the brightest pixel in the picture drew as the second-darkest glyph
on a ramp that ends in space. An all-white image rendered as the emptiest
possible picture on a Mac; a pale photograph came out one step too dark. It is
integer arithmetic now, and the ramp length is folded into the numerator rather
than dividing twice.

### One more provider, and `/setup` fits a small terminal

- **Cline** is a first-class option in `/setup`. It is a gateway rather than a
  client-gated service: `api.cline.bot` serves plain OpenAI `/chat/completions`
  with tool calling, and wants an ordinary key from `app.cline.bot`. Nothing
  about it is faked, which is why it sits next to the others. The default model
  is `anthropic/claude-sonnet-4-6`, because that is what Cline's docs name for
  coding.
- **`/setup` no longer outgrows the screen.** The panel's height budget counted
  its header as three rows when the header is one row that wraps to two at 72
  columns, so on a 22-row terminal the bottom border fell off. The header is
  measured now rather than counted — which fixes the palette and the model
  picker too, since all three go through the same helper. Sixteen providers
  cannot each be visible on a 22-row terminal however they are drawn, so what is
  asserted is the invariant that does hold: every option is on screen or counted
  by the overflow marker, and the panel fits.
- **OpenCode Zen's default model is `big-pickle`**, not
  `nemotron-3-ultra-free`. Both places that name it — the wizard's option list
  and the keyed preset — have to agree, or the wizard sets up a different model
  than the key alone selects.

### Every list marks the row under the cursor the same way

The command list, `ctrl+p`, the model picker and the GGUF browser already drew
the selected row with a triangle, so entering `/setup` from the palette changed
the marker on the way in. The provider list, `/proxy`, `/lang`, `/sessions` and
the `ask_user` options did the same. All of them use the triangle now, and the
rule lives on the helper they all render through, so the next list inherits it
instead of inventing a glyph. A question mark stays where it means something
else — the prefix of a prompt title, as in `? provider key`.

### The installers verify what they downloaded

Every release publishes a `sha256sums.txt` over its assets, and both installers
check their download against it before installing: a mismatch stops with both
digests printed, and a release that predates the file — or a machine with no
`sha256` tool — is told so and continues. This is integrity against a corrupt
download, not a signature; **releases are still unsigned.**

### CI now runs where the code branches

The suite runs on macOS and Windows as well as Linux, and under `-race` on the
two images with a C toolchain cgo can find. This is what found everything in the
first section, and it will keep finding what a developer's machine cannot show.
`golangci-lint` runs the set named in `.golangci.yml` — govet, ineffassign,
misspell, staticcheck's SA checks — plus a `gofmt` pass over tracked files, and
it gates the push. Turning it on caught two pieces of dead code in the editor
along with the style findings.

### Also in this release

The v0.2.1 follow-ups are listed under *What's new since v0.2.0* below and
shipped in this tag: `/image` is reachable again, resuming a session no longer
loses the code, `dmcode -s` reopens a session, clicking a change in the
transcript opens the file at that line, and the editor stops showing an
`[untitled]` tab it did not open.

## What's new since v0.2.0

Three fixes from the workspace's first days, no new surface:

- `ctrl+e` in the editor now returns to the chat — the key that opened the
  editor toggles both ways. `ctrl+q` still works, `F1` keeps the help panel,
  and the help table and the status hints name the new binding.
- The project tree no longer opens itself when the editor is entered. It
  answers `ctrl+b`, `F9` or its own status-bar icon, and otherwise stays
  where the user last left it.
- Status-icon tooltips no longer freeze over the transcript. Chat mode keeps
  tracking the icon strip on mouse motion, so a callout left over from the
  editor mode clears on the first move instead of sitting on the screen with
  nothing to remove it.
- `ctrl+q` quits dmcode from the chat — the key the sidebar has advertised
  all along actually works now. Inside the editor it still means "back to
  the chat"; from the chat the key ends the program, the way `ctrl+c` did
  on an empty prompt.
- A multi-cursor crash reported from the field is fixed: a line join moved
  the lines under the cursors below it without moving the cursors, and the
  next backspace sliced past the end of an empty line, taking the whole
  session down. Joins now run strictly bottom-up regardless of cursor
  order — which also un-skips the higher of two joins — and shift every
  cursor at or below the joined line; a stale cursor is clamped instead of
  panicking.
- Every `edit_file` and `write_file` now draws what it changed in the
  transcript: a header naming the file, real line numbers from the old and
  the new text in a gutter, and the code highlighted with the editor's
  syntax theme over a dim green or red wash for the added and removed rows.
- Those line numbers are now something you can act on. **Click any line of a
  change block and the editor opens the file there**, cursor on the row you
  pointed at — including a line the write removed, which opens the line that
  replaced it. `alt+g` (or `/changes`) does the same without aiming: it opens
  the next change below where you are, and pressing it again walks the rest of
  the session's edits and comes back round.
- A click that is not on a change row still does nothing, so the
  select-and-copy that a plain click is careful not to break keeps working.
- A `write_file` cut off by the model's output limit no longer loses the
  turn when the model had narrated first: the re-ask goes ahead, preceded
  by a blank line, with a concrete recipe for writing the file in chunks.
  When the turn really cannot be saved, the error says what to ask for
  next.
- The editor's status notes (config reloaded, terminal exited and friends)
  no longer surface on the chat screen; the open git panel keeps its
  context line.
- `/new` and `/sessions` now close the workspace's clean tabs, so the
  next `ctrl+e` starts from a bare editor rather than the previous
  conversation's files. A tab with unsaved typing survives the reset.
- A fresh program start opens a bare editor too: the workspace no longer
  restores the tabs the last run saved. The standalone editor keeps its
  session restore.
- The editor no longer shows an `[untitled]` tab it did not open. Opening the
  workspace on a session where the agent had changed nothing used to put a tab
  bar reading `1:[untitled]` over an empty gutter and a status line reading
  `Ln 1, Col 1` — a document nobody has, reporting a cursor that is nowhere.
  It now says **no file open — Ctrl+O to find one · Ctrl+P for a new file**,
  over nothing: no tab, no gutter, no line number. The moment you type, the
  buffer appears under its own name as anything else would.
  `ctrl+w` with no file open is no longer an exit, which it never should have
  been — `ctrl+q` and `F1` are the advertised ones.
- Typing `/` now matches what you type against command names **in order,
  anywhere in the name**, instead of only as a prefix. One keystroke used to
  leave one row — `/p` was `/proxy` and nothing else, `/n` was `/new` — so the
  list closed the moment it opened, and finding `/resume` meant backspacing out
  to reach the `r`. The order answers "which one did I mean": an exact name,
  then names starting with it, then the rest by how close together your letters
  appear. `/md` is `/mode`, not `/models`; `/c` is `/cd`, not `/changes`. The
  window is also a few rows taller, since more commands stay plausible at once.
- `/debug` works, is named in the README, and appeared in neither the `/` list
  nor `ctrl+p` — typing `/de` matched nothing at all. A command hidden this way
  is the list of commands and the set of commands being two different sets, so
  it is listed now, from both places, and a test pins that every command that
  answers is offered.
- **`/image` is reachable again.** Two ways to lose a path, both of them
  reporting nothing wrong: typing `/im` and pressing enter **ran** `/image` with
  no argument, so a usage line appeared, the prompt was emptied, and the path
  typed next was sent to the model as a question about a filename — even though
  the list had just offered that row as the completion of what was typed. A
  command that needs an argument is now completed into the prompt instead of run,
  and `/resume <id>` gets the same treatment. And a quoted path
  (`/image "…/my shot.png"`) is a path again: the quotes a terminal puts around
  a dropped name, or a user copies back, were being taken as part of the file
  name.
- **Resuming a session no longer loses the code.** Switching to or resuming a
  saved conversation printed the prompts and the prose and nothing else: every
  tool call, every tool result and every change block was gone, so a session came
  back as a conversation in which the agent appeared to have done no work. The
  store had all of it — the function parts are in the events and survive to disk —
  and the transcript builder simply never read it. Both halves are fixed: the
  store hands back what each event contained, and the transcript draws it through
  the same functions the live turn draws it with. A restored change block is a
  real change block again, so clicking it still opens the file at that line.
- **`dmcode -s` reopens a session, and dmcode tells you the command when it
  exits.** A bare `-s` resumes the newest session, `-s <id>` that one, and the
  other flags still work beside it (`dmcode -s -C ~/myapp`). The hint is printed
  after the TUI closes — the only moment a line about the session survives the
  window going away — and the resumed conversation is printed before the first
  frame, so a resume does not open on an empty transcript beside a model that
  remembers everything.

## What's new since v0.1.7

### The editor lives in the same window

`ctrl+e` opens it, `ctrl+q` puts it back. One screen rather than one window per
thing: the transcript is the main area when the editor is closed, and the panel
toggles stay live in both modes.

What came across is the editor body — syntax highlighting, the project tree, a
git panel with inline diffs and blame, a real PTY, fuzzy file finding, splits,
bookmarks, LSP completion and go-to-definition. dmcode keeps its own agent, so
the old editor's AI panel, ghost text, chat rail and DAP debug panel are gone
rather than half-present.

`F1` inside the editor lists its keys. It is a long list on purpose: a project
tree, a git panel and a terminal are three different grammars, and a table in a
README is not where anyone looks while they are typing.

### One status bar, and only what belongs to the screen you are on

The bottom row is the workspace's, and its four icons are: editor, tree, git,
terminal. Each is clickable, each shows its label on hover.

The editor icon is first deliberately. Every other icon opens a panel; that one
changes what the whole screen is, so it belongs where the eye lands before a row
of toggles has been read. It is also the only icon whose state is a mode rather
than a panel, and it lights up while the editor is up.

That reorder freed the rest of the row. In chat mode the bar now carries the
icons and the git branch, and nothing else: `Ln 4, Col 12`, the encoding, the
language tag and the F1 hint are gone, because they described a file nobody can
see on that screen while competing with the only part of the row a user can act
on. In the editor mode all of it comes back — the file's own state belongs to
the file's own screen.

### The agent can see

Drop a screenshot into the prompt, paste one from the clipboard, or attach one
with `/image` — and dmcode draws it, in colour, before you send it.

An attachment lives in exactly one place at a time: while it waits it is a strip
above the input, and when you send that same rendering moves into the transcript.
Three ways in — `/image <path>`, drag-and-drop of a picture path in the prompt,
and `ctrl+v` for the clipboard's picture on Windows.

Reduction happens before both outputs: an image over 1568px is shrunk first, and
*then* the preview is drawn and the same bytes go on the wire. Drawing the
original and sending a reduced copy would show you a preview of something the
model never saw.

Pictures reach only providers on the `/chat/completions` wire, and dmcode says so
at the moment you attach rather than failing later inside the SDK.
`DMCODE_API=chat` sends everything down the chat wire instead.

### A conversation you can take back

`ctrl+z` rewinds the last turn — the prompt comes back to the input and the
answer goes with it — and `/sessions` lists conversations with `/resume` to
switch between them.

### Selection, yolo mode, and the tools that now work

`ask_user` and `todo_write` compiled, passed their unit tests and did nothing at
all: the transcript showed a tool call and a schema-validation message, and no
result. The cause was not their logic but their *generated argument schema* —
`functiontool` derives it from the Go type, so a field with no description
reaches the model as a bare `{"type":"string"}`, and a field is required unless
its JSON tag says otherwise. `ask_user` had declared its options as a nested
object, so every shape a model naturally sent was refused. Both are flat now,
every field described, with the exact payloads a model was observed to send driven
through a real `runner.Run` turn by the tests.

`shift+tab` is yolo: act's reach with `ask_user` withdrawn, so "the agent will
not stop to ask" is a property of what it can reach rather than a line in an
instruction it is asked to believe.

A drag selects in the transcript and releases into the clipboard, with a
character count in the status bar — a selection can be one word or three screens
of build output, and "copied" alone does not say which happened. `/mouse` turns
it off, because with the mouse on the terminal's own drag-select is gone.

## Fixes worth naming

Each of these looked correct and was wrong, and none was found by reading the
code. They are here because the pattern is the lesson.

- **The chat frame was one row short with the terminal docked**, so the status bar
  sat a character above the bottom edge. Chat mode framed the terminal without
  the leading divider row that `termExtraRows` reserves and that every mouse
  coordinate counts from.
- **The tests wrote to your clipboard.** Every copy and cut test in the editor
  suite put its own fixture — "hello", "alpha" — into the one clipboard the user
  has, so a `go test ./...` left that text behind; and a paste test *read* the
  real one, so what the buffer received depended on what you had copied last.
  The clipboard is now reached through two indirections in both packages and
  swapped per test, and a test fails if anything calls the clipboard directly.
- **`ctrl+v` was bound to a key the terminal never sends.** A terminal that binds
  `ctrl+v` converts it to a paste, and a screenshot produces no text to fall back
  to, so the shortcut did nothing at all.
- **A clipboard format the OS advertises is not one it will render.** Windows
  synthesises formats from the ones it holds, so an app that lists `CF_DIBV5`
  and declines to render it left the format "available" while `GetClipboardData`
  returned `ERROR_NOT_FOUND` — as "Element not found", with a readable `CF_DIB`
  beside it.
- **The picture bounds check forgot the header shared the allocation**, so a DIB
  overstating its dimensions by more than a header's worth read past the end of
  memory the clipboard owns.
- **The preview never reset its colour**, so the caption below was drawn in the
  colour of the image's bottom-right pixel — invisible on a picture with dark
  edges, which is why a careful look missed it.
- **The help had rotted.** It listed a duplicate git-diff row, a tree-ops row
  pointing at `help.tree_ops`, a key that does not exist and so rendered as the
  raw key, and it left out F12, Ctrl+Space and Ctrl+/. It also had no entry for
  the way back to the chat. A test now holds the list to the catalog and to
  itself, which is how the missing key was found.

## Known limitations

Stated plainly, not hidden.

- Sending a picture to a model is unverified end to end (above).
- A rewind does not rewrite `~/.dmcode/history.jsonl`, so an undone prompt is
  still offered by `/history` until the next start.
- Cancellation reaches the context but not the process, so a running
  `run_command` finishes on its own schedule.
- The workspace boundary is a lexical check at resolve time; the tools that open
  files close the symlink gap themselves, but `grep` skips symlinks rather than
  following one out of the tree.
- The editor's sub-agent nested turn, the rewind against a real runner, and the
  session-file round trip through `runner.Run` all have unit tests and no
  end-to-end check.

# dmCode v0.1.8

The agent can see. Drop a screenshot into the prompt, paste one from the
clipboard, or attach one with `/image` — and dmcode draws it, in colour, before
you send it, so you can see what you are about to ask about.

> ### ⚠️ Partly verified — read this before trusting it with a real screenshot
>
> **Attaching and previewing are confirmed working on Windows**: a clipboard
> screenshot is read, drawn, and attached, and a dropped path attaches the moment
> the path is complete. That was tested against a real clipboard, on a real
> session, and the failures it took to get there are listed at the bottom because
> each of them was invisible until something was measured.
>
> **Sending a picture to a model is not yet confirmed.** A picture has not been
> put through a real vision endpoint end to end, so what is unproven is that the
> `image_url` data URL dmcode puts on the wire is one a live endpoint accepts, and
> that the model then answers about the picture. Everything up to the request is
> covered by tests, including the exact JSON shape.
>
> Known gaps, stated plainly: `ctrl+v` reads the clipboard on Windows only, because
> a screenshot is a DIB there and every other platform needs its own protocol —
> pasting a picture on Linux or macOS falls through to the text paste. 24- and
> 32-bit DIBs are read; a 1-, 4- or 8-bit palettised one, or a compressed one, is
> refused with a message naming what is supported. The picture sent to the model
> is the same reduced bytes the preview is drawn from, never the original.

## Install

```bash
# macOS / Linux / BSD
curl -fsSL https://raw.githubusercontent.com/dedomorozoff/dmcode/main/install.sh | bash
```

```powershell
# Windows (PowerShell)
irm https://raw.githubusercontent.com/dedomorozoff/dmcode/main/install.ps1 | iex
```

Or from a checkout:

```bash
make install       # -> $(go env GOBIN), or GOPATH/bin
```

Or with Go 1.26+:

```bash
go install github.com/dedomorozoff/dmcode@latest
```

## What's new since v0.1.7

### You can see the picture you are about to send

An attachment is drawn in the transcript out of half-block glyphs, two pixels to a
cell, with the file name, the dimensions and the size underneath:

```
[image] screenshot.png · 1920×1080 · 214 KB
```

It is in exactly one place at a time. While it waits it is a strip above the
input; when you send, that same rendering moves into the transcript and the strip
empties. It used to do both, and that was a bug rather than a redundancy: the same
picture sat on screen twice, and removing it took away one copy and left the
other. So "what am I about to send" is answerable from the screen, and there is
only ever one copy of it.

### Three ways in, and two of them are how you already work

- `/image <path>` attaches without sending, so you can look and decide.
- **Drag and drop.** A terminal cannot hand over a file — dropping one inserts its
  *path* as text — so a picture path in the prompt is taken out of the prompt and
  attached. The model reads your question without the filename in it. A quoted
  path with spaces works; a path that is not a picture stays exactly where it is.
- `ctrl+v` pastes the clipboard's picture when it holds one, and falls through to
  the ordinary text paste when it does not. Windows only.

### The preview is the picture, not a picture of the picture

Reduction happens first and both outputs come from it: an image longer than 1568
pixels is shrunk, and *then* the preview is drawn and the same bytes go on the
wire. Drawing the original and sending a reduced copy would show you a preview of
something the model never saw.

The preview is also a fixed width rather than the panel's, because a row that does
not fit is dropped whole — a preview sized to the panel would vanish on a narrower
terminal instead of shrinking. And the left edge is part of the image: the
transcript indents every row, so the picture samples two extra cells to reach the
border. A margin of spaces was tried first and reads as a dark stripe down the side
on a dark terminal; painting the margin in a sampled colour is worse still, because
a space holds one colour while the cell beside it holds two, so a seam runs down
the edge wherever the image changes top to bottom.

### Pictures need the chat wire, and dmcode says so when you attach

On a provider configured for `/v1/responses` the attach is refused at once, naming
the fix, instead of failing later inside the SDK — ADK's own client rejects an
inline picture outright. `DMCODE_API=chat` sends everything, including OpenAI, down
the chat wire instead.

### Deleting the path takes the picture with it

A picture that came from a path in the prompt belongs to that text: delete the path
and the preview goes, on the keystroke that removed the last character of it. A
picture from `/image` or the clipboard is not tied to the prompt and stays, because
it was attached on purpose.

The slow part of this was the delete. Decoding a file is asynchronous, so a read
started on a path can finish after the path is gone — the picture arrives onto a
prompt that no longer mentions it, which is the same bug as a preview that will
not be deleted, arriving afterwards instead of before. The read now carries the
path it was started for and the arrival is matched against what the prompt says.

### `/unimage` works in a prompt that already holds a file

`/unimage` is most often wanted exactly when a dropped path is sitting in the
prompt, and typing it there *appends* to the path, so a whole-line command match
never fired. That was worse than doing nothing: the line stopped being a command
and was sent to the model as a question about a file called `/unimage`, carrying
the very picture being removed.

It is now recognised as the last thing typed, and it takes the path with it —
otherwise the removal does not hold, because the prompt still names the file and
the send attaches the same picture again. A pasted picture has no path in the
prompt, so nothing is cut and your text is left alone.

### Four things that only showed up once something was measured

Each of these looked correct and was wrong, and none of them was found by reading
the code. They are here because the pattern is the point: every one is a case where
a *question* was answered with the wrong question.

- **`ctrl+v` was on a key the terminal never sends.** A terminal that binds `ctrl+v`
  converts the key to a paste and does not deliver the keystroke, so the picture
  branch was unreachable on most terminals — and a screenshot on the clipboard has
  no text to paste, so there was nothing to fall back to. The paste event now asks
  the clipboard too, and the keystroke route asks for the picture and falls back to
  the text, because it previously returned the picture command unconditionally and
  so did *nothing at all* when the clipboard held text.
- **A format the clipboard advertises is not a format it will render.** Windows
  synthesises clipboard formats from the ones it holds, so an application that
  lists `CF_DIBV5` but will not render it leaves the format "available" while
  `GetClipboardData` returns `ERROR_NOT_FOUND` — reported to the user as
  "Element not found" while a perfectly readable `CF_DIB` sat next to it. dmcode now
  takes the first format that actually *decodes*, which is the only thing that can
  tell a handle that is not a picture from one that is missing.
- **The picture bounds check forgot the header was in the same allocation.** It
  compared the pixel count against the handle's size, so a DIB lying about its
  dimensions by more than a header's worth of bytes passed and the decoder read
  memory the clipboard does not own — directly under a comment claiming every read
  was bounds-checked.
- **The preview never reset its colour.** Each cell re-states both of its colours,
  so the one that survived a row was the last cell's, and the caption underneath
  was drawn in the colour of the image's bottom-right pixel. Invisible on a picture
  whose edges happen to be dark, which is why it survived a careful look.

One more, about the tests rather than the code: the clipboard round-trip test
destroyed the user's clipboard on every `go test ./...` while its own comment
claimed an environment-variable gate that did not exist. It is gone. The decoder is
now tested through synthesised bytes — orientation, 24- and 32-bit, row padding,
bit-field masks, and nine malformed headers — and the format-selection policy is
tested through injected functions. Nothing in the suite touches the clipboard, and
a test that has to reach a global, shared, destructive resource to check a branch
is a test that will fail for someone else.

# dmCode v0.1.7

Three tools that did nothing, a yolo mode, and selection you can copy with.

## What's new since v0.1.6

### Two tools that never ran, and why

`ask_user` and `todo_write` compiled, passed their unit tests, and did nothing at
all: the transcript showed a tool call and a schema-validation message, and no
result. The cause was not their logic but their *generated argument schema*,
which `functiontool` derives from the Go type — so a field with no description
reaches the model as a bare `{"type":"string"}` and tells it nothing, and a field
is required unless its JSON tag says otherwise. `ask_user` had declared its options
as a nested object, so every shape a model naturally sent was refused;
`todo_write` marked a step's `status` required, so a plan written without it was
rejected whole.

Both are flat now, every field described, with the exact payloads a model was
observed to send driven through a real `runner.Run` turn by the tests.

### `shift+tab` runs without stopping to ask

Yolo mode is act's reach with `ask_user` withdrawn, so "the agent will not stop to
ask" is a property of what it can reach rather than a line in the instruction it is
asked to believe. It is that one key and nothing else: `tab` cannot reach it, no
command names it, and leaving it returns to the mode it came from.

### Selecting with the mouse

A drag selects in the transcript and releases into the clipboard, with a character
count in the status bar because a selection can be a word or three screens of build
output. `/mouse` turns it off, because with the mouse on the terminal's own
drag-select is gone.

# dmCode v0.1.6

The agent reaches the web, and to the tools you already have.

## What's new since v0.1.5

### `web_search`, without a key

DuckDuckGo's HTML endpoint, fetched directly. It is the one instrument that
deliberately reaches past the workspace boundary, and it is the reason the boundary
is stated as a boundary rather than a wall: everything else stays inside the
project, and this one does not.

### MCP servers

Config from `~/.dmcode/mcp.json` and from a `.mcp.json` in the workspace, in the
common `mcpServers` format — a stdio `command` or a `url`. One lazy toolset per
server, wired in so a dead server costs nothing until a turn actually needs it.
`/mcp` is the one eager pass: names for the sidebar, and a note for each server
that did not come up.

# dmCode v0.1.5

A conversation you can take back: undo the last message, keep several sessions and
switch between them, and let the agent plan, ask and delegate. Plus a model on
your own disk, an agent that stops repeating itself, and a turn that survives
the model running out of room.

> ### ⚠️ Unverified — work in progress
>
> **Everything in this section compiles and passes unit tests, but none of it has
> been verified end to end.** There are no live checks against a real endpoint,
> and no TUI session has been driven through a rewind, a session switch, a
> question overlay, a plan or a delegation. Test it, expect rough edges, and
> please report what breaks.
>
> What that leaves unproven: that a rewind cuts the model's memory and not just
> the screen; that a session read back after a restart is what a live turn would
> have written; that the question timer behaves against a live turn; that
> `switch_mode` lands between turns without stranding the runner; and that a
> sub-agent's report survives the trip back into the parent's context.
>
> Known gaps, stated plainly: a rewind does not rewrite
> `~/.dmcode/history.jsonl`, so an undone prompt is still offered by `/history`
> until the next start. Cancellation reaches the context but not the process, so
> a running `run_command` finishes on its own schedule. Session file permissions
> cannot be asserted on Windows, so that test skips there.

## Install

```bash
# macOS / Linux / BSD
curl -fsSL https://raw.githubusercontent.com/dedomorozoff/dmcode/main/install.sh | bash
```

```powershell
# Windows (PowerShell)
irm https://raw.githubusercontent.com/dedomorozoff/dmcode/main/install.ps1 | iex
```

Or from a checkout:

```bash
make install       # -> $(go env GOBIN), or GOPATH/bin
```

Or with Go 1.26+:

```bash
go install github.com/dedomorozoff/dmcode@latest
```

## What's new since v0.1.4

### `ctrl+z` undoes a message

`ctrl+z` (or `/rewind`) takes back the last turn. The prompt comes back into the
input so you can edit it and send it again, the transcript loses the exchange,
and the model's memory is cut at the same place — so the next reply cannot be to
a question you can no longer see. Press it again to go back further.

The two cuts have to land together, and that is why dmcode now runs on its own
session store. The stock ADK in-memory service hands out a *copy* of the event
slice, so nothing upstream can take an event back: against it, both a rewind and
a second conversation are impossible. `internal/memsession` implements the same
interfaces, which is enough to make both ordinary.

### Sessions that survive, and a way to get back to them

Conversations are kept in `~/.dmcode/sessions`, one JSONL file each, and are still
there after a restart. `DMCODE_SESSIONS_DIR` puts them beside a project instead.

- `/sessions` lists them, searchable by typing. `enter` switches, `d` deletes —
  twice, because a deleted conversation cannot be brought back, and `esc` closes.
- `/resume <id>` opens one directly.
- `/new [name]` starts a fresh conversation. **The old one is kept**, not
  discarded, so a `/new` pressed by mistake costs one keypress.
- Switching prints the last few exchanges of the session you opened. Without
  that you would be looking at an empty screen next to a model that remembers
  everything.

### A rate limit no longer ends the turn

A failed request is retried on the same endpoint before the pool moves on: three
attempts by default, with a pause that doubles each time and a little jitter so
that clients which all hit the same limit do not all come back at the same
instant. The transcript says what it is waiting out — `↻ attempt 2/3 in 1s — HTTP
429` — because a silent pause after an error reads as a hang.

`DMCODE_LLM_RETRIES` and `DMCODE_LLM_RETRY_MS` tune it. Two things are never
retried: a request the provider rejected (it will be rejected again, here and on
every other host) and one that has already streamed part of an answer (the user
would read it twice).

### The agent's plan

`todo_write`, `todo_set` and `todo_read` are the plan. The agent publishes it
before it starts and moves each step along as it works, so a long task is visible
while it happens rather than described afterwards. `/todo` prints it, `/todo
clear` empties it, and the sidebar carries a `PLAN 2/5` line with the step in
hand.

### Questions, with a timer you choose

When a decision changes what the agent would do, it stops and asks. You get the
question, two to five concrete options, the one it recommends marked, and the
option to type your own. `↑` `↓` and `enter` choose, `space` ticks several when
it is a multi question, `c` opens the text field, `esc` skips and lets the agent
carry on with its best guess.

The wait is **off by default**. `DMCODE_ASK_TIMEOUT=60` turns on a countdown; if
it runs out the recommended option is chosen, and the model is told it was chosen
by default and not confirmed by you.

### Delegation

`sub_agent` hands one research task to a separate agent with its own context:
surveying how something works across many files, tracing a call path, listing
every call site. Its reading does not land in your conversation, and it can
neither write anything nor ask you anything — so what comes back is yours to act
on. Its progress is shown as it happens, so a delegation that reads forty files
does not look like a frozen turn.

### Leaving plan mode by itself

In plan mode the agent can call `switch_mode` once it has a plan it is confident
in. The switch happens at the end of that turn — the runner cannot be rebuilt
underneath a running one — and the conversation carries over into act mode.

It cannot go the other way. Returning to plan mode is `Tab`, and that one is
yours; the tool is not even present in act mode, which is also what keeps the
agent from planning and unplanning the same change for ever.

Plan mode also keeps the non-write tools it now needs: `todo_*`, `ask_user`,
`sub_agent` and `switch_mode`. A mode whose entire output is a plan should not be
unable to publish one.

### A model on your own disk

Point dmcode at a `.gguf` file and it starts [llama.cpp](https://github.com/ggml-org/llama.cpp)'s
`llama-server` itself, on a free loopback port, waits for the model to load and
talks to it over the ordinary OpenAI-compatible wire. No API key, no manual
server, no second terminal.

The file is picked in `/setup` - typed, or browsed on disk - or named in
`DMCODE_GGUF`. Everything the server needs goes in `DMCODE_LLAMA_ARGS`
(`--ctx-size 16384`, `--n-gpu-layers 99`, and so on; it is llama-server's own
command line, split on spaces). The binary is looked for in the project's
`llama/` folder, then `DMCODE_LLAMA_SERVER`, then `PATH`, and it is shut down
again when dmcode exits. A model that fails to load never blocks startup:
detection falls through to the usual providers.

A local model is also the one most likely to run out of room mid-sentence, so
this release is a good place to read the next item.

### A turn the model ran out of room for

A tool call the model could not finish used to end the whole turn with
`unexpected end of JSON input`, which reads as a bug in dmcode rather than as a
limit: the output cap had cut the call's arguments off part way through, the
call was discarded, and the work it was about to do simply did not happen.

Now the endpoint is asked the same question **once more**, with a note that the
call was too big and that nothing was applied, and - where the endpoint reports
its token usage - a budget of twice what the call had already used. A few rules
keep that from being a surprise:

- the re-ask only happens while nothing has been shown yet, so an answer is
  never printed twice;
- a request that carries a budget of its own is left alone, which keeps the
  tool-support probe a single fast request;
- if the second attempt is cut off too, you get the original truncation, not
  whatever the failed re-ask had to say.

The agent is also told to keep arguments small in the first place: one hunk per
`edit_file`, a new file written short and then extended, and no essay before a
call. A model that insists on one huge call still gets the error - that is the
honest answer, and the message now names the token count it hit.

### The agent stops repeating itself

Three separate faults let a single word send the model into an endless
`list_dir` - the same call, byte for byte, until the runner cut the turn off.
Any one of them alone would have been survivable.

- The session store handed the runner a snapshot taken at `Create`, while the
  runner reads the conversation back out of the object `AppendEvent` mutates.
  Every request therefore carried an empty conversation: the model never saw
  your prompt, never saw the result of the tool it had just called, and had no
  way to know it had already asked.
- Tool arguments were never put on the wire. `functiontool` fills in
  `ParametersJsonSchema` and leaves `Parameters` nil, and the converter read
  the nil one, so all eleven tools were advertised as `{"type":"object"}` - as
  taking no arguments at all.
- The optional arguments of `read_file`, `edit_file`, `list_dir`, `grep` and
  `run_command` were all marked required by the schema generator, so the model
  was asked to pass `limit_lines` and `recursive` on every call - a contract it
  cannot honour, because it does not know the defaults.

With the loop gone, the reason it could spin is gone too. `list_dir`, `grep`
and `glob` used to report truncation as a bare `... (truncated)` with no way to
ask for the rest, so the only move left was to repeat the call and get the same
truncation. All three now return one page at a time with `offset`, `returned`,
`total`, `next_offset` and `truncated`; `grep` grows `context_lines`, which is
what makes it an answer rather than a list of line numbers.

### Only the line that changed is redrawn

Streaming used to rebuild and re-wrap the whole transcript on every token. The
render cache is now per-line, index-aligned with the history, so a token
re-renders only the line whose text changed - and a test compares the cache
against a full rebuild, so it cannot quietly stop matching.

### Symlinks no longer walk out of the project

The workspace boundary was a lexical check on the path as written, which left a
soft spot: a symlink *inside* the tree could reach files outside it. `write_file`
has to be allowed to create files that do not exist yet, so nothing can be
resolved before it is touched - the tools that actually open something re-check
the path after dereferencing links, `write_file` checks the deepest existing
ancestor of the target directory, and `grep` skips symlinked entries instead of
reading through them.

### `/proxy` is a dialog

Setting a proxy used to drop the argument before using it, so `/proxy <url>`
tried to parse the word `/proxy` as part of the address and `/proxy off` fell
through to the agent as a chat message. It is now a dialog in the style of
`/setup`: the current state is in the title, the menu covers turning it on,
editing the bypass list, turning it off and testing the connection, and an
invalid address keeps the field on screen with the reason in the status bar.
The typed fast paths still work beside it.

`ctrl+l` clears the screen and `ctrl+n` starts a session, both through one
method - the palette's copy of that behaviour had already drifted, and three
implementations of one action is three chances to drift again.

### Configuration

| Variable | What it does |
|---|---|
| `DMCODE_SESSIONS_DIR` | where conversations are kept (default `~/.dmcode/sessions`) |
| `DMCODE_LLM_RETRIES` | attempts per endpoint before failing over (default 3) |
| `DMCODE_LLM_RETRY_MS` | first backoff pause, doubling after that (default 500) |
| `DMCODE_ASK_TIMEOUT` | seconds before a question picks its own answer (default 0 — off) |
| `DMCODE_GGUF` | a `.gguf` model to run through a self-started `llama-server` |
| `DMCODE_LLAMA_ARGS` | that server's own flags, e.g. `--ctx-size 16384` (default none) |
| `DMCODE_LLAMA_SERVER` | where `llama-server` is, if not in `llama/` or on `PATH` |
| `DMCODE_GGUF_STARTUP` | seconds to wait for a model to load (default 180) |

# dmCode v0.1.4

The interface gets out of the way, there are more providers that are genuinely
free, and dmcode works behind a proxy.

## Install

```bash
# macOS / Linux / BSD
curl -fsSL https://raw.githubusercontent.com/dedomorozoff/dmcode/main/install.sh | bash
```

```powershell
# Windows (PowerShell)
irm https://raw.githubusercontent.com/dedomorozoff/dmcode/main/install.ps1 | iex
```

Or from a checkout:

```bash
make install       # -> $(go env GOBIN), or GOPATH/bin
```

Or with Go 1.26+:

```bash
go install github.com/dedomorozoff/dmcode@latest
```

## What's new since v0.1.3

### Four more free providers

The setup wizard now offers **Cerebras**, **NVIDIA NIM**, **SambaNova** and
**Hugging Face**. All four issue a working OpenAI-compatible key on signup with no
card attached, and each was probed live before being listed — `/v1/models` answers,
so a key from the signup page is all it takes to reach the agent. NVIDIA NIM alone
serves eighty-odd models, including GLM, Kimi and Nemotron.

**GitHub Models** and **Mistral** were already picked up from a key in the
environment but were missing from the wizard, so they are offered there too.

The preset table and the wizard are two hand-maintained copies of the same
endpoints, free to drift with nothing to show it: a user with `NVIDIA_API_KEY`
exported would run on one model, and the same user picking NVIDIA in `/setup` on
another. The preset list is now a named function and a test compares it against the
wizard by URL, model and wire.

### The status bar says what matters

It carried the model name, a run of hotkeys, the mode and the state. The model was
the third place on screen showing it — the header and the sidebar already have it —
and the hotkey list was a fixed string competing for one row, so on a narrow
terminal it was the part that dropped off, leaving `ctrl+p │ ctrl+y │ esc` half
printed. Neither earns its place.

The bar is now the mode badge leading, then the state, then whatever status fits.
The mode leads because it decides whether the agent is allowed to touch your files,
so it is the one thing that must never be hunted for.

### `tab` means one thing

It completed a suggestion inside a `/` command and switched mode everywhere else —
the same key doing two unrelated things depending on what happened to be in the
input. The command list is now picked with the arrows, which leaves `tab` meaning
one thing everywhere: the mode.

### The command list is a dialog

Typing `/` opens a bordered dialog just above the input, in the same chrome as
`ctrl+p`. `↑` `↓` move through it, `enter` runs the highlighted command, `esc`
closes it and keeps what you typed.

It is drawn **over** the chat panel rather than taking rows from it. As rows of the
frame the list shrank the transcript every time a `/` was typed and jumped back when
it closed, and on a short terminal it ran into the bottom of the screen with the
input box still to fit. The frame is now identical with the dialog open and closed.
Only the chat panel's columns are rewritten, so the sidebar — model, folder, tools —
stays readable while you pick.

### The sidebar reports what changed

The SESSION block now carries a file count and a signed line count:

```
 SESSION
  sess-1448381972…
  turns: 4
  tools: 11
  files: 3
  +128 -34
```

The numbers come from the tools, not the interface: every write passes through one
place, and it is the only place that knows a file's before and after. The tally is
diffed against the content a file had when the session first touched it, so an agent
that rewrites one line three times has changed one line — the sidebar reports the
end state, not the agent's steps. The block stays hidden until something has
changed, and `/new` clears it.


### Behind a proxy

`HTTP_PROXY`, `HTTPS_PROXY` and `NO_PROXY` are honoured, so a proxy already
configured for the rest of the system works with no setup. `/proxy` shows the
setting, changes it, and says whether the provider answers through it:

```
/proxy                          show what is in effect
/proxy 127.0.0.1:3128           set one (a bare host:port is fine)
/proxy off                      clear it
/proxy no localhost,127.0.0.1   bypass list, without touching the proxy
```

The change applies to the running session and is written to `.env`, so it survives
a restart. Two details worth knowing:

- Go's own `http.ProxyFromEnvironment` reads the environment once, on the first
  request, and caches it — a proxy set from inside the program would appear to do
  nothing until a restart. dmcode consults the proxy per request instead, which is
  what makes `/proxy` take effect immediately.
- `/proxy off` **removes** the variables from `.env` rather than just ceasing to
  write them. A proxy left in the file would be read back on the next launch and
  silently come back.

`localhost` and the loopback addresses are never proxied: a proxy that cannot reach
the machine's own services is common enough that following it would break local
providers that otherwise work.

## Assets

Binaries for `linux`, `darwin`, `freebsd`, `openbsd` and `netbsd` on `amd64`
and `arm64`, plus `windows-amd64` as both a raw `.exe` and a zip. Packages:
`.deb`, `.rpm`, Arch `.pkg.tar.zst`, and a termux tarball.

## Known limitations

*(At v0.1.3. Most of these are addressed in v0.1.4 above — see the current
section for what is still true.)*

- ~~No cancellation yet: `Esc` interrupts a turn, but a running shell command is
  not cancellable.~~ Fixed: the turn runs on a cancellable context. A child
  process still finishes on its own schedule.
- ~~Switching models starts a new session, so conversation history is dropped.~~
  Fixed: `/model` keeps the session id and the store.
- The transcript is re-rendered on every streamed token, so a long session can
  lag. The fix is an incremental per-line cache. **Still true.**
- The workspace boundary is a lexical check. A symlink *inside* the directory can
  still reach outside it, because `write_file` must be allowed to create files
  that do not exist yet and cannot be resolved first. **Still true.**
- The change tally counts what passed through the tools. A file changed by
  `run_command` is not counted, and neither is a change made outside the session.
- ~~`tab` is overloaded: it completes a suggestion inside a `/` command and
  switches mode everywhere else.~~ **Fixed in v0.1.4**: the command list is picked
  with the arrows and `enter`, so `tab` only ever switches mode.
- ~~`~/.dmcode/history.jsonl` is append-only~~ — a prompt that was rewound is
  still offered by `/history` until the next start. The session files are
  rewritten; the prompt history is not.

See [ROADMAP.md](https://github.com/dedomorozoff/dmcode/blob/main/ROADMAP.md)
for what is planned next.
