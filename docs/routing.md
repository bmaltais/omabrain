# Routing

The router answers one question for each turn: which brain, model, and effort. It is a pure function of the turn's role and task type, the brains, the outcome log, the account limits, and the time.

## The starting rule

The rule is tmk's `pick` (`packs/brains/pick.c`), ported to Go as `route.Pick` in `internal/route`. It is a pure function of its `Input`: the role, the task type, the need (text or vision), the candidate brains, the recent outcome lines, the time, a random int, the brains already tried this turn, and the roles table. The caller reads the log and the clock and builds the candidates, so a test replays a pick with no file and no sleep. Route does not import `internal/brain`.

1. If the turn's role pins a brain, use that brain, with the pin's model and effort. The pin wins over the score, the need, a `down` brain, and exploration. It yields to a brain already tried this turn and to a blocked brain, so a failed pin falls back to the next brain. A pin whose brain is not a candidate is an error, not a silent reroute. A typed `/NAME text` pins the role or brain `NAME` for that turn (the caller puts it in the roles table).
2. Otherwise, keep the brains that can take the turn's input: a `vision` need keeps the brains that list `vision` in `Does`; text keeps all.
3. Drop each brain whose latest outcome is `down` within the last 60 s (a later answer ends that early), and each brain already tried in this turn.
4. Drop each candidate the caller marked `Blocked`, such as an account whose usage is over its Omarchy `threshold`, until its `resetsAt` time.
5. Score each remaining brain from its own outcomes for this role and task type. If it has none, use all of its outcomes.

	```
	score = 100000 * passes / (tries + 2) - 10000 * average cost - average seconds * 1000 / 36
	```

	A `corrected` outcome takes one pass back (never below zero) and is not a try. A `down` outcome is neither. The average time is capped at 300 s. Cost is in dollars, so a dollar costs 10000 points (tmk's cost is in thousandths of a relative unit; see decisions.md). A brain with no outcomes scores 0.
6. Take the brain with the best score. A tie goes to the fewer tries, then to the cheaper `Cost`, then to the earlier candidate. On one turn in ten (`Rand % 10 == 0`), take the brain with the fewest tries instead, so that new brains get measured.

The result is the brain, plus a model and an effort when the role pins them. A role's effort pin also applies to a brain the router chose; a model pin applies only to its own pinned brain, because a model name means nothing to another brain. `Choice.Why` says `pinned`, `best score`, or `exploring`, for the status line. When nothing is left, `Pick` returns an error that wraps `route.ErrNoBrain` and says how many candidates it dropped and why.

A brain with no outcomes scores 0. It loses to a brain with a passing record, because a pass is worth thousands of points and a second or a cent costs tens. It beats a brain that has only failed. It still runs on the one turn in ten that explores, which is how it gets its first outcomes. A brain that fails for free and instantly ties it at 0, and the fewer-tries rule gives the tie to the unmeasured one.

### Roles

`roles.toml` has one table for each role with the keys `brain`, `model`, and `effort`. A key left out, or set to `-`, is unpinned. A model needs a brain. An unknown key is an error. `route.ParseRoles` reads the bytes; the caller reads the file, and a missing file means no pins.

```toml
[build]
brain = "claude"
model = "sonnet"
effort = "high"

[chat]
effort = "low"
```

## Fallback

When a brain fails, the router runs again with that brain added to the tried list. The turn continues on the next brain. The person sees one answer.

## Task type

tmk guessed the task type from keywords (`classify_task` in `tmk/brains.py`): vision, build, ui, or command. omabrain keeps the keyword guess and changes the types to the three that the quality signal below can grade: `build`, `edit`, and `chat`. Vision is a need of the input, not a task. A ui request and a command request were both asks for a change, so they are `edit`. `route.Classify` applies four rules in order:

1. A request that opens with a question or explain word (what, why, how, is, does, explain, show, list, describe, compare, review, ...) is `chat`, after a polite opening such as "can you" or "please".
2. A request that names a build, a test run, a compile, a lint, or a check is `build`. "Build me a tool" and "build a new feature" create something and are not.
3. A request with a verb that changes files (add, fix, change, write, rename, ...) is `edit`.
4. Anything else is `chat`.

A wrong guess costs only a less exact score. A small local model may replace the guess later. That change waits on a measurement of its accuracy and its latency. See [open-questions.md](open-questions.md).

## What tmk's trials taught

- **The log scores answers, not correct answers.** Asked "17 times 23", a 2B model answered `echo "17*23"`, which printed the question. The log counted a pass. A free and weak brain then keeps winning on cost.
- **The router does learn per task type.** After one qwen failure on `ui`, the next `ui` request went straight to claude.
- **A large local model can do real work, slowly.** On one edit task, Qwen3.8 27B on the gx10 took 11 calls and 462 s for $0. Claude took 2 calls and 17 s for $0.26.

## The quality signal

omabrain grades a turn by what its task type asks for, not by whether the brain answered. `route.Grade(task, evidence)` does it. The caller fills `Evidence` from the turn's actions: the commands run with their exit codes, how many files changed, and whether the brain answered.

| Task type | Pass when |
|---|---|
| build | The last build or test command the turn ran exited 0 |
| edit | The turn changed at least one file |
| chat | The brain answered, and you did not correct it |

A turn that only says something when its type asks for a change is a fail. A correction from you appends a `corrected` outcome to the last turn; the caller writes it, not `Grade`.

`route.IsBuildCommand` decides which commands count as a build or test: `go build|test|vet|install`, `make`, `cmake`, `ninja`, `npm|pnpm|yarn|bun test|build|check|lint|typecheck`, `cargo build|test|check|clippy`, `pytest`, `python -m pytest|unittest`, `tsc`, `eslint`, `ruff`, `mypy`, `golangci-lint`, `shellcheck`, `mvn`, `gradle`, `dotnet build|test`, and `scripts/check.sh`, anywhere in the line. The list is by name. Add a tool when a turn that used it was misgraded.

## Not yet decided

- A ladder of models and efforts inside one brain, raising effort before changing model. tmk designed it but never built it.
- Whether to keep a task on one brain for its prompt cache, as OpenRouter's auto router does.
