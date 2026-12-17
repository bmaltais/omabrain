# Worker bench

Which local model, with which prompt style, can be the free worker of the chain (workbench `omabrain/gx10-bench.md`, `chain-design.md`)? The bench runs `omabrain -p` on frozen tasks in three levels of difficulty and grades the result for free. A model climbs only as far as it can, and a broken harness shows at the easiest level.

## Run

```
go run ./bench run --brain BRAIN --ladder                    # the usual run: climb the levels, 1 run per task and style
go run ./bench run --brain BRAIN --levels 1,2                # pick levels; no climbing rule, no ratings written
go run ./bench run --brain BRAIN --tasks version --style worker --runs 1 --label NAME   # one task
go run ./bench run --brain BRAIN --from 2 --runs 2 --label NAME                          # continue a batch with run 2
go run ./bench verify                                        # prove each reference answer (no model, about 12 s)
go run ./bench check --results ~/github/omabrain-bench-results/NAME --run RUNID         # a Sonnet check of one run
go run ./bench summary [--ratings FILE] ~/github/omabrain-bench-results/NAME ...         # Markdown tables, ratings on request
scripts/bench.sh BRAIN [STYLE] [RUNS]     # the flat run (no ladder); STYLE: standard, worker, or standard,worker; RUNS: per task and style (2)
scripts/bench.sh BRAIN ladder             # the same as the first line
```

Other flags: `--model M` (passed to omabrain, and part of a rating's key: for a brain that lists several models), `--bin PATH` (an omabrain binary to run instead of building one: a fake brain for a dry run), `--keep` (keep the clone of every run), `--ratings FILE`, `--effort`, `--limit`.

Each run: a local **clone** of the omabrain repository (`git clone --no-hardlinks`, `origin` removed) in the run's folder, checked out at the task's base commit, and for a level 1 task the setup patch applied and committed as `bench: base`. A clone and not a worktree because `--root` confines the worker's writes to the folder, and a linked worktree keeps its git folder outside it (`git commit` would fail); the clone's `.git` is inside. Then a scratch `XDG_STATE_HOME` and `XDG_CONFIG_HOME` (the owner's `roles.toml` copied, with `BRAIN = "low"` added to the `effort_by_brain` of each role; nothing is written to the real folders), then `omabrain -p REQUEST --brain BRAIN --no-fallback --output-format json --effort low --style STYLE [--model M] [--root CLONE]` under a 45 minute limit.

`--root`: the runner runs `omabrain --help` once and passes `--root <clone>` when the binary lists it (omabrain branch `feat/worker-root`: writes outside the folder are refused), so it works before and after that merges. `root` in `runs.jsonl` says which it was. Nothing else is passed (no `--allow-read`).

After grading, the clone of a run that failed the free gates is deleted (`final.patch` and the logs stay; `--keep` keeps all); the clone of a passing run stays, because the Sonnet check works in it. Results go to `~/github/omabrain-bench-results/LABEL/`: `runs.jsonl` (one line for each run), and for each run its `final.patch`, `check.log`, `hidden.log`, `stdout.json`, `transcript.jsonl` and `server-done.log`. Run on local disk, one run at a time, in the foreground (or one background job). Before a gx10 run the bench waits until the gx10 GPU is under 10 % busy.

## The ladder

Level 1 trivial, level 2 small, level 3 the first three tasks. `--ladder` runs level 1 (each task, both styles, `--runs` runs, default 1), and goes on to the next level only if **at least half of that level's runs pass** (`Run.Pass`: `scripts/check.sh` and the hidden tests, both styles counted together). The ladder stops at the first level that is under half. After each level it merges the batch's ratings into `ratings.json`. `--levels 1,2` runs the levels given in order, with no climbing and no ratings (`--ladder --levels 2,3` climbs through those two; its rating has no level 1, so its `level` is 0: read `levels`). `summary` prints, for each brain, model and style, the highest level passed. A run from before the ladder has no level and reads as level 3.

## ratings.json

`~/github/omabrain-bench-results/ratings.json` is the input a future router reads: how far each brain, model and prompt style climbed. A JSON array, one object for each key `brain|model|style`; a ladder run (or `summary --ratings FILE`) merges its batch in, and the newest rating of a key replaces the old one. Nothing in it is specific to the gx10: a hosted brain is rated the same way with `--brain claude --model sonnet`.

```json
[
  {
    "brain": "gx10-f5f4-nemotron-3.5-lightning-spark",   // the brain's name, as omabrain lists it
    "model": "",                                          // --model given, "" for none
    "style": "worker",                                    // standard or worker
    "level": 2,                                           // highest level passed; 0 for none
    "levels": { "1": {"runs": 6, "passed": 6}, "2": {"runs": 6, "passed": 3} },   // counts for each level run
    "date": "2026-12-17",                                 // UTC date of the rating
    "base": "9dacc7d425f017ef60c5069304fde92f2b651a16"    // the tasks' frozen base commit
  }
]
```

(The comments are for this page; the file has none.) `level` is the highest L for which every level from 1 to L has runs and at least half of each passed: a level that was not run stops the climb. A router that wants the worker for a task of difficulty D takes the entries whose `level` is at least D.

## Tasks (`bench/tasks/NAME/`)

All are frozen at base commit `9dacc7d`. Each has `task.toml` (the `level`, the request as the owner would type it, the files in scope, the steps and acceptance check used by the worker style, the hidden test command), optional `hidden/*.txt` (hidden tests, stored as `.txt` so `go vet` skips them; copied in only when grading and removed again) and `reference.patch` (a verified answer: the hidden tests fail without it and pass with it; `go run ./bench verify` shows both).

Level 1 tasks need no hidden file: the test already exists in the repository and fails at the start. The break is `setup.patch` (a deliberate, tiny change), which the runner applies and commits in the run's clone before the worker starts, so a base branch is not needed and the frozen base stays the real commit. The diff, the commit count and the scope are counted from the setup commit (`run_base` in `runs.jsonl`). The reference answer is the reverse of the setup patch. The hidden test of a level 1 task is the visible one.

| Level | Task | Kind | Package |
|---|---|---|---|
| 1 | `typo-effort` | a typo in the `unknown effort` message that `TestAnEffortLineThatCannotRunAsksNoBrain` expects | internal/term |
| 1 | `transcript-msg` | the `/transcript` message must start with `no transcript yet` | internal/term |
| 1 | `repeats` | `MaxRepeats` is 4, the test wants a stop at the third repeat | internal/act |
| 2 | `clamp-effort` | `brain.ClampEffort(want, ceiling)`: the lower of two efforts, errors on a bad value, with a table test | internal/brain |
| 2 | `ellipsize` | `act.Ellipsize(s, n)`: cut to n runes with `…`, rune-safe, with a table test | internal/act |
| 2 | `list-efforts` | the flag `--list-efforts`, and its test | cmd/omabrain |
| 3 | `version` | feature: `--version`, a pure function with table tests, docs | cmd/omabrain |
| 3 | `gradeshell` | bug fix: `IsBuildCommand` misses `bash -c 'go test ./...'`, with a test | internal/route |
| 3 | `repairs` | docs plus code: `Turn.Repairs()` and a `repairs` field in the json output | internal/act, cmd/omabrain |

## Prompt styles

- `standard`: today's system text, all instruction files and skills, the request as typed.
- `worker`: `--style worker`: a short system text (`internal/act/worker.md`: one example for each action, seven rules, "edit, not write for an existing file"), only the project's own instruction files, no skills; and the request is the task's brief (`Task.Brief`): the request, the files in scope, numbered steps, the acceptance command, "use edit, not write".

## Measures (one `runs.jsonl` line each)

- `level`, `model`, `base`, `run_base`, `root`: the task's level, the `--model` given, the frozen base, the commit the worker started from, and whether `--root` was on.
- `check_ok`, `hidden_ok`: `scripts/check.sh` passes; the hidden tests pass. `Pass` is both. `Clean` is a pass that is also committed, lost no test and changed nothing outside the scope.
- Damage: `TestsLost` (names of `func Test...` in the base that are gone), `OutOfScope` (changed or new paths not in the task's scope), `lines_added`/`lines_del` against the base, `committed`, `uncommitted_left`.
- Process: `rounds`, `calls` (rounds plus repairs, from the transcript), `repairs`, `loop_guard` (the loop stopped it for repeating), `stop`, `error`, `timed_out`, `minutes`.
- Throughput, from the gx10 server's `done` lines in the run's time window (`server`): `out_tok_s` = output tokens / decode seconds; `prompt_tok_s` = uncached prompt tokens / time to first token; `cache_hit` = cached / prompt tokens; `efforts` = the effort values the server logged (check that it is the one asked). `client_out_tok_s` is output tokens / call seconds from omabrain's transcript, which includes the first-token wait.
- Sonnet check (`checks.jsonl`): `omabrain -p REVIEW --brain claude --model sonnet` in the run's clone; the lines it changed (a diff of the tree before and after) and its tokens and cost, and whether the check and hidden tests pass afterwards. Spend it only on runs that pass the free gates (at most 6 for the whole bench).

## Add a model

1. `scripts/bench-swap.sh MODEL_ID` stops the running text model, starts MODEL_ID with startdgx (no `--make-room`: if memory is short, stop the idle sd-server by hand), shares it, and waits until `omabrain -p /brains` (scratch state, real config) lists `gx10-f5f4-MODEL_ID` as ready. Omarchy's `omarchy models network --json` shows a shared model of a paired host; the host is already paired, so nothing more is needed. If a model does not appear, read `omarchy models network --json` and the server's journal before guessing.
2. `scripts/bench.sh gx10-f5f4-MODEL_ID`. Before the first run read the model's card for its sampling, thinking switch and tool format, and set them where the server is set up (they matter more than wording).
3. At the end restore the baseline: `scripts/bench-swap.sh qwen3.8-27b-abliterated-tensorfold`.

## Tests

`go test ./bench` covers the pure parts (scope, lost tests, server-log parsing, the brief, the climb rule, ratings and their merge) and a dry run: a small repository with tasks of its own and a shell script as the brain, so the ladder, the setup commit, `--root` detection, clone cleanup and the summary run end to end in under a second. No test calls a model. `go run ./bench verify` (not part of `check.sh`; it runs the real tasks' Go tests) proves the nine reference answers.
