# Roadmap

The goal is a minimal omabrain that uses several brains and is good enough for real work. Features come after that, each one only when it proves useful. Each milestone ends with a check on real use. The ideas taken from other projects are listed with their sources in [prior-art.md](prior-art.md).

Status on 2026-12-20: items marked Dropped or Parked below were reviewed after the native CLI brains (decisions.md, 2026-12-17) and the removal of the protocol arms (#106). A native CLI does its own skills, tools and compaction, and a local model is often stopped to free memory, so those items no longer pay for themselves.

Status on 2026-12-18: items 1.1, 1.2, 1.4, 1.5, 1.6 and 1.6b to 1.6e (the trust slice) are done, as are 2.2 (the replay harness), 2.4 (later grades), 5.1 (routed subagents), 5.2 (Markdown agent definitions), and priority item 1 (queued prompts). Item 2.1 is done but for codex (grok and copilot). omabrain has headless `-p`, the terminal, the dialect, many brains, the router, fallback, the outcome log, discovery, one live claude process per turn, routed fresh-context child turns, and the owner's instructions and skills in every turn.

## Owner-prioritized next additions (2026-12-18)

| Priority | Item | Value now |
|---|---|---|
| 1 | Queue prompts while a brain turn is running, and run them at the next turn boundary | Done 2026-12-18: brain requests run FIFO after completion or cancellation; shell lines stay immediate |
| 2 | Agent definitions as Markdown files (5.2) | Done 2026-12-18: scoped Markdown definitions configure named routed child turns |
| 3 | Architect/editor pair (5.3) | Superseded by the chain (2026-12-20). Uses frontier planning with cheaper implementation on suitable tasks |
| 4 | `/consensus` (5.4) | Dropped 2026-12-20. Useful for high-stakes decisions, lower day-to-day value |

## Milestone 1: omabrain works on omabrain

The first finish line is that the owner switches to omabrain to add features to omabrain. Only what that work needs is in this milestone.

| # | Item | Why |
|---|---|---|
| 1.1 | One live claude process per turn, and the tools-off self-check per CLI version | Done (PR #11): 0.8 to 1.1 s a round instead of 1 to 3 s. |
| 1.2 | Instructions and skills in the system prompt, `/skill-name`, user-only skills hidden (`disable-model-invocation`), `CLAUDE.local.md` read | Done: also `--skill`, `/context`, and `--context`. The repo's AGENTS.md and the owner's rules reach every turn. |
| 1.3 | A stable install and a dev build | Done. `scripts/install.sh` builds main to `~/.local/bin/omabrain`. A change under work runs from its worktree, so a broken build never breaks the omabrain the owner is working in. Until the router has a log of real work, the owner's `roles.toml` pins build and edit turns to claude; chat stays routed. |
| 1.4 | Long turns | Done: the limit is 500 rounds. When the record passes 60 % of the brain's window, old tool results shrink to one line each and a verbatim tail stays (crush); a cut goes down to 40 % so cuts stay rare. No model call. See [tool-loop.md](tool-loop.md), "Long turns". |
| 1.5 | Loop and refusal guards | Done: the same actions three rounds in a row stop the turn. A refusal is retried once, then the turn falls back to the next brain (crush). Both are logged as failures. See [tool-loop.md](tool-loop.md), "Guards". |
| 1.6 | The shell and the brain share context | Done: a brain turn gets the shell lines since the previous one, with exit codes and a capped tail of their output (Butterfish). A shell line that fails offers `? line` in the next prompt (Lacy Shell). The prompt shows the route (`$` shell, `?` brain, `/` command) while you type (Warp). See [terminal.md](terminal.md). Building omabrain is a loop of `scripts/check.sh`, a failure, and "fix that". |
| 1.6b | Task type: an order after a review or a question | Done: a request that opens with `review`, `explain` or a question word is still chat unless a later sentence opens with a build or change verb, so "Review notes... Fix these" gets the build pin (dogfood-friction.md, 8). See [routing.md](routing.md), "Task type". |
| 1.6c | No CLI default model | Done: an agent-CLI call that names no model runs the profile's `default_model` (claude: `sonnet`), never the CLI's own default (Opus). See [brains.md](brains.md), "Which model runs". |
| 1.6d | A transcript for each turn | Done: one JSON-lines file for each turn, with every call (round, repair, nudge, fallback), what was sent, the raw reply, restarts and usage; the newest 200 kept; `/transcript`, and `-p` names the file on stderr. The outcome line counts rounds, repairs and restarts. See [data-model.md](data-model.md), "Transcript". |
| 1.6e | A git line after a turn | Done: one line from git itself under the final say (new commits with up to 3 subjects, files uncommitted), so a brain's claim of commits can be checked at a glance. A moved HEAD (rebase, switch of branch) is reported as moved, not counted; git runs under a 3 s deadline and the turn's context. See [terminal.md](terminal.md), "The git line". |
| 1.7 | Proof: omabrain builds 1.6 itself | Done 2026-12-17. In its dogfood session (claude, a worktree, driven by the coordinator in a headless terminal) omabrain built three merged features: narrow windows (#39), clickable links (#42) and the Ctrl+O pager (#45), each reviewed and checked on screen like any agent's diff. Where it needed help became fixes: repairs that restarted the claude process and lost the cache (#36), a junk answer taken as final (#38), a context that passed the window unseen (#41). The owner can switch. |

## Milestone 1B: usable in every repo

| # | Item | Why |
|---|---|---|
| 1.9 | A day of real use in the owner's other repos | Every friction point becomes an item. The routing defaults, including the pins of 1.3, are reviewed against that day's outcome log. |

## Milestone 2: more brains, better blending

The router learns from verified outcomes, which the research found is what holds up on unseen work. Each router change is kept only if the replay harness shows a gain.

| # | Item | Why |
|---|---|---|
| 2.1 | grok, codex, and copilot profiles | The owner's other subscriptions. The self-check of 1.1 guards the tool lock of a tools-off profile (today `copilot` alone). tmk's probe notes list each CLI's traps. Partly done: grok and copilot (their profiles, parsers and discovery; proof in decisions.md, 2026-12-17). Codex is left, Parked until the owner wants codex: tmk found no tools-off flag, only sandbox modes, and its account is not signed in here. |
| 2.2 | A replay harness over the outcome log | Done 2026-12-17: `omabrain replay`. Measures regret, cost per passing turn, wasted exploration, and brain switches per task, and runs a policy over the log turn by turn. Every later router change is judged by it, not by guess. See [routing.md](routing.md), "Replay". It says when the log cannot separate brains, which today's log cannot: it is nearly all claude. |
| 2.3 | Router v2 | Done 2026-12-17: `route.Pick` is v2 (see [routing.md](routing.md), "The starting rule"; v1 stays as `route.PickV1`, the replay baseline). Built 2026-12-17: an answer failure retries the same brain/model once at the next effort it accepts before fallback, including with `--no-fallback`. Thompson sampling over a Beta posterior per brain, role, and task, in place of the fixed score and 1-in-10 exploration. Thin cells borrow from the brain's wider record (shrinkage). Old outcomes fade. Switching brains inside a task costs the prompt-cache rebuild, and effort rises before the brain changes (OpenRouter's stickiness). Subscription headroom becomes a price that rises as the limit nears. |
| 2.4 | Stronger grades | Done 2026-12-17 (the base for 2.2 and 2.3). An edit passes for good only when later evidence agrees: a later build passes, the change survives, no correction follows. The grade becomes a number from 0 to 1 (`route.Value`): a pass is 1, a failed later build halves it, a revert or a correction makes it 0. The evidence is appended to the log as `later` lines that name the turn. See [routing.md](routing.md), "Later evidence". A correction is detected by a fix-like request over the same files (2026-12-17, decisions.md). |
| 2.5 | Cheap roles on local models | Parked 2026-12-20: needs a local model that stays up, and only replaces rules that work. Title, summary, commit message, and "is this turn done" go to local brains, and the router scores them like any role (plandex, aider, crush). |
| 2.6 | The brain's `say` and thinking text stream as they arrive | Done for claude (the openai brain does not stream yet: [brains.md](brains.md), "Streaming"). A round of 10 to 30 s with no text feels stalled. Thinking stays hidden until the person turns it on (`/thinking`, or a key); then it streams dimmed into the scrollback. The claude CLI sends empty thinking text unless it gets `--settings '{"showThinkingSummaries":true}'` (measured: 1,424 characters for 1,164 thinking tokens); local servers send reasoning as its own field or in `<think>` tags. |
| 2.7 | A spending cap and a model catalog kept as data | The catalog is done 2026-12-17: prices as data (`internal/brain/catalog.toml`, the owner's file over it), the router's prior for an arm before its first call, `route.ByPrice`, and the prices shown in `omabrain replay`, `/brains` and `/model` (see [routing.md](routing.md), "Prices"). Not done: the spending cap, which must come before the first brain that is billed per token (every brain today is a subscription or local, so it waits for that trigger). Dropped 2026-12-20: windows in the catalog (a window is still the brain's) and a refresh of the file from its sources. |
| 2.8 | A privacy floor | Parked 2026-12-20: low value while every brain is the owner's own. A turn that holds a secret-looking value, or a file the owner marks private, goes to local brains only (Switchboard). |

## Milestone 3: skills chosen better than a harness chooses them

The design is tmk's `skills-selection-design.md` (workbench). Each step runs only if the step before it shows a gap.

| # | Item | Why |
|---|---|---|
| 3.1 | Measure: log which skills were sent and which the brain read; a selection set of about 15 of the owner's real requests with their expected skills; one run of the same set through `claude -p` with skills on | Gives recall before the first action, dollars per turn, and rounds to the first action, for omabrain and for the CLI. "Smarter" must be a number. |
| 3.2 | Dropped 2026-12-20 (native CLIs choose their own skills): preload a skill on a confident match, with a threshold that grows with the skill's size; learn cues from turns where the brain read a skill itself and the turn passed its grade | A correct preload saves the extra round that a harness always pays. Only graded turns teach. |
| 3.3 | Dropped 2026-12-20 (only helps small-window local brains): a catalog sized for each brain | A small local model gets the preloaded skills and a names-only list. |
| 3.4 | Dropped 2026-12-20 (native CLIs search the repo themselves): a repo map for small-window brains | A ranked outline of the repo's symbols within a token budget, built locally (aider, plandex). Kept only if it beats plain search for local brains. |

## Milestone 4: smart layers on local models

Each item is first measured against the plain rule it would replace.

| # | Item | Replaces |
|---|---|---|
| 4.1 | Parked 2026-12-20 (needs a local model that stays up): a local model classifies the task type | The keyword guess |
| 4.2 | Parked 2026-12-20 (needs a local model that stays up): a local model judges whether a turn did what was asked | Part of the grade by task type |
| 4.3 | Dropped 2026-12-20 (native CLIs compact themselves): a local model writes the recap of what cannot be read again: the requests, the decisions, what was tried and failed. It works in the background as rounds age, so the recap is ready when a cut comes, and it is cut in the same rare deep steps as 1.4 | Adds to the one-line cut of 1.4, which stays first because results can be read again. Kept only if the replay harness shows more turns passing than with the cut alone |
| 4.4 | Dropped 2026-12-20 (with 3.2): a local model chooses skills | The word and cue match of 3.2, only if its recall stays below the CLI's |
| 4.5 | Dropped 2026-12-20 (native approval uses fixed rules, no model): a local model reviews risky commands before they run, and stops the clearly destructive ones | Part of the never-do list, without a prompt (Codex). Kept only if its cost per command is small. |
| 4.6 | Done 2026-12-21: `omabrain retro` reads the turns of the last days and asks one brain with no tools for proposals (tool, skill, AGENTS.md rule, omabrain fix), each with the turns it comes from; nothing is applied ([retro.md](retro.md)). On demand only: no `/retro`, no schedule. Not done: seeing whether brains use a new tool and turns get shorter, and proposing an unused one for removal | A pattern needs many turns, so it is never part of a turn. A proposal lands like any change, checked before every brain sees it |

## Milestone 5: brains working together

| # | Item | Why |
|---|---|---|
| 5.1 | Routed subagents | Done 2026-12-18: JSON actions and native ACP subagent calls start fresh routed turns under a separate `subagent` role. The local-margin rule applies; child summaries and evidence return to the parent. Native background requests run inline, and nested delegation is disabled. Updated 2026-12-20: a JSON/tools-loop `subagent` action runs in the background (decisions.md). |
| 5.2 | Agent definitions as Markdown files | Done 2026-12-18: named child turns load global then project definitions with role, pinned brain, effort, and step limit. 2026-12-20 (#116): `model:` pins the child's model and `prompt: lean` gives it the protocol and body only. |
| 5.3 | The architect and editor pair | Superseded 2026-12-20 by the chain (workbench `chain-design.md`: free worker, fixer, reviewer; blocked while the gx10 model is stopped). A strong brain plans and a cheap brain edits (aider). Kept for a task type only if the log shows it beats one brain alone. |
| 5.4 | `/consensus` | Dropped 2026-12-20 (ranked last, low day-to-day value). Several brains answer one question with assigned stances, and one brain writes the synthesis (polycode, PAL MCP). Opt-in, for decisions. |

## Later, when a use appears

- Undo v1 and the never-do list (was 1.8; owner, 2026-12-17: git already gives an easy rollback). A git checkpoint of the working tree in a hidden ref before each task, `/undo` to restore it (opencode), and a list that blocks the commands undo cannot take back and protects `.git` internals and credential files (Codex). Until then, uncommitted work is the person's to commit or stash before a large request.
- An MCP client.
- The Agent Client Protocol, so that editors drive omabrain.
- `--output-format stream-json` for `-p`.
- The task record on disk, and resuming a task.
- An Omarchy package in omarchy-pkgs.
- Image and other media brains. Pictures as input are done (2026-12-27: Ctrl+V and routing to a brain that can see, [routing.md](routing.md), "Images"); image content for HTTP brains and generation are not.
- Plugins for layers that a brain grows.
- Discovery that refreshes when Omarchy's files change.
- The router served as an OpenAI-compatible endpoint, so other tools use omabrain's routing (claude-code-router, Swobu).
- Hooks with Claude Code's payloads, so the owner's existing hooks work (crush, Codex). `PreToolUse` is built (#160, [safety.md](safety.md), "Hooks"); the other events and project settings are not.
- `/redo`, and a dialect override list (`dialect.toml`).
- A keep-alive for the live claude process during long tool runs (crush).
