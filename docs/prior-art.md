# Prior art

Five research passes on 2026-12-17 compared omabrain with the projects closest to it. The full notes, with sources and what could not be verified, are in the owner's workbench at `omabrain/research/`: `cli-routers.md`, `coding-agents.md`, `routers.md`, `ai-shells.md`, and `infinitary.md`. Most facts come from READMEs, docs, and papers. Few projects were run.

## Where omabrain stands

No project found routes between models by measured outcomes of real work. Every coding agent studied chooses its model by hand: per session, per mode, per agent, or per role. That point, plus in-turn fallback and Omarchy's local and paired models, is omabrain's ground.

The strongest competitor is opencode. It has omabrain's shape (its own tool loop, many providers, local models, AGENTS.md, skills, ACP, undo) and a very large community. It lacks learned routing, fallback inside a turn, and CLI transports. It could add them, so omabrain's lead holds only if routing visibly works.

One result sets the limit of routing. In the Agent-as-a-Router preprint (arXiv 2606.22902), the strongest single model beat every router on its coding set (75 against 62.5). Routing saves cost and survives outages. It cannot add quality that the brains lack. So omabrain routes to a cheaper brain only where the log shows that brain passes.

## The projects

| Project | Shape | How it picks a model | Better than omabrain at | Falls short of omabrain at |
|---|---|---|---|---|
| opencode | Coding agent, own loop, many providers | By hand per agent or session | Maturity, providers, subagents, ACP, client and server | No learned routing, no in-turn fallback, no CLI transports |
| crush (Charm, Go) | Coding agent, own loop | By hand, plus a small model for side jobs | Context engineering: pruning stale tool results, loop and refusal guards | No learned routing |
| Codex CLI | Coding agent | By hand, per role for subagents | Safety without prompts: model auto-review of risky actions, protected paths | One provider family in practice |
| aider | Coding agent | By hand; architect and editor pair | The two-model pair (+3 to +4 points in its 2024 benchmark), repo map | Last release Aug 2025; no learning |
| goose | Coding agent | By hand; lead and worker mode removed | ACP, many extensions | No learning |
| polycode (Go) | Coding agent, own loop | Sends every prompt to every model, then a consensus | Consensus answers | Alpha; no learned routing; approvals on writes |
| Bernstein | Drives other agents | Epsilon-greedy bandit seeded from history | Closest learning router | Agents act with their tools on |
| Switchboard | Router in front of Claude Code, Codex, Ollama | Rules and a classifier, privacy-aware | A privacy floor that keeps sensitive turns local | Drives agents with their own tools |
| claude-code-router | Proxy for Claude Code | By scenario (background, thinking, long context) | Serves other clients as an endpoint | One client; scenario routes not verified in the current version |
| OpenRouter Auto Router | Hosted router | Its own model; sticks to one model per session | Cache stickiness | Not personal; no tool results |
| RouteLLM, Not Diamond | Trained routers | Prompt classifiers trained on preference data | Cold start | Static routers fell below random on unseen coding tasks (Agent-as-a-Router) |
| Infinitary (TypeScript, Electron, MIT) | Desktop studio: a first mate hands tasks to crewmates in their own git worktrees; results come back as cards | A tier computed from the task's shape through a table, then allowance bands across subscriptions; a hand-made table, with no outcome ledger (its docs say the owner cut it) | Delta handoff to reviewers, cache keep-alive, reviewer on another provider, per-use scorers that count costly errors, a limits ledger | Every crewmate runs with tools on (Claude at bypass permissions, Pi with its own bash and edit); isolation is a worktree and a prompt line; no local worker tier; its small decision models are hosted and keyed |
| Warp | AI terminal | By hand | A local classifier that tells a command from English while you type, shown live | Full-screen blocks; autodetection off by default |

## What the research changed in the roadmap

| Idea | From | Where it went |
|---|---|---|
| Recent shell lines, their exit codes and an output tail reach the brain; a failed shell line offers `? line`; the route shows in the prompt while typing | Butterfish, Lacy Shell, Warp | 1.5 |
| Prune stale tool results to one line when the record passes 60 % of the window; keep a verbatim tail | crush, goose | 1.4 |
| Loop guard and refusal retry, then fallback | crush | 1.6 |
| Protected paths in the never-do list; `/undo` returns the request to the prompt | Codex, opencode | 1.3 |
| A replay harness over the outcome log before the router changes | routers research | 2.2 |
| Thompson sampling over a Beta posterior, shrinkage from cell to brain, recency, a switch cost inside a task | ParetoBandit, Agent-as-a-Router, OpenRouter | 2.3 |
| Grades from later evidence: a later build passes, the change survives, no correction | Agent-as-a-Router, Bernstein | 2.4 |
| Cheap roles on local models: title, summary, commit message, continue-or-stop | plandex, aider, crush | 2.5 |
| A privacy floor | Switchboard | 2.8 |
| A repo map for small-window brains, measured against plain search | aider, plandex | 3.4 |
| Model auto-review of risky commands | Codex | 4.5 |
| A reviewer gets its whole assignment once, then only the commits and paths since its last read; a reviewer on another provider than the builder | Infinitary | Milestone 5, the chain loop |
| A no-tool look at 50 to 58 minutes keeps a 1-hour prompt cache warm while a fixer waits | Infinitary | Later (keep-alive), chain loop |
| Allowance bands (room, conserve, near-floor, unknown, credits), unknown never counted as zero | Infinitary | 2.3 |
| A decision use ships only if it is at least as right as the plain rule with no more confident-wrong answers; below a confidence floor it returns the plain rule | Infinitary | Milestone 4 |
| A failed worker's tree is saved on a hidden ref before a retry or hand-up; up and down moves read typed facts, not prose | Infinitary | 1.8, chain loop |
| Dated, append-only log of vendor terms as read; a check that every named limit says what it rests on | Infinitary | decisions.md, `scripts/check.sh` |
| Routed subagents, agent definitions as files, the architect and editor pair, opt-in consensus | opencode, crush, aider, polycode | Milestone 5 |
| The router served as an OpenAI-compatible endpoint; Claude-compatible hooks | claude-code-router, crush | Later |

## Rejected

- A trained prompt classifier as the router. Static routers broke on unseen coding tasks; routers that kept learning from verified outcomes held up.
- A model call to classify every typed line. Warp's local rules are fast and good enough.
- Warp's blocks interface. It needs a full-screen layout, which omabrain left on purpose.
- Infinitary's way of driving agents: tools on, Claude at bypass permissions, Pi in-process with the subscription's OAuth, and a model that reviews each call. omabrain's native brains run their own tools, but omabrain judges each permission request by a fixed rule, with no model ([safety.md](safety.md)). Its first mate persona, cards and multi-computer pairing do not fit a terminal.
