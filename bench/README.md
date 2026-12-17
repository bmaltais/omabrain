# Worker bench

Which local model, with which prompt style, can be the free worker of the chain (workbench `omabrain/gx10-bench.md`, `chain-design.md`)? The bench runs `omabrain -p` on three frozen tasks and grades the result for free.

## Run

```
scripts/bench.sh BRAIN [STYLE] [RUNS]     # STYLE: standard, worker, or standard,worker; RUNS: per task and style (2)
go run ./bench run --brain BRAIN --tasks version --style worker --runs 1 --label NAME   # one task
go run ./bench run --brain BRAIN --from 2 --runs 2 --label NAME                          # continue a batch with run 2
go run ./bench check --results ~/github/omabrain-bench-results/NAME --run RUNID         # a Sonnet check of one run
go run ./bench summary ~/github/omabrain-bench-results/NAME ...                          # Markdown table
```

Each run: a fresh `git worktree` at the task's base commit, a scratch `XDG_STATE_HOME` and `XDG_CONFIG_HOME` (the owner's `roles.toml` copied, with `BRAIN = "low"` added to the `effort_by_brain` of each role; nothing is written to the real folders), then `omabrain -p REQUEST --brain BRAIN --no-fallback --output-format json --effort low --style STYLE` under a 45 minute limit. Results go to `~/github/omabrain-bench-results/LABEL/`: `runs.jsonl` (one line for each run), and for each run its `final.patch`, `check.log`, `hidden.log`, `stdout.json`, `transcript.jsonl` and `server-done.log`. Run on local disk, one run at a time, in the foreground (or one background job). Before a gx10 run the bench waits until the gx10 GPU is under 10 % busy.

## Tasks (`bench/tasks/NAME/`)

All three are frozen at base commit `9dacc7d`. Each has `task.toml` (the request as the owner would type it, the files in scope, the steps and acceptance check used by the worker style, the hidden test command), `hidden/*.txt` (hidden tests, stored as `.txt` so `go vet` skips them; copied in only when grading and removed again) and `reference.patch` (a verified answer: `git apply` it at the base commit; the hidden tests fail without it and pass with it).

| Task | Kind | Packages |
|---|---|---|
| `version` | feature: `--version`, a pure function with table tests, docs | cmd/omabrain |
| `gradeshell` | bug fix: `IsBuildCommand` misses `bash -c 'go test ./...'`, with a test | internal/route |
| `repairs` | docs plus code: `Turn.Repairs()` and a `repairs` field in the json output | internal/act, cmd/omabrain |

## Prompt styles

- `standard`: today's system text, all instruction files and skills, the request as typed.
- `worker`: `--style worker`: a short system text (`internal/act/worker.md`: one example for each action, seven rules, "edit, not write for an existing file"), only the project's own instruction files, no skills; and the request is the task's brief (`Task.Brief`): the request, the files in scope, numbered steps, the acceptance command, "use edit, not write".

## Measures (one `runs.jsonl` line each)

- `check_ok`, `hidden_ok`: `scripts/check.sh` passes; the hidden tests pass. `Pass` is both. `Clean` is a pass that is also committed, lost no test and changed nothing outside the scope.
- Damage: `TestsLost` (names of `func Test...` in the base that are gone), `OutOfScope` (changed or new paths not in the task's scope), `lines_added`/`lines_del` against the base, `committed`, `uncommitted_left`.
- Process: `rounds`, `calls` (rounds plus repairs, from the transcript), `repairs`, `loop_guard` (the loop stopped it for repeating), `stop`, `error`, `timed_out`, `minutes`.
- Throughput, from the gx10 server's `done` lines in the run's time window (`server`): `out_tok_s` = output tokens / decode seconds; `prompt_tok_s` = uncached prompt tokens / time to first token; `cache_hit` = cached / prompt tokens; `efforts` = the effort values the server logged (check that it is the one asked). `client_out_tok_s` is output tokens / call seconds from omabrain's transcript, which includes the first-token wait.
- Sonnet check (`checks.jsonl`): `omabrain -p REVIEW --brain claude --model sonnet` in the run's worktree; the lines it changed (a diff of the tree before and after) and its tokens and cost, and whether the check and hidden tests pass afterwards. Spend it only on runs that pass the free gates (at most 6 for the whole bench).

## Add a model

1. `scripts/bench-swap.sh MODEL_ID` stops the running text model, starts MODEL_ID with startdgx (no `--make-room`: if memory is short, stop the idle sd-server by hand), shares it, and waits until `omabrain -p /brains` (scratch state, real config) lists `gx10-f5f4-MODEL_ID` as ready. Omarchy's `omarchy models network --json` shows a shared model of a paired host; the host is already paired, so nothing more is needed. If a model does not appear, read `omarchy models network --json` and the server's journal before guessing.
2. `scripts/bench.sh gx10-f5f4-MODEL_ID`. Before the first run read the model's card for its sampling, thinking switch and tool format, and set them where the server is set up (they matter more than wording).
3. At the end restore the baseline: `scripts/bench-swap.sh qwen3.8-27b-abliterated-tensorfold`.

## Tests

`go test ./bench` covers the pure parts (scope, lost tests, server-log parsing, the brief). No test calls a model.
