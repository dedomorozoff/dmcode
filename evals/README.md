# Eval suite

Each task under `tasks/` is a small repository fixture, a prompt, a budget and
one or more grader commands:

```
tasks/<id>/
  task.json      prompt, budget and checks
  fixture/       the repository the agent starts from
```

`task.json` fields:

| field | meaning |
|---|---|
| `title` | label shown in results |
| `prompt` | what the headless agent is asked to do |
| `budget.max_turns` | maximum model calls (`--max-turns`) |
| `budget.timeout_seconds` | wall-clock limit for the agent turn |
| `checks` | grader commands run in the finished workspace; each has `name`, `command` and optional `timeout_seconds` |

## Running

```bash
make eval
dmcode eval --suite evals --output-format json
dmcode eval --suite evals --task fix-sum-bounds --no-save
```

Options:

- `--suite <dir>` — suite directory containing `tasks/` (default `evals`)
- `--task <id>` — run one task
- `--output-format text|json` — summary or the full `SuiteResult` JSON
- `--result-dir <dir>` — where to write the result JSON (default `<suite>/results`)
- `--no-save` — do not write a result file
- `--binary <path>` — dmcode binary to run (default: the running executable)
- `--keep-work` — keep the temporary task workspaces for inspection
- `--delay <duration>` — pause between tasks (e.g. `75s`) for an endpoint with a
  requests-per-minute limit

Each task is copied to a fresh temporary directory and run there with a
throwaway dmcode state directory (`DMCODE_SESSIONS_DIR`,
`DMCODE_CHECKPOINTS_DIR`, `DMCODE_RAG_DIR`, `DMCODE_AUDIT_DIR`,
`DMCODE_TRUST_FILE` and a temporary `HOME`/`USERPROFILE`). Provider settings
stay readable through `DMCODE_SETTINGS_PATH` so an already configured endpoint
works; environment provider overrides such as `OPENAI_BASE_URL`,
`OPENAI_API_KEY`, `DMCODE_MODEL` and `DMCODE_API` pass through.

The fixture itself is never modified. The result records pass/fail, model calls,
prompt and completion tokens, total time, agent time, workspace diff size
(`files`, `added`, `removed` lines), every grader command's exit code and output
on failure, and any agent error.

## Results

Saved results live in `results/` and are named
`YYYY-MM-DD-HHMMSSZ-<commit>-<model>.json`. Each file carries the suite, UTC
date, commit, model, summary counts and per-task details. Keep results for
honest before/after comparisons: a change to a prompt, tool or context rule is
accepted only with an eval run that shows its effect.

Checked-in baseline: `results/2026-12-28-190349Z-1e17e60-deepseek-v4-1-flash-1017.json`
— 3/3 tasks, 21 model calls, 30,406 tokens, run with `--delay 75s` to stay
under the endpoint's 10-requests-per-minute limit. No local llama-server/ollama
model was available in that environment, so there is no local baseline yet.
