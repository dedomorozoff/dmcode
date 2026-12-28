# AGENTS.md — Guidelines for AI Coding Agents in `dmcode`

`dmcode` is an autonomous, terminal-based AI coding assistant inspired by Charmbracelet's `crush`, built with **Go**, **google/adk-go** (`google.golang.org/adk/v2`), and **Bubble Tea** (`charm.land/bubbletea/v2`).

> ### ✅ Verified — `ask_user`, `todo_*`, and attaching a picture; ⚠️ still unverified — the rest
>
> The `todo_*` and `ask_user` tools **were broken end to end and are now fixed**.
> They compiled, their unit tests passed, and in use they did nothing at all: the
> transcript showed a tool call and a schema-validation message, and no result.
> The cause was their **generated argument schema**, not their logic — see §4,
> "A tool's argument schema is generated from its Go type". `ask_user` took its
> options as a nested, closed, undocumented object, so every shape a model
> naturally sent was rejected; `todo_write` marked a step's `status` required, so
> a plan written without it was rejected whole. Both are fixed, and the fix is
> covered by tests that drive the exact payloads a model was observed to send
> through a real `runner.Run` turn.
>
> **Attaching a picture is verified on Windows against a live session**: a
> clipboard screenshot is read, drawn and attached, and a dropped path attaches as
> the path completes. Four bugs on that path were invisible until something was
> measured, and every one is worth reading before changing this feature — see §5,
> "Four bugs that only a measurement found". The one thing still unproven is the
> step after the attachment: no picture has been sent to a real vision endpoint, so
> nothing has confirmed that a live endpoint accepts the `image_url` data URL dmcode
> puts on the wire, or that the model then answers about the picture.
>
> **Headless `-p ... --output-format json` is verified against a live
> endpoint**: the eval baseline (2026-12-29, `deepseek-v4-1-flash-1017` at
> Coarena, commit `1e17e60`) ran three fixture tasks end to end, 3/3 passed, with
> per-task model, call, token and usage fields parsed from the JSON answer. See
> `evals/results/2026-12-28-190349Z-1e17e60-deepseek-v4-1-flash-1017.json`.
>
> Still unverified, and worth testing first:
> - **slash commands** in a live session: discovery, expansion, the
>   `allowed-tools` gate and the `/` list are covered by tests, and the turn a
>   command starts is asserted up to `beginTurn`, but no live session has run a
>   command file end to end;
> - **agent definitions** in a live session: discovery, narrowing, the refusal
>   of a primary agent and a `model:` that really lands on a second endpoint are
>   covered — the last against two fake endpoints — but no live model has ever
>   named one in its `agent` argument, so whether it picks the specialist the
>   description offers is a claim about the model;
> - **hooks** in a live session: the block, the exit code and the deadline are
>   driven end to end against a fake endpoint and a real shell, but no live model
>   has been refused by a hook and asked to carry on;
> - **the reading budget**: the streak, the note, its rendering and the wrapper
>   are covered by unit tests, but no live model has been told to stop reading
>   and seen to do it;
> - **auto-edit** (`/mode auto`, and a rule with `effect: ask`): the three
>   verdicts, the posture, the adapter to the ask broker and the mode's own
>   bookkeeping are covered — against a real decorated tool, a real reply
>   channel and the model's key path — but no live model has ever been refused
>   by an approval and asked to carry on, and no hand has typed `/mode auto` in
>   a terminal;
> - **permissions** against a live model: the decorator, the wire and the exit
>   code are driven end to end against a fake endpoint (the refusal reaches the
>   model as text and the process exits `2`), but no live model has been refused
>   and asked to carry on;
> - a **citation** — a `path:line` in the agent's reply that a click opens in the
>   editor. The click is driven end to end by a test that builds a real frame and
>   clicks the row, but no live session has done it, and the model has never been
>   asked for a citation against a real endpoint: whether it writes `path:line`
>   when asked is a claim about the model, not about dmcode;
> - `read_file`'s new paging contract — `offset_line` counts from one, and the
>   result carries `start_line` and `next_offset`. Whether a live model learns
>   the new numbering in one session is unmeasured;
> - `sub_agent`'s nested turn — a second agent with its own session, run from
>   inside a tool call. Unit-tested in isolation; not driven against a live
>   endpoint end to end, and not yet checked for its report fitting the parent's
>   context window without truncation problems.
> - that a session file read back after a restart is what a live turn would have
>   produced — the tests check the store in isolation, not the round trip through
>   `runner.Run`;
> - that the ask overlay's timer and channel behave against a **live** TUI turn —
>   the broker side is now driven end to end, but the overlay's own key handling
>   is tested with no ADK goroutine on the other end;
> - that `switch_mode`'s `EndInvocation` plus deferred `rebuildRunner` does not
>   strand the runner — the UI test covers the pending-mode bookkeeping only;
> - yolo mode has unit tests for the binding, the tool set and the badge, but no
>   TUI session has been driven through a real yolo turn;
> - the file half of a rewind (the turn journal in `internal/tools/undo.go`,
>   persisted by `journal.go`) is unit-tested and driven through a real turn in
>   `internal/host/checkpoint_test.go`, and the restart itself was checked on the
>   real binary with two processes — but no *key press* has been driven in a
>   live TUI session, so the overlay between `bindJournal`, `ctrl+z` and the
>   transcript is covered by tests of its parts, not of the whole;
> - `/rewind files` and `/rewind chat` are covered by UI tests against the real
>   journal; nobody has driven them against a live endpoint;
> - skills, RAG and `/compact` have unit and wire-shape tests, but no live model
>   has called `skill` or `rag_search`, and `/compact` has not been driven
>   through a real TUI turn against an endpoint;
> - the language server tools are driven against a **real gopls** (diagnostics,
>   definition and the note a write carries) and against a fake server for the
>   settle rules, but no live model has called one in a session, and only the
>   Go entry of the server table has ever been run: the `.ts`, `.py`, `.rs` and
>   `.c` commands come from each server's own documentation;
> - the write-time diagnostics are opt-in (`DMCODE_LSP=1`) and the 700 ms budget
>   has been measured only on a small module — a large one may answer too late
>   and the note is then simply absent, which is the designed behaviour and has
>   not been seen in practice;
> - the Linux/macOS clipboard image ladder (`clipimg` on `wl-paste`/`xclip`/
>   `osascript`) is unit-tested through the injected-command seam and compiles
>   for both platforms, but no real Wayland, X11 or macOS clipboard has ever
>   answered it — which on this machine is untestable, not an oversight;
>
> Also untested on Windows: the session file's permission mode, which `os.Chmod`
> cannot express there, so `TestSessionFileIsNotWorldReadable` skips itself.
>
> Verified on a live session 2026-11-24: `ctrl+z` after a tool-writing turn cut
> the model's memory, returned the prompt to the input, restored the file and
> left CHANGES clean. `TestLiveRewindCutsModelMemory` covers the runner half
> against a real endpoint; the rest was confirmed in the TUI by hand.
>
> Verified on a real double-click 2026-12-06: a Windows build launched from a
> classic console window hands the session to Windows Terminal and the interface
> appears there — the first launch of a session starts the terminal itself, so
> the same run also covers the positive half of `isConsole`. It did not, at
> first: see §1, "The Windows console".
>
> Known gaps, deliberately left and documented in the code: the workspace
> boundary is lexical and a symlink can escape it. The turn journal is no longer
> one of them — it is written to `~/.dmcode/checkpoints`, so a resumed session
> can undo its last turns; see §1, "The turn journal". (A rewind erases the
> prompt from both halves of the input history now — memory and
> `~/.dmcode/history.jsonl`. Process trees are killed everywhere too: a
> cancelled turn takes down what `run_command` started and interrupts a
> sub-agent's model call, and closing an editor terminal takes down the tree
> its shell started — see §4.)

---

## 1. Architecture & Stack Overview

- **Language & Runtime:** Go 1.25+ (configured for toolchain 1.26+ in `go.mod`).
- **Core Agent Framework:** `google.golang.org/adk/v2`
  - `llmagent` (`agent/llmagent`): handles tool execution, prompt formatting, reasoning loop.
  - `openaimodel` (`model/openaimodel`): OpenAI-compatible endpoint driver (Groq, OpenRouter, Mistral, GitHub Models, Ollama, etc.).
  - `runner` (`runner.Runner`): executes turns, streams events (`StreamingModeSSE`), manages session states.
  - `session` (`session.Service`): tracks conversation history and context window.
- **TUI Framework:** Charmbracelet's `bubbletea/v2`, `bubbles/v2`, `lipgloss/v2`.
- **Key Modules:** the code is already split into `internal/` packages:
  - `main.go`: startup only — flag parsing, `-C` relocation, then chaining the packages below.
  - `internal/config`: provider config and the `.env` file.
  - `internal/discover`: which providers the session can run on, and the llama-server around a local `.gguf`.
  - `internal/llm`: the OpenAI-compatible wire and the failover pool.
  - `internal/agent`: the system instruction (act and plan variants), agent construction, and the two tools that change what the agent *is* — `subagent.go` (delegation) and `modeswitch.go` (the plan→act switch).
  - `internal/tools`: the workspace instruments (`read_file`, `read_files`, `write_file`, `edit_file`, `apply_patch`, `list_dir`, `grep`, `glob`, `run_command`, `move_file`, `delete_file`, `web_search`, `fetch_url`, `project_map`, `git_status`, `git_diff`, `rag_index`, `rag_search`) **and the workspace boundary** they are confined to. `web_search` and `fetch_url` are the two instruments that reach past the boundary on purpose (DuckDuckGo HTML, no key; and the page a search finds), and both only ever read. `move_file`/`delete_file` exist because the only route before them was `mv`/`rm` through `run_command`, which the shell watcher could mark as "changed somewhere" but not invert — see §1's "The turn journal". `apply_patch` is the one editing tool that takes a unified diff; it parses and applies in memory before writing, and every write goes through `writeFileAtomic` so it is counted and undoable. `read_files`, `git_status`, `git_diff`, `rag_index` and `rag_search` are read-only. `todo_*` is added from `internal/todo`, not here.
  - `internal/skills`: OpenCode-compatible skill discovery and the `skill` tool. Sources are `.opencode/skills`, `.claude/skills`, `.agents/skills`, native `.dmcode/skills` (workspace and home), and `~/.config/opencode/skills`; a skill is a nested `SKILL.md` or a flat `.md`. The id is path-derived and exact; frontmatter `name` is only a label. Later sources override earlier ones, so project beats global. `metadata.opencode/autoinvoke: false` and `disable-model-invocation: true` keep a skill out of the advertised list while leaving it loadable by id. The tool is appended to both act and read-only sets in `main.go`, so plan mode and sub-agents can use it.
  - `internal/rag`: the local retrieval index. A JSON file under `~/.dmcode/rag` (override `DMCODE_RAG_DIR`), one per workspace, containing line-numbered chunks and a BM25 index derived on load. `Build` walks text files and optionally saved conversations; `Search` never rebuilds. The index is a cache, not history.
  - `internal/compact`: manual `/compact`. It calls the same public `compaction.NewLLMSummarizer` ADK's tail-retention path uses, summarizes all but the newest eight events, and appends a `session.Event` carrying `Actions.Compaction.CompactedContent`. It works even when automatic compaction is off.
  - `internal/eval`: the eval suite runner — loads `evals/tasks/*/task.json`, copies each fixture to a temporary workspace, runs the headless binary with isolated dmcode state, measures the diff, runs the grader commands and writes dated/model/commit JSON results under `evals/results/`. `eval.go` dispatches `dmcode eval`, and `make eval` runs the suite through the built binary.
  - `internal/export`: a stored `memsession.Transcript` as one Markdown document. Prose stays prose, consecutive tool traffic is folded into `<details>`, a diff stays a diff, and a truncated session or an unanswered turn says so. Pure, so the document is asserted line by line without a terminal; `internal/ui/export.go` adds the path check and the goroutine.
  - `internal/mcp`: external MCP servers — config from `~/.dmcode/mcp.json` and the workspace `.mcp.json` (the common `mcpServers` format, a stdio `command` or a `url`), one lazy `mcptoolset` per server, wired through `llmagent.Config.Toolsets` so a dead server costs nothing until a turn needs it. Each server's tools are wrapped in the same `budget → perm → hooks → toolerr → audit` chain as built-in tools; `States` is the one eager pass: what each server offered, or why it could not be asked.
  - `internal/ui`: the Bubble Tea TUI — `ui.go` (event loop, status bar, turn
    plumbing), `frame.go` (frame geometry, assembly, selection paint),
    `theme.go` (the chat's chrome styles, and names for the palette that
    `internal/theme` owns), `render.go` (row rendering, `rowStyle`, `renderHistory`, cell wrapping),
    `markdown.go` (reply rendering), `mode.go` (plan/act, and the pending
    agent-requested switch), `history.go` (prompt history, `/cd`), `rewind.go`
    (ctrl+z, session switching), `jump.go` (clicking a change opens the file at that line),
    `sessions_view.go` (the `/sessions` overlay), `ask_view.go` (the
    question overlay and the sub-agent notes), `plan_view.go` (the plan
    block), `git_sidebar.go` (the repository snapshot, read off the
    frame path) and `sidebar_sections.go` (CHANGES, GIT, MCP).
  - `internal/budget`: the soft limit on a run of reading. A twelfth call in a
    row that only reads comes back with a note — make the edit or answer — added
    to the result the model was waiting for, and drawn under it, because the user
    is reading the same transcript. Counts a streak, not a turn (the counter
    resets on an edit, which is the fact that matters and needs no turn boundary
    plumbed through every entry point), and asks `perm.Classify` what a read is
    rather than keeping its own list.
  - `internal/perm`: the policy between the agent and its instruments — rules
    `{action, resource, effect}`, last match wins, and one decorator around
    every tool. An effect is `allow`, `deny` or `ask`, and a call that asks
    blocks on the user's answer through `ask.Broker.Approver`; a posture
    (`Set.SetPosture`) answers for the calls no rule names, which is what
    auto-edit mode is. The decorator is the whole of the enforcement: there is no
    second place a rule is checked, because a second place is a second answer
    to "may this run".
  - `internal/commands`: the workspace's own slash commands — a Markdown file
    with frontmatter in `.dmcode/commands`, `.opencode/commands` or
    `.claude/commands`, global or per project. A command is a prompt with holes,
    not a program: three substitutions, one of which executes and only when the
    author listed `run_command`.
  - `internal/subagents`: the workspace's own agent definitions — `.dmcode/agents`,
    `.opencode/agents`, `.claude/agents`, global or per project. A definition
    names tools that the delegation is *narrowed* to, a model that moves it to
    another endpoint, and a mode. `sub_agent` takes an optional `agent`; with
    none it is the read-only research agent it always was.
  - `internal/hooks`: the user's own commands around a tool call —
    `.dmcode/hooks.json` and `~/.dmcode/hooks.json`, both applied. It is a second
    decorator around the same tools, outside the permission one: permissions →
    PreToolUse → the tool → PostToolUse.
  - `internal/theme`: the pigments both halves draw with. It sits below `ui` and
    `editor` because the dependency runs from the TUI into the editor and the
    editor cannot import the TUI: its chrome used to be its own 256-colour
    indices (greys 240/253, a cyan directory, an orange icon, a blue status
    chip), so opening the editor changed the hue family. Two complete palettes
    (`DarkPalette`, `LightPalette`) and a mode (`auto | dark | light`, persisted
    in `settings.json`); switching repaints both halves through `OnChange`,
    because a style is a value that captured its colours when it was built.
    Roles, not colours; a dark text role clears 3:1 against black *and* white, a
    light one 4.5:1 against white; fill roles (a badge, a selection, a diff wash)
    are a separate group, so brightening one cannot make a diff line illegible.
    The syntax theme stays in `internal/editor/syntax` — a language's colours
    are the language's, not dmcode's chrome.
  - `internal/memsession`: the session store — the ADK `session.Service` dmcode runs on, plus the JSONL persistence under `~/.dmcode/sessions`.
  - `internal/host`: the turn without a terminal — opens the store, builds the agent and the runner, and prints `-p` output. `host.RunnerConfig` is the one place the app name, the compaction threshold and auto-create are decided, so the TUI and a headless run cannot be served by runners that disagree.
  - `internal/textround`: what one text part adds to a round that may already have been streamed — the rules that keep a closing response from being printed twice. The TUI and the headless printer share it.
  - `internal/todo`: the agent's plan — the store behind `todo_write`/`todo_set`/`todo_read` and the `/todo` view.
  - `internal/ask`: the broker between the `ask_user` tool and the question overlay. Its own package because `tools` cannot import `ui` and `ui` does not build tools; the `Broker` is the seam.
  - `internal/i18n`: user-facing strings; English is the source language, `catalog_ru.go` holds the Russian one.
  - `internal/imgprev`: turns image bytes into a picture in the terminal and into
    the reduced bytes that go on the wire. Two outputs from one input, in that
    order, so what is drawn is what is sent. `Load` does all of it. `Render` and
    `Decode` are the editor's half of the same package: the first draws one frame
    at a width the caller chooses, the second decodes an animation frame by frame —
    exported rather than copied so a picture looks the same whichever half of
    dmcode opened it.
  - `internal/clipimg`: reads the clipboard's picture. A package of its own
    because the answer is entirely platform-specific — a Windows screenshot is a
    DIB, a macOS one a file URL, a Linux one an image URI from whichever tool owns
    the selection — and nothing about that belongs in the TUI.
  - `internal/winterm`: whether a Windows session should move itself into Windows
    Terminal before it draws, and the code page fix for when it cannot. The
    decision is a pure function of the environment; the syscalls are twelve lines
    around it.

### Mouse selection

`MouseModeAllMotion`, not `CellMotion`. Cell motion is enough for the wheel, but
a drag only arrives as `MouseMotionMsg`, and cell-motion reporting never sends
one — so selection and scrolling cannot both be had under `CellMotion`. The cost
is that the terminal's own drag-select is gone while the mouse is on, which is
what `/mouse` is for; that trade is stated in the comment on the `MouseMode`
line in `View`, because it is otherwise invisible.

Three decisions in here are the ones to keep:

- **The clipboard is fed from `m.frame`, not from `m.history`.** `frame` is the
  last frame handed to the renderer, cached in `View` *after* `paintSelection`.
  Copying the history instead would hand back unwrapped lines and the render's
  gutter markers — not what the user pointed at.
- **`selectionCells` normalises the two corners.** A backwards drag must copy in
  reading order; storing them as anchor/focus and sorting at read time is what
  makes that true.
- **`highlightCells` re-arms reverse video after every SGR**, rather than
  wrapping the selected slice in it once. A styled row carries its own resets and
  a wrapper applied at the front is cancelled by the first colour change, so the
  selection would visibly stop halfway along a line.

Columns are cells, not bytes and not runes: the loop decodes each rune and asks
`ansi.StringWidth` for its width, because a CJK character is two cells wide and
counting runes cuts the first one in half. `TestSelectionCountsWideRunesAsTwoCells`
is the one that would catch a regression there.

### The look

`internal/ui/theme.go` owns the palette and the chrome styles, and the call
sites name a role (`cAgent`, `cTool`, `cErr`) rather than a colour. The pigments
themselves are `internal/theme`, because the editor draws with them too and
cannot import the TUI. Four decisions are worth keeping:

- **The reply is the terminal's own foreground** (`cAgent` is
  `lipgloss.NoColor`). A painted body is a body unreadable on the profile it was
  not tuned for: the old white reply vanished on a light terminal, because 15 is
  a terminal's *brightest* colour, not its default one. Every other colour here
  is a signal, and a signal needs a background to stand against.
  `TestTheReplyUsesTheTerminalsOwnColour` is the guard.
- **Every text role clears 3:1 against black *and* white.** The pigments are
  mid-tone on purpose; `TestPaletteStaysReadableOnBothProfiles` computes WCAG
  contrast, so a nicer-looking shade that fails on a light profile is a test
  failure rather than a taste argument. A real light theme — darker inks rather
  than middle ones — is still a plan item; the middle tones are a compromise and
  are documented as one.
- **The logo's ramp is applied in `renderHistory`, not in `rowRows`.** rowRows is
  what the width tests compare against the plain art, and the logo is dropped
  whole when it does not fit; a ramp that added a cell would make the banner
  disappear on a terminal that used to hold it. `TestTheLogoRampKeepsItsWidth`
  strips the escapes and measures the cells.

The chrome follows from the same rule: rounded borders, the sidebar a step
dimmer than the chat panel, and the input box the only accented frame, because
it is the one target on screen. A test that hard-codes an SGR instead of asking
the style fails the next time the palette is tuned — `sgrPrefix` and
`backgroundSGR` in `theme_test.go` are how a test says "this row is dimmed"
without naming the pigment.

### The Windows console

`internal/winterm`. A Windows build started by double-clicking `dmcode.exe` used
to open in the classic console, where this interface is unreadable: conhost decodes
the program's UTF-8 bytes by the console code page (866 on a Russian Windows, 437
on an English one), so each block glyph of the logo arrives as two or three
letters, and the font it draws with was chosen for cmd, which has no reason to hold
the marks the interface uses. Windows Terminal is Unicode-native and ships with
Windows 11, so the session hands itself over before it draws anything.

Four decisions:

- **The decision is a pure function; the act is twelve lines of syscall.**
  `Decide(Options) Decision` reads only what the environment says — interactive or
  not, a console or not, the `DMCODE_NO_WT` / `WT_SESSION` / `TERM_PROGRAM` /
  `ConEmuANSI` / `ANSICON` / `DMCODE_RELAUNCHED` markers, the path to `wt.exe` — so
  `winterm_test.go` covers every rule on any OS, and only `Relaunch`, `isConsole`,
  `findWt` and `spawn` are Windows-only.
- **`DMCODE_RELAUNCHED` is set on the child and checked before the move.** Without
  it, a Windows Terminal that did not set `WT_SESSION` — an older build, a stripped
  environment — would be handed the session on every start, and the window count
  would grow without bound.
- **The command line is carried over, never rebuilt.** `wt -d <cwd> <exe> <args…>`
  treats the first non-option token as the command and everything after it as that
  command's line, so `-s`, `-C` and a prompt with spaces arrive exactly as typed.
  Re-quoting them through a shell would be a second parser and a new class of bug;
  `main` snapshots `os.Args` before `-s` is taken out of it, which is why `-s`
  survives the move that `takeResumeFlag` would otherwise have eaten.
- **The code page is the fallback, and it is put back.** With no Windows Terminal,
  or with `DMCODE_NO_WT`, the console is switched to UTF-8 and restored on exit —
  the code page belongs to the window, so leaving it at 65001 would garble the next
  legacy program the user runs in that shell. `-p` and `--version` are never
  relaunched (a window that closes by itself would eat the answer, and the exit code
  would come from the launcher), and neither is a pipe, a pty, or a console that is
  already Windows Terminal.

Verified against the real `wt.exe`: `wt -d <dir> cmd /c …` writes its file into
that directory, and `spawn` — `DETACHED_PROCESS`, the marker in the child's
environment — starts that app-execution alias and outlives the caller.

**Measured after it shipped, and it was wrong: the launcher was started hidden.**
`HideWindow: true` sets `STARTF_USESHOWWINDOW` with `SW_HIDE`, and the first
`ShowWindow` call of a process ignores its own argument in favour of that value —
and the first launch of a session starts Windows Terminal itself rather than
handing a tab to one that exists. Its window was therefore born hidden: with the
flag set, every top-level window of the process reported `IsWindowVisible ==
false`, including one titled `dmcode — [untitled]` that was running perfectly.
Because the terminal is single-instance, every later double-click forwarded a tab
into that invisible window: the console `main` returned from closed as designed
and nothing appeared, which reads as the terminal crashing at launch.
`launchAttr` now hides nothing — Windows Terminal is a GUI application, so no
console flashes either — and `TestTheLauncherIsNotStartedHidden` holds the bit.
The whole path was re-measured afterwards: `cmd.exe` → `dmcode.exe` → the
launching process gone → a window with a handle and the title `dmcode —
[untitled]` → dmcode alive. That run also exercises the positive half of
`isConsole`, which the earlier note had recorded as unproven.

Still unproven: the handover when a *visible* Windows Terminal is already
running (the tab joins it), and any Windows Terminal older than 1.25.

### The rhythm of the transcript

Four decisions make a long session readable at a glance, and each is a thing
that reads fine in code and wrong on a screen full of text:

- **The turn gap is drawn, not stored.** A blank row before every prompt but the
  first separates one turn from the next; `renderHistory` writes it from the
  shape of the history. Appending it to `m.history` would put a message nobody
  sent into the record that a rewind counts, `/debug` lists and an export prints.
  Because `rowRefs` is positional, the drawn row pushes a zero ref — a screen row
  without an entry shifts every citation below it by one, and a click then opens
  the wrong line silently. `TestTheClickIndexCountsTheTurnGap` is the guard.
- **The gap is asked for by a condition, not repeated.** `lastRowBlank` remembers
  whether the row just written was empty, so a rule that wants a gap where one
  already exists is still one gap. The welcome block already ends with a blank
  line; a second one would leave the first screen with a hole in it.
- **The prompt wears a bar on every row of it.** `▌` (a half block) rather than
  `│` (box drawing): a font may draw the box vertical with a gap above and below,
  and the bar then reads as a dashed line. A marker on the first row only leaves
  the wrap looking like something the agent said.
- **The key hint is a table, not a sentence.** `keyRows` splits the translated
  hint on the middle dot its translations already use, right-aligns nothing and
  left-aligns the keys, and lays out two columns when the panel holds them —
  falling back to the wrapped sentence when it does not, because half a hint is
  not a hint. Keeping the i18n string whole is why the layout is the renderer's
  job: one string per language, not one per key.

**The glyphs are part of the palette.** `⏺` (U+23FA) and `⎟` (U+239F) look like
the right marks and are *missing* from both Cascadia Mono and Consolas — the
fonts answer with `.notdef`, so a machine whose terminal does not fall back to a
symbol font opens every tool line with a tofu box. `●` and `│` are in both at one
cell. This is not visible in code review and only appears in a picture of the
frame; it is why the visual pass is done on a rendered PNG as well.

**A result that does not fit says so, and can be opened.** The transcript caps a
tool result at eighteen lines, and the marker it leaves — `+12 more lines ·
click to expand` — is a promise, so something has to keep it. Three decisions:

  - **One renderer, two caps.** `renderToolResultLimit` is the only
    implementation; the transcript calls it with the caps and the click calls it
    with none. A second renderer for the expanded form would be a second answer
    to how a result reads, and the two would drift the first time a shape was
    added.
  - **Both forms are stored, keyed by history index.** `clippedResults` holds
    the capped and the whole text for a row that was cut; re-deriving the capped
    form at click time would be a rendering that could disagree with what the
    reader is looking at. The index is the same key `rowRefs` uses, and it is
    why a rewind calls `forgetClipped`: a history that shrinks can grow again
    over the same indices, and a stale entry there would make a row clickable
    that has nothing more to show.
  - **`codeRef.expandable`, not a path.** A clipped row's ref carries the
    history index and no file, so a click opens the result and leaves the
    `alt+g` walk alone (it asks `ok()`, which is still about files).
    `/expand` is the same toggle without a mouse — `/mouse` can be off, and a
    terminal that reports no clicks has no other route to the rest of a result.

**The editor has no palette of its own.** Its chrome (frame, gutter, status
band, tree, git marks, diff washes, search hits, selection) draws from
`internal/theme` like the chat does; the syntax theme stays in
`internal/editor/syntax`, because a language's colours are the language's. The
tree's file names carry no colour at all — body text is the terminal's own ink,
which is the only foreground readable on a profile nobody chose. Two tests hold
it: `TestTheEditorChromeIsTheSharedPalette` compares the styles a reader sees,
and `TestTheEditorHasNoColoursOfItsOwn` scans the package's sources for a
256-colour literal, because a table catches a value that was *edited* and only
the scan catches one that was *added* at a call site — which is how the second
palette grew the first time.

**A palette is two palettes and a switch.** `theme.Palette` is one complete set
of roles; `DarkPalette` keeps the mid-tones that clear 3:1 on both profiles, and
`LightPalette` is darker inks that clear 4.5:1 on white — a mid-tone cannot, and
that is the difference between a theme and a compromise. The mode is auto, dark
or light: auto asks the terminal (`tea.RequestBackgroundColor` in `Init`) and
follows the answer, and an explicit choice is never overruled by it. `/theme`
without an argument reports the mode and the syntax instead of guessing, because
the three modes look identical to someone who has seen only one.

The hard part is that a switch has to repaint *everything*. A style is a value
that captured its colours when it was built, so both halves rebuild their styles
through `theme.OnChange` — the chat's, its markdown renderer's, and the editor's
`ApplyTheme` — and `rebuildTheme` re-derives the hex roles before it builds a
single style. A style built at init is a style that keeps the palette of the
moment the program started, and the symptom is `/theme light` turning the frame
light while every heading and reply stays dark. `TestASwitchRepaintsTheChat`
and `TestThemeLightRepaintsTheScreen` are the guards; the second one renders the
transcript, because a switch that dirties nothing leaves cached rows in the old
colours until they scroll.

**A command is not its own prefix.** `commandArg` cuts a command's name off the
line and answers whether the line is that command at all: the name has to end the
line or be followed by a space. `strings.CutPrefix` alone matched `/new` inside
`/newer`, so a prompt beginning "/newer idea" reset the session, and the guards
that looked like they fixed it (`return m, nil` on a non-space argument) dropped
the prompt instead of passing it on — a message the user watched disappear. Every
branch of the dispatcher uses the helper now, and
`TestAPromptThatStartsWithACommandReachesTheModel` is the guard.

**Degrading is measured, not assumed.** A style renders truecolor escapes and
the *writer* downsamples them (`colorprofile.Writer`), so a test that calls
`Style.Render` and looks at the result sees truecolor whatever profile it
thought it was testing — the first attempt at this returned an empty string and
would have "proved" that every role survives. Measured properly through a
writer, a 16-colour terminal merged `ACT` with `PLAN` and a tool call with a
passing check; both were split (plan is cyan now, a tool call is teal). Two
merges are accepted and written down instead: sixteen slots hold one saturated
blue, shared by a heading and the prompt (which is bold and barred), and
`WORKING` shares bright red with `STOPPED`, where the word does the work.
Trading the truecolor palette for distinctions only a 16-colour terminal needs
is the wrong direction, and `TestTheRolesSurviveASixteenColourTerminal` names
the pairs whose merge would change meaning.

### From a change in the transcript to the file

A `kindDiff` row can be clicked and the editor opens the file at that line
(`internal/ui/jump.go`). Five things about it are not obvious, and each is one
that reads fine until it is wrong:

- **The line number has to survive as a value, not as text.** By the time the
  click arrives the row is styled, gutter-numbered, maybe wrapped onto a second
  screen row and maybe ANSI-truncated, so the number is a `codeRef` beside the
  rendered row (`renderedRows`). Reading it back out of the drawn row would mean
  re-deriving the gutter's own arithmetic — including which blank gutter was a
  wrapped continuation — which is the "answers a different question" mistake.
- **`cachedLine` holds the refs, not just the strings.** The render cache exists
  so a streamed token re-wraps one line, which means most frames reuse it. A
  cache that kept the rows and dropped the refs would empty the click index on
  exactly those frames: the click works once, then stops working on every message
  that scrolls past. `TestTheChangeIndexSurvivesTheRenderCache` is the guard.
- **A screen row is not a transcript row.** `transcriptTop()` (the header, when
  it is up, plus the panel's own top border) and `vp.YOffset()` are that
  arithmetic. The tests build a real frame, *find* the change row in it and click
  there, so an off-by-one fails instead of jumping somewhere plausible — the four
  mutations worth trying are `transcriptTop`, the cached refs, the `hostCall` flag
  in `Host.Release`, and `jumpFrom`.
- **A box on screen is a box on screen.** With an overlay up, `buildFrame` draws
  the box and not the chat, so the hit test's arithmetic is answering about a
  screen that is not there. `chatOverlayUp` covers the command list too, which
  is painted *over* the panel rather than replacing it: those transcript rows are
  still in the frame, and the row under the pointer would be the one behind the
  list.
- **`alt+g`, not `ctrl+g`.** The editor answers `ctrl+g` with its git panel
  before the chat sees the key, so the mnemonic would work in a bare chat and do
  nothing once the editor existed — §5's `ctrl+v` trap from the other direction.
- **`Host.Click/Motion/Release/Wheel` set `hostCall`, exactly as `Host.Key`
  does.** A jump taken from a click that arrived through the editor is *inside*
  the editor's `Update`, and a direct `m.ed.Chat = false` there is clobbered by
  the copy that `Update` returns — the jump would be lost every time, silently.

A `-` row carries the old file's number and lands on the replacement: the block
trims a shared prefix and suffix off both texts and numbers both sides from the
same place, so the line a removal used to be on is the line its replacement is on.

### A place the reply named

A `path:line` in the agent's own prose is a place too, and it is clicked the
same way (`internal/ui/cite.go`). Three things about it are worth keeping:

- **The citation is read out of the drawn row, not out of the model's text.**
  The markdown renderer may have styled part of it — `**internal/ui/ui.go**:412`
  arrives as `internal/ui/ui.go:412` on screen — and a styled run still says the
  same thing as an unstyled one. The row is stripped of its escapes and read
  from there, so what is found is what the user is looking at.
- **The extension is the whole of the "is this a place" decision.** There is no
  rule that separates `internal/ui/ui.go:412` from `example.com:8080`: both are
  a path, a colon and digits. The list of extensions a citation may name is
  what tells a file from a domain, and a URL is skipped whole so an address
  ending in `.go:12` stays an address.
- **A row may name several places, and the first one wins.** The first is the
  one the sentence is about. The alternative — a list per row, cycled by
  repeated clicks — buys a keypress on a row that almost never has two
  citations, and costs the click its meaning.

The citation is *marked* — the tool colour and a weight — because a thing that
can be clicked and does not look like it is a thing nobody clicks. An underline
was tried and dropped: lipgloss paints it a character at a time, so one citation
became a hundred escape sequences. The marking happens in `mdInline`'s plain
run, cut into pieces and rendered side by side, because a style applied around
an already-rendered string nests two escape sequences and the inner reset
cancels the outer one for everything after it.

### Code in a reply

A fenced block is collected whole before it is drawn, and a fence that names a
language is coloured by that language's lexer (`internal/editor/syntax`). Three
decisions:

- **The block is collected, not streamed line by line.** A block comment or a
  multi-line string is one token; colouring each line as it arrives would break
  the token at the first line that is only half of it.
- **The tag is the first word of the info string, and no tag means no guess.**
  `` ```go title=main.go `` is Go; a bare fence keeps the single code colour,
  because guessing a language from the text would restyle a block the author
  deliberately left plain.
- **Highlighting paints, it does not rewrite.** A highlighted row is cut to the
  panel after styling (`indentCodeRow`), and `cutCells` is measured in cells and
  escape-aware, so a long line is cut without splitting an escape or a rune.
  `TestAFencedBlockIsHighlightedByItsLanguage` asserts the stripped text is
  identical to the plain path.

The renderer is handed the same highlighter the diff blocks use
(`uiModel.diffHighlighter`), so a reply and a change block read in one theme.

### The editor's empty buffer

`internal/editor/editor` always has a tab, so there is always a buffer to type
into and a `cur()` that cannot be nil. `renderPaneRows` indexes
`tabs[pane.tabIdx]` outright and about a hundred other places call `cur()`, so
that tab is load-bearing and cannot simply be deleted — which is why the fix is
presentational rather than structural: `tab.scratch()` derives "this is the
standing empty buffer, not a file" from the state already there (no path, not
dirty, nothing typed), and everything that draws it asks that.

Three consequences, each with a test in `scratch_tab_test.go`:

- **Derived, not tracked.** A `bool` set once would have to be unset in every
  path that clears a buffer; the predicate cannot disagree with the buffer.
- **It is dropped when a file opens** (`openPath`), not just hidden. Left in the
  slice it is an invisible tab 1, and every tab the user can see is numbered
  from 2 — and `Alt+1..9` jumps by real index, so the numbers and the keys
  would disagree.
- **Both tab-closing paths ask `lastTabIsEmpty()`** — `closeActiveTab`
  (`ctrl+w`) and `closeTabAt` (`ctrl+x`, middle-click) each decide "the last tab
  going means quit" independently. A rule written into one of them is a trap in
  the other, which is exactly what `TestCloseLastTabReturnsQuit` used to pin.

### The `/` list

Typing `/` builds the list through `rankCommands` and `commandRank`
(`internal/ui`), and neither is a prefix filter. Three grades, lower first: an
exact name, a name starting with what was typed, and a name containing those
letters **in order**. The third is the whole point — with prefix matching alone
`/p` is `/proxy` and nothing else, so one keystroke left one row and the list
closed the moment it opened. A length tie-break inside a grade settles what the
rank cannot (`/md` is `/mode`, not `/models`), and the highlighted row is the one
a single `enter` takes, so its being the *likely* one is the whole contract.

**`@` is the same list with files in it** (`internal/ui/atfiles.go`). Typing a
mention opens the picker the `/` commands use, narrowed by `rankAtFiles`, and
`enter` completes the word. Four decisions:

- **The walk is the tools' walk.** `tools.WorkspaceFiles` uses `resolve` and
  `isIgnoredDir`, so everything the picker offers is something the agent may
  read; a picker with its own walk would offer paths the boundary then refuses,
  and two lists of directories to skip would drift.
- **The list is walked once per folder, on a goroutine.** `needAtFiles` starts it
  on the keystroke that typed `@`, `atFilesMsg` fills the cache, and the filter
  runs in memory. A walk inside `Update` freezes the frame on exactly that
  keystroke; a walk per keystroke would do it on every letter of the mention.
  `/cd` drops the cache, and a walk that lands after the change is discarded by
  the root it recorded, because a path from the previous tree is one the new
  boundary refuses. It also asks only when a mention is actually being typed —
  unconditionally it would be a disk walk batched onto every keystroke.
- **Only a mention that ends the text is completed.** `atToken` reads the last
  word, and only if it starts with `@`. Offering rows for a `@` behind the
  cursor would rewrite a word the user is not looking at, and the same rule is
  what keeps `dedomorozoff@gmail.com` from being treated as a path.
- **`enter` completes; it does not send.** A file row writes the path into the
  mention and stops, because a path is one word of a prompt the user is still
  writing. The path is *not* inlined either: a whole file behind one keystroke
  spends context nobody counted, and the agent has `read_file` for what it
  needs.

Three things that are easy to get wrong here:

- **An empty needle keeps the declared order.** Every command ties at rank 0, so
  the length tie-break would otherwise sort the whole list by how long the
  command names happen to be. `rankCommands` returns early instead.
- **The list of commands and the set of commands must be one set.** `/debug` was
  handled by the dispatcher, named in the README, and in neither the `/` list nor
  `ctrl+p` — `/de` matched nothing. A command that works but is not offered is
  invisible, and `TestEveryCommandThatWorksIsOffered` is the guard. `/model <id>`
  is deliberately *not* listed: bare `/model` does nothing, and offering it would
  advertise a trap.
- **`HasPrefix` on a command name is a trap in the dispatcher too.** `/debug`
  answered to `/debugger` too; every other prefix command uses `CutPrefix`, and so
  does this one now.
- **`enter` on a row that needs an argument completes it; it does not run it.**
  `/im`, `enter`, path is the flow the list invites, and it used to run `/image`
  with no argument: a usage line, an emptied prompt, and the path sent to the
  model as a question about a filename. `command.takesArg` is the per-command
  half, and it is deliberately narrow — `/proxy`, `/cd`, `/new`, `/mode` and
  `/todo` all have a useful *bare* form, and completing those would take it away.

### The sidebar

`internal/ui/sidebarView` draws a 31-column panel whose inner width is 27, so
every decision about it is really about how much a row can say. The sections are
`MODEL`, `SESSION`, `CONTEXT`, `FOLDER`, `GIT`, `LAST TOOL`, `CHANGES`, `MCP`
and `PLAN`, and each one is **hidden when it has nothing to say** — that rule is
older than this feature and is the reason the panel is readable. `PROXY` set the
precedent, `LAST TOOL` followed, and `TestAFreshPanelIsNotAFurniture` holds all
of them to it.

Two sections are gone. `TOOLS` listed the agent's instrument names and was the
one part of the panel that answered no question: identical on every frame of
every session, unchanged while a turn ran, nothing the user could do with it —
and at twelve rows it was the largest thing on the panel, which is what pushed
`PLAN` off the bottom of a short terminal. `TestTheSidebarDoesNotListTheTools`
guards that removal, and it is a test that something is *gone* because the list
was deliberate once: it showed the plan-mode instrument set honestly, and a mode
change with no visible consequence is how a panel starts lying again. `HOTKEYS`
went next, for the same reason one row lower: `/help` lists the same keys in the
same place a user would look, `ctrl+q` — the only way out of the chat — was on
the panel and *not* in `/help`, so it moved rather than vanishing.

Five things about what replaced them are not obvious, and each is one that reads
fine until it is wrong:

- **A row's file is a value beside the row, not text inside it.** `sideRefs` is
  filled by `valueRef`/`row` while the panel is drawn, index-aligned with the
  body — the same shape as the transcript's `rowRefs`, and for the same reason:
  by the time a click arrives the row is a styled, possibly-wrapped string.
  `sidebarTop` / `sideRefAt` are the sidebar's answer to "which screen row is
  which file", and they are written out rather than shared with `transcriptTop`
  because the two are separate facts that happen to agree today.
- **Every row records a ref, including the ones naming nothing.** A heading, a
  section separator (`blank()`) and a count all push a zero ref. The index is
  positional, so a row that skipped its entry would shift every ref below it by
  one — and the separator rows were the ones doing it, because they were the only
  writer that bypassed `row()`.
- **`build` returns the index rather than storing it.** It used to be called
  twice for one frame (with the hotkeys, then without), so a field would describe
  the body from the *first* call: the right file at the wrong row. The trimmed
  body also cuts the index, and clears the entry the ellipsis replaced.
- **A separator between nothing and nothing is not a row.** `blank()` compares
  against `marked` and writes nothing when the section above it drew no rows. The
  hotkeys hid this for as long as they were there — they filled the bottom of the
  panel, so nobody looked at the gaps above them — and a panel whose four hidden
  sections leave four blank lines reads as four sections that *failed* to draw.
  `TestAHiddenSectionLeavesNoGapBehindIt` is the guard.
- **The repository is read off the frame path, never on it.** `readGitState`
  walks the worktree, which is disk I/O, and `View` runs on every keystroke — so
  `gitStatusCmd` answers on a goroutine and sends `gitStatusMsg`. It is asked for
  at `Init`, at the end of every turn, and on `/cd` and on leaving the editor: the
  turn is the only moment the agent can have moved the tree, and the editor is the
  only place the user can have. The counts are therefore as of the last refresh,
  which is why `walked` exists — an unreadable tree says `status unavailable`
  rather than printing zeros, which would be a claim about a clean tree nobody
  checked. A `/cd` **clears** the state: the old folder's branch still drawn is a
  claim about where the agent is working, and it is not working there.
- **An MCP server that answered is not one that did not.** `mcp.States` carries
  `Tools` *and* `Err`, because "reachable and offering nothing" and "unreachable"
  were one row between them and they are not the same: the first is a
  misconfigured server, the second needs a process hunted down. One eager pass
  feeds both the sidebar and `toolNames` — a second listing would be a second
  answer to "what does this server offer", and a server that came up between the
  passes would appear in the panel and not in the agent's reach.

### Mode switches

`uiModel.pendingMode` is a mode the **agent** asked for, and it is applied only
in `turnDoneMsg`, never where it is asked for: the runner is built around one
instrument set for the whole turn, so swapping it mid-turn would let the model
keep calling tools that have just been withdrawn. `switch_mode` therefore calls
`ctx.EndInvocation()` and records the request; the UI rebuilds between turns,
keeping the session id and the store, so the planning context survives.

The tool exists **only in the plan-mode set**, which `ui.newRunner` builds rather
than `main.go` — it needs the model's hook and the current mode. In act mode the
model cannot ask for a mode it is already in, and cannot ask to go back to plan
mode at all; that is `Tab`, and it belongs to the user. This is what prevents
plan↔act oscillation.

### The reading budget

`internal/budget` is the answer to "he lists the tree, reads four files, and
answers with a summary of what he saw". Nothing in the protocol stops that but
the context window, which arrives after the money is spent. Four decisions:

- **A streak, not a turn.** `Guard.Note` resets on an edit and only counts
  `perm.Read` calls; `shell`, `web` and delegation neither count nor reset. The
  question it answers is "has anything changed recently", and a turn boundary
  would be a second fact to carry into every entry point — the headless path has
  no turn to speak of.
- **The class table decides what a read is.** `perm.Classify` is the same table
  the policy uses; a list of read tools here would answer the same question
  differently the first time a tool was added.
- **Said once per streak.** A note on every call past the twelfth is noise a
  model learns to skip.
- **The note rides in the result, and is drawn.** It is a field of the tool
  result the model was waiting for, not a refusal — the model may need the
  thirteenth read — and `renderToolResult` appends it under the result, because a
  program that quietly re-steers the agent changes behaviour with nothing on
  screen to explain it.

The wrapper sits innermost in the chain — wrapping order (innermost first) is
budget → perm → hooks → toolerr → audit, so execution runs audit → toolerr →
hooks → perm → budget → tool — and it packs itself in `ProcessRequest` for the
reason the other decorators document.

### Auto-edit

`/mode auto` is the middle ground the plan asked for, and it is deliberately
**not** a fourth tool set. The tools are act's; what changes is the policy the
decorator consults. `perm.Set.SetPosture(PostureAutoEdit)` makes a `shell` call
no rule mentions *ask*, and `setModeValue` (`internal/ui/mode.go`) is the one
place a mode becomes real — it assigns the mode and moves the posture together,
so a path that changes the badge and not the behaviour is a path nobody wrote.

Four decisions:

- **A posture, not a rule.** The alternative was for the mode to write rules into
  a set at runtime, which would mean the policy the user wrote and the policy the
  mode wrote living in one file with no way to tell them apart. The posture is
  read last, only for calls no rule names, so a user's `allow` still wins for the
  command it names — and `/mode act` removes every trace of the mode in one
  store.
- **Files are the line.** An edit is visible in a diff and one `ctrl+z` away; a
  command is neither. That is the whole reason the mode exists, and it is why
  `web` is not in it: a search reaches outward but reads.
- **No key reaches it.** `Tab` is the plan/act pair and `shift+tab` is yolo; a
  mode whose cost is a question per command has to be something the user asked
  for by name, and `/mode auto` is the name. `/mode yolo` still refuses, for the
  reason it always did.
- **Yolo suspends it.** Entering yolo sets the posture autonomous — a set that
  asks would not be the mode the key promises — and coming back restores it,
  because `beforeYolo` records the mode and the mode carries its posture.

The refusal a model gets is the same three-field result a rule produces, with
`do_not_retry`, so a refused command is not retried as a transient failure.

### Yolo mode

`shift+tab`, and nothing else. Yolo is act's reach with `ask_user` withdrawn
(`main.go` builds `yoloTools`; `activeTools` picks it), so "the agent will not
stop to ask" is a property of what it can reach rather than a line in the
instruction it is asked to believe. Three rules hold it in place, each with a
test in `internal/ui/mode_test.go`:

- **`Tab` does not reach it.** `agentMode.toggled` is the plan/act pair only.
  If `Tab` could, the mode with the least warning attached would be one keypress
  from the mode the user chose, on the key they already trust for something else.
- **No command reaches it.** `/mode yolo` names the key instead of reporting a
  bad spelling, and `setModeRequest` refuses a yolo request from the agent, as
  does `applyPendingMode` for anything already queued. A mode whose cost is paid
  while it runs has to be something the user pressed for.
- **Leaving it returns to the mode it came from** (`uiModel.beforeYolo`), so the
  key does not silently undo a deliberate plan-mode choice.

`agentMode` and `agent.Mode` are converted by written-out `agentMode()` /
`agentModeFrom` functions, never by a numeric cast. The two enums used to line up
by accident; a cast would keep that true silently and build the wrong agent the
day either side is reordered. A yolo session that finds no `yoloTools` says so
rather than showing a badge it cannot honour.

### Conversation is not a task

The act instruction used to open with "1. EXPLORE: use list_dir and glob", and
the project briefing asked for `project_map` "once at the start". Both are
orders that every message satisfies, and the result was the reported behaviour:
"привет, как дела" answered with a directory listing.

The workflow cannot be dropped — a coding agent that does not explore is
useless — so the instruction now says which messages it is for. Three rules:

- **The case is named.** A greeting, a thank-you, a question about dmcode or
  about the conversation is conversation, and gets a sentence with no tool call.
- **The workflow and the map are conditional.** "Workflow, for a request that
  touches the code", and `project_map` "at the moment a turn first needs the
  project — not before a greeting".
- **`run_command` is verification, not a way to look around.** Every command runs
  in the user's workspace and its output is charged to the conversation; reading
  a file is what answers "what is in here".

`TestAGreetingIsNotATask` pins all three in the text that reaches the model, in
every mode, because the text is the only lever dmcode has here. It cannot pin
behaviour: whether a model then answers a greeting with a greeting is a claim
about the model, and no live endpoint has been asked since this was written.

### Questions and delegation

- `ask.Ask` blocks the tool goroutine on a channel the UI answers. The reply
  channel is buffered: the tool may already have been released (cancelled turn,
  or the broker's timer), and a send that waited for a reader that had gone would
  hang the event loop instead of the turn. The same rule is why the `ask_user`
  tool returns every outcome — including "nobody answered" — as *text*, never as
  a tool error the model would sensibly retry.
- The question is **docked under the transcript**, not a centred box over it:
  the reply it is about has to stay readable while the user answers. Its height
  is measured from the rendered box rather than counted from the options (a note
  wraps), and `chromeHeight` subtracts it from the viewport, so the frame keeps
  exactly the terminal's rows. `askMaxHeight` leaves at least one transcript row.
  It still owns the keyboard through `modalUp`, but `otherModalUp` is what
  decides whether the frame is replaced — the question does not replace it.
- The overlay's timer is off by default (`DMCODE_ASK_TIMEOUT=0`). With it off,
  no `tea.Tick` is scheduled at all: waking the event loop once a second for a
  question with no deadline is work for nothing.
- A sub-agent gets `memsession.NewMemory()` — never the persistent store. Its
  reading must not reach the parent's memory, and its throwaway session must not
  appear in `/sessions`. It also gets no `sub_agent` (recursion) and no
  `ask_user` (a prompt whose context the user cannot see).

### Pictures

Five decisions in here are the ones to keep:

- **The art is stored in `line.text`, not in a field.** `line{kind, text}` is
  built positionally in a hundred places, so a third field would touch all of
  them. `kindImage` + `verbatim` renders the stored string as-is instead, which
  means `cachedLine` needed no change either — its key is `(kind, text, width)`
  and the art *is* the text.
- **The preview is a fixed width, not the panel's.** A verbatim row that does not
  fit is dropped whole, so a preview sized to the panel would vanish on a narrower
  terminal; a fixed one also means `rowRows` never has to re-render it.
  `captionLast` is the exception that keeps this honest: when the block cannot
  fit, the caption row survives on its own, because a turn sent as nothing but a
  screenshot would otherwise leave nothing on screen at all.
- **The bleed is part of the picture, not a margin beside it.** The transcript
  indents every row by `chatIndent`, so a preview has to reach the panel border.
  Two other ways were tried and both are worse: bare spaces carry the terminal's
  own background (a dark stripe down the left on a dark terminal), and painting the
  margin in a sampled colour is worse still, because a space holds one colour while
  the cell beside it holds two — so a seam runs down the edge wherever the image
  changes top to bottom. `imgprev.Load` takes a `bleed` and samples `cols+bleed`
  cells, so the edge is continuous.
- **A pending attachment is drawn in exactly one place.** `addPending` writes
  nothing to the transcript; the strip above the input is the whole of what an
  unsent picture looks like, and `showPreviews` runs at the send, which is the
  moment it joins the conversation. It used to do both, and that was a bug rather
  than a redundancy: the same picture sat on screen twice, and dropping it removed
  one copy and left the other. A rewind returns pictures to the strip for the same
  reason — an un-sent turn's pictures are undecided, and the transcript is for
  things that happened.
- **`watchInputImage` runs on every keystroke**, so its guard is the whole design:
  a path is only read once its extension says it could be an image, and only a
  change of that candidate (`m.watchedPath`) triggers anything. It returns a command
  rather than decoding inline, because a file read inside `Update` freezes the
  interface on the keystroke that completed the path.
- **Reduction happens before both outputs.** `imgprev.Load` shrinks to 1568px
  *first*, then renders the preview from the shrunk image and hands the same bytes
  to the wire. Drawing the original and sending a reduced copy would make the
  preview a picture of something the model never saw.
- **`chatMessage.Content` is `any`.** The chat API has two shapes for it and a
  turn with no picture still sends a plain string — byte-identical to what it was
  before images existed, which is what keeps an endpoint that implements only the
  string form working. `Text()` exists because every reader wants the prose and
  none of them should type-assert.

`contentsToChat` gained an `InlineData` case that used to be **absent**, and its
absence is the bug this whole feature would have shipped against: a part that is
neither text, nor a call, nor a response was skipped, so a turn carrying a picture
would succeed and the model would answer about something else with nothing on
screen to say a picture was involved. An empty blob is now an error for the same
reason.

**Pictures only reach the chat wire.** `canSendImages()` refuses on
`/v1/responses` at the moment of the attach, naming `DMCODE_API=chat`, because
ADK's `openaimodel` rejects an inline blob outright (`unsupported content part:
InlineData` — true in both v2.4.0 and v2.5.0). Refusing early turns an SDK
error into an instruction.

### Pictures in an editor tab

`internal/editor/editor/imageview.go`. A tab can hold a picture instead of text,
and the decisions in it are the ones to keep:

- **The buffer stays, and stays empty.** It is not deleted and not bypassed:
  about a hundred places index `tabs[pane.tabIdx]` and call `cur()`, so a picture
  tab with no buffer is a nil dereference in a key handler rather than a picture.
  What changes is that nothing may write to it. The old behaviour was worse than
  ugly: the bytes went in as latin-1 prose, and `ctrl+s` wrote the buffer back
  over the file — a picture was destroyed by saving it.
- **Read-only is enforced where the keys are, not by convention.** The guard sits
  *before* the editing switch, because the keys that must not arrive (typing,
  `enter`, `backspace`, `ctrl+s`) are that switch's own cases; a check inside it
  would be one more case to forget. `pasteInput` carries a second guard because a
  paste is one message with the whole text and walks straight past a key-press
  check. `TestEveryKeyOnAPictureTabIsHarmless` is the table that keeps a new key
  out of the wrong switch.
- **`imgprev.Render` is exported rather than copied.** One picture, one drawing
  routine: a second renderer would mean the same file looks different depending on
  which half of dmcode opened it. `TestRenderIsTheSameRenderer` asserts the art is
  byte-identical to what `Load` produces.
- **GIF frames are composited, not just decoded.** A frame is the rectangle that
  changed, drawn over the last one, so rendering frames as decoded shows an empty
  cell for every partial frame — in a real animation, most of them.
  `DisposalPrevious` keeps a copy to restore and `DisposalBackground` clears.
  Without this the feature works on a test GIF of full-size frames and shows
  nothing on a real one.
- **The animation is a tick chain, not a goroutine.** One `tea.Tick` per frame,
  each scheduling the next, so it stops by itself when there is nothing to
  advance — a closed tab, another file, the chat on screen — with no cancel path
  to get wrong. `imgPending` is the one guard against two chains: every message
  asks for a frame, and without it the picture runs at twice its declared speed.
  The frame advances *after* the delay is checked, so a tick that arrives after
  the picture went away cannot leave it one frame on.
- **The extension is the cheap question, the bytes are the real one.** A content
  sniff instead would decode every file the editor opens, which is the wrong
  question to ask of a 4 MB log. A `.png` that does not decode opens as text with
  the reason on the status line — a tab that refuses to open is a far worse
  answer than a tab showing text with one line of explanation.
- **The caption goes on the last row, not under the art.** The art's height
  follows the aspect ratio and the pane's does not, so a caption placed under the
  art would move up and down as the terminal is resized. It carries the base name
  rather than the tab's path: on one row at the pane's width an absolute path is
  truncated to an ellipsis, taking the dimensions and frame counter with it.
- **No gutter.** `gutterWidthForTab` returns 0, which also stops `paneContentWidth`
  from narrowing the art for a column of line numbers over a document that has
  none.

### Session store

`memsession.Service` replaces `session.InMemoryService` for one reason: that
service hands out a *copy* of the event slice, so nothing upstream can take an
event back, and neither ctrl+z nor a session switch is possible against it. Every
ADK session interface (`Service`, `Session`, `Events`, `State`) is exported, so
the store is implemented outside the ADK package.

- `RewindToLastUserMessage` cuts at the last `Author == "user"` event, removing
  that message too, and replays state from what survives.- Writes are append-only JSONL, one file per session, with a metadata header on
  the first line so `/sessions` never has to read a conversation to list it.
  A rewind rewrites the file (temp + rename); an error is recorded, not returned,
  so a full disk cannot fail a turn.
- **A resume reads the tail, not the file.** `read` used to be one pass over the
  whole file that decoded every event and then kept the last `maxLoadEvents` —
  O(file) for a job that needs O(tail). Measured on a synthetic session in the
  store's own format: 27 ms at 2,000 events (1.0 MiB), 232 ms at 20,000 (9.7 MiB),
  437 ms at 40,000 (19.4 MiB), growing linearly, on the keystroke that resumes a
  conversation. `readEventsTail` now takes a window of `readTailBlock` from the
  end and doubles it until it holds more lines than the cap: 18/25/20 ms on the
  same three files, flat, and what is left is decoding the events the interface
  draws anyway. `tailBytes` is the part worth keeping — it drops the window's
  first line, because a window almost always starts mid-line and half a line
  either decodes as nothing or, worse, as the wrong event. The header is read
  separately from the front, so the two never meet. `BenchmarkOpenSession`
  (`internal/memsession/loadbench_test.go`) is the measurement;
  `tail_test.go` pins the answers (the last events, the `maxLoadEvents`/`+1`
  boundary) and the boundedness *by offset*, not by a clock: a timing assertion
  passes on a fast disk and fails in CI, an offset says what the reader did.
- **The session list counts without decoding.** `countEvents` walked every line
  through a `bufio.Scanner` and a `strings.TrimSpace(sc.Text())`, which is a copy
  and a string per line: 83 ms for five 20,000-event sessions, on the event loop,
  on the key that opens `/sessions`. It now splits 1 MiB blocks on newlines in
  place — 33 ms for the same list — and, because there is no scanner buffer any
  more, a line longer than `maxLineBytes` no longer takes the whole session out
  of the list, which is what the scanner's error used to do.
- **`Turn` carries `Entries`, not an `Agent` string.** `eventText` reads text
  parts and nothing else, so a transcript built from it dropped every tool call,
  every result and every change block — a restored session came back as a
  conversation in which the agent had plainly done no work, while the events sat
  on disk unread. `Entry` hands back the raw `*genai.FunctionCall` /
  `*genai.FunctionResponse` rather than text this package formatted, because the
  UI has one renderer for a tool line and one for a result
  (`toolLine`/`toolArgs`/`renderToolResponse`), and a second set of formatters
  would be a second answer to the same question with nothing to catch the drift.
  `Broken` means *no* entries, not "no prose": a turn whose model answered with a
  tool call is not a broken one.
- `Service` is mutex-guarded and every method that may do I/O takes the write
  lock — including `load`, which can lazily read from disk. `recordWriteErr` is
  the one helper that must **not** take the lock itself.

### Headless

`-p` is the same session without the interface. `internal/host` owns the seam:
`Open` builds the store, the agent and the runner from the same `RunnerConfig`
the TUI uses, and `Print` consumes the same SSE events the TUI does. Three
things are deliberate:

- **The tool set is the caller's.** `main` hands the act, plan and yolo sets
  over; `runPrint` only adds `switch_mode` for plan, with a nil request, so the
  model gets a readable refusal instead of an unknown tool.
- **`ask_user` stays in the set.** The broker has no prompt function in a pipe,
  and `Ask` returns "skipped" immediately — withdrawing the tool would change
  the instruction for a reason that is not the model's.
- **Text mode buffers a round.** A stream cannot be un-written, so a provider
  that rewrites its own deltas would otherwise print both versions. The rules
  live in `internal/textround`, shared with the TUI.

### Coming back to a session

`-s` is the door back into a saved conversation, and it is taken out of
`os.Args` by hand rather than declared, because Go's `flag` package cannot
express an optional value: a string flag demands an argument, a bool flag refuses
one, and the two requests are different — "the newest session" is what a user
types almost every time, and it is not an id anyone can guess. `takeResumeFlag`
also leaves a following `-flag` alone, so `dmcode -s -C ~/myapp` resumes *and*
relocates rather than reading `-C` as a session id.

Two things about where the id is settled, both of which are answers to "which
bug":

- **main resolves it, before the UI exists.** `NewestSessionID` reads only the
  header of each session file, and `r.Run` is handed `m.sessionID` at *turn*
  time — so a session chosen after `newRunner` would have the runner already
  pointed at the fresh id `InitialModel` minted. An empty answer is not an error:
  a store with nothing in it means a new session, and failing a start over a flag
  the user typed out of habit would be worse.
- **The hint is a string, and it is printed after `prog.Run` returns.** The
  transcript was on the alternate screen, so every row that named the session —
  header, sidebar, `/sessions` — is gone by then, and this is the only moment a
  line about it survives. Making it `resumeHint(id) string` rather than a print
  is what lets a test say the line names a command the parser accepts.

### Retries

`failoverModel.GenerateContent` retries a single endpoint before moving to the
next. `retryable()` answers "is another host worth trying" and so allows a 401;
`sameEndpointRetryable()` answers "is asking this host again worth it" and does
not. Keeping them separate is the point — a rejected key is another endpoint's
problem, not a reason to repeat the same request twice.

### A request larger than the endpoint's cap

`internal/llm/payload.go`. A 413 whose body names a *character* cap is typed as
`PayloadTooLargeError`, apart from the token-window `ContextExceededError` in
`context.go`, because the two have opposite answers: a window overflows on every
host and wants a bigger model or a compaction, a character cap belongs to the
host that stated it and wants a *smaller request*.

Pollinations' anonymous text host caps a whole request at 16,000 characters,
counting messages and tools, and dmcode's twenty-eight tool declarations are
roughly thirty thousand, so no turn can succeed unshrunk. Four decisions:

- **The figure is read, not invented.** `payloadCap` pulls `N characters max` /
  `maximum of N characters` out of the `error.message`. A 413 with no number
  cannot be fitted against and is not retried. The cap is *learned*, remembered
  on the `chatModel`, and applied before the first attempt of every later
  request, so only the first turn pays the second round trip.
- **Two levers, history before tools.** `fitPayload` drops older conversation
  first, keeping the system instruction and everything from the last user
  message on — the only cut that cannot orphan a tool result from the call that
  asked for it — and then drops tools. The tools are what the turn can still
  *do*, so history is spent first. `payloadMargin` keeps headroom under the
  stated cap for `max_tokens` and the JSON shell.
- **The order of the drop is a separate list from `MakeTools`.**
  `payloadPriority` names the coding core first
  (`read_file`, `write_file`, `edit_file`, `list_dir`, `grep`, `run_command`, …)
  and `sub_agent`, `ask_user`, `skill`, the LSP and RAG tools, `web_search`,
  `fetch_url` last; an unknown tool name is first to go. `run_command` sits
  ahead of `glob`: a free-tier turn that can read, edit and test is worth more
  than one that can also list. `TestFitPayloadKeepsTheCodingCore` pins it.
- **A shrunk request says so.** `withPayloadFit` retries once and reports
  through the same `onRetry` callback a backoff uses, as
  `RetryEvent.Shrink`; the UI draws a `kindSys` note, not "attempt 1/1 in
  0ms". Said once per endpoint. A headless `-p` prints the same line to stderr.
  If even the smallest request dmcode can build does not fit, the typed 413 is
  reported with the figure. `retryable()` returns true for a
  `PayloadTooLargeError` so another pool member can try the full request;
  `sameEndpointRetryable()` still says no.

### A local model loads behind the interface

`discover.StartGGUF` starts llama-server and returns; the wait is somebody else's
job. `main` no longer blocks — `DetectProviders` returns a `Session` carrying the
pool **and** the in-flight `Launch`, because a pool alone would claim the model is
available when nothing is listening on its port yet.

Four things about it are not obvious, and each is one that reads fine until it is
wrong:

- **The split is spawn / wait, not slow / fast.** Everything checkable in a
  millisecond — the file exists, the binary exists — is checked *before* the
  interface is drawn, because a mistyped path should be reported in milliseconds
  rather than after the load timeout. Only loading the weights is deferred.
- **`ggufState` is set at spawn, not after the wait.** That is the whole difference
  between a load that can be abandoned and one that cannot: `StopGGUF` reaching the
  child mid-load is what stops quitting from leaving an orphan holding a large
  model in memory. The state is also what makes a second `/setup` pick *share* the
  in-flight load instead of serialising on a mutex for its whole duration, on the
  event loop.
- **The UI holds an interface, not `*discover.Launch`** (`ggufLoad`). Every
  behaviour worth testing here — refusing a message, cancelling, swapping the
  provider in — needs a load that is not a real model, and the only way to have a
  load without one is the seam. `internal/discover` tests spawn the test binary
  itself as a fake llama-server, because "the caller is not blocked" and "the child
  is killed" are only provable against a real process.
- **A cancelled load is not a failed load** (`discover.ErrCancelled`). The user
  ended it; a report naming a timeout they caused is the tool arguing with them.

`handleGGUFReady` sets `m.pool` as well as `m.prov`. A runner rebuilt from a stale
pool — `Tab`, `shift+tab`, `/cd` all do — would otherwise put the session back on
the endpoint the user just switched away from, so the swap would hold for one turn
and be quietly undone.

llama-server reports the context it was actually started with under
`data[0].meta.n_ctx`, not the OpenAI-style top-level aliases: `context_length` is
the model's training cap in router mode, and the slot context is the smaller
number the server enforces. `fetchModels` reads `meta.n_ctx` first and falls back
to `meta.n_ctx_train`, because without it a GGUF provider's `Provider.Context` is
zero, `compactionConfig` returns nil, and the session runs until the endpoint
refuses a prompt instead of summarizing before that. The second half of the same
bug was `rebuildRunnerFor`: it built a `runner.Config` without `Compaction` and
without re-reading the window, so the model that had just finished loading was
served by a runner that could not compact. Both paths now share `runnerConfig`
and call `applyWindow`; `HasCompaction` lets the sidebar say when a summary has
actually replaced older turns, since ADK appends that event to the store rather
than yielding it through `runner.Run`.

### Slash commands

`internal/commands` discovers and fills in a command file; `internal/ui` offers
it and dispatches it. The rules worth keeping:

- **A command is a prompt with holes, not a program.** The body is sent as a
  typed prompt would be, after three substitutions. Anything that is not
  `$ARGUMENTS`, `$1`…`$9`, `@path` or `` !`cmd` `` is left alone: a prompt is
  prose, and `$HOME` in prose is a word.
- **The order of substitution is the safety property.** `` !`cmd` `` and `@path`
  are expanded over the *body* and only then are the user's words inserted. A
  command that inlines `$ARGUMENTS` therefore cannot be made to execute
  something by the person typing the argument. `TestTheArgumentsCannotExecuteAnything`
  is the guard.
- **`` !`cmd` `` is gated on `allowed-tools: run_command`**, and the runner main
  installs checks the permission rules first. A command file is shared; a
  substitution that executes must be its author's request and the reader's
  policy.
- **A built-in name wins.** `commands()` = built-ins + the workspace's own, and
  the dispatcher asks the same function, so a file cannot shadow `/quit` and a
  name that is offered is a name that runs.
- **The expansion runs on a `tea.Cmd`**, because `@path` reads the disk and
  `` !`cmd` `` starts a process: either one inside `Update` freezes the
  interface on the keystroke that asked for it.
- **The turn is started by `beginTurn`**, the same function the enter key uses.
  It was extracted for that: the prompt mark has to go in before the pictures so
  a rewind cuts the whole turn, and a second copy of that order would drift.

`agent` and `model` in the frontmatter are parsed and not applied — one model
per session in this version — so a command file that names one is not silently
obeyed and not silently ignored either: the README says so.

### Agent definitions

`internal/subagents` reads the files; `internal/agent` resolves one per call.
Four decisions:

- **`tools` narrows, it never widens.** The delegated set is the session's
  read-only set intersected with the names, and `sub_agent`/`ask_user` are
  dropped however they are named — recursion and a question whose context the
  user cannot see are the two things a definition must not be able to hand
  itself. `TestADefinitionNarrowsTheToolSet` builds a set with `write_file`
  inside it, so a restriction that did nothing would fail.
- **A name the set does not have is reported, not dropped.** Once at startup
  (where it can still be fixed) and once in the delegation's result (where it
  matters): an agent that believes it has `grep` and does not comes back with a
  thin report for a reason nobody can see.
- **`model` resolves against the pool, and a miss is a note.** Three
  spellings — `Label/Model`, the model name, the label — because all three are
  natural in a file. A name the pool lacks runs on the session's endpoint and
  says so in `note`; silently obeying would make the cost lever a decoration,
  and refusing would lose the delegation over a typo.
- **`mode: primary` is parsed and refused.** A primary agent is written to be
  the conversation, with a write reach this tool does not have; running it
  read-only would answer in a voice that assumes powers it does not have. An
  unknown `mode` is a load-time note rather than the default, because the
  default is precisely what makes an agent callable.

The ids reach the model only through the tool's description (`Catalog.Describe`),
which is why a definition with no description falls back to the first sentence
of its body: an agent the model cannot see is one it will never name.

### Hooks

`internal/hooks` wraps the same tool sets the permission decorator wraps, and
the order in `main` is the contract: **permissions → PreToolUse → tool →
PostToolUse**. Four things are not obvious:

- **`hooked` must implement `ProcessRequest` and pack itself**, for exactly the
  reason `guarded` does (§4): the framework calls `Run` on whatever the tool
  filed into the request, and a function tool files *itself*. A wrapper that
  forwarded that call would never run.
- **A hook that exits 2 blocks with text; a hook that exits anything else is a
  note.** Blocking everything because a script broke is a machine nobody can work
  on, and the note names the command so it can be found. `TestAFailedHookDoesNotBlock`
  is the guard, and it is the one that matters when a user's hook starts
  failing.
- **The payload is JSON on stdin, never arguments.** A command line built from a
  model's tool arguments is a quoting bug waiting for a filename with a space.
- **Every hook runs under a deadline and the same process-tree kill as
  `run_command`** (`tools.RunShellInput`, the one place the shell is chosen).
  `TestARealHookIsKilledAtTheDeadline` measures a real `sleep 30`, because a
  timeout test with a fake clock proves the arithmetic and not the kill.

**The Windows trap, measured:** pwsh reports a *called program's* non-zero exit
status as `1`, not as the number the program returned. So a hook written as
`bash script.sh` loses its `exit 2` on Windows and becomes a note instead of a
block. `exit 2` written in the hook itself works (`TestARealHookThatExitsTwoBlocks`),
and `{"decision":"deny"}` works everywhere — which is why the README recommends
it.

v1 wires two events, `PreToolUse` and `PostToolUse`; `UserPromptSubmit`,
`SessionStart` and `Stop` are not implemented. A hook file that names one of
them is reported at startup rather than silently ignored — `hooks.Load` records
a note for every event name it does not wire, and `main` prints it.

### Permissions

`internal/perm` wraps every tool in one decorator (`WrapAll`), and `main` wraps
all three sets — act, plan and yolo — plus the read-only set *before* the
sub-agent is built from it. Five things about it are not obvious:

- **The wrapper has to implement `ProcessRequest`, and it must pack itself.** The
  framework requires that method on every tool in the set and then calls `Run`
  on whatever the tool filed into the request; a function tool's own
  `ProcessRequest` is `toolutils.PackTool(req, itself)`. Delegating to the inner
  tool would put the *unguarded* tool on the wire — the decorator would exist,
  every test that called `Run` directly would pass, and no rule would ever run.
  `TestTheGuardedToolIsWhatTheRequestCarries` is the guard.
- **`WrapAll` is idempotent.** It skips a tool it already wraps, so main can
  guard the read-only set early (the sub-agent inherits it) and wrap all three
  sets again at the end without double-counting a refusal.
- **An unclassified tool stops the startup.** A rule that silently does not
  apply to a new tool is a hole; `TestEveryShippedToolIsClassified` builds the
  real set, so the failure lands in CI rather than in a session at 3am.
- **A denial is a result, not an error.** Text with `denied`, `do_not_retry`,
  `what_to_do` — the model reads it and stops. A tool error would invite the
  retry the user just refused.
- **The check runs on every resource a call names** — both ends of
  `move_file`, every path in `read_files` — because a call refused on one of
  them is a call that would have done the refused thing.

Paths are normalised before matching: relative to the root, forward slashes, no
leading `./`, and folded for case on Windows only (the filesystem there is
case-insensitive; a URL is not, so `web` is left alone). Without it the same
file has three spellings and the rule matches one of them.

**MCP tools are not a gap**: they arrive through `llmagent.Config.Toolsets`,
not as a flat tool, so `internal/mcp.Wrap` puts the same chain on each server's
tools at `Tools()` time. `perm.WrapExternal` classifies them by `server/tool`
with action `mcp` instead of the built-in tool table, so a rule that names the
server/tool or `*` reaches them; hooks, toolerr and audit/redaction sit around
them in the same order as built-ins. A rule that names only `shell` still does
not infer that an opaque MCP tool runs commands — the policy sees the `mcp`
action and the `server/tool` resource it was given.

### The third verdict

A rule's `effect` is `allow`, `deny` or **`ask`**, and `ask` is a different
answer rather than a softer deny: the call is put to the user, the tool's
goroutine blocks on the answer, and the turn carries on with a yes or a refusal.
Four decisions:

- **An approval is a question, so it uses the question.** `ask.Broker.Approver`
  built in `internal/ask` turns the broker into perm's seam: the same overlay,
the same `esc`, the same timeout, the same rule about nobody answering. A second
  dialog would be a second answer to "does this program stop and ask", and the
  one that drifted would be the one that forgot silence is not consent.
- **The refusal is a refusal.** The recommended option is `refuse`, so a timeout
  — if one is turned on — lands on no rather than on a grant nobody gave. A
  detached broker and a cancelled turn are both no, and the model is told which
  of the three things happened: the user said no, nobody could be asked, or the
  turn was stopped.
- **The seam is a function, not an interface.** `perm.Approver` is
  `func(ctx, Call) bool`, so the TUI can hand in the broker, a test can hand in a
  closure, and a headless run hands in nothing — which is the case that must
  refuse.
- **`WrapAll` wraps a set with no rules.** It used to return the tools untouched,
  and that made the posture below unreachable: a policy with no file is the
  normal case, and a mode that says "ask about the shell" has to reach the
decorator that asks. See §1, "Auto-edit".

### Workspace boundary

`tools.SetRoot` is called once at startup (and again on `/cd`) and every tool
path goes through `tools.resolve`. A path resolving outside the root is refused
with an error naming both directories. Two consequences to keep in mind:

- Relative paths are resolved against the **root**, not the process directory.
  They coincide in a normal session, but resolving against the root is what stops
  `/cd` and the boundary from disagreeing.
- The check is lexical. A symlink *inside* the tree used to be the soft spot:
  `write_file` has to be allowed to create files that do not exist yet, so they
  cannot be resolved first. The tools that open something now re-check the path
  after following symlinks (see §4).
- **The boundary does not apply to a picture the user attached.** Screenshots live
  in `~/Pictures` as often as in the project, and a user naming their own file is
  not the agent reaching out of its workspace. `tools.ResolveExisting(p,
  allowOutside)` is the seam: the symlink re-check is still done, but a path
  outside the root is only refused when the caller says so. An image leaves the
  machine either way, which is the thing the boundary is actually for.

### Skills

`internal/skills` reads the layout OpenCode already uses, so a project's skills
do not have to be rewritten to work here. Four decisions hold it together:

- **The id is the path, not the frontmatter name.** A directory skill is named
  for its directory; a flat skill is named for its file without `.md`. Two
  skills may call themselves "Review" and still be selectable separately. The
  frontmatter `name` is only what `/skills` and the tool description show.
- **Later sources override earlier ones, project over global.** The order is
  global `.claude`, `.agents`, `~/.config/opencode`, native global `.dmcode`,
  then project `.claude`, `.agents`, `.opencode`, native `.dmcode`. A skill in
  `.dmcode/skills/review` therefore wins over `.opencode/skills/review`.
- **A hidden skill is not an unloadable one.** `metadata.opencode/autoinvoke:
  false` and `disable-model-invocation: true` remove a skill from the advertised
  list; `skill` still loads it by exact id. This is what keeps a release
  checklist out of every turn while leaving it one call away.
- **Supporting files are confined to the skill directory.** A nested skill may
  have files beside `SKILL.md`; `skill` with `file` resolves relative to that
  directory, follows symlinks, and refuses an escape. A flat skill has no
  supporting files because it has no directory of its own.

`main.go` appends the tool to both the act and read-only sets, so plan mode and
sub-agents can load a skill. `skillLines` travels to the UI separately for
`/skills`; it is a display list, not the tool's catalogue.

### The language server

`internal/lspmgr` is the agent's half of the language servers. The editor's
client (`internal/editor/lsp`) was not rewritten: it gained three things —
`References`, a context on a request, and a diagnostics stamp — and everything
else lives in the manager.

Five decisions:

- **A server is started by a question, never by a write.** `Warm` is what a
write calls, and it answers "nothing" when no server is running. A write that
spent four seconds loading a module graph is a write that froze the turn, and
the first write of a session is exactly when nothing is warm.
- **"Clean" and "did not answer" are different.** The client counts the
diagnostic sets published per document; a caller records the stamp before its
`didOpen`/`didChange` and waits for a different one. The wait is a *settle* —
every publish restarts a 250 ms quiet window — because a server may publish an
empty set on open and the real one after type-checking, and returning the first
would report a file with errors as clean. `settled=false` reaches the model as
"ask again", never as "fine". `TestTheEmptyFirstPublishIsNotTheAnswer` is the
guard.
- **Every line number crossing the boundary is converted.** LSP counts from
zero; the tools take and return one-based numbers, and `TestTheDiagnosticsToolCountsFromOne`
asserts the `main.go:6:` in the output rather than the 5 the server sent.
- **The cap is memory, and LRU is the whole policy.** At most `DMCODE_LSP_MAX`
(two) servers; asking about a third language closes the least recently used one,
because the alternative is refusing to answer while module graphs the turn does
not need sit in memory. A question in flight on the closed server fails, which
is worse for that one call and better for everything after.
- **A file is synced, not opened once.** The agent reads the file from disk on
every question and sends a `didChange` when the text differs from what it last
sent; without that, a write followed by a diagnostics call describes the file
that used to be there. When nothing changed and the server has already spoken,
the cached set *is* the answer — waiting for a publish that is not coming was a
real bug the fake server found.

The three tools are in `internal/tools/lsp.go`, registered in `MakeTools`, part
of `readOnlyNames` (a server process reads the tree and cannot write it) and
classified as `Read` in `internal/perm`. `main` defers `lspmgr.CloseAll()`: on
Windows a child does not die with its parent, and a language server is a large
child.

`tools.SetRoot` calls `lspmgr.SetRoot`, so `/cd` closes the servers rooted in the
old tree — a diagnostic about a file the agent no longer works in is a true
answer to a question nobody asked.

### Local retrieval

`internal/rag` is deliberately a cache, not a service. `rag_index` walks the
workspace, skips binary files and the usual build directories, and writes one
JSON file per workspace under `~/.dmcode/rag` (or `DMCODE_RAG_DIR`). Chunks keep
their start and end line, so a hit can be opened and cited. Search is BM25 with
a small exact-phrase bonus; the statistics are rebuilt from the chunks on load
rather than stored twice.

Two rules are easy to get wrong:

- **`rag_search` never rebuilds.** A missing or stale index is reported with the
  instruction to call `rag_index`; rebuilding inside a search would turn a
  cheap query into an unbounded disk walk.
- **Saved conversations are opt-in.** `include_sessions=true` appends chunks
  from `memsession`'s store, using the same prose and tool traffic the UI
  restores. Workspace-only is the default because a session store can be large
  and private, and the caller should choose that cost.

### Manual compaction

`/compact` lives in `internal/compact`, not in the runner. It calls the public
`compaction.NewLLMSummarizer` with the session's current model, summarizes every
event except the newest eight, and appends one `session.Event` whose
`Actions.Compaction.CompactedContent` is the prose summary. The summary is
written to the store directly, so no runner rebuild is needed and the command
works when automatic compaction is off.

The UI runs it as a `tea.Cmd`, copies `m.pool` before the goroutine starts, and
puts its cancel function in `m.cancelTurn`, which is what makes `esc` stop a
summary. `compact.ErrNothing` is reported as a normal "nothing to compact yet",
not as an error. `noteCompaction` is no longer gated on
`compactionConfig()`: a manual summary must show in the sidebar even on a model
whose window is unknown.

### Export

`/export <file.md>` writes the conversation as one Markdown document. The
rendering is `internal/export` — a pure function of `memsession.Transcript` —
and `internal/ui/export.go` adds only the two things a terminal owns: the path
check and the goroutine. Four decisions:

- **Tool traffic is folded, not dropped.** Consecutive calls and results become
  one `<details>` block; a diff stays a fenced diff block. An export of the prose
  alone is a conversation *about* code, not the work on it.
- **The document says what it is not.** A session the store only partly loaded
  (`Transcript.Truncated`) and a turn with no answer (`Turn.Broken`) are both
  stated; silence would make the file claim to be the whole session.
- **The walk is `FullTranscript`, not `TranscriptOf(…, a big number)`.**
  `maxTurns == 0` is the "all of it" spelling, so the constant a session switch
  uses for "a few lines" stays where it is. A test pins that 0 means 30 of 30,
  not zero.
- **The file is written plainly, inside the workspace, and never journaled.**
  It is the user's copy of the conversation, not an edit the agent made: the
  change tally and the undo journal belong to the agent's writes, and a rewind
  that deleted the export would be undoing something nobody asked it to touch.
  `filepath.Rel` refuses a target outside `dmtools.Root()`.

`clamp` cuts on a rune boundary by asking `utf8.ValidString`, not by testing the
last byte: a cut that stops right after the first byte of a multi-byte rune is
invalid, and the byte test used to leave it behind.

### The turn journal

`ctrl+z` rewinds a turn twice: the conversation in the store and the files on
disk. The second half lives in `internal/tools/undo.go` — a stack of turn
groups the UI opens with `dmtools.BeginTurn()` at the same moment it sends a
prompt, and pops with `dmtools.UndoTurn()` inside `rewind()`. Every write the
tools make passes through `writeFileAtomic`, which records what it replaced
and whether the file existed at all; `move_file` and `delete_file` record
enough to invert themselves (a rename back, a restore); the shell watcher
records its finds as **unrestorable** — a `sed -i` result is reported on the
rewind line and left alone, because no content was ever captured for it. Three
rules hold it together, each with a test in `internal/tools/undo_test.go`:

- **Undo applies in reverse order, without dedupe.** Two writes to one file
  undo to where the first one found it; a file written, moved and edited lands
  exactly where the turn began. Restoring forward — or restoring "each path
  once" — leaves every compound case on its last-but-one state.
- **A restore does not become an edit.** Undo writes go through
  `writeFileBytes`, the bare writer, not `writeFileAtomic` — otherwise a rewind
  would count itself in the tally and journal itself for another rewind. The
  tally *is* updated alongside (`recordChange` recomputes against the session
  baseline), so the CHANGES panel stops showing an edit the rewind just removed.
- **A shell-touched path is never half-restored.** If any entry in the turn
  names a path the shell changed, its content restores are skipped and the path
  is reported as not restored — restoring the post-write content over an unknown
  pre-turn state would be the same guess the panel's `touched` flag refuses to
  print as a number.

`ResetChanges` clears the journal along with the tally, so `/new` cannot let a
rewind reach back into a previous session's files.

### The journal on disk

`internal/tools/journal.go` gives that stack a file, because a rewind that dies
with the process is a safety net with a hole in it:
`~/.dmcode/checkpoints/<session>/journal.jsonl` plus `blobs/<sha256>` for the
content each write replaced (`DMCODE_CHECKPOINTS_DIR` overrides the root). Four
decisions:

- **The line is appended as the turn runs, not written at the end.** The turn a
  rewind is most needed for is the one that was killed, and a journal written
  after it would be empty in exactly that case.
- **Content never goes into the line.** It goes into a blob named by its hash.
  Inlining it would hit the same per-line limit that loses a 6 MB screenshot's
evidence in `memsession` — and the file most worth restoring is often the big
  one. `TestABigFileSurvivesTheJournal` asserts both halves: the line stays
  small, the content comes back.
- **The file is a stack, so an undo rewrites it without the group it popped.**
  An undone turn that stayed in the file would be undone twice after a restart.
  `TestARewindDoesNotJournalItself` is the guard, and it also pins the other
  half: the restore writes through the bare writer, never through
  `writeFileAtomic`.
- **A write that cannot be journaled does not fail the turn.** The tool's job
  is to write; the entry is recorded as `lost`, and a later rewind says the
  content was not saved rather than restoring a guess. `JournalProblem()` is
  how the UI reports it, at the one moment it matters.

The journal is bound to a session by `uiModel.bindJournal()`, called at start,
on `/new` and on `/sessions`; `host.Open` does the same for `-p`, so a headless turn
is rewindable when the same conversation is resumed in the interface. `/new`
detaches rather than deletes: the old conversation's checkpoints belong to it,
and `/sessions` can still switch back.

`/rewind` takes three forms — bare (both halves, `ctrl+z` is the fast key),
`/rewind chat` and `/rewind files`. The plan called for a menu; arguments were
chosen instead because the overlay machinery is a second thing to get wrong for
a choice of three, and both spellings fit in the `/` list's description.

Bounds: a group per turn up to `checkpointMaxGroups` (64), content addressed
blobs collected when a group goes, and session directories older than 30 days
removed when any journal is opened. `checkpointsRoot` is overridden in the `ui`
and `host` test packages by a `TestMain`, because a suite that binds the real
one leaves a directory per run in the user's home — §5's trap, one package over.

---

## 2. Development Workflow & Commands

Whenever you make changes to `dmcode`, execute the following checks:

```bash
# 1. Check formatting and tidy dependencies
go fmt ./...
go mod tidy

# 2. Run existing unit tests
go test -v ./...

# 3. Build executable to verify compilation
go build -o dmcode.exe .
```

Always verify compilation and run `go test ./...` after any code modification.

**Build for another OS once after touching a platform file.** `GOOS=darwin go
build ./...` takes a second and catches the class of bug a native build cannot:
a stub in `*_other.go` whose signature drifted from its `*_windows.go` twin
compiles on Windows and nowhere else. It happened with `winterm.Relaunch`, whose
non-Windows stub still said `string` where the real one took `[]string` — every
cross-compile job went red while the local build was green.

**The formatter is versioned, and CI pins a different version from a dev
machine.** CI reads the Go version out of `go.mod` (1.26.6 today) and runs
`gofmt -l` with it; a developer with Go 1.27 gets 1.27's `gofmt`, whose alignment
rule differs in one detail: it ends a composite literal's alignment run at a key
much longer than its neighbours where 1.26 aligns the whole run. On a block that
disagrees, each version rewrites the other's output — forever, and CI is the one
that fails. `internal/i18n/catalog_ru.go` has two such blocks, marked with blank
lines and a comment; the blank lines are load-bearing and must not be "tidied".
Reproduce CI's formatter with `GOTOOLCHAIN=go1.26.6 go fmt ./...`, and check
both after adding a long key to a big map or a long signature to a block of
aligned ones.

---

## 3. Core Coding Conventions & Rules

1. **Idiomatic Go:**
   - Return clean errors with `%w` wrapping where appropriate.
   - Do not ignore returned errors without justification.
   - Avoid global mutable states where possible; pass dependencies cleanly.

2. **Cross-Platform Compatibility (Windows, macOS, Linux):**
   - Handle path separators using `filepath.Clean`, `filepath.ToSlash`, and `filepath.FromSlash`.
   - Never hardcode `/bin/sh` without fallback to Windows shells (`powershell.exe` or `cmd.exe`).
   - Normalise newlines (`\r\n` vs `\n`) when processing text files and doing string replacements.

3. **Concurrency & Thread Safety in Bubble Tea:**
   - `prog.Send(...)` sends messages into the Bubble Tea event queue. Ensure long-running operations run as `tea.Cmd` goroutines.
   - Respect context cancellation: any running command or LLM stream must be cancellable via a `context.Context` when the user interrupts (e.g., `Esc` or `Ctrl+C`).

4. **Safety & File Operations:**
   - Always validate that file paths remain within permissible workspace boundaries (unless user explicitly confirms).
   - Atomic writes: use temporary files + rename when writing to avoid corrupting files on unexpected exit.
   - Create parent directories automatically (`os.MkdirAll`) before creating files.

5. **Tool Design Principles:**
   - Tool arguments must have clear JSON tags and descriptive documentation in `functiontool.Config`.
   - Return structured results or truncated strings to prevent blowing up the LLM's context window.

---

## 4. Current Architecture Deficiencies to Keep in Mind

If you are asked to fix or improve `dmcode`, be aware of these known architectural pitfalls:

- **A tool's argument schema is generated from its Go type, and it is unforgiving.**
  `functiontool` derives the declaration with `jsonschema.For[T]`, which means:
  a field with no `jsonschema:"…"` tag reaches the model as a bare
  `{"type":"string"}` and tells it nothing; a field is **required** unless its
  `json` tag carries `omitempty`/`omitzero`; and any struct becomes an object with
  `additionalProperties:false`. A nested object is therefore a shape the model has
  to guess, and a wrong guess is a hard rejection the model cannot act on. This is
  not hypothetical: `ask_user` declared its options as `[]Option{Label, Note,
  Recommended}`, and models sent `["a","b"]` and then
  `[{"Label": "a", "value": "1"}]`. Both were refused — the first because items
  had to be objects, the second for the unknown property `value` — so the tool did
  nothing at all, and the transcript showed only a validation message.
  **Prefer flat arguments, `omitempty` on anything with a sensible default, and a
  `jsonschema` tag on every field.** See `internal/ask/ask_test.go`
  (`TestOptionsArePlainStrings`, `TestEveryArgumentIsDescribed`) and
  `internal/todo/todo_test.go` (`TestTodoWriteStepNeedsOnlyItsText`), which fail if
  the shape regresses. Note that the rejection came from the *endpoint* validating
  the schema dmcode put on the wire, not from the ADK's own argument conversion,
  which is lenient — so a lenient Go unmarshaller would not have helped.
- **A tool decorator must implement `ProcessRequest`, and it must pack
  itself.** Every tool in `llmagent.Config.Tools` is asked for that method
  before a turn, and the framework then calls `Run` on whatever the tool filed
  into the request — a function tool files *itself*. A decorator that forwards
  the call to the inner tool therefore removes itself from the wire: the rules
  exist, the direct-Run tests pass, and nothing is ever checked. See §1,
  "Permissions".
- **The wire is where a tool's shape is decided, and there is a harness for it.**
  `internal/agent/e2e_test.go` drives whole turns against an `httptest` server
  that speaks the OpenAI chat protocol: the real chat client, the real agent, the
  real tool set, the real session store. It is where a tool's arguments are
  read the way an endpoint reads them, and it pins three things — every
  argument is described, no argument is a nested object, and the *required* set
  of every tool is the one in a table somebody decided on. That table is the
  guard against the class of bug above: a field that becomes required is a
  contract with the endpoint, and it arrives by accident, one lost `omitempty`
  at a time.
  Two of its turns replay the payloads that actually broke — a list of plan
  steps with nothing but their text, and a list of options as plain strings.
  **When you add or change a tool's arguments, this is the file that will tell
  you the model cannot use them.**
- **Workspace boundary is lexical at resolve time:** `tools.resolve` must decide before the file is touched, so a path that does not exist yet cannot be dereferenced. Tools that actually open something close the gap themselves: `read_file`, `edit_file` and `write_file` re-check the path after following symlinks (`withinRootAfterLinks`), `write_file` checks the deepest existing ancestor of the target directory, and `grep` skips entries that are symlinks rather than reading through them. See `internal/tools/tools.go` and `internal/tools/symlink_test.go`.
- **Cancellation reaches the context, the process tree `run_command` starts,
  and a sub-agent's in-flight model call:** `startTurn` runs the turn on a
  cancellable context and `Esc`/`Ctrl+C` cancel it. A killed turn now kills
  what the shell spawned: on Unix `Setpgid` plus a group `SIGKILL`, on Windows
  a kill-on-close job object — Git Bash and Cygwin re-parent external
  processes, so `taskkill /T` cannot see the grandchildren and a job object is
  the only mechanism that holds (`internal/proctree`, used by
  `internal/tools/proc.go`, `kill_tree_test.go`). Background commands are
  covered the same way, and `StopBackground` still reaps them at exit.
  A delegation already mid-model-call is interrupted too: the sub-agent's HTTP
  request is built with `http.NewRequestWithContext`, so cancelling the parent
  turn drops the live stream (`internal/agent/subagent_cancel_e2e_test.go`
  proves exactly this — the sub endpoint sees the hang-up). The editor's PTY
  is on the same seam: `proctree.Attach` at ConPTY start and
  `proctree.Kill` in `Close` take down the shell's whole tree, not only the
  shell (`ptyterm_tree_windows_test.go` measures the child, the same bounded
  way the run_command tests do).
- **An oversized picture is a lost turn, not a slow one.** The session store reads
  a file as lines; when the reader was a `bufio.Scanner` capped at `maxLineBytes`
  (8 MB), a line past the cap failed the whole file and the session loaded with no
  events at all. Base64 of a 6 MB screenshot is right at that edge, so one large
  picture could cost the conversation on the next resume. The reader no longer has
  a per-line ceiling — it splits blocks on newlines and an unparseable line costs
  one event (§1, "A resume reads the tail") — but `imgprev`'s 4 MB limit stays:
  what it is for is the request, and it is not a courtesy to the endpoint.
- **Session store and retries are unverified.** See the warning at the top: the
  rewind, the JSONL round trip, the ask overlay's timer and the mode switch have
  unit tests but no end-to-end check.

### Diagnosing "the TUI shows X but my test says otherwise"

A stale process is the first thing to rule out, not the last. Overwriting
`dist/dmcode.exe` fails with "being used by another process" while a *previous*
build keeps running, and a session started from that old binary shows output no
amount of rebuilding will change. When output disagrees with a passing test,
confirm which binary the session is running before reading any more code.

`/debug` exists for the same reason: it prints the line kind, the markdown flag
and the width of the last transcript lines. A reply that renders as raw markup
is a routing problem (the text is stored under a kind whose `rowStyle` has
`markdown: false`) rather than a parsing problem, and the counter tells the two
apart in one line.

Already fixed, and worth not regressing:

- **Cancellation:** `startTurn` runs the turn on a `context.WithCancel` it stores in `m.cancelTurn`; `Esc` and `Ctrl+C` cancel the running LLM/tool call instead of killing the process.
- **Model Switching Context Bug:** `switchModelCmd` reuses the session service and `modelSwitchedMsg` handling preserves `m.sessionID`, so a model switch keeps the conversation. A regression test covers it (`internal/ui/model_switch_test.go`).
- **Render History Performance:** `renderHistory()` keeps a per-line cache (`m.cachedRows`, `cachedLine` in `internal/ui/render.go`) that is index-aligned with the history. A streamed token re-renders only the line whose text changed; the cache is compared against a full rebuild in `internal/ui/render_cache_test.go`.
- Monolithic `package main` — split into `internal/*` (see §1).
- No path confinement — `tools.SetRoot`/`tools.resolve`.
- `edit_file` rigidity — a whitespace-tolerant match was added.
- **Overloaded `tab`** — it completed a suggestion inside a `/` command and
  switched mode everywhere else, so the same key did two unrelated things
  depending on what was in the input. The `/` commands are now a dialog picked
  with `↑` `↓` + `enter` (`esc` dismisses it and keeps the typed text), which
  leaves `tab` meaning one thing everywhere: the mode.
- **The command list was a block of frame rows** — it shrank the transcript on
  every `/`, jumped back when it closed, and on a short terminal ran into the
  bottom of the screen with the input still to fit. It is now a bordered dialog
  painted over the chat panel, anchored above the input, in the same chrome as
  `ctrl+p`; the frame is byte-identical with it open and closed, and only the
  chat panel's columns are rewritten so the sidebar survives.
- **The status bar carried a hotkey list and the model name** — the model was the
  third place on screen showing it, the header and the sidebar already have it,
  and the fixed `ctrl+p │ ctrl+y │ esc` run was the part that dropped off the edge
  on a narrow terminal, leaving it half-printed. The bar is now the mode badge and
  the state badge, and `TestStatusBarShowsTheModeAndNothingElse` pins it there.
- **The progress note sat in the status bar** — "calling: …" and "running…" are
  turn state, and the bar is one row the badges need. The note now renders in
  the transcript flow itself, right under the last message: `syncVP` appends
  `progressTail` to the viewport content, so it scrolls with the conversation
  and leaves nothing behind when the turn ends. The bar keeps the badges while
  a turn runs.
- **The header and the sidebar said the same things** — model, session, folder,
  twice on screen whenever the panel was open. `headerVisible` now shows the top
  bar only when the sidebar is absent (narrow terminal or ctrl+b), and its rows
  go back to the transcript.
- **The sidebar lost its bottom sections** — one row per tool spilled past the
  panel width or ate the whole height, trimming the plan. The tool list became one
  wrapped entry, and the hotkeys then left the panel entirely; the sections now on
  it are in §1's sidebar. What replaced the two is the point: a list of names that
  never changes was never what a panel is for.
- **Markdown "working every other time"** — the per-turn text accumulator was never
  reset at the end of an LLM round, so a turn that used a tool had its second
  round's closing response appended on top of the deltas already shown. The
  duplicate landed without a line break, which is what turned `## Done` into
  `## Done## Done` and left a table without its delimiter row. `turnText` in
  `internal/ui/ui.go` now owns the accumulator per *round* and either trims the
  already-streamed prefix or replaces the round; `applyAgentText` applies the
  result. Tests live in `internal/ui/turn_text_test.go`.
- **A session you cannot take back** — `memsession` owns the store, which is what
  made ctrl+z and `/sessions` possible at all (see §1).
- **A change tally outliving its session** — `newSession` calls
  `dmtools.ResetChanges()`, so a fresh session does not report edits the previous
  one made.
- **A turn lost to the output limit** — a tool call the model could not finish
  (`finish_reason=length` mid-JSON) ended the turn with `unexpected end of JSON
  input`, which reads as a bug in dmcode. `internal/llm/truncate.go` types that
  failure apart from a merely malformed one (`truncatedCallError`) and re-asks the
  same endpoint once: the same conversation, a note saying the call was too big
  (with a concrete recipe for `write_file`: a short head, then appends anchored
  on the last line), and — only where the endpoint reported its usage — a budget
  of twice what the call had already used. Two rules keep it honest: a request
  that carries a budget of its own is left alone, which keeps the 64-token tool
  probe in `verify.go` a single request, and the re-ask happens once. Text the
  first attempt already streamed stays on screen — the transcript cannot take it
  back — but the re-ask goes ahead anyway: a duplicated sentence is cheaper than
  a lost turn, and the second attempt is preceded by a blank-line delta so the
  re-done narration lands on its own row instead of glued to the half-answer.
  A second truncation is reported as the first one, never as whatever the failed
  re-ask said. The cost is a second generation on a local model, and it can
  still fail — a model that insists on one huge call gets the truncation error,
  which now also tells the user what to ask for next.

---

## 5. Four bugs that only a measurement found

Attaching a picture compiled, passed its unit tests, and was wrong in four
separate ways. Each one looks correct when read, and each one survived a careful
look at the code. They are collected here because the pattern is the lesson: in
every case the code answered a **different question** than the one being asked.

- **`ctrl+v` was bound to a key the terminal never sends.** A terminal that binds
  `ctrl+v` converts the key to a paste and does not deliver the keystroke, so
  `case "ctrl+v"` was unreachable on most terminals — and a screenshot on the
  clipboard produces no text, so there was no paste to fall back to and the
  shortcut did nothing at all. `tea.PasteMsg` now asks the clipboard too. The
  keystroke route asks for the picture and *then* the text, because it used to
  return the picture command unconditionally: on any chat-wire provider, a
  text-only clipboard produced no message whatsoever, so `ctrl+v` had silently
  stopped pasting text too.

- **An advertised clipboard format is not a renderable one.** Windows synthesises
  clipboard formats from the ones it holds, so an application that lists
  `CF_DIBV5` and declines to render it leaves the format "available" while
  `GetClipboardData` returns `ERROR_NOT_FOUND` — surfaced to the user as "Element
  not found" while a readable `CF_DIB` sat beside it. `clipimg.firstImage` takes
  the first format that actually *decodes*, because a handle that is not a DIB
  cannot be told apart from a missing one until its header has been read.

- **The bounds check forgot the header shares the allocation.** `decodeDIB`
  compared the pixel count against the handle's size, so a DIB overstating its
  dimensions by more than a header's worth passed and the read went past the end
  of memory the clipboard owns — immediately below a comment claiming every read
  was bounds-checked. The check is now `off+total > size`.

- **The preview never reset its colour.** Each cell re-states both of its
  colours, so the one surviving a row is the last cell's, and the caption below
  was drawn in the colour of the image's bottom-right pixel. Invisible on a
  picture whose edges are dark, which is why looking at it did not find it.

And one about the tests rather than the code: the clipboard round-trip test
destroyed the user's clipboard on every `go test ./...`, while its own comment
claimed an environment gate it never implemented. It is gone. `decodeDIB` is
tested through synthesised bytes and the format policy through injected
functions, because **a test that has to reach a global, shared, destructive
resource to check a branch is a test that will fail for someone else** — and will
be deleted, or worked around, by whoever it breaks for.

That rule was then broken a second time by the editor tree that landed after it,
which called `clipboard.WriteAll` straight from ctrl+c, ctrl+x and ctrl+v. Every
copy and cut test put its own fixture into the user's clipboard — which is why
`go test ./...` left "hello" and "alpha" there — and ctrl+v *read* the real one,
so what a paste test received depended on what the user had copied last. The
seam `internal/ui` already had for reading is now on both sides in both
packages (`writeClipboardText`, `readClipboardText` in `panel_select.go` and
`image.go`), and `fakeClipboard` swaps it for the duration of a test.
`TestClipboardTestsNeverTouchTheRealClipboard` is the guard on that seam: a
direct call still compiles and still passes every other test, so something has
to assert that the copy reached the write indirection. The lesson generalises —
**the fix for a destructive test is an injection point plus a test that fails
when the injection point is bypassed, not the removal of the test.**
