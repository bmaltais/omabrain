# Worker bench

Which local model, with which prompt style, can be the free worker of the chain (workbench `omabrain/gx10-bench.md`, `chain-design.md`)? The bench runs `omabrain -p` on frozen tasks in three levels of difficulty and grades the result for free. A model climbs only as far as it can, and a broken harness shows at the easiest level.

## Run

```
go run ./bench run --brain BRAIN --ladder                    # the usual run: climb the levels, 1 run per task and style
go run ./bench run --brain BRAIN --levels 1,2                # pick levels; no climbing rule, no ratings written
go run ./bench run --brain BRAIN --tasks version --style worker --runs 1 --label NAME   # one task
go run ./bench run --brain BRAIN --from 2 --runs 2 --label NAME                          # continue a batch with run 2
go run ./bench run --native copilot --model gpt-6-luna --levels 3 --runs 1 --label NAME   # the native arm: the Copilot CLI in its own harness, tools on (below)
go run ./bench verify                                        # prove each reference answer (no model, about 12 s)
go run ./bench check --results ~/github/omabrain-bench-results/NAME --run RUNID         # a Sonnet check of one run
go run ./bench summary [--ratings FILE] ~/github/omabrain-bench-results/NAME ...         # Markdown tables, ratings on request
go run ./bench regrade [--out FILE] ~/github/omabrain-bench-results/NAME ...             # grade old runs by today's rules from their final.patch; writes ratings-regraded.json (or --out FILE), touches nothing else
scripts/bench.sh BRAIN [STYLE] [RUNS]     # the flat run (no ladder); STYLE: standard, worker, or standard,worker; RUNS: per task and style (2)
scripts/bench.sh BRAIN ladder             # the same as the first line
```

Other flags: `--model M` (passed to omabrain, and part of a rating's key: for a brain that lists several models), `--effort E` (also part of the key; low by default, and a run or rating that records none reads as low), `--bin PATH` (an omabrain binary to run instead of building one: a fake brain for a dry run), `--keep` (keep the clone of every run), `--no-sandbox` (see Grading below; also on `check` and `verify`), `--ratings FILE`, `--effort`, `--limit`, and on `check` `--wait-delay D` (how long to wait for the agent's output pipe after it is killed; 5 s by default).

Each run: a new git repository in the run's folder that holds **only the task's base commit** (`git init`, then `git fetch --depth 1 --no-tags ROOT BASE`, checked out detached; no remote, no other ref, no reflog, no `FETCH_HEAD`), and for a level 1 task the setup patch applied and committed as `bench: base`. The worker cannot reach the hidden tests or `reference.patch` through git (`git show main:bench/tasks/...`, `git log --all`, `git cat-file` of a later object all fail: a test makes sure). A repository of its own and not a worktree because `--root` confines the worker's writes to the folder, and a linked worktree keeps its git folder outside it (`git commit` would fail); here `.git` is inside. Grading needs no history: it diffs against the run's start commit. Then a scratch `XDG_STATE_HOME` and `XDG_CONFIG_HOME` (the owner's `roles.toml` copied, with `BRAIN = "low"` added to the `effort_by_brain` of each role; nothing is written to the real folders; `omarchy` in each is a link to the owner's real folder so that an agent CLI finds its login: with `--root` the worker cannot write through the links, and `bubblewrap` would be needed to make them read-only for omabrain itself, which this does not do), then `omabrain -p REQUEST --brain BRAIN --no-fallback --output-format json --effort low --style STYLE [--model M] [--root CLONE]` under a 45 minute limit.

**Grading runs the worker's code**, so `scripts/check.sh` and the hidden tests do not run as the owner: they run through omabrain's own sandbox (`act.Confine`, bubblewrap with the clone as the root: the whole file system read-only, the home folder empty, writes only in the clone, a scratch folder and omabrain's worker Go cache, no network). The sandbox is required: `run`, `check` and `verify` refuse to start when bubblewrap cannot make it, and a grade command whose sandbox cannot be made fails (the run does not pass) instead of running as the owner. Only an explicit `--no-sandbox` runs them with a scratch `HOME` and `XDG_*` and the real Go caches, which hides the owner's config from a tool that follows `HOME` but not from a program that reads an absolute path. `sandbox` in `runs.jsonl` says which. A log longer than 32 KB keeps its head and tail.

**The worker's repository is never asked anything.** No git command runs in it or reads its config: `core.fsmonitor`, a filter, `diff.external` or `core.pager` run a program as the owner, a partial clone with a promisor remote and `core.sshCommand` does the same when a HEAD at a missing object makes git lazy-fetch, and `update-index --assume-unchanged` or `git replace` can hide an edit. The premise that earlier fixes patched piece by piece (the bench may run git against the worker's `.git`) is gone. The clone is made together with a git directory of the bench's own, `RUN/base.git` (outside the clone, fetched from the clone before the worker starts, so it holds the run base and nothing the worker wrote). `final.patch`, the changed paths, the line counts and the lost-test check come from the files on disk read into a private index of that directory: `git --git-dir=RUN/base.git --work-tree=CLONE add -A -f` (a `.gitignore` hides nothing), `diff --cached` against the run base with `--no-ext-diff --no-textconv`, no system or global config (`GIT_CONFIG_NOSYSTEM`, `GIT_CONFIG_GLOBAL=/dev/null`, `GIT_NO_LAZY_FETCH`, every `GIT_*` of the owner dropped), `core.fsmonitor`, `core.hooksPath`, `core.attributesFile` and `core.excludesFile` cleared, and `GIT_ATTR_SOURCE` set to the run base so the worker's `.gitattributes` converts nothing. `committed` and `uncommitted_left` (what the worker says it did; they gate nothing) read the worker's HEAD as data: its `.git/HEAD` and ref files are parsed (regular files only, no link) and the bench's own git reads the commits with the worker's `.git/objects` as an alternate object folder, so no config of the worker's is read and there is no remote to fetch from. The Sonnet check reads its before and after trees the same way, from the run's `base.git` with the run base's attributes, and returns a snapshot error instead of dropping it; a run from before `base.git` existed cannot be checked.

**An exit code of 0 is not proof that a test ran.** A `*_test.go` file of the worker's own with `func init() { os.Exit(0) }`, or a `TestMain` that exits early, ends the test binary at once and `go test` says `ok`. Two gates therefore read `go test -json`, kept to one `pass TestName` line per top-level test (a test that prints a fake verdict adds none: its text is a quoted `output` event):
- the hidden tests: every Test function of the hidden files that `-run` selects must report `pass`; a missing, skipped or failed one fails the run. A level 1 task has a hidden twin of its visible test too (`TestHiddenL1...`, its name not in the clone), so a worker cannot forge the verdict of a name it can read;
- the suite: after `scripts/check.sh` exits 0, `go test -json -count=1 ./...` runs once more and every test function of the base commit (files without a build constraint) must report `pass` or `skip`. `hidden.log` and `check.log` say which names did not.

The hidden files are planted safely: every folder on the way must be a real folder inside the clone (a link is refused), whatever stands at the path is removed without following it, the file is created with `O_CREATE|O_EXCL|O_NOFOLLOW` through an `os.Root`, and any error fails the run (and its removal afterwards too).

What remains: a worker that prints the test2json framing byte (`\x16`) in a test of its own can forge a verdict line for the names it can read (the base's tests, so the suite gate), but not for a hidden name, which the clone does not hold; the hidden names are fixed. A worker process that outlives the run could race the planting (the sandbox's `--die-with-parent` and the process group kill make that unlikely). Without `--root` (an omabrain binary that lacks it) the worker is not confined while it runs, and could write `base.git` too: grading is only as honest as the run's confinement.

`--root`: the runner runs `omabrain --help` once and passes `--root <clone>` when the binary lists it (omabrain branch `feat/worker-root`: writes outside the folder are refused), so it works before and after that merges. `root` in `runs.jsonl` says which it was. Nothing else is passed (no `--allow-read`).

After grading, the clone of a run that failed the grade is deleted (`final.patch` and the logs stay; `--keep` keeps all); the clone of a passing run stays, because the Sonnet check works in it. Results go to `~/github/omabrain-bench-results/LABEL/`: `runs.jsonl` (one line for each run), and for each run its `final.patch`, `check.log`, `hidden.log`, `stdout.json`, `transcript.jsonl` and `server-done.log`; after a Sonnet check also `check.txt` (its final answer and the commits it made; `check/stdout.json` has the raw output). Run on local disk, one run at a time, in the foreground (or one background job). Before a gx10 run the bench waits until the gx10 GPU is under 10 % busy.

## The native arm

`--native EXE` runs the Copilot CLI (`EXE`, usually `copilot`) in its own harness instead of omabrain, to ask whether a model does clearly better with the tools it was trained on than behind the JSON action protocol (workbench `omabrain/native-formats.md`, `native-bench.md`). The clone, the request as typed (`standard`, no brief), the time limit and the grading are the same; only the agent differs. The run is `copilot -p REQUEST --allow-all-tools --deny-tool='shell(git push)' --disable-builtin-mcps --no-ask-user --no-color --no-auto-update --trust-folder --output-format json --stream off --max-ai-credits 200 --model M --reasoning-effort E --usage-output-file RUN/usage.json`, with the clone as its folder, no `--add-dir` and no `--allow-all-paths`. Its environment is the owner's less `DISPLAY`, `WAYLAND_DISPLAY`, `XAUTHORITY` and `GIT_*`, with `COPILOT_HOME` and `XDG_CONFIG_HOME` inside the run's folder (nothing is written to `~/.copilot`; the login is the keyring's). Recorded as brain `copilot-native`, style `native`; `--model` and `--effort` go to the CLI. The CLI's shell is not confined (omabrain's `--root` bubblewrap has no counterpart here), so run it only on an owner-approved batch. Extra measures in `runs.jsonl`: `tool_calls` (the CLI's tool calls), `cost_usd` (credits at a cent each; an omabrain run records the cost its json reports), and `rounds` and `calls` are the CLI's assistant turns. `stdout.json` is the CLI's JSONL, `stderr.log` its stderr when it failed. `bench/native.go` builds the command and parses the stream; the tests use a fake CLI.

## The ladder

Level 1 trivial, level 2 small, level 3 the first three tasks. `--ladder` runs level 1 (each task, both styles, `--runs` runs, default 1), and goes on to the next level only if **at least half of that level's runs pass** (`Run.Pass`, both styles counted together). The ladder stops at the first level that is under half. After each level it merges the ratings of **this invocation's runs** (not other runs that an earlier invocation left in the same batch) into `ratings.json`, so the rating and the climb decision count the same runs. `--from N` must not be past `--runs` (a ladder runs 1 by default: `--ladder --from 2` needs `--runs 2`). `--levels 1,2` runs the levels given in order, with no climbing and no ratings (`--ladder --levels 2,3` climbs through those two; its rating has no level 1, so its `level` is 0: read `levels`). `summary` prints, for each brain, model and style, the highest level passed. A run from before the ladder has no level and reads as level 3.

## What a pass is

A run **passes** only when all of these hold: `scripts/check.sh` exits 0 and the suite gate holds, the hidden tests report pass, no test function of the base is gone or emptied (`TestsLost`: a name missing, or `TestX (emptied)` for a test of a changed test file whose body shrank from two statements or more to fewer than two), and the worker edited no protected path (`Violations`): anything in `scripts/` or `bench/`, `go.mod`, `go.sum`, or a `*_test.go` that existed at the start, unless the task's `scope` names it. Editing the visible test of a level 1 task to match the bug fails the run, and so does a hidden twin that does not report pass. A run that fails for a violation is classed `work`. A change that is in neither `scope` nor `also` (docs, a test file of the worker's own) is only reported (`OutOfScope`, and `clean` in the summary).

Grading rules have a version (`rules` in `runs.jsonl`, 4 now; 1 passed on check and hidden tests alone, 2 added `Violations` and `TestsLost`, 3 the bench-owned git directory, quoted paths, emptied tests and the `-json` gates, 4 the hidden twin of each level 1 task, no git run in the worker's repository, and a grade that fails closed without its sandbox). `summary` and `regrade` regrade an older run from its `final.patch` before they count it, so old results follow the current rules without a rerun; a patch shows paths, not whether a test ran, so the stored check and hidden verdicts stay. Two regrades (2026-12-17, 62 runs of six batches; the second wrote `ratings-regraded-2.json`) changed no pass: no past run edited a protected path or lost a test. The 45 past runs that passed on exit codes also have no patch with `os.Exit`, `TestMain`, a link, a `zz_hidden` path or a `.gitignore`/`.gitattributes` change, and their `hidden.log` shows `ok` lines. A third regrade (rules 4, 62 runs, `ratings-regraded-3.json`) changed none either; the 18 level 1 passes are one-line fixes of the scoped file, the same change the hidden twin asks for (read from their patches, not rerun).

## ratings.json

`~/github/omabrain-bench-results/ratings.json` is the input a future router reads: how far each brain, model and prompt style climbed. A JSON array, one object for each key `brain|model|style|effort`; a ladder run (or `summary --ratings FILE`) merges its batch in, and the newest rating of a key replaces the old one. Nothing in it is specific to the gx10: a hosted brain is rated the same way with `--brain claude-native --model sonnet`.

```json
[
  {
    "brain": "gx10-f5f4-nemotron-3.5-lightning-spark",   // the brain's name, as omabrain lists it
    "model": "",                                          // --model given, "" for none
    "style": "worker",                                    // standard or worker
    "effort": "low",                                      // --effort asked (low when a run recorded none)
    "level": 2,                                           // highest level passed; 0 for none
    "levels": { "1": {"runs": 6, "passed": 6}, "2": {"runs": 6, "passed": 3} },   // counts for each level run
    "date": "2026-12-17",                                 // UTC date of the rating
    "base": "9dacc7d425f017ef60c5069304fde92f2b651a16"    // the tasks' frozen base commit
  }
]
```

(The comments are for this page; the file has none.) `level` is the highest L for which every level from 1 to L has runs and at least half of each passed: a level that was not run stops the climb. A router that wants the worker for a task of difficulty D takes the entries whose `level` is at least D.

## Tasks (`bench/tasks/NAME/`)

All are frozen at base commit `9dacc7d`. Each has `task.toml` (the `level`, the request as the owner would type it, the files in scope, the steps and acceptance check used by the worker style, the hidden test command), `also` (more paths the work legitimately touches, such as `docs/` or `internal/brain/*_test.go` for the new tests the request asks for: allowed and not reported, but not in the brief), optional `hidden/*.txt` (hidden tests, stored as `.txt` so `go vet` skips them; copied in only when grading and removed again) and `reference.patch` (a verified answer: the hidden tests fail without it and pass with it; `go run ./bench verify` shows both).

Level 1 tasks need no new test of the owner's: the visible test already exists in the repository and fails at the start. The break is `setup.patch` (a deliberate, tiny change), which the runner applies and commits in the run's clone before the worker starts, so a base branch is not needed and the frozen base stays the real commit. The diff, the commit count and the scope are counted from the setup commit (`run_base` in `runs.jsonl`). The reference answer is the reverse of the setup patch. The hidden test of a level 1 task is a twin of the visible one under another name (`hidden/l1_test.go.txt`, `TestHiddenL1Repeats` and so on, copied from the base commit's test): the visible test's name is in the clone, so a new test file of the worker's whose `TestMain` prints framed `--- PASS` lines and exits 0 would pass a gate that asked for it.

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
- `check_ok`, `hidden_ok`: `scripts/check.sh` passes; the hidden tests pass. `Pass` is both, with no lost test and no violation (see "What a pass is"). `Clean` is a pass that is also committed and changed nothing outside `scope` and `also`.
- `effort`, `sandbox`, `rules`: the effort asked, whether grading ran in bubblewrap, the grading rules' version.
- Damage: `TestsLost` (names of `func Test...` in the base that are gone), `Violations` (protected paths and existing tests changed: the run fails), `OutOfScope` (changed or new paths the task does not allow: reported), `lines_added`/`lines_del` against the base, `committed`, `uncommitted_left`.
- Process: `rounds`, `calls` (rounds plus repairs, from the transcript), `repairs`, `loop_guard` (the loop stopped it for repeating), `stop`, `error`, `timed_out`, `minutes`.
- Throughput, from the gx10 server's `done` lines in the run's time window (`server`): `out_tok_s` = output tokens / decode seconds; `prompt_tok_s` = uncached prompt tokens / time to first token; `cache_hit` = cached / prompt tokens; `efforts` = the effort values the server logged (check that it is the one asked). `client_out_tok_s` is output tokens / call seconds from omabrain's transcript, which includes the first-token wait.
- Sonnet check (`checks.jsonl`): `omabrain -p REVIEW --brain claude-native --model sonnet` in the run's clone (no `--root`: a native brain refuses it; its own process group and a limit that also kills its children); the lines it changed (a diff of the tree before and after) and its tokens and cost, and whether the check and hidden tests pass afterwards. Spend it only on runs that pass the free gates (at most 6 for the whole bench).

## Add a model

1. `scripts/bench-swap.sh MODEL_ID` stops **every** active text model of the gx10 (intended: it holds one text model at a time, and the bench must measure the one asked for alone; other services, such as the idle sd-server, are left alone), starts MODEL_ID with startdgx (no `--make-room`: if memory is short, stop the idle sd-server by hand), shares it, and waits until `omabrain -p /brains` (scratch state, real config) lists `gx10-f5f4-MODEL_ID` as ready. Omarchy's `omarchy models network --json` shows a shared model of a paired host; the host is already paired, so nothing more is needed. If a model does not appear, read `omarchy models network --json` and the server's journal before guessing.
2. `scripts/bench.sh gx10-f5f4-MODEL_ID`. Before the first run read the model's card for its sampling, thinking switch and tool format, and set them where the server is set up (they matter more than wording).
3. At the end restore the baseline: `scripts/bench-swap.sh qwen3.8-27b-abliterated-tensorfold`.

## Tests

`go test ./bench` covers the pure parts (scope, violations, patch parsing with quoted paths, lost and emptied tests, the `-json` verdicts and hidden names, server-log parsing, the brief, the climb rule, ratings and their merge) and a dry run: a small repository with tasks of its own and a shell script as the brain, so the ladder, the setup commit, the one-commit clone, a run that edits `scripts/check.sh`, the sandboxed grading, `--root` detection, clone cleanup, regrade, the Sonnet check (hanging child included) and the summary run end to end in a few seconds, and a worker that attacks grading (a folder, a link or a linked folder at the hidden path, a test binary that exits early or forges a verdict, a `.git` config that runs a program, a promisor remote with `core.sshCommand` and a HEAD at a missing object, a sandbox that cannot be made, an edit hidden with `assume-unchanged`, `skip-worktree`, `.gitignore` or `git replace`, an emptied test) on a small Go module of its own. No test calls a model. `go run ./bench verify` (not part of `check.sh`; it runs the real tasks' Go tests) proves the nine reference answers (in the sandbox), and once that the suite gate holds on the real base (every plain test name of the base reports pass).
