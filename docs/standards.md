# Standards

omabrain follows the open standards and the common conventions of coding agents. A file written for another harness should work in omabrain unchanged. omabrain departs from a standard only when the standard conflicts with what omabrain is. Each departure is listed at the end of this page with its reason.

The sources were read on 2026-12-17: [agents.md](https://agents.md), the [Agent Skills specification](https://agentskills.io/specification) with its [client integration guide](https://agentskills.io/client-implementation/adding-skills-support.md), and the [Agent Client Protocol introduction](https://agentclientprotocol.com).

## AGENTS.md

omabrain reads instructions from AGENTS.md files.

- **Project files.** omabrain reads every AGENTS.md from the working folder up to the repository root. The nearest file takes precedence, as agents.md specifies. What you type in the current turn overrides every file.
- **Global files.** omabrain reads `~/.agents/AGENTS.md`, then `~/.claude/CLAUDE.md`. Omarchy's `omarchy agent instructions` links each harness's global instructions to `~/.agents/AGENTS.md`. The owner's global rules live in `~/.claude/CLAUDE.md`. When both files resolve to the same file, omabrain reads it once.
- **CLAUDE.md fallback.** In a folder with no AGENTS.md, omabrain reads CLAUDE.md. Many of the owner's repos have one.
- **Imports.** omabrain resolves a line of the form `@path` in these files, as Claude Code does. The owner's files use imports. agents.md defines no import syntax.

omabrain adds the instructions to the system prompt. The instructions stay in the prompt through compaction.

## Agent Skills

omabrain implements the Agent Skills specification in full.

- **Format.** A skill is a folder with a `SKILL.md`: YAML frontmatter, then Markdown. `name` and `description` are required. omabrain reads `license`, `compatibility`, and `metadata`, and ignores `allowed-tools`, because omabrain has no permission system.
- **Folders.** omabrain scans `.agents/skills/` and `.claude/skills/` in the project, then `~/.agents/skills/` and `~/.claude/skills/` for the user. A project skill overrides a user skill of the same name, and omabrain logs a warning.
- **Parsing.** omabrain is lenient. A name that does not match its folder, or that is too long, gets a warning. A skill with a missing or empty `description` is skipped.
- **Catalog.** At start, omabrain puts each skill's `name`, `description`, and location in the system prompt. A skill's catalog entry costs about 100 tokens.
- **Activation.** The brain activates a skill with a `read` action on its `SKILL.md`. You activate a skill by typing `/skill-name`. The brain reads the files in `scripts/`, `references/`, and `assets/` only when it needs them.
- **Compaction.** The text of an active skill is never compacted away.

## Commands and mentions

omabrain uses the line syntax that other harnesses use.

| Syntax | Meaning |
|---|---|
| `/name` | An omabrain command, such as `/clear`, or a skill. See [terminal.md](terminal.md). |
| `@path` | Attaches the file or folder at `path` to the turn |

A shell-like terminal needs one more rule, because `/` also starts an absolute path. A line is a command only when its first word is `/name`, with no other `/`, and `name` is a known command or skill. Every other line goes to the dialect layer. So `/clear` is a command, and `/usr/bin/ls` runs as a shell command.

## Model Context Protocol

omabrain is an MCP client for stdio and HTTP servers.

- **Configuration.** omabrain reads the `mcpServers` object of `.mcp.json` in the project, and of `~/.config/omabrain/mcp.json` for the user. Both use the format that Claude Code and other harnesses use.
- **Tools.** An MCP tool reaches the brain as an action: `{"kind": "mcp", "server": "...", "tool": "...", "args": {...}}`. The catalog lists each server's tools.
- **Order.** MCP support comes after the first working slice. It is not part of the core loop.

## Headless mode

omabrain runs one prompt without the terminal, as `claude -p` and `codex exec` do.

```
omabrain -p "add a --verbose flag" --output-format text
```

`--output-format` takes `text`, `json`, or `stream-json`. Scripts, scheduled jobs, and other agents can then use omabrain.

The first slice has `text` and `json`; `stream-json` is refused with a message. It also has `--effort` (to whichever brain answers), `--model` (to a pinned brain, or one that lists the model) and `--brain NAME` (pins a role or a brain; an unknown name is exit code 2). `json` adds `brain`, the brain of the last answer. Text output prints each round's `say`, then one short line per action with its result (`run` also shows the first 10 lines of its output). `json` prints one object at the end: `say` (the last one), `stop`, `rounds` (each with `say`, `actions`, and `repairs`), `model`, `tokens_in`, `tokens_out`, `cost_usd`, and `error` when the turn failed. The exit code is 0 when the brain finished, 1 when the turn failed or hit the round limit, and 2 for a bad command line.

## Agent Client Protocol

The Agent Client Protocol lets an editor drive a coding agent, through JSON-RPC over stdio. omabrain may later serve ACP, so that editors can use it as their agent. ACP would then be the answer to "other front ends" in [open-questions.md](open-questions.md). Only the protocol's introduction was read. Its file system and terminal methods need reading before a design.

## Where omabrain departs

| Convention | omabrain | Reason |
|---|---|---|
| Agent CLIs run their own tools | Tools off, used as model transports | omabrain is the only actor, so the task record stays true. See [brains.md](brains.md). |
| Native tool calling per provider | One JSON action protocol | One parser, and a task can move between brains. See [tool-loop.md](tool-loop.md). |
| Permission modes and approval prompts | None. Three guards never ask. | Full access is the design. See [safety.md](safety.md). |
| Only harness-neutral global files | Also reads `~/.claude/CLAUDE.md` | The owner's global rules live there. Moving them would change what every other harness reads. |
| A trust check before project skills load, from the Agent Skills guide | No trust check | A trust prompt is an approval. A malicious skill in a cloned repo is an accepted risk, covered by undo. |
| Full-screen interface with its own input box | Shell-like, inline | See [terminal.md](terminal.md). |
