# Testing

The owner found tmk-os slow to test. omabrain keeps its tests fast by design.

## Why tmk-os tests were slow

These numbers were measured at tmk commit `55c8489` on 2026-12-17:
- 171 test files held 66,000 lines, against 41,000 lines of host code.
- 99 of the 171 files used the weights engine. Each engine process takes about 2 GB, so memory capped parallel runs.
- The fast suite took about 13 minutes at 8 workers.
- Each security rule brought hostile-case tests.
- Most changes went through one 4,180-line file (`tmk/cockpit.py`), so most changes needed the full suite.
- Tests that waited on the clock failed under load.

## Rules

- **The suite has a time budget.** `scripts/check.sh` checks formatting, runs `go vet`, then runs `go test -count=1 ./...` with a 30 s timeout, and reports the suite's time against its budget. Going over prints a warning with the load average and does not fail the check, because the machine is shared and often busy (owner, 2026-12-17). A slowdown that holds on a quiet machine is looked into. Tests that time themselves (the pathological-input tests) use limits far above normal and far below the blowup they guard against. The aim is under 10 s.
  Measured 2026-12-17 (markdown unit): the suite takes 3.8 s, and `internal/brain` and `internal/act` are its slowest packages. The budget is 5 s, so little is left for load on the machine. The check compiles the test binaries first, so a cold build cache does not count.
- **No test calls a real model.** Tests replay recorded streams from `testdata/streams/`. A recording comes from one real call, made once by hand.
- **Omarchy fixtures.** `testdata/omarchy/` holds hand-written, sanitized copies of the shapes of `status.json`, `network.json`, the account list, a pairing, and a few recipes (no e-mail, organisation, home or key). Tests that need a key file write a fake one in a scratch folder. No test opens a file of `~/.config/omarchy/agent-local`.
- **Recordings.** `testdata/streams/claude-answer.jsonl` and `claude-tool-use.jsonl` are real claude 2.1.345 output, cut of the account-specific `init` and rate-limit fields. `claude-error.jsonl` is written by hand: a real failure needs a broken sign-in. The tool-use recording came from a run with the Bash tool on, because a locked CLI sends none.
- **grok and copilot recordings.** `grok-answer.jsonl`, `grok-tool-list.jsonl` (the model recites tools; no tool event), `grok-tool-call.jsonl` (a broken lock: a shell `ls` ran), `grok-error.jsonl` (a bad model: the init event only), `copilot-answer.jsonl`, `copilot-tool-call.jsonl` (a broken lock) and `copilot-error.jsonl` (`exitCode` 1) are real output of grok 1.0.106 and Copilot CLI 1.0.124 from 2026-12-17, cut of ids, reasoning blobs, the skills list and paths. The two broken-lock streams came from runs with the lock left off in an empty folder, because a locked CLI sends none. `copilot-person-config.jsonl` is the real skill, MCP server and status events of a copilot run with a test skill and a test MCP server in its config folder (2026-12-17), with a made-up answer after them; `grok-schemas-loaded.jsonl` is `grok-answer.jsonl` with the input tokens of a call whose tool schemas loaded (12,900, from the probe). `lock_test.go` holds the tests of the tool lock: a leak in one tool family (grok has seven: shell, todo, web search, X search, code execution, subagents, MCP meta-tools), tool schemas that load, the person's skills and MCP servers, a tool event before a timeout or the output limit, and private homes. `private_test.go` holds the login tests: a refresh copied back after a kill when whole and not when partial, a login that is a link, and grok calls that run one at a time. The brain tests run with state, cache and runtime folders of their own (`TestMain`), so no test writes a login lock or a call folder into the real ones. Their fake CLIs (`clis_test.go`) pick a stream by the question and record the call folder's files, argv, stdin and environment names.
- **Fake CLIs.** The live process and the self-check are tested with shell scripts that read stream-json lines on stdin and answer one result for each line (`internal/brain/live_test.go`, `toolcheck_test.go`), with words in a line that make them crash, hang, show a tool or send two results. They record each start and each line, so a test counts processes and reads what was sent. `testdata/streams/claude-none.jsonl` is `claude-answer.jsonl` with its answer text replaced by `NONE` (a locked CLI's answer to the first question of the self-check); the smoke test's fake claude replays it.
- **Tests that run git** make a scratch repository in a temp folder, with `HOME`, `GIT_CONFIG_GLOBAL=/dev/null`, `GIT_CONFIG_NOSYSTEM=1` and author variables of their own, and unset `GIT_DIR`, `GIT_INDEX_FILE`, `GIT_WORK_TREE` and the other repository variables of git, so that nothing writes into the repository the tests run in (a test run from a git hook inherits them).
- **Live tests are separate.** Tests that call a real CLI or server have the `live` build tag. They run only on demand.
- **Logic is pure.** Routing, composing, parsing, and dialect are functions from data to data. They get table tests.
- **The clock is a parameter.** No test sleeps.
- **Few rules, few tests.** Three guards need a few tests each.

`go test -tags live ./internal/discover -run Live -v` runs discovery on this machine and makes one real call, at effort low, to a qwen3.8 model of a paired machine (the gx10; about 5 s when the listing is stale, mostly `omarchy models network`). It prints brain names, never a key.

`go test -tags live ./internal/layer -run Live -v` reads this machine's real instruction files and skills for `~/github/omabrain` (or `$OMABRAIN_WORKDIR`). It prints the files read, the warnings, and the catalog's count and size, never what a file says. The other tests of `internal/layer` build their trees in temp dirs and never read the real home.

`go test -tags live ./cmd/omabrain -run Live -v` runs the whole headless path with the real claude CLI (haiku, effort low). It makes about two calls.

`OMABRAIN_TEST_WINDOW=N` (tokens) replaces the window of every brain, so that the pruning of a long turn ([tool-loop.md](tool-loop.md), "Long turns") can be shown on a real brain with a small folder. It is for proofs by hand, and no test reads it from the real environment. The unit tests of the loop use `Pick.Window` and `blend.Options.Window`.

## Impacted tests

`go test` caches the result of each package whose inputs have not changed. A rerun therefore tests only the packages a change touched, and the packages that import them.

## The look of the screen

`scripts/smoke-look.sh` plays `omabrain --demo --demo-speed 0` in a headless tmux server and compares what is on the screen and in its scrollback (`capture-pane -p -e`, so colours too, ESC written as `\e`) with `testdata/look/screen-*.golden`, at 60 and 100 columns, with and without `NO_COLOR`. The environment is made from nothing, and elapsed times and the scratch folder in a link (`file://.../demo/`) are replaced, so that two runs give the same text. A change of the look shows as a diff of the goldens; `--update` rewrites them. It takes a few seconds and is not part of `check.sh`.

Each element of the look has a golden too, `testdata/look/NAME.golden`, with its drawing at 40 and 100 columns, coloured and plain; `go test ./internal/look -update` rewrites them. Links have tests of their own (`internal/look/link_test.go`, `internal/term/link_test.go`, `internal/act/link_test.go`): the encoders with a hostile path and URL, the one strict shape, the zero width, and a link cut by wrapping.

## The terminal smoke test

`scripts/smoke-term.sh` builds omabrain and drives it in a headless tmux server on its own socket (`tmux -L omabrain-smoke-PID`, one per run so parallel worktrees can run it at once, no display variables), with `HOME` and the XDG folders in a scratch folder (so discovery finds nothing of the real machine, and a `brains.toml` declares claude), and with a fake `claude` first on `PATH` that stays open and answers each stdin line from `testdata/streams/claude-answer.jsonl` (and the self-check's two questions from `claude-none.jsonl`). It checks the prompt on its own line, `ls` as a shell line, a brain answer with an action, the router's reason in the status line, the running mark (the spinner moves and the empty prompt ends in `…`), Ctrl+C in the middle of a turn, `/brains`, `less` taking and returning the terminal, `/context` counting the instruction file and the skills of the scratch home, a shell line that has a terminal, a failed one that reports its exit, Ctrl+C ending a shell line, output with no newline, a job left behind by a script, the next brain turn getting those lines with their output but not the pages of `less`, the tools-off check run once with its verdict in `toolcheck.json`, no claude process left after a turn, a transcript file written for the turn and git's line (`git: 1 new commit ...`) printed after a turn that commits in a scratch repository, and Ctrl+D with the scrollback kept. In fresh terminals it then checks the screen: the status line and the prompt stay whole after printed lines with tabs or wide characters, an input that grows at the top of the screen leaves no copy, and a pasted request is echoed whole. A line with a background job has a terminal too. Last, it plays `omabrain --demo --demo-speed 0` at 60 columns and checks what it shows, that a later request is answered, that the scratch home is removed, and that nothing outside it changed and no claude was called. It plays the demo once more and closes the window while a shell line runs: the line ends and the scratch home goes. It takes about 20 s, kills its tmux server on every exit path, runs under a 120 s timeout, and is not part of `check.sh`. `SMOKE_SHOW=1` prints the final scrollback. The model's own tests (`internal/term`) need no terminal.
