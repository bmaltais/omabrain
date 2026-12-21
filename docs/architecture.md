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
6. omabrain checks each action against the never-do list, then runs it.
7. If the brain asked for another round, the results go back to step 4.
8. When the turn ends, omabrain appends one line to the outcome log.

If a brain fails at step 5, the router picks the next brain and the turn continues from step 4. Built: `internal/blend` joins the parts. A `blend.Set` holds the brains of a session; each turn gets a chooser from it, and the loop in `internal/act` asks the chooser for a brain, falls back, and tells it how each brain did. The chooser writes the outcome lines.

## Proposed packages

The package layout is a starting point. It changes when the code shows a better seam.

| Package | Job |
|---|---|
| `cmd/omabrain` | The entry point and flags |
| `internal/brain` | The three transports and the stream parsers |
| `internal/discover` | Reads Omarchy's files and commands, and returns found brains |
| `internal/blend` | The brain set (found, declared and roles), the router as the loop's chooser, the outcome lines, and the `/brains` report |
| `internal/route` | Picks a brain from the outcome log. Pure functions only. |
| `internal/record` | The task record, what each brain has seen, and compaction |
| `internal/compose` | Builds a prompt from the record and the layers. Pure functions only. |
| `internal/act` | The action protocol, the tools, and the round loop |
| `internal/layer` | Skills, memory, and dialect |
| `internal/guard` | Undo, the spending cap, and the never-do list |
| `internal/outcome` | The outcome log |
| `internal/replay` | Replays a routing policy over the outcome log (`omabrain replay`). Pure. |
| `internal/retro` | Transcripts to a digest, and the check of the proposals (`omabrain retro`). Pure. See [retro.md](retro.md). |
| `internal/term` | The line editor and the inline output. See [terminal.md](terminal.md). |
| `internal/look` | What the terminal prints of a turn, drawn from data: blocks, notices, the footer, the git line. Pure. See [terminal-look.md](terminal-look.md). |

## Files on disk

omabrain follows the XDG base directories. A variable such as `XDG_STATE_HOME` that is not an absolute path is ignored, as the XDG specification says, and the default under the home folder is used (`blend.XDGDir`).

| Path | Contents |
|---|---|
| `~/.config/omabrain/brains.toml` | Brains you declare by hand. A declared brain wins over a found brain of the same name. |
| `~/.config/omabrain/roles.toml` | Roles, and the brain, model, and effort each one pins |
| `~/.config/omabrain/never.toml` | The never-do list |
| `~/.config/omabrain/mcp.json` | MCP servers for the user, in the common `mcpServers` format |
| `~/.config/omabrain/profiles/` | Your own agent CLI profiles, beside the shipped ones |
| `~/.local/state/omabrain/outcomes.jsonl` | The outcome log |
| `~/.local/state/omabrain/records/` | One task record per task |
| `~/.local/state/omabrain/memory.jsonl` | Memory facts |

Instructions, skills, and project MCP servers come from the standard places. See [standards.md](standards.md).
