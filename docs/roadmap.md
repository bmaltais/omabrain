# Roadmap

The goal is a minimal omabrain that uses several brains and is good enough for real work. Features come after that, each one only when it proves useful. Each milestone ends with a check on real use.

Status on 2026-12-17: slices 1 to 3 are merged (headless `-p`, the terminal, the dialect, many brains, the router, fallback, the outcome log, discovery). Item 1.2 (instructions and skills in every turn) is built on `feat/m1-prompt`.

## Milestone 1: usable for real work

The owner uses omabrain for a day of real work in his own repos, with claude and the gx10 models.

| # | Item | Why it is in the first milestone |
|---|---|---|
| 1.1 | One live claude process per task, and the tools-off self-check per CLI version | A new process each round adds 1 to 3 s and loses the prompt cache. The self-check keeps omabrain the only actor. In progress. |
| 1.2 | Instructions and skills in the system prompt, `/skill-name`, user-only skills hidden (`disable-model-invocation`), `CLAUDE.local.md` read | Real work in the owner's repos depends on their AGENTS.md rules and his skills. Done 2026-12-17 (also `--skill`, `/context`, `--context`). |
| 1.3 | Undo v1 and the never-do list | Full access needs a way back. v1 takes a git checkpoint of the working tree in a hidden ref before each task, and `/undo` restores it. That covers the repos, where the work happens. The never-do list blocks the few commands undo cannot take back. |
| 1.4 | A bounded task record | A long turn replays every result. The record cuts old results to their summary lines, so a 20-round turn never overflows a brain's window. No model call. |
| 1.5 | Install and first real use | `scripts/install.sh` builds to `~/.local/bin`. The owner works with it for a day, and every friction point becomes an item. The routing defaults (the cost prior that sends unpinned turns to the gx10 first) are reviewed against that day's outcome log. |

## Milestone 2: more brains, better blending

| # | Item | Why |
|---|---|---|
| 2.1 | grok, codex, and copilot profiles | The owner's other subscriptions. The self-check of 1.1 guards their tool locks. tmk's probe notes list each CLI's traps. |
| 2.2 | Routing tuned from real logs: the cost prior, and a ladder of model and effort inside a brain | Decided from the outcome log of 1.5, not by guess. |
| 2.3 | The brain's `say` text streams as it arrives | A round of 10 to 30 s with no text feels stalled. |
| 2.4 | A spending cap | Before the first brain that is billed per token. Subscription brains are already limited by Omarchy's account headroom. |

## Milestone 3: skills chosen better than a harness chooses them

The design is tmk's `skills-selection-design.md` (workbench). Each step runs only if the step before it shows a gap.

| # | Item | Why |
|---|---|---|
| 3.1 | Measure: log which skills were sent and which the brain read; a selection set of about 15 of the owner's real requests with their expected skills; one run of the same set through `claude -p` with skills on | Gives recall before the first action, dollars per turn, and rounds to the first action, for omabrain and for the CLI. "Smarter" must be a number. |
| 3.2 | Preload a skill on a confident match, with a threshold that grows with the skill's size; learn cues from turns where the brain read a skill itself and the turn passed its grade | A correct preload saves the extra round that a harness always pays. Only graded turns teach. |
| 3.3 | A catalog sized for each brain | A small local model gets the preloaded skills and a names-only list. |

## Milestone 4: smart layers on local models

Each item is first measured against the plain rule it would replace.

| # | Item | Replaces |
|---|---|---|
| 4.1 | A local model classifies the task type | The keyword guess |
| 4.2 | A local model judges whether a turn did what was asked | Part of the grade by task type |
| 4.3 | A local model writes the recap of a long record | The summary-line cut of 1.4 |
| 4.4 | A local model chooses skills | The word and cue match of 3.2, only if its recall stays below the CLI's |

## Later, when a use appears

- An MCP client.
- The Agent Client Protocol, so that editors drive omabrain.
- `--output-format stream-json` for `-p`.
- The task record on disk, and resuming a task.
- An Omarchy package in omarchy-pkgs.
- Image and other media brains.
- Plugins for layers that a brain grows.
- Discovery that refreshes when Omarchy's files change.
