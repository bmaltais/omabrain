# Architecture

## One process, one binary

omabrain is one Go program, `omabrain`. It holds the API keys, the task records, the outcome log, and the layers. It starts the agent CLIs as child processes and calls HTTP models directly. It runs your commands itself, as your user.

The models never touch the machine. Each one receives a prompt and returns an answer. Only omabrain acts. With one actor, the task record stays the single truth about what happened.

## The path of one turn

1. You type a line in the terminal.
2. The dialect layer checks the line. If the line is a shell command, omabrain runs it with no model and the turn ends.
3. The router picks a brain for the line's role and task type.
4. The composer builds the prompt. It adds the system text, the AGENTS.md instructions, the skill catalog and active skills, the memory facts, and the parts of the task record that this brain has not seen.
5. The brain answers with one JSON object: something to say, a list of actions, and whether it wants another round.
6. omabrain asks your `PreToolUse` hooks about each action, then runs what they let through.
7. If the brain asked for another round, the results go back to step 4.
8. When the turn ends, omabrain appends one line to the outcome log.

If a brain fails at step 5, the router picks the next brain and the turn continues from step 4. Built: `internal/blend` joins the parts. A `blend.Set` holds the brains of a session; each turn gets a chooser from it, and the loop in `internal/act` asks the chooser for a brain, falls back, and tells it how each brain did. The chooser writes the outcome lines.

## Packages

| Package | Job |
|---|---|
| `cmd/omabrain` | The entry point and flags |
| `internal/brain` | The three transports and the stream parsers |
| `internal/discover` | Reads Omarchy's files and commands, and returns found brains |
| `internal/blend` | The brain set (found, declared and roles), the router as the loop's chooser, the outcome lines, and the `/brains` report |
| `internal/route` | Picks a brain from the outcome log. Pure functions only. |
| `internal/hook` | Loads, matches and runs Claude Code `PreToolUse` hooks |
| `internal/act` | The action protocol, the tools, the round loop, the task record and its compaction, and the loop guards |
| `internal/layer` | Skills, memory, dialect, and the system prompt (`layer.Composer`) |
| `internal/outcome` | The outcome log |
| `internal/gitfact` | What a turn left in a repository, read from git: the commits HEAD gained and the files left uncommitted |
| `internal/modelfact` | The effort scale and its mapping, the token estimate and the hint for a retired brain name: the facts the router and the layers use, standard library only |
| `internal/environ` | A few lines on the machine a turn runs on (OS, shell, date, git state, set variables), for the first message of a turn |
| `internal/transcript` | One JSON-lines file per turn: every call to a brain, what it was sent and what it answered |
| `internal/replay` | Replays a routing policy over the outcome log (`omabrain replay`). Pure. |
| `internal/retro` | Transcripts to a digest, and the check of the proposals (`omabrain retro`). Pure. See [retro.md](retro.md). |
| `internal/term` | The line editor and the inline output. See [terminal.md](terminal.md). |
| `internal/look` | What the terminal prints of a turn, drawn from data: blocks, notices, the footer, the git line. Pure. See [terminal-look.md](terminal-look.md). |
| `internal/demo` | The world of `omabrain --demo`: a fixture repository in a scratch home and two scripted in-process brains. See [terminal-look.md](terminal-look.md). |

An earlier version of this page proposed `internal/record`, `internal/compose` and `internal/guard`. They were never made: the task record and the loop guards are in `internal/act`, the prompt composer is `layer.Composer`.

## Tiers

`docs/tiers.json` is the tier map: each package belongs to one numbered tier, from 0 (plain facts) up to the entry points, and a package may import only a lower tier, or its own. It also lists the packages that are meant to stay pure and the imports they may not use. It is "tier", not "layer", because `internal/layer` and [layers.md](layers.md) already use "layer" for the smart layers.

`scripts/tiers` reads the real imports with one `go list` call, so no edge is written by hand:

```
go run ./scripts/tiers            # text report, and bin/tiers.html
go run ./scripts/tiers --check    # failures only; exit 1 on any
```

The report lists upward edges, same-tier edges, cycles, packages with no tier or in two tiers, config packages that do not exist, purity breaks, test-only upward edges, and a table of fan-in, blast radius (transitive importers), fan-out and lines per package, with junk-drawer names and heavy hubs flagged by stated rules. `bin/tiers.html` draws the graph by tier, with upward edges in red.

`--check` runs in `scripts/check.sh`, right after `go vet`, and fails on a cycle, an upward edge, a package with no tier, a purity break or a reach break.

A reach rule in `tiers.json` (`reach`: `from`, `to`, `why`) says that no package in `from` may depend on a package in `to`, directly or through other packages, by production imports. The report shows one shortest path per break (`internal/route -> x -> internal/brain`) with the rule's why. The first rule keeps `internal/route` and `internal/replay` from reaching `internal/brain`, which holds the gain of #154: the tiers alone allow it, because `route` (tier 2) importing `brain` (tier 1) is a downward edge.

Purity is checked on a package's direct imports only, not transitively: at package level every pure package reaches `os` through an internal package it uses for data (`outcome` writes and reads the log), so a transitive check could not pass without splitting data types from I/O in `outcome`, `act`, `brain` and `gitfact` (#156).

## Files on disk

omabrain follows the XDG base directories. A variable such as `XDG_STATE_HOME` that is not an absolute path is ignored, as the XDG specification says, and the default under the home folder is used (`blend.XDGDir`).

| Path | Contents |
|---|---|
| `~/.config/omabrain/brains.toml` | Brains you declare by hand. A declared brain wins over a found brain of the same name. |
| `~/.config/omabrain/roles.toml` | Roles, and the brain, model, and effort each one pins |
| `~/.claude/settings.json` | Claude Code's file, read and never written: the `PreToolUse` hooks omabrain runs ([safety.md](safety.md), "Hooks") |
| `~/.config/omabrain/mcp.json` | MCP servers for the user, in the common `mcpServers` format |
| `~/.config/omabrain/profiles/` | Your own agent CLI profiles, beside the shipped ones |
| `~/.local/state/omabrain/outcomes.jsonl` | The outcome log |
| `~/.local/state/omabrain/records/` | One task record per task |
| `~/.local/state/omabrain/memory.jsonl` | Memory facts |

Instructions, skills, and project MCP servers come from the standard places. See [standards.md](standards.md).
