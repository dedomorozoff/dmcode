  ```
  ███████╗ ███╗   ███╗ ██████╗ ██████╗ ███████╗ ██████╗
  ██╔═══██║████╗ ████║██╔════╝██╔═══██╗██╔═══██╗██╔═══╝
  ██║   ██║██╔████╔██║██║     ██║   ██║██║   ██║█████╗
  ██║   ██║██║╚██╔╝██║██║     ██║   ██║██║   ██║██╔══╝
  ███████╔╝██║ ╚═╝ ██║╚██████╗╚██████╔╝███████╔╝██████╗
  ╚═════╝  ╚═╝     ╚═╝ ╚═════╝ ╚═════╝ ╚═════╝ ╚══════╝
```
**A coding agent for your terminal.**

![GitHub Release](https://img.shields.io/github/v/release/dedomorozoff/dmcode)
[![Go Version](https://img.shields.io/github/go-mod/go-version/dedomorozoff/dmcode)](https://github.com/dedomorozoff/dmcode)
[![License](https://img.shields.io/github/license/dedomorozoff/dmcode)](https://github.com/dedomorozoff/dmcode/blob/main/LICENSE)
[![Last Commit](https://img.shields.io/github/last-commit/dedomorozoff/dmcode)](https://github.com/dedomorozoff/dmcode)
![GitHub Downloads (all assets, all releases)](https://img.shields.io/github/downloads/dedomorozoff/dmcode/total)

Ask it something. It reads your files, edits them, runs your tests, searches the
web and talks to your MCP servers.

---

## Install

**macOS / Linux / BSD:**

```bash
curl -fsSL https://raw.githubusercontent.com/dedomorozoff/dmcode/main/install.sh | bash
```

**Windows (PowerShell):**

```powershell
irm https://raw.githubusercontent.com/dedomorozoff/dmcode/main/install.ps1 | iex
```

Both scripts check the download against the release's `sha256sums.txt`.

**From source** — needs Go 1.26+:

```bash
go install github.com/dedomorozoff/dmcode@latest
```

Then just run it:

```bash
dmcode
```

**On Windows**, a double-clicked `dmcode.exe` hands the session to Windows
Terminal when it is installed. The classic console decodes the program's UTF-8 by
its own code page — `█` arrives as two or three letters — and the font it draws
with was picked for cmd, which has no reason to include the marks this interface
uses. `DMCODE_NO_WT=1` keeps the session in the console it was started from, which
is then switched to the UTF-8 code page and switched back on exit. A pipe is
never relaunched, so `-p`, a script and `dmcode | tee log` behave as they always
did; neither is a terminal that already speaks UTF-8 (Windows Terminal, VS Code,
ConEmu, mintty), nor a command line that prints and exits.

## The provider finds itself

No key required. On startup dmCode looks for an endpoint that actually answers,
and fails over to another one if the current provider dies mid-session.

| What it finds | When |
|---|---|
| **Ollama, LM Studio, llama.cpp, vLLM, Jan** | running locally — probed first |
| **Pollinations** | its anonymous text host — no key at all, tools included |
| **Groq, OpenRouter, OpenCode Zen, Cline, Kilo, Mistral, GitHub Models, Cerebras, NVIDIA NIM, SambaNova, Hugging Face** | the key is already in the environment |

`/setup` is ordered free-first, and a test fails the build if that stops being
true: every option whose whole cost is zero is listed above every option that can
bill you. Credit-based signups (NVIDIA, Hugging Face) count as billable, because
a credit that runs out stops being free.

If nothing answers, the `/setup` wizard runs: pick a provider, paste the key,
and it lands in `~/.dmcode/settings.json`. The free tiers that need no card are
all in that list — Cerebras (`CEREBRAS_API_KEY`), NVIDIA NIM (`NVIDIA_API_KEY`),
SambaNova (`SAMBANOVA_API_KEY`) and Hugging Face (`HF_TOKEN`) all hand out
working keys on signup, and any of them is picked up automatically once the
variable is set. Some options need no key at all; others are your own endpoints
(Unsloth, LM Studio, vLLM — anything speaking the OpenAI-compatible API).

> **Two Pollinations, and they are not the same.** The anonymous
> `text.pollinations.ai` host is the free path: no key, and it serves tool calls,
> which is why it is probed at startup. The newer `gen.pollinations.ai` host has
> the large catalogue but answers `401 A valid API key is required` the moment a
> request carries `tools` — measured on every model tried, so it is the host and
> not the model — and it meters usage in pollen. It is offered as a separate
> option under `POLLINATIONS_API_KEY`, signed up at
> [enter.pollinations.ai/keys](https://enter.pollinations.ai/keys), and picked up
> automatically once that variable is set. Most of its catalogue runs on the
> free Quest Pollen tier with no card, so it is metered rather than paid.
>
> The anonymous host also caps a whole request at **16,000 characters**, counting
> the messages *and* the tool declarations — about four thousand tokens, less than
> dmcode's twenty-eight tools alone. When that happens dmcode learns the figure,
> drops the least useful tools (and, if it must, older conversation) until the
> request fits, and resends it once. The transcript says how many tools survived;
> a coding turn keeps the core — read, write, edit, list, grep, glob, shell — and
> loses the conveniences. For the full set, use a local model or a keyed
> endpoint.

A custom endpoint is three variables in the environment:

```bash
OPENAI_BASE_URL=https://api.groq.com/openai/v1
OPENAI_API_KEY=gsk_...
DMCODE_MODEL=qwen/qwen3-32b
```

A `.env` file in the working directory is still read at start-up, so an older
setup keeps working — but nothing writes it any more, and everything dmcode
saves goes to `~/.dmcode/settings.json` instead. That file is written
atomically, holds the provider credentials, the chosen model, the proxy and
the interface language, and is global rather than per-project, so a choice made
in one workspace applies in the next. `DMCODE_SETTINGS_PATH` points it
somewhere else, which is what you want if you keep state beside a project.

Worth knowing: `DMCODE_API=chat` forces the `/chat/completions` wire, and
`DMCODE_REASONING_EFFORT=low` caps the reasoning channel. An environment
variable beats the saved value for the endpoint, the key, the proxy and the
GGUF path, so one run can override a stored choice without editing anything —
with one exception: `DMCODE_MODEL` is replaced by the model `/models` saved, so
a shell that exports it loses to the settings file.

### Picking a model

`/models` lists what the current endpoint serves, and the list is a browser
rather than a wall: `↑` `↓` move, the wheel scrolls, and the box scrolls its
body around the highlighted row instead of growing past the screen — three
hundred models on a twenty-row terminal stay a twenty-row box.

Typing filters, and the header counts how much of the catalogue survived, so
"the list shrank" is distinguishable from "this endpoint has three models".
Every word has to match, not the whole string: a model id is
`meta-llama/Llama-3.3-70B-Instruct` and `llama 70b` is how somebody types it.

`ctrl+f` narrows to what this endpoint serves without a paid plan — which is a
question about the endpoint, not about the id. Groq's free tier has no `:free`
in any of its names and OpenRouter's paid half is named exactly like its free
one, so filtering by the id could only ever find the gateways that advertise
themselves. `/models free` does the same thing in one word.

The model you pick is saved and used by the next start. Picking one does not
disturb the rest of the configuration: a GGUF path or a `llama-server` binary
saved earlier survives a switch to a cloud model, so the local one is not
orphaned by it.

### Running a GGUF model

dmCode can start llama.cpp's `llama-server` itself, on any `.gguf` file you
already have. Pick **Local GGUF** in `/setup` and either type the path or press
`ctrl+o` to browse the disk for the file; the path is saved to
`~/.dmcode/settings.json` and used by every later start. Setting it yourself
works too:

```bash
DMCODE_GGUF=C:\models\qwen2.5-coder-7b-q4_k_m.gguf
DMCODE_LLAMA_SERVER=llama-server            # or the full path to the binary
DMCODE_LLAMA_ARGS=--ctx-size 16384 -ngl 99  # llama-server flags, passed as-is
```

The binary is looked up in this order: `DMCODE_LLAMA_SERVER`, then
`./llama/llama-server(.exe)` — unpack a llama.cpp release into the project's
`llama/` folder and it is found with no configuration — then `PATH`.

A saved `.gguf` path outranks a saved cloud provider, because pointing at a
file is the more explicit of the two. Choosing a cloud provider in `/setup`
therefore clears the local one rather than leaving both on disk for the next
start to arbitrate.

The server is started on a free loopback port and the model loads **in the
background**: the interface is up and usable while the weights are read, the
status bar reads `LOADING`, and the progress line counts the seconds and shows
llama-server's own last line (`load_tensors: 42%`). A message typed meanwhile is
kept in the input rather than sent to a port nothing is listening on — press
enter again when the model is up. `esc` gives up on the load and shuts the server
down.

The load is given `DMCODE_GGUF_STARTUP` seconds, 180 by default; give up sooner
with `esc`. A missing `.gguf` or a missing `llama-server` is reported at once,
before the interface is drawn, because those are instant to check. The server's
output goes to `~/.dmcode/llama-server.log`, and the process is taken down when
dmCode exits — including when it exits during the load.

Once the server answers, dmcode reads the context size llama-server was actually
started with from `/v1/models` (llama.cpp reports it under `meta.n_ctx`). That is
the figure the context meter uses and the point where older turns are summarized,
so a long session on a local model does not simply hit the wall and stop. The
sidebar says `compressed` once a summary has replaced older turns. If a single
turn is larger than the whole window there is nothing to summarize yet, and the
restart offer with a larger `-c` remains the answer.

## Tools

The agent works on files and a shell, rather than just talking:

`read_file` · `read_files` · `write_file` · `edit_file` · `apply_patch` · `list_dir` · `grep` · `glob` · `run_command` · `verify` · `command_output` · `move_file` · `delete_file` · `project_map` · `git_status` · `git_diff` · `rag_index` · `rag_search` · `skill` · `lsp_diagnostics` · `lsp_definition` · `lsp_references`

`project_map` is the one to reach for first. It answers "what is this project"
in a single call — the directory tree, the languages it is written in, and the
build files, entry points and manuals it contains — so the agent orients itself
before it starts guessing at filenames. Its language share and file counts cover
the whole tree however shallow the tree it shows, and it says so when a bound
stopped it early.

`read_file` pages through a large file and says where it is: the answer carries
`start_line`, the number of the first line you got, and `next_offset`, the
offset to pass for the page after this one. The agent never counts lines
itself, which is what lets it name a place — `internal/ui/ui.go:412` — that you
can then click.

`read_files` is the batch form: several files in one call, each with the same
paging facts, and an unreadable file reports its error in its own entry rather
than failing the whole batch.

`apply_patch` takes a unified diff — the format `git diff` produces — and
applies it to one or more files. It parses and applies the patch **in memory
first**, so a conflict in any file is reported before anything is written. It
supports new files, modifications and deletions, and refuses renames, copies and
binary patches; those have `move_file`, `edit_file` and `write_file`. Every
write goes through the same change tally and undo journal as the other editing
tools, so `ctrl+z` takes a patch back.

`git_status` and `git_diff` are read-only views of the repository: the short
status with its branch, and a unified diff of unstaged changes or — with
`staged=true` — what the index holds. They never stage, commit or apply
anything; the agent asks `git` rather than guessing at its output.

`edit_file` takes one replacement or a list of them. The batch form applies
every replacement in order and writes the file **once** — so five edits to one
file cost one round trip and produce one diff block in the transcript rather
than five rewrites — and it writes nothing at all if one of them fails, because
a file left with three of five changes applied is a state no diff describes.
Each edit sees the result of the ones before it, so a later one can anchor on
text an earlier one introduced.

`move_file` and `delete_file` exist so a rename or a removal is *recorded*
rather than routed through the shell. Every one of them is counted in the
session's change list and undone by `ctrl+z` — see
[Sessions and rewinding](#sessions-and-rewinding) — and `move_file` refuses to
overwrite an existing destination, because a move that silently replaced a file
would destroy content the agent may never have read.

Every `read_file` result carries a `hash` of the whole file. Passing that hash
as `expected_hash` to `edit_file` or `write_file` makes the write refuse when
the file changed since the read — naming both hashes and saying to read it
again — instead of silently overwriting a concurrent edit. A write whose result
is byte-identical to the file already on disk touches nothing, reports no diff
and does not enter the change list or undo journal.

`run_command` waits, and it waits at most ten minutes. A build on a cold cache
or a full test suite on a big repository can take longer, and a command that is
killed at the timeout teaches the agent nothing — so a command can also be
started in the background: it returns a handle at once, and `command_output`
tells the agent what it has printed and whether it has finished. The output is
the *tail* of what the command printed, because a build's failure is at the
end. A command started this way is stopped when dmcode exits.

`verify` runs the checks the project already declares — detected from
`go.mod` (`go test ./...`, `go vet ./...`), `package.json` (`npm test`, lint and
typecheck scripts), `Cargo.toml`, pytest configuration and a `test` target in a
Makefile — or one command the agent names, through the same gate and sandbox as
`run_command`. The answer is structured: pass/fail per check, exit code,
duration and an error excerpt, drawn as its own block under the answer. The
agent instruction asks it to verify before reporting a code change and to say
what verify said; for docs or a trivial edit it says why no check was run.

`/auto_verify` sets what happens after a successful `write_file`, `edit_file` or
`apply_patch`: `off` (the default) does nothing; `ask` attaches a reminder
naming the project's fast checks and asks the agent to run `verify`; `always`
runs the fast checks immediately (for this repository `go vet ./...`, plus lint
and typecheck scripts when `package.json` declares them) and attaches their
result to the edit, drawn in the transcript under the change. Heavy test suites
are never started automatically: they remain the agent's or the user's call.
Detected checks and auto-verify checks are chosen by the tool rather than passed
by the model, so they are checked against the same shell permission rules as
`run_command`; a denied or unconfirmed check is reported as a failed check and
counts as a refusal.

When a tool fails, the model gets the error text plus a category it can act on:
`fix_arguments` (the call was wrong), `retry` (may be transient; try at most
once more), `do_not_retry` (another call cannot help) or `permission` (the
policy or the operating system refused it), with a `what_to_do` instruction.
`do_not_retry` and `permission` also set `do_not_retry: true`. The transcript
shows the category under the error, and the point is to break the retry loop a
bare error message invites.

By default the shell is not a sandbox: it reaches anything you can. A short list
of catastrophic commands is refused outright — a recursive delete of a root
directory, a format, a raw write to a device, a force push, a forced clean, a
hard reset — and the refusal says what to use instead. When you want the
operating system to hold the line as well, `--sandbox workspace` or `--sandbox
read-only` (also `DMCODE_SANDBOX`, or `sandbox` in `settings.json`) wraps every
shell command through the platform's own backend: `bwrap` (bubblewrap) on Linux,
`sandbox-exec` on macOS. `workspace` allows writes inside the workspace and
leaves the rest of the filesystem read-only; `read-only` refuses filesystem
writes altogether. The network is denied inside an active profile unless you
allow it with `--sandbox-net` / `DMCODE_SANDBOX_NET=1`. The status bar shows the
profile, and an active profile that this machine cannot enforce — Windows has no
user-mode filesystem sandbox dmcode can install — is reported as `UNSANDBOXED`
and in the command result rather than silently trusted. Permission rules and a
sandbox are meant to be worn together.

It can also reach past the workspace on purpose:

- `web_search` — a web search over DuckDuckGo's HTML, no key needed, for when
  the answer is in a changelog or a man page rather than in the repository.
- `fetch_url` — opens a URL `web_search` found (or one you gave) and hands back
  the page as text. It is the second half of a search: without it the agent
  could find a link and not follow it, which is what plan mode used to offer.
- MCP servers — see the next section.

On top of those, five that change how it works rather than what it touches —
see [the plan, questions and sub-agents](#the-plan-questions-and-sub-agents):

`todo_write` · `todo_set` · `todo_read` · `ask_user` · `sub_agent`

and, in plan mode only, `switch_mode`.

## MCP servers

dmCode speaks the Model Context Protocol. Servers are configured in the common
`mcpServers` format — the same block every MCP client uses — in
`~/.dmcode/mcp.json` (all sessions) or `.mcp.json` in the workspace (this
project only). A server is either a stdio child process:

```json
{
  "mcpServers": {
    "filesystem": {"command": "npx", "args": ["-y", "@modelcontextprotocol/server-filesystem", "."]}
  }
}
```

or a remote one behind a URL:

```json
{
  "mcpServers": {
    "remote": {"url": "https://example.com/mcp"}
  }
}
```

A project's `.mcp.json` is gated by workspace trust — see
[Workspace trust](#workspace-trust) — because starting a stdio server runs a
process and a remote URL sends the session's calls to someone else's endpoint.
`~/.dmcode/mcp.json` is your own configuration and needs no trust.

Servers come up lazily: a dead one costs nothing until a turn actually needs
it, and its tools simply do not appear. `/tools` lists what is reachable, and
the sidebar's `MCP` section says what came of asking each one — a `✗` for a
server that did not answer, `(no tools)` for one that answered with an empty
list, and the number of tools for the rest. The two failures are different
problems and are drawn differently: the first needs a process hunted down, the
second is a misconfigured server that is running perfectly well.

## Skills

A skill is a markdown instruction file the agent loads only when it needs it.
dmcode uses the same layout as OpenCode, so an existing skills directory works
without conversion:

- `.opencode/skills`, `.claude/skills` and `.agents/skills` in the workspace;
- `~/.config/opencode/skills`, `~/.claude/skills` and `~/.agents/skills` for the
  whole machine;
- the native `.dmcode/skills` and `~/.dmcode/skills` alongside them.

A skill is either a directory with a `SKILL.md` inside it, or a flat `.md` file
directly under a skills root. The id is derived from the path — the directory
name for a `SKILL.md`, the file name without `.md` for a flat file — and the
frontmatter `name` is only the label shown to you. Project sources override
global ones with the same id, and a later source overrides an earlier one.

```markdown
---
name: Release checklist
description: Use when cutting a release or updating the changelog.
---
Read CHANGELOG.md, bump the version in the build file, and run the release tests.
```

The `description` is what the agent matches a task against; a skill with no
description stays loadable by id but is not advertised. `metadata.opencode/autoinvoke: false` and `disable-model-invocation: true` do the same thing: the skill is left
out of the tool's advertised list and can still be loaded by name. `/skills`
lists every skill dmcode found, including the hidden ones.

A nested skill may ship supporting files beside its `SKILL.md`. The `skill` tool
loads the body by default and takes `file` to read one of those files, resolved
against the skill's own directory — so a checklist can have templates and
examples without copying them into the workspace or the prompt.

## Local retrieval

`rag_index` builds a local BM25 index of the workspace: text files are chunked
with line numbers, and `rag_search` returns the best-matching chunks with their
path and line range. There is no database service, no embedding endpoint and no
key — the index is a JSON file under `~/.dmcode/rag`, one per workspace, and
`DMCODE_RAG_DIR` puts it somewhere else.

By default the index covers the workspace. Call `rag_index` with
`include_sessions=true` to add the saved conversations from
`~/.dmcode/sessions`; that is useful when the answer is in an earlier session
rather than in a file. `rag_search` never rebuilds the index itself: a stale
index is stale until the next `rag_index`, which is what keeps a search from
turning into a surprise walk of the whole tree.

## The language server as a tool

The editor has had a language server for a while; the agent did not, and its
only way to learn what a compiler thinks was a whole `go build` through the
shell. Three tools now ask the server directly:

- `lsp_diagnostics(path)` — errors, warnings and hints for one file, worst
  first, as `internal/ui/ui.go:412:5: error: undefined: foo`.
- `lsp_definition(path, line, column)` — where the symbol is declared, plus the
  declaration's own source line.
- `lsp_references(path, line, column)` — every place it is used. The declaration
  is left out unless `include_declaration` is set, because the declaration is
  where the symbol *is* and the question is who else names it.

Lines and columns count from **1**, as an editor shows them, and the answer uses
the same `path:line:column` shape as a citation — so a diagnostic the agent
repeats in its reply is a line you can click.

`settled` is the part worth knowing: a server that has not finished indexing has
published nothing, and "no problems" then would be a lie the model builds on. An
unsettled empty answer says so and asks to be asked again.

Servers: gopls (`.go`), typescript-language-server (`.ts`, `.tsx`, `.js`, `.jsx`),
pyright-langserver (`.py`), rust-analyzer (`.rs`), clangd (`.c`, `.h`, `.cc`,
`.cpp`, `.hpp`). A file whose language has no entry is told so, with the list it
knows. At most two servers run at once (`DMCODE_LSP_MAX`); the least recently
used one is closed when a third language is asked about, because a module graph
is the memory.

**After a write**, with `DMCODE_LSP=1`, a warm server's diagnostics are attached
to the write's own result — so the model learns it broke the file in the same
call that broke it. Off by default: it costs up to 700 ms on a warm server, and
a write never *starts* a server. The explicit tools always work; asking is
asking.

## Interface language

English by default. Run `/lang` to switch to Russian; the choice is saved to
`~/.dmcode/settings.json` and restored on the next start. `DMCODE_LANG=ru`
overrides it for a single run.

## Working directory

dmcode works in the directory it was started in. To point it somewhere else
without changing directory first:

```bash
dmcode -C ~/projects/myapp     # or: --dir ~/projects/myapp
```

Bare `/cd` opens a folder browser rather than printing where you are: a path is
not a choice, and a user who would have to type a folder they have not
memorised has to open another terminal to look at it first. `enter` descends
into a directory, `..` goes up, and the first row — **→ use this folder** — is
the answer to the question the header asks. `esc` closes it and hands the prompt
back. `/cd <path>` keeps the typed fast path, the same split `/proxy` makes
between its dialog and its one-line form.

The sidebar shows the full path, trimmed from the left, and the `GIT` section is
cleared on the way out: the old folder's branch still drawn would be a claim
about where the agent is working, and it is not working there.

Every tool is confined to that directory: a path that resolves outside it is
refused and the error names both directories. `run_command`'s `work_dir` is
checked the same way. The tools that open a file re-check the path after
following symlinks, so a symlink planted inside the tree cannot reach out of it.

## Coming back to a session

A session is a file in `~/.dmcode/sessions`, and dmcode prints the command to
reopen it when it exits:

```
dmcode: session sess-42 saved — resume it with:  dmcode -s sess-42
```

That line lands after the TUI is gone, so it is the one thing that survives the
window closing. `-s` on its own resumes the newest session, which is what you want
most of the time — "where I was" rather than a session you can name:

```bash
dmcode -s                # the most recent session
dmcode -s sess-42       # that one
dmcode -s -C ~/myapp    # resume and work somewhere else
```

The conversation comes back whole: the tail is printed before the first frame, so
the session does not open empty beside a model that remembers everything. The tool
calls, the results and every change block come back with it, drawn by the same code
that drew them the first time — so a restored session looks like the session you
left rather than a summary of it.

## Markdown in replies

Replies are laid out as markdown, not re-wrapped as plain prose:

- `#`–`######` headings, `**bold**`, `*italic*` and `` `code` `` are styled and
  the markers consumed. Emphasis carries colour as well as weight, so it stays
  visible on terminals whose font has no separate bold face.
- Fenced code blocks keep their indentation and are coloured by the language
  their fence names (`go`, `python`, `json`); a block with no tag keeps the one
  code colour. An over-long line is cut rather than wrapped, since a wrapped
  code line reads as a different line of code.
- Pipe tables become aligned columns, and a table too wide for the panel sheds
  its borders and shrinks instead of breaking the frame.
- `>` blockquotes become indented asides, and `---` becomes a rule.

Prose without markup passes through unchanged. Tool output and your own prompts
are never treated as markdown, so a JSON payload containing `**` survives intact.

## What a turn cost

Every finished turn prints one line under its answer, and a running turn prints a
counter that keeps moving — a long wait and a hung one look identical otherwise:

```
time: 1m 04s · first token: 0.9s · answer: 842 tokens · context: 12% full (15 240 of 128 000 tokens) · 61 tok/s
```

Three numbers, because three different things go wrong separately: the wait to
the first token is the endpoint and the network, the total is the turn, and the
context is what the next request will have to carry. One "it took four minutes"
cannot tell a slow model from a full context, which are fixed by opposite
things. The context is a fraction of the window rather than a pair of numbers,
because the fraction is the part that answers anything.

A turn the endpoint cut at its output limit says so on the same row
(`cut at the output limit`) — it is not an error, but the answer on screen is a
half sentence, and without the note the only number left to read is the context
meter, which invites exactly the wrong conclusion.

`/stats` prints the same numbers in full plus what the whole session has cost:
total time, average turn, mean first token and how many model calls a turn
averages. That last one separates a slow endpoint from a tool loop that called
the model five times — three cases a single duration hides.

Near the window's end the conversation is summarised rather than refused. That
needs a real figure for the window, so it is on only when dmcode knows one: a
model it recognises, a window the endpoint reported, or `DMCODE_CONTEXT`. An
unknown window gets compaction switched off rather than a guessed threshold —
an invented one would compact a conversation that was never near full, or fail
to compact one that was.

`/compact` does the same thing on demand. It summarizes all but the newest eight
events with the model the session is already running on, appends the summary to
the session, and keeps the recent turns raw. It works even when automatic
compaction is off, because wanting a smaller conversation is a reason of its
own; `esc` cancels the summary while it runs.

## One prompt without the interface

`-p` runs a single turn and exits. It is the same agent, the same tools, the
same session store and the same compaction threshold as the interface — what is
missing is the interface, not the agent. The answer goes to stdout; tool traffic
and errors go to stderr, so a pipe carries the reply and nothing else.

```bash
dmcode -p "explain internal/llm/failover.go" > answer.md
dmcode -p "fix the failing test" --mode yolo --max-turns 40
dmcode -p "review the diff" --output-format json | jq -r .result
```

| flag | what it does |
|---|---|
| `-p <prompt>` | run one turn and exit |
| `--output-format text\|json\|stream-json` | the answer alone, one object at the end, or one object per event |
| `--mode act\|plan\|yolo` | the same three modes the interface has |
| `--max-turns N` | stop after N model calls; exits non-zero, because the work is not done |
| `--verbose` | tool calls and results on stderr |
| `-s [id]` | continue a saved conversation, exactly as in the interface |

Global flags around the whole session: `-C <dir>` / `--dir` (working folder),
`--trust` (allow this workspace's executable project configuration without
storing a decision), `--no-project-config` (skip project hooks, MCP servers and
commands), `--sandbox off|workspace|read-only`, `--sandbox-net`, `-e` (open the
editor instead of the agent), `--version`.

`json` is one object at the end: `result`, `session_id`, `model`, `mode`,
`calls`, `context_window`, `usage`, and `error` when the turn failed.
`stream-json` is one object per line — text deltas (with `replace` when the
provider rewrote a round), `tool_call`, `tool_result`, `usage`, and a final
`done` — so a program can watch a long turn as it happens.

Exit codes are `0` when the turn finished, `1` when it failed, and `2` when a
call or prompt was refused by the permission rules or a hook (a turn that failed for
another reason is still `1`, even if something was also refused). There is no
one to answer `ask_user` in a pipe, so the tool reports the question as skipped
instead of waiting: the model gets an answer it can act on and the turn does not
hang. In plan mode the agent's `switch_mode` is refused the same way, because
there is no next turn to apply it to.

## Permissions

Rules live in `.dmcode/permissions.json` in the workspace, in
`~/.dmcode/permissions.json` for every project, or in
`.dmcode/permissions.local.json` — the untracked one for what applies to you and
not to the repository. They are read in that order and the last one wins where
they disagree.

```json
{"rules": [
  {"action": "shell", "resource": "git push*",  "effect": "deny"},
  {"action": "edit",  "resource": "*.env",       "effect": "deny"},
  {"action": "read",  "resource": "secrets/*",   "effect": "deny"},
  {"action": "shell", "resource": "rm *",        "effect": "ask"}
]}
```

An `effect` is `allow`, `deny` or `ask`. `ask` puts the call to you: the agent
waits, you see the tool and the exact command, and the turn carries on with your
answer. It is the middle ground a rule could not express before — not
"forbidden", not "your problem" — and it works in any mode.

`action` is `read`, `edit`, `shell`, `web`, `mcp`, `subagent` or `ui` (a
question, the plan, the mode switch — the tools that talk to the user rather
than reach anything), and `*` for all of them. `resource` is what the call is
about: a path for `read` and `edit`, the command for `shell`, the query or URL
for `web`, and `server/tool` for `mcp`. It is a glob where `*` matches any run
of characters, separators included — `internal/*` covers the whole tree below
it, and `git push*` covers the subcommands.

Three things about how they are applied:

- **The last matching rule wins.** A rule appended below an earlier one is the
  one that decides, which is what a person editing the file expects.
- **Rules only narrow.** With no file nothing changes: act mode is autonomous,
  and that is the point of it. Yolo mode is fenced too, so "do not stop to ask"
  does not mean "ignore what I wrote down".
- **A refusal is text, not a tool error.** The model is told which rule refused
  it and told not to retry — a tool error would invite exactly the retry the
  user just refused. The turn carries on with the model knowing what it may not
  do. A headless run exits `2` if anything was refused, and says so on stderr.
- **Silence is not consent.** A call that asks and gets no answer — Esc, a
  cancelled turn, a `-p` run where nobody is watching — does not run. The model
  is told which of those happened, so it does not go looking for a way around a
  refusal that was never given.

MCP tools go through the same chain as built-in tools despite arriving through
a toolset: budget, permissions (action `mcp`, resource `server/tool`), hooks,
error classification, and audit/redaction. A rule that covers `*` or names the
server/tool therefore reaches an MCP call too, and every call and result appears
in the audit journal with secrets redacted.

## Workspace trust

A cloned repository can ship `.dmcode/hooks.json`, `.mcp.json`, or a slash
command with `` !`cmd` `` / `allowed-tools: run_command` — all three run commands
on your machine. Before any of them is loaded, dmcode scans the workspace for
executable configuration:

- **Nothing executable?** There is nothing to trust and no prompt. Plain prompt
  commands and the rest of the session work as before.
- **Something executable?** An interactive start lists every file and command
  and asks `trust [y/N]?`; anything except an explicit yes skips the project's
  hooks, MCP servers and executable commands for this session. Global
  configuration (`~/.dmcode/hooks.json`, `~/.dmcode/mcp.json`, global commands)
  is yours and always loads.
- **Headless `-p`** has nobody to ask, so it fails closed and names the files
  unless you pass `--trust` (or `DMCODE_TRUST=1`) or `--no-project-config` (or
  `DMCODE_NO_PROJECT_CONFIG=1`) to ignore project configuration altogether.

The decision is stored in `~/.dmcode/trust.json` (`DMCODE_TRUST_FILE` moves it),
keyed by workspace and by the SHA-256 of every trust-relevant file. Adding or
editing one of those files — including a pull that drops a new hook into a
previously trusted repository — invalidates the stored decision and asks again
rather than running the change silently.

`/trust` prints the status and what was found; `/trust trust` stores the
approval and `/trust revoke` removes it. Both take effect on the **next start**:
hooks, MCP servers and commands are wired around the decision made at startup,
and the output says so instead of pretending the change is already live.

## Hooks

`.dmcode/hooks.json` in the workspace and `~/.dmcode/hooks.json` for every
project — both apply once loaded. The workspace file is gated by
[workspace trust](#workspace-trust); the global file is yours and always applies.
A hook is a command run around a tool call:

```json
{
  "PreToolUse":  [{"command": "check-push.ps1", "timeout_ms": 5000}],
  "PostToolUse": [{"command": "gofmt -w ."}]
}
```

The call arrives on the hook's **standard input** as JSON — `session_id`,
`cwd`, `hook_event_name`, `tool_name`, `tool_input`, and for a post hook
`tool_response`. A command line built out of a model's arguments is a quoting
bug waiting for a filename with a space in it, so nothing is passed as an
argument.

The answer is a shell's own answer:

| the hook | what happens |
|---|---|
| exits `0` | the call goes ahead |
| exits `2` | the call is blocked; the output is the reason the model is given |
| exits anything else | the call goes ahead and the failure is reported |
| prints `{"decision":"deny","reason":"…"}` | the call is blocked, whatever its exit code |
| prints `{"additionalContext":"…"}` | the model gets that text beside the call |

A hook that exits 2 is reported the same way a permission rule is — as text
the model must not retry — and the run exits `2`. Permissions are checked
first, so a hook never sees a call the rules already refused.

Every hook has a deadline, 10 seconds by default: one that hangs is killed
together with whatever it started, and the turn carries on with a note.

**On Windows a hook runs in pwsh**, and pwsh reports a *called program's*
non-zero status as `1` rather than passing it through. A bash or Python script
that blocks by exit status therefore has to end with `exit $LASTEXITCODE` in
its PowerShell wrapper, or say `{"decision":"deny"}` on stdout — which works
everywhere and is the better habit.

Seven events are wired: `PreToolUse`, `PostToolUse`, `UserPromptSubmit`,
`SessionStart`, `Stop`, `SubagentStop` and `PreCompact`. An entry may carry a
`matcher` — a tool name or `*` pattern for the tool events, an agent id for
`SubagentStop` — and a hook with no matcher runs for every subject:

```json
{
  "PreToolUse": [{"command": "guard-push.sh", "matcher": "run_command"}],
  "UserPromptSubmit": [{"command": "add-context.sh"}],
  "SessionStart": [{"command": "greet.sh"}],
  "PreCompact": [{"command": "check-compact.sh"}],
  "SubagentStop": [{"command": "log-report.sh", "matcher": "reviewer"}]
}
```

`UserPromptSubmit` and `PreCompact` can block with exit `2` or
`{"decision":"deny"}`; their `additionalContext` reaches the model. `Stop` and
`SubagentStop` run after the answer/report exists, so a refusal there is shown
as a note and cannot un-say it. A hook's output, block and context are drawn as
their own transcript row under the result, not only in the JSON the model sees.
A non-zero exit other than `2` never blocks.

Headless runs (`-p`) fire the same lifecycle hooks: `SessionStart` when the
session opens, `UserPromptSubmit` before the turn (a refusal exits `2` without
asking the model) and `Stop` after the answer. With no transcript to draw in,
their notes and context go to stderr as `dmcode: <event>: ...` lines.

## Audit log and redaction

Every tool call — built-in or MCP — is written to a local JSONL audit journal,
one file per session under `~/.dmcode/audit` (`DMCODE_AUDIT_DIR` moves the
root). A record names the time, session, tool, masked arguments, whether the
call ran or was refused (`allow`, `deny`, `error`), the reason, duration and,
for shell commands, the exit code. `/audit [n]` prints the newest entries
(default 20) of the current session in the transcript; the files themselves
never leave the machine.

Secrets are redacted before they reach the journal, a transcript, an export, a
JSON stream or the model's result: values dmcode already knows (the provider key
from settings, and environment variables whose names say `TOKEN`, `SECRET`,
`PASSWORD`, `API_KEY` and the like) plus recognizable `Bearer …` and `sk-…`
shapes — replaced with `[REDACTED]` rather than silently removed. Redaction is
pattern- and knowledge-based, not a guarantee against every secret shape.

## Your own commands

A Markdown file in `.dmcode/commands/` becomes a slash command. The file name is
the command, so `/review` is `review.md`:

```markdown
---
description: Review a change
argument-hint: <path>
allowed-tools: read_file, grep
---
Review @$1. Report only what you can point at with a path:line,
and say nothing about style.
```

`.opencode/commands/` and `.claude/commands/` are read too, and so are the
global folders (`~/.config/dmcode/commands`, `~/.config/opencode/commands`,
`~/.claude/commands`). The project beats the global folder, the same way skills
work — a repository that ships `/review` means it. Project command files sit
behind [workspace trust](#workspace-trust): a command that can execute something
is skipped until the workspace is trusted, and declining trust skips the
project's command files while the global ones stay available.

The body is a prompt with three holes in it:

| written | becomes |
|---|---|
| `$ARGUMENTS` | everything after the command name |
| `$1` … `$9` | the words in it |
| `@path` | the file's contents, up to 256 KB |
| `` !`cmd` `` | the command's output |

`@path` reads through the workspace boundary the tools use, so a command is not
a way out of the project. `` !`cmd` `` runs **only** when the frontmatter lists
`run_command` in `allowed-tools`, and it goes through the permission rules
before the same shell `run_command` runs — a command file is shared, so a
substitution that executes has to be its author's request and your policy.

Commands appear in the `/` list with their description and argument hint, and
`enter` on one completes the prompt instead of running it bare. A built-in name
always wins: a file in a repository cannot take `/quit` away.

`agent` and `model` are parsed out of the frontmatter but not acted on yet —
there is one model per session in this version.

## Your own agents

A Markdown file in `.dmcode/agents/` becomes a specialist the agent can delegate
to. The file name is the id, so `reviewer.md` is named `reviewer`:

```markdown
---
name: Reviewer
description: Reads a change with a critical eye
tools: read_file, grep, git_diff
model: gpt-4o
---
You review changes. Report only what you can point at with a path:line,
and say nothing about style.
```

`.opencode/agents/` and `.claude/agents/` are read too, project over global, the
same way commands and skills work. `/agents` lists what you have.

The agent names it in `sub_agent`'s `agent` argument:

```
sub_agent(task: "review internal/ui/jump.go", agent: "reviewer")
```

Without `agent` the tool behaves exactly as it did before definitions existed:
one read-only research sub-agent.

Two fields are worth explaining:

- **`tools` narrows, it never widens.** The delegation only ever has read
  tools, and an agent that names `read_file, grep` gets those two and nothing
  else. A tool the session does not have is reported at startup and in the
  delegation's result rather than dropped in silence.
- **`model` picks an endpoint from the session's pool**, written as
  `Label/Model`, the model name, or the provider label. It is also the cost
  lever: a cheap model for surveying, a strong one for review. A name the pool
  does not have is reported and the delegation runs on the session's model.

`mode: primary` is read and listed, but this version cannot run a primary agent
— it is written to be the conversation, with a write reach `sub_agent` does not
have, so delegating to one is refused with an explanation instead of quietly
downgrading it.

## Sending a picture

Attach an image and you see it before you send it — a small coloured preview
drawn in the transcript out of half-block glyphs, two pixels to a cell, with the
file name, the dimensions and the size underneath:

```
[image] screenshot.png · 1920×1080 · 214 KB
```

Three ways in, and they all end at the same place:

- `/image <path>` attaches one without sending anything, so you can look at the
  preview and decide. It appears once, as a strip above the input while it waits,
  and moves into the transcript when it is sent — the same rendered art either
  time, so what you approved and what went are the same picture. A path with spaces
  works quoted (`/image "…/my shot.png"`), the same form a dropped path arrives in.
  Type `/im` and press `enter` and the command is *completed* into the prompt with
  room for the path, rather than run — a command that needs an argument has nowhere
  to put one otherwise.
- **Drag and drop.** A terminal cannot hand over a file — dropping one inserts its
  *path* as text — so a picture path in the prompt is taken out of the prompt and
  attached. The model reads your question without the filename in it. A quoted path
  with spaces works; a path that is not a picture stays exactly where it is. The
  preview appears the moment the path is complete, not when you press enter.
- `ctrl+v` pastes the clipboard's picture when it holds one, and falls through to
  the usual text paste when it does not. Windows only: a screenshot there is a DIB
  and the rest of the platforms would each need their own protocol.

### Taking one back

A picture that came from a path in the prompt belongs to that text, so deleting the
path takes the preview with it — on the keystroke that removes the last character
of it, not on the next one. A picture from `/image` or the clipboard is not tied to
the prompt and stays put, because it was attached on purpose.

`/unimage` drops the last attachment whatever the prompt holds, and it works
mid-sentence as long as it is the last thing typed. It also removes the dropped
path, because a removal that leaves the path behind is not one: the prompt still
names the file, so sending would attach the same picture again.

PNG, JPEG and GIF are read. An image longer than 1568 pixels is reduced before it
goes anywhere, because that is the size the vision APIs treat as the point of
diminishing returns and a 4K screenshot is several megabytes of base64 in every
subsequent request of the conversation. Over 4 MB after that is refused with a
message rather than sent: it would not fit the session store's per-line limit, and
the store drops a line it cannot read — a lost turn with nothing on screen to say
so.

To *look* at a picture without sending it, open it in the editor instead — see
[The editor](#pictures-in-a-tab). There it is drawn at the pane's width rather
than at 32 columns, and an animated GIF plays.

Pictures need the **chat wire** (`/chat/completions`). On a provider configured for
`/v1/responses` dmcode says so at the moment you attach, naming the fix, rather
than failing later inside the SDK — ADK's own client rejects an inline picture
outright. `DMCODE_API=chat` sends everything, including OpenAI, down the chat wire
instead.

Rewinding a turn brings its pictures back with the prompt, and `/new` and a session
switch leave them behind — they belong to the conversation that was going to carry
them.

The first screen ends with three example prompts. They are examples rather
than a list of capabilities on purpose: a capability is what the program has, an
example is something you can ask for, and the first screen is the only place
with room to show the range before there is a conversation to ask in.

## Plan, act and yolo modes

`tab` switches between act and plan. `shift+tab` turns yolo mode on and off —
that key is the only way in, deliberately (see below). Typing `/` opens a command
dialog just above the input; `↑` `↓` move through it, `enter` runs the
highlighted command, `esc` closes it and keeps what you typed. The dialog is
drawn over the transcript, so nothing in the layout shifts and the sidebar stays
readable.

- **ACT** — the full tool set; the agent reads and writes.
- **PLAN** — no write tools. The agent investigates and returns a plan without
  changing anything.
- **YOLO** — act's reach, with `ask_user` taken away. The agent works to the end
  of the task in one turn and never stops to ask.
- **AUTO** — act's reach, with `run_command` put to you before it runs. Files
  are edited freely (an edit is visible in a diff and one `ctrl+z` away); a
  command is not, so it waits for your yes. `/mode auto` enters it, `/mode act`
  or `tab` leaves it, and no key lands in it by accident — the mode whose cost
  is a question per command has to be something you asked for by name.

Plan mode is enforced by withholding the write tools, not by asking the model in
the prompt. `run_command` is withheld too, because a shell can write a file
through `>` or `Out-File`; `move_file` and `delete_file` are withheld for the
same reason at their own scale, since they change the tree by name. What is
left is `read_file`, `list_dir`, `project_map`, `grep`, `glob`, `web_search`,
`fetch_url`, the plan tools, `ask_user`, `sub_agent` and `switch_mode` — a plan
is a document and a question is a question, so a mode whose whole output is a
plan should not be unable to publish one, and neither should it be unable to
open the page a search found. The current mode is shown as a badge
in the status bar and the sidebar lists only the tools actually reachable.
A switch is refused while a turn is running; the conversation is kept across a
switch.

The agent can also ask to leave plan mode by itself, through `switch_mode`, once
it has a plan it is confident in. The switch lands at the end of that turn — the
runner cannot be rebuilt underneath a running one — and the conversation carries
over. It cannot go the other way: returning to plan mode is `Tab`, and that one
is yours.

### A turn that reads and changes nothing

Twelve tool calls in a row that only read, and the twelfth comes back with a
note: make the edit or answer with what you found. It is a reminder, not a cap —
the thirteenth read still works, because a thorough agent is not a bug — and the
line is drawn under the result, so a session that is being steered is a session
you can see being steered. The count starts again the moment something is
edited, which is the fact that matters: the budget is about reading without
changing anything, not about reading.

### What auto-edit is, and what it is not

`/mode auto` is act mode with one rule added: the shell asks. It is not a
smaller tool set — the agent can reach everything it reaches in act — and it is
not yolo with a limiter. It is the permission engine's third verdict, put to
work: an `ask` rule and the auto-edit posture are the same mechanism, and a rule
you write outranks the posture for the command it names.

What counts as a question is the tool's class, not the model's wording: `shell`
is `run_command`, so `git status` asks exactly as `rm -rf build` does. Refusing
to guess which commands are dangerous is deliberate — a list of "safe" commands
is a list somebody has to maintain, and the command that is not on it is the
one that matters. Write an `allow` rule for the commands you run all day.

The question is the same overlay `ask_user` uses, with the command on it, and
every way of not answering is a *no*.

### Why yolo is a key and not a command

Yolo mode is the only mode whose cost is paid *while it runs* rather than when it
is entered. Nothing about the request changes when you turn it on; what changes
is that the agent will not come back and ask, so a turn that needed a decision
now has to make it alone. Two things follow from that.

It is bound to `shift+tab` and to nothing else — no `/mode yolo`, and the agent
cannot ask for it either. A mode whose whole point is to remove interruptions
should not be reachable by accident, and should not be something a plan-mode
model can hand you on its own initiative. `/mode yolo` says which key it is
rather than reporting a bad spelling, because the likeliest way to meet this mode
is to have heard of it and guessed the command.

Leaving yolo returns to whichever of act and plan you were in, so the key does
not quietly undo a plan-mode choice you made on purpose.

The badge is the point. Yolo is the one badge drawn in the warning colour, and it
stays on screen for the whole turn, because the user has to be able to see that
the agent is not going to ask before they stop watching.

## The look

The interface is drawn from one palette (`internal/ui/theme.go`), and the
palette is chosen by **role** rather than by taste at each call site: a reply, a
tool call, a prompt, a failure, a hint and a heading each have a name, and one
file decides what pigment that name is. Every text colour keeps at least 3:1
against **both** black and white, so a label stays readable on a light profile
as well as a dark one — a test measures that, rather than an eye.

The reply itself is deliberately **not** coloured: it is the one thing on
screen that has to be readable on whatever terminal you use, and a fixed white
foreground vanishes on a light one. The frame around it is rounded and quiet,
the sidebar is one step quieter than the chat, and the input box is the only
frame drawn in the accent — it is the one place you act. The logo is a six-row
ramp from the accent to the brand's rose, and the sidebar's small rendition
walks the same ramp, so the banner and the panel are recognisably one name.

The transcript has a rhythm: a blank row before each turn of yours and before
the answer that closes a tool round, and a `▌` down the side of your prompt, so
a long session can be skimmed instead of read. The first screen's shortcuts are
a two-column key map rather than a run-on line — and a wrapped line again when
the panel is too narrow for columns, because half a hint is not a hint. The
marks in front of a tool call and its output are `●` and `│`, chosen because the
more expressive `⏺` and `⎟` are missing from both Cascadia Mono and Consolas and
would be boxes on a machine without a symbol fallback.

The editor draws from the same palette (`internal/theme`): the frame, the line
numbers, the status band, the file tree, the git marks and the diff washes are
the chat's colours, so switching between the two no longer changes the hue
family. A file name carries no colour at all — the terminal's own ink is the one
foreground that reads on any profile. The colours of *code* stay the
highlighter's own, because a language's palette is not the application's.

Still ahead, and listed in the roadmap: a turn header with a time and an edit
count.

`/theme` chooses the colours: `auto` follows the terminal's own background,
`dark` and `light` pin one. The two palettes are not the same pigments
brightened — the dark one is mid-tone so it stays readable on a light terminal,
and the light one is darker inks that clear 4.5:1 on white, which a mid-tone
cannot. The choice is remembered in `~/.dmcode/settings.json`, and the change
repaints the chat, the replies and the editor without a restart.

**A result that does not fit says so, and opens.** A long tool result is cut at
eighteen lines with a marker that counts what was left out — and the marker is a
promise, so clicking the row (or `/expand`, when the mouse is off) shows the
rest, and clicking again puts it back. Both forms come from one renderer with
two cap settings, and both are kept beside the row, because a second rendering at
click time is a second chance to disagree with what the reader was looking at.

On a 16-colour terminal the palette is measured rather than hoped at: the pairs
whose merging would change meaning (two modes, a tool call and a passing check)
are kept apart, and the two merges sixteen slots cannot avoid are written down
— a heading and the prompt share the one saturated blue, and the words
`WORKING` and `STOPPED` carry what the colour cannot.

## Keys

| | |
|---|---|
| `ctrl+e` | the editor — or back to the chat; the `▣` icon at the head of the status bar does the same |
| `ctrl+p` | command palette |
| `ctrl+b` | toggle the sidebar |
| `ctrl+y` | copy the reply |
| `ctrl+z` | undo the last message, and the files it changed (rewind) |
| `ctrl+l` | clear the screen (the conversation is kept — `/new` is what starts one) |
| `ctrl+n` | new session |
| `ctrl+v` | paste — text, or the clipboard's picture when it holds one (Windows, Linux, macOS) |
| `alt+g` | open the next change the agent made, in the editor (repeat to walk them) |
| `ctrl+q` | quit dmcode (in the editor it returns to the chat first) |
| `f1` | the full key and command reference |
| `tab` | plan / act mode |
| `shift+tab` | yolo mode on / off (act and plan keep their tools) |
| `/mode auto` | auto-edit: files freely, a command asks first (`/mode act` leaves) |
| `esc` | close the dialog, or stop the current turn |
| `↑` `↓` | prompt history, or the list while `/` or `@` is typed |
| `@` | name a file: `@` opens the workspace's files, `enter` completes the path |
| `pgup` `pgdn` | scroll · `home` `end` — top and bottom |
| `wheel` | scroll (`/mouse` turns it off, restoring drag-select) |
| drag | select anything on screen; the selection is copied on release |
| click | open the file at the line you clicked — a change, or a `path:line` the reply named |

Typing `@` opens the workspace's own file list, narrowed as you type — the same
dialog `/` uses, because it is the same question: what am I naming. Choosing a
row writes the path into the mention and leaves the prompt alone, so `@` is a
way to spell a path, not a way to send one; the agent opens the file with its
own tools. The list and the tools share one walk of the tree, so everything
offered is something the agent may read.

Inside the editor, `F1` lists its own keys — a project tree, a git panel, a real
PTY, LSP completions, splits and bookmarks, which is too much for a table here.
In the chat, `F1` opens the reference above, scrolled with `pgup`/`pgdn`.

## Going to a change, or to a place

When a write lands, the transcript draws what changed: the file's name, the real
line numbers in the gutter, and the code itself. **Click any line of that block
and the editor opens the file there**, cursor on the row you pointed at. The same
goes for a line the write removed — it opens the line that replaced it, which is
the one a reader is looking for.

`alt+g` (or `/changes`) does the same without aiming: it opens the next change
below where you are, and pressing it again steps through the rest of the
session's edits and comes back round to the first.

### A place the reply named

The agent is asked to write a place as `path:line` — `internal/ui/ui.go:412` —
and **clicking that line opens the file at that line**, the same way a click on
a change block does. The citation is drawn in the tool colour, because a thing
that can be clicked and does not look like it is a thing nobody clicks.

The number is not decoration: it is read out of the drawn row and carried
beside it, so a line that wrapped, was styled by the markdown renderer or came
out of the render cache still opens the place it names.

A click that is not on a change row or a citation still does nothing, which is
the rule that keeps the selection below usable: without it, every click in the
transcript would be a jump.

## The editor

`ctrl+e` opens a code editor in the same workspace, and pressing it again puts
the chat back (`ctrl+q` does the same). The project tree waits for `ctrl+b`
rather than opening itself, and the files the agent changed are not opened on
the way in: a click on a change row in the transcript, or on a file in the
sidebar's `CHANGES` list, opens that one file.
It is a real editor, not a viewer: syntax highlighting, a project tree, a git
panel with inline diffs and blame, a terminal, fuzzy file finding, splits,
bookmarks, multi-cursor editing (`alt+d`, `alt+click`), LSP completion and
go-to-definition. Saving writes atomically through the same writer the agent's
tools use, records the change in `CHANGES` and puts the previous content in the
undo journal, so `ctrl+z` takes back an editor save as well as a tool write.

The two modes share one screen rather than one window per thing. The transcript
stays in the main area when the editor is closed, the panel toggles stay live in
both, and the status bar at the bottom is the same row in each — in chat mode it
carries the icons and the git branch, and in the editor mode it adds the file's
own state (`Ln`, `Col`, encoding, language).

With no file open the editor says so rather than showing an empty tab: no tab in
the bar, no line numbers down the side, and one line naming the keys that fill it
(`ctrl+o` finds a file, `ctrl+p` has a new-file command). The editor always has a
buffer behind that, so typing works straight away — the tab appears the moment
there is something in it, under `[untitled]` until you name it with `ctrl+s`.

The four icons at the left of that row are the workspace: `▣` editor, `▤` project
tree, `⎇` git, `❯` terminal. Each is clickable, each shows its label on hover,
and the first one is the mode toggle.

### Pictures in a tab

Open a `.png`, `.jpg`, `.gif`, `.bmp` or `.webp` and the editor draws it rather
than showing you its bytes. It is rendered at the pane's width, out of the same
half-block glyphs the chat's picture preview uses, with no line-number gutter —
there are no lines in it to number. The caption underneath names the file, its
dimensions, its format, and for an animation which frame you are on:

```
shot.png  800×600 png
anim.gif  320×240 gif  2/17
```

A **GIF animates**, at the speed the file declares. Every frame is composited the
way the format means — a frame is the rectangle that changed, drawn over the one
before it — so a partial frame shows the picture with the change in it, not an
empty cell. It stops by itself when it is not what you are looking at: switch
tabs, or go back to the chat, and the animation stops rather than drawing frames
behind the screen.

A picture tab is **read-only**, because there is nothing to edit and `ctrl+s`
would write an empty document over the file you opened. Typing, `enter`,
`backspace`, paste and `ctrl+s` say so instead of doing it. What still works is
what is about the workspace rather than the file: `alt+←`/`alt+→` switch tabs,
and the wheel, `↑`/`↓` and `pgup`/`pgdn` scroll a picture taller than the pane.

If a file is *named* like a picture but is not one — a `.png` holding text — it
opens as that text with the reason on the status line, and a picture overwritten
with text reloads as text rather than going on showing the frame of a file that
is no longer there. PNG, JPEG, GIF, BMP and WebP all decode; anything else is
named in the message.

## Selecting with the mouse

Drag with the left button over anything on screen — a reply, an error, your own
prompt, the status bar — and the selection is copied to the clipboard the moment
you let go. The status bar says how many characters went in, because a selection
can be one word or three screens of build output and "copied" alone does not say
which happened.

The text that lands on the clipboard is taken from the rendered frame rather than
from the transcript, so it is what you actually pointed at: the wrapping is the
wrapping on screen, and the escape sequences the renderer used are stripped. A
selection works backwards as well as forwards, and a drag that runs past the end
of a row takes what is there.

A plain click copies nothing. Without that rule every click in the transcript
would overwrite the clipboard with a single character and the feature would be
worse than useless. The one thing a click *does* do is open a change in the
editor — see [Going to a change](#going-to-a-change).

`/mouse` turns the whole thing off and hands the terminal back, which is what you
want if you prefer the terminal's own drag-select and paste menu — dmcode cannot
do both at once, because reporting mouse motion is what stops the terminal from
doing it itself.

The status bar carries the mode and the state, and nothing else — the model is in
the header and the sidebar, and the keys are in `F1`.

## The panel

`ctrl+b` opens the sidebar, and a terminal too narrow to hold it leaves the
header bar in its place instead. Every section of the panel answers one question
and **disappears when it has nothing to say** — which is what makes a panel
readable, and why a fresh session's panel is not furniture:

| Section | Says |
|---|---|
| `MODEL` | the model, and the provider it is reached through |
| `PROXY` | the proxy type, its address, and the bypass list — only when one is set |
| `SESSION` | the session id, the turn and tool counts, and what the session has cost |
| `CONTEXT` | a bar, the token count against the window, and roughly how many more turns fit |
| `FOLDER` | the working directory, trimmed from the left |
| `GIT` | the branch, plus staged / changed / untracked counts — only inside a repository |
| `LAST TOOL` | the last tool the agent called |
| `CHANGES` | the files this session changed, with `+n -n` each, and clickable |
| `MCP` | each configured server and what came of asking it |
| `PLAN` | how far along the agent's plan is |

Four details worth knowing. The `CHANGES` counts are the real diff rather than
a sum of the write calls: a file edited three times shows the one line that
differs at the end. A file a *command* changed is listed with a leading `±` and
no counts at all, because nothing ever captured its contents — printing `+0 -0`
would claim the command changed nothing. The panel carries the brand and the
version rather than the header bar, since the header hides itself whenever the
panel is open. And `GIT`'s counts are as of the last
refresh (the start, the end of a turn, a `/cd`, leaving the editor), read off
the frame rather than on it, so an unreadable tree says `status unavailable`
instead of printing zeros about a clean tree nobody checked.

Commands: `/setup` `/models` `/model <id>` `/tools` `/skills` `/agents` `/history` `/lang` `/theme` `/mode` `/cd` `/mouse` `/proxy` `/new` `/sessions` `/resume` `/rewind` `/compact` `/export <file.md>` `/todo` `/changes` `/expand` `/editor` `/image` `/unimage` `/stats` `/trust` `/audit` `/auto_verify` `/clear` `/copy` `/sidebar` `/debug` `/help` `/quit`

## Commands

Type `/` and the list opens with everything in it. Type a letter or two and it
narrows by matching those letters *in order* anywhere in a command's name, not
only at the front — so `/p` keeps `/proxy`, `/copy`, `/help` and `/setup` on
screen instead of collapsing to the one command that starts with `p`, and `/se`
finds `/sessions` whether or not you finished typing it.

The order is the answer to "which one did I mean": a command that *is* what you
typed comes first, then those that start with it, then the rest by how close
together the letters you typed appear in the name. The row under the highlight is
what a single `enter` takes, so it is the one most likely meant — `/md` gives
`/mode` rather than `/models`, `/c` gives `/cd` rather than `/changes`.

`/debug` used to work without appearing anywhere: it was handled by the
dispatcher, named in this file, and in neither the `/` list nor `ctrl+p`. The
list of commands and the set of commands being two different sets is how a
command hides.

## HTTP proxy

`HTTP_PROXY`, `HTTPS_PROXY` and `NO_PROXY` are honoured, so a proxy already
configured for the rest of the system works with no setup. `/proxy` on its own
opens a dialog, and the typed forms still work beside it:

```
/proxy                          the dialog: on, off, bypass
/proxy 127.0.0.1:3128           set one (a bare host:port is fine)
/proxy http://user:pass@host:8080
/proxy off                      clear it
/proxy no localhost,127.0.0.1   bypass list, without touching the proxy
```

The dialog asks for **type, host, port, login and password** as separate fields,
and the port is required — it will not accept an empty one. That is not fussiness:
Go fills an absent port from the scheme, so a `socks5://user:pass@vpn.example.com`
with no port dials 1080, and refused at 1080 it reads as "the proxy is down"
rather than as the number nobody chose. A typed port is never overwritten by the
one a type change suggests, and the type is a list stepped with arrows rather
than free text, because `socks` is a value dmcode accepts as a bare host and
then dials on 80.

The password is masked everywhere it would otherwise appear — the dialog title,
the transcript, the confirmation line — and is assembled through
`url.UserPassword`, so a password containing `@` or `:` cannot split the
address into a different host and a different password.

The change applies to the running session — the next request goes through it —
and is written to `~/.dmcode/settings.json`, so it survives a restart and
applies in every workspace rather than only where you set it. The `PROXY`
section of the sidebar names it while it is in effect.

`localhost` and the loopback addresses are never proxied: a proxy that cannot
reach the machine's own services is common enough that following it would break
local providers that otherwise work.

## Sessions and rewinding

Conversations are kept in `~/.dmcode/sessions`, one JSONL file each, and survive
a restart. Set `DMCODE_SESSIONS_DIR` to keep them beside a project instead.

- `ctrl+z` (or `/rewind`) undoes the last turn: the prompt comes back to the
  input for editing, the transcript loses the exchange, and the model's memory
  is cut at the same place — so the next reply cannot be to a question the user
  can no longer see. Press it again to go back further.
- **`ctrl+z` also puts the files back.** A turn journal records every write with
  the content it replaced and whether the file existed at all; `move_file` and
  `delete_file` record enough to invert themselves, so a rename comes back as a
  rename and a deletion as the file. Saves from the editor go through the same
  atomic writer and journal, so a file you edited by hand is counted and put
  back too. Restores go in reverse order, so two writes
  to one file land where the first of them found it, and a file written, moved
  and then edited lands exactly where the turn began. The transcript says what
  came back — `files restored on disk: a.go, b.go` — because a rewind that
  silently changed your tree is the same lie the change panel used to tell.
- **What a command changed is reported, not guessed.** `run_command` is the one
  instrument that can change the tree without saying so, so the tree is compared
  either side of it and anything it touched is journalled as *unrestorable*: the
  rewind names the paths and leaves them alone. Restoring post-write content
  over an unknown pre-turn state would be a guess, and a half-restored file is
  worse than an untouched one.
- `/new [name]` starts a fresh conversation. The previous one is **kept**, not
  discarded, so a `/new` pressed by mistake costs one keypress.
- `/sessions` lists what is there, searchable by typing; `enter` switches,
  `d` deletes (twice — a deleted session cannot be brought back), `esc` closes.
  `/resume <id>` opens one directly.
- `/export <file.md>` writes the whole conversation as one Markdown document.
  The prose stays prose and the tool traffic is folded into `<details>` blocks,
  so a turn that made twenty reads reads as its answer with the working one
  click away; a diff stays a diff. The target must be inside the workspace, and
  the file is a copy of the conversation rather than an edit the agent made — a
  rewind does not take it back.

### The undo journal survives the process

A journal is written to `~/.dmcode/checkpoints/<session>/` as each turn runs —
`journal.jsonl` and a content-addressed blob for every file a write replaced
(`DMCODE_CHECKPOINTS_DIR` moves the root). That is what makes a rewind reach
back **after a restart**: kill dmcode, `dmcode -s`, `/rewind`, and the file the
last turn wrote is back. The blobs are why a 6 MB file comes back intact: the
content is never inlined in the journal line, which would hit the same per-line
limit that loses a large event in the session store.

- **`/rewind` takes three forms:** bare (both halves; `ctrl+z` is the same
  thing, one keypress), `/rewind chat` — the conversation only, leaving the work
  on disk — and `/rewind files` — the files only, leaving the transcript and the
  model's memory as they are.
- Sessions are kept for **30 days** and the newest **64 turns** each; unreferenced
blobs are collected with their turn. A journal that cannot be written does not
fail the turn: the rewind says the content was not saved instead of pretending.
- `-p` writes the same journal, so a headless turn is rewindable when the same
  conversation is resumed in the interface.

A failed request is retried on the same endpoint before the pool moves on: three
attempts by default, with a growing pause, so a rate limit no longer ends a turn.
Set `DMCODE_LLM_RETRIES` and `DMCODE_LLM_RETRY_MS` to change that. A request the
provider rejected is not retried, and neither is one that already streamed part
of an answer. A tool call the model could not fit into its output limit is
re-asked once with a note and a bigger budget, instead of ending the turn with a
JSON error.

## The plan, questions and sub-agents

- `todo_write` / `todo_set` / `todo_read` are the agent's plan. It publishes it
  before it starts and moves each step along as it works; `/todo` prints it and
  the sidebar shows how far along it is. `/todo clear` empties it.
- `ask_user` puts a decision to you. The agent gives two to five concrete
  options and marks the one it recommends; you pick with `↑` `↓` and `enter`,
  tick several with `space` when it is a multi question, or type your own with
  `c`. `esc` skips the question and the agent carries on with its best guess.
  The question docks under the conversation rather than covering it, so the
  reply it is about stays readable while you answer.
  The wait is **off by default** — set `DMCODE_ASK_TIMEOUT=60` to have the
  recommended option chosen for you after a minute, with a countdown on screen.
- `sub_agent` delegates one research task to a separate agent with its own
  context: surveying how something works across many files, tracing a call path,
  listing call sites. It cannot write anything and cannot ask you anything, and
  its session is throwaway — its reading does not end up in your conversation.

In plan mode the agent can call `switch_mode` to move the session to act mode on
its own, once it has a plan it is confident in. The switch happens at the end of
that turn. It cannot go back to plan mode itself — that is `Tab`, and it is
yours.

## Known limitations

Stated plainly, not hidden: a rewind cannot put back a file a *command*
changed — those paths are named on the rewind
line and left alone rather than restored from a guess. A cancelled turn kills
what `run_command` started — the shell and everything it spawned — and
interrupts a sub-agent's model call mid-stream; closing an editor terminal
takes down its shell's tree too. The workspace
boundary is a lexical check at resolve time; the tools
that open files close the symlink gap themselves, but `grep` skipping symlinks
means it will not follow one to a file outside the tree.

Shell sandbox profiles are only as strong as the platform backend: Linux needs
`bwrap` (bubblewrap) in `PATH` and macOS uses `sandbox-exec`; there is no
user-mode filesystem sandbox dmcode can install on Windows, so an active profile
there is reported as `UNSANDBOXED` and the command runs without it rather than
pretending to be confined. Redaction covers known configured secrets and
recognizable `Bearer`/`sk-` shapes, not every possible secret format; the audit
journal is local and nobody has reviewed it as a tamper-proof log. Workspace
trust is checked at start-up, so `/trust` changes take effect only on the next
run.

Pictures reach only
providers on the `/chat/completions` wire, and `ctrl+v` pastes the clipboard's
image on Windows, Linux (via `wl-clipboard` or `xclip`) and macOS (via
`osascript`) — with no such tool installed it pastes text, as it always did. A
pasted DIB is read at 24 or 32 bits; a palettised or compressed one is refused
with a message saying so rather than guessed at.

A `.env` file in the working directory is still read at start-up, so a setup
written by an older build keeps working — but nothing writes it any more. A
provider key left in a project's `.env` is worth moving into
`~/.dmcode/settings.json` if you want `/setup`, the model picker and `/proxy` to
remember it, since those three save only to the settings file.

Attaching and previewing a picture is confirmed working end to end on Windows.
**Sending one to a model is not yet confirmed** — no picture has been through a
real vision endpoint, so whether the `image_url` data URL dmcode puts on the wire
is one a live endpoint accepts, and whether the model then answers about the
picture, are both untested. Please report what breaks.

## Troubleshooting

`/debug` prints the line kind, the markdown flag and the width of the last
transcript lines. A reply rendering as raw markup is a routing problem — the
text is stored under a kind that is not treated as markdown — rather than a
parsing problem, and one line of output tells the two apart.

If output does not change after a rebuild, a previously built `dmcode` is still
running: overwriting `dist/dmcode.exe` fails with "being used by another
process" in that case. Close the old session and start the new binary.

## Evaluation suite

`dmcode eval` runs the fixture tasks in `evals/` through the headless agent and
grades each finished workspace with the task's check commands. A task is a small
repository, a prompt, a turn/time budget and the checks that decide pass or fail;
the fixture is copied to a temporary directory, so a run never edits the checked-in
copy or the user's sessions, checkpoints, audit log or trust file.

```bash
make eval
dmcode eval --suite evals --output-format json
dmcode eval --task fix-sum-bounds --no-save
dmcode eval --delay 75s          # pause between tasks on a rate-limited endpoint
```

The result records pass/fail, model calls, prompt and completion tokens, time,
workspace diff size and every check's exit code and failure output. Files are
saved under `evals/results/` as `YYYY-MM-DD-HHMMSSZ-<commit>-<model>.json`; see
[`evals/README.md`](evals/README.md) for the task format and all flags. The
checked-in baseline is 3/3 tasks for `deepseek-v4-1-flash-1017` via Coarena
(`evals/results/2026-12-28-190349Z-1e17e60-deepseek-v4-1-flash-1017.json`);
no local model was available for a second baseline.

## Build from source

```bash
git clone https://github.com/dedomorozoff/dmcode
cd dmcode
make install       # build and install into GOBIN (or GOPATH/bin)
dmcode
```

`make install` defaults to `$(go env GOBIN)`, falling back to `GOPATH/bin` —
both writable without root, and both present on Windows. For a system-wide
install pass a prefix:

```bash
sudo make install PREFIX=/usr/local   # -> /usr/local/bin/dmcode
make uninstall                        # remove it again
```

Other targets:

```bash
make build              # -> dist/dmcode
make test               # unit tests
make test-race          # unit tests with the race detector
make vet                # go vet
make lint               # golangci-lint (.golangci.yml decides the set)
make fmt-check          # fail if a tracked .go file is not gofmt'd
make eval               # run evals/ through the built binary
make clean              # remove dist/
```

Cross-compile with `make build-linux-amd64`, `build-darwin-arm64`,
`build-windows-amd64`, or any other GOOS-GOARCH pair. Packages: `make deb`,
`make rpm`, `make pkg`.

`v*` tags build releases through GitHub Actions: binaries for eight platforms,
plus `.deb`, `.rpm`, an Arch package and a Windows zip.

## Layout

```
main.go              chains the packages together, nothing else
internal/agent       the agent, its instructions, sub-agents, the mode switch
internal/ask         the ask_user broker and its timer
internal/atomicfile  temp-file-and-rename writes shared by tools and the editor
internal/audit       per-session JSONL journal of tool calls, wrapped outermost
internal/budget      the soft limit on a run of read-only tool calls
internal/clipimg     reads a picture off the system clipboard (Windows DIB; wl-paste/xclip on Linux; osascript on macOS)
internal/commands    workspace slash commands loaded from Markdown files
internal/compact     manual /compact: summarize older events and append the summary
internal/config      endpoints, the provider presets, the setup wizard, the proxy
internal/eval        the eval suite: task loading, fixture runs, grading, results
internal/export      a stored conversation as one Markdown document, tools folded
internal/discover    finds the providers that actually answer, starts llama-server
internal/editor      the workspace editor: tree, git, terminal, splits, LSP, picture view
internal/hooks       lifecycle commands around tool calls and session events
internal/i18n        English source strings and the Russian catalog
internal/imgprev     draws an image as coloured half-blocks, reduces it for the wire,
                     and decodes an animation frame by frame for the editor
internal/llm         OpenAI-compatible wire, failover, retries, context budget
internal/mcp         external MCP servers and their config
internal/memsession  the session store and its JSONL persistence
internal/pathnorm    one spelling of a path, so two names for one file compare equal
internal/perm        permission rules and the policy decorator around every tool
internal/rag         the local BM25 index and its session-history loader
internal/redact      secret masking for results, audit, exports and JSON streams
internal/sandbox     shell sandbox profiles (bwrap on Linux, sandbox-exec on macOS)
internal/settings    ~/.dmcode/settings.json — saved provider, model, proxy, language
internal/skills      OpenCode-compatible skill discovery and the skill tool
internal/subagents   workspace agent definitions for sub_agent
internal/theme       shared dark/light palette for the chat and the editor
internal/todo        the agent's plan
internal/toolerr     classifies tool errors into actionable categories for the model
internal/tools       the workspace tools, the boundary they are confined to,
                     the change tally and the turn journal ctrl+z reads
internal/trust       workspace trust gate for hooks, MCP servers and executable commands
internal/ui          the Bubble Tea terminal interface
internal/verify      detects a project's own checks and summarizes their results
```

## Configuration

Everything is optional; the defaults work without any of it. An environment
variable beats the saved value in `~/.dmcode/settings.json`, so any of them
overrides a stored choice for one run — except `DMCODE_MODEL`, which the saved
model replaces.

| Variable | What it does |
|---|---|
| `DMCODE_SETTINGS_PATH` | where `settings.json` lives (default `~/.dmcode/settings.json`) |
| `DMCODE_SESSIONS_DIR` | where conversations are kept (default `~/.dmcode/sessions`) |
| `DMCODE_CHECKPOINTS_DIR` | where the undo journal and blobs live (default `~/.dmcode/checkpoints`) |
| `DMCODE_AUDIT_DIR` | where the audit journal lives (default `~/.dmcode/audit`) |
| `DMCODE_TRUST_FILE` | where workspace trust decisions are stored (default `~/.dmcode/trust.json`) |
| `DMCODE_RAG_DIR` | where the local retrieval index lives (default `~/.dmcode/rag`) |
| `DMCODE_TRUST` | `1`/`true`/`yes` trusts the workspace's executable config for this run (`--trust`) |
| `DMCODE_NO_PROJECT_CONFIG` | `1`/`true`/`yes` skips project hooks, MCP servers and commands (`--no-project-config`) |
| `DMCODE_SANDBOX` | shell sandbox profile: `off`, `workspace` or `read-only` |
| `DMCODE_SANDBOX_NET` | `1`/`true`/`yes` allows network inside an active sandbox profile |
| `DMCODE_LLM_RETRIES` | attempts per endpoint before failing over (default 3) |
| `DMCODE_LLM_RETRY_MS` | first backoff pause, doubling after that (default 500) |
| `DMCODE_ASK_TIMEOUT` | seconds before a question picks its own recommended answer (**default 0 — off**) |
| `DMCODE_LANG` | `en` or `ru` for one run |
| `DMCODE_API` | `chat` to force the `/chat/completions` wire |
| `DMCODE_REASONING_EFFORT` | caps the reasoning channel |
| `DMCODE_MAX_OUTPUT` | the answer budget in tokens (`max_tokens`), default 16384 |
| `DMCODE_CONTEXT` | the model's real window in tokens, when the built-in table gets it wrong |
| `DMCODE_MODEL` | the model to run, ahead of the preset's own |
| `DMCODE_GGUF` | a `.gguf` file to serve through llama-server, loaded in the background |
| `DMCODE_LLAMA_SERVER` | the llama-server binary (default: `./llama/llama-server`, then `PATH`) |
| `DMCODE_LLAMA_ARGS` | extra llama-server flags, split on spaces |
| `DMCODE_GGUF_STARTUP` | seconds a local model may take to load (default 180; `esc` gives up sooner) |

`DMCODE_MAX_OUTPUT` and `DMCODE_CONTEXT` are about two limits dmcode cannot
otherwise see. A request with no `max_tokens` leaves the output ceiling to the
endpoint, so a model writing a long calculation stops mid-sentence and dmcode
says so rather than leaving you to read the context meter;
`DMCODE_MAX_OUTPUT` raises the ceiling for a model the default overshoots.
`DMCODE_CONTEXT` names a window for a model the built-in table does not
recognise — which also switches automatic context compaction on, because that
needs a real figure rather than a guess.

## Roadmap

The current plan is [PLAN.md](PLAN.md); [ROADMAP.md](ROADMAP.md) keeps the
feature history. The trust boundary landed in v0.3.0 — workspace trust for
project hooks/MCP/commands, MCP tools under the shared permission and audit
chain, shell sandbox profiles with honest platform reporting, editor saves in
the atomic writer and undo journal — alongside lifecycle hook events, project
verification (`verify` and `/auto_verify`), classified tool errors, the eval
harness with a first baseline, and the local context-detection fix. What remains
open is the longer Phase 3–4 work in [PLAN.md](PLAN.md): broader eval coverage
(more tasks, a local-model baseline, a second hosted model), autonomy and
long-session improvements, and distribution/UX polish.

## License

[MIT](LICENSE) © Dedo Morozoff
