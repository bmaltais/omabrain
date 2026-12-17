# Standards

omabrain follows the open standards and the common conventions of coding agents. A file written for another harness should work in omabrain unchanged. omabrain departs from a standard only when the standard conflicts with what omabrain is. Each departure is listed at the end of this page with its reason.

The sources were read on 2026-12-17: [agents.md](https://agents.md), the [Agent Skills specification](https://agentskills.io/specification) with its [client integration guide](https://agentskills.io/client-implementation/adding-skills-support.md), and the [Agent Client Protocol introduction](https://agentclientprotocol.com).

## AGENTS.md

omabrain reads instructions from AGENTS.md files (`layer.LoadInstructions`, `internal/layer/instructions.go`).

- **Project files.** omabrain reads one file from every folder from the repository root down to the working folder. The root is the nearest folder, from the working folder upward, that holds a `.git` (a folder, or a file in a worktree). With no `.git`, the chain starts at the home folder when the working folder is inside it, and is the working folder alone otherwise, so a stray file high in the tree is never read. The nearest file takes precedence, as agents.md specifies: the files are ordered from general to near, the preamble says that the later file wins, and what you type in the current turn overrides every file.
- **Global files.** omabrain reads `~/.agents/AGENTS.md`, then `~/.claude/CLAUDE.md`. Omarchy's `omarchy agent instructions` links each harness's global instructions to `~/.agents/AGENTS.md`. The owner's global rules live in `~/.claude/CLAUDE.md`. A file that resolves (through links) to one already read is read once.
- **CLAUDE.md fallback.** In a folder with no AGENTS.md, omabrain reads CLAUDE.md. Many of the owner's repos have one. Only these two names are read: not `.claude/CLAUDE.md` or `CLAUDE.local.md`, which other harnesses read and agents.md does not mention.
- **Imports.** A line that holds only `@path` is replaced by the text of that file, as Claude Code does. A relative path is relative to the importing file, `~` is the home folder, and imports nest to five levels (`layer.MaxImportDepth`). A line that is not alone (`see @x for more`) is not an import, and neither is one inside a fenced code block. A missing file, a folder, an import past the depth limit or a loop gives a warning, and the line stays as written. A file already in the result is not included twice. agents.md defines no import syntax.
- **Comments.** HTML comments (`<!-- ... -->`) are dropped outside code blocks, so the stub that Omarchy writes in `~/.agents/AGENTS.md` costs nothing. A file with no text left is listed as read and adds nothing to the prompt.
- **Shape.** The text for the prompt is one preamble, then each file inside `<instructions file="/abs/path">`, and each import inside `<imported file="/abs/path">`, so the brain and a reader can see where each part came from. `Instructions.Files` lists every file read, with its origin (global, project, import), and `Instructions.Warnings` lists the problems.

omabrain adds the instructions to the system prompt. The instructions stay in the prompt through compaction.

## Agent Skills

omabrain implements the Agent Skills specification in full (`layer.LoadSkills`, `internal/layer/skills.go`).

- **Format.** A skill is a folder with a `SKILL.md`: YAML frontmatter, then Markdown. `name` and `description` are required. omabrain reads `license`, `compatibility`, and `metadata`, and ignores `allowed-tools`, because omabrain has no permission system.
- **Folders.** Each skills folder is scanned one level deep: a subfolder, or a link to one, that holds a file named exactly `SKILL.md` is a skill. Links are followed. Hidden folders (`.trash`) and `node_modules` are skipped. A skill nested deeper is not found, as in Claude Code: `~/.claude/skills/synced/<id>/<skill>` holds skills that Claude's own apps sync, and they are not the owner's.
- **Where.** In the project: `.agents/skills/` then `.claude/skills/` in every folder from the repository root down to the working folder (the same chain as the instructions; the guide suggests ancestors up to the git root for monorepos). For the user: `~/.agents/skills/` then `~/.claude/skills/`. The nearest folder wins over a farther one, `.agents` over `.claude` in the same folder, and a project skill over a user skill. The skill that loses gets a warning, except when it is the same file or has the same text (the owner has copies in both user folders).
- **Parsing.** omabrain is lenient. A name that does not match its folder, is longer than 64 characters or breaks the character rules, a description over 1024 characters, and a `compatibility` over 500 characters each give a warning, and the skill loads. A skill with no `name` takes its folder's name. A skill is skipped, with a warning, when its description is missing or empty, when the frontmatter is missing or has no closing `---`, or when the YAML cannot be parsed. A plain value with an unquoted colon (`description: Use when: asked`), which YAML refuses and other harnesses accept, is retried with such values quoted. A number or a boolean value is read as text. Descriptions have their white space made one space.
- **Catalog.** At start, omabrain puts each skill's `name`, `description`, and the absolute path of its `SKILL.md` (as found, links not resolved) in the system prompt, ordered by name, after one sentence that tells the brain to `read` a `SKILL.md` when a request needs it (`Catalog.Render`). With no skill, nothing is added. Measured 2026-12-17 on the owner's machine (75 skills): 23,685 bytes, about 5,900 tokens (bytes divided by four), 79 tokens for a skill. The descriptions are 76 % of it, and half of them are longer than 168 bytes. See [layers.md](layers.md) for how to keep it small.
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
