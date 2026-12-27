# Standards

omabrain follows the open standards and the common conventions of coding agents. A file written for another harness should work in omabrain unchanged. omabrain departs from a standard only when the standard conflicts with what omabrain is. Each departure is listed at the end of this page with its reason.

The sources were read on 2026-12-17: [agents.md](https://agents.md), the [Agent Skills specification](https://agentskills.io/specification) with its [client integration guide](https://agentskills.io/client-implementation/adding-skills-support.md), and the [Agent Client Protocol introduction](https://agentclientprotocol.com).

## AGENTS.md

omabrain reads instructions from AGENTS.md files (`layer.LoadInstructions`, `internal/layer/instructions.go`).

- **Project files.** omabrain reads one file from every folder from the repository root down to the working folder. The root is the nearest folder, from the working folder upward, that holds a `.git` (a folder, or a file in a worktree). With no `.git`, the chain starts at the home folder when the working folder is inside it, and is the working folder alone otherwise, so a stray file high in the tree is never read. The nearest file takes precedence, as agents.md specifies: the files are ordered from general to near, the preamble says that the later file wins, and what you type in the current turn overrides every file.
- **Global files.** omabrain reads `~/.agents/AGENTS.md`, then `~/.claude/CLAUDE.md`. Omarchy's `omarchy agent instructions` links each harness's global instructions to `~/.agents/AGENTS.md`. The owner's global rules live in `~/.claude/CLAUDE.md`. A file that resolves (through links) to one already read is read once.
- **Vault manual.** When `OBSIDIAN_VAULT_PATH` is set (Claude Code's convention; the owner sets it in `~/.claude/settings.json`) and the folder it names holds a `_CLAUDE.md`, that manual is read first, before the global files: it is the operating manual of the owner's Obsidian second brain, and it governs every note an agent writes to the vault. A variable that names no manual gives a warning and adds nothing.
- **CLAUDE.md fallback.** In a folder with no AGENTS.md, omabrain reads CLAUDE.md. Many of the owner's repos have one.
- **CLAUDE.local.md.** In each folder of the chain, omabrain also reads `CLAUDE.local.md` after that folder's main file (AGENTS.md or the CLAUDE.md fallback). It is Claude Code's private, uncommitted per-project file, and the owner's hub repo uses one. There is no global `CLAUDE.local.md`. No other names are read: not `.claude/CLAUDE.md`, which other harnesses read and agents.md does not mention.
- **Imports.** A line that holds only `@path` is replaced by the text of that file, as Claude Code does. A relative path is relative to the importing file, `~` is the home folder, and imports nest to five levels (`layer.MaxImportDepth`). A line that is not alone (`see @x for more`) is not an import, and neither is one inside a fenced code block. A missing file, a folder, an import past the depth limit or a loop gives a warning, and the line stays as written. A file already in the result is not included twice. agents.md defines no import syntax.
- **Comments.** HTML comments (`<!-- ... -->`) are dropped outside code blocks, so the stub that Omarchy writes in `~/.agents/AGENTS.md` costs nothing. A file with no text left is listed as read and adds nothing to the prompt.
- **Shape.** The text for the prompt is one preamble, then each file inside `<instructions file="/abs/path">`, and each import inside `<imported file="/abs/path">`, so the brain and a reader can see where each part came from. `Instructions.Files` lists every file read, with its origin (global, project, import), and `Instructions.Warnings` lists the problems.

omabrain adds the instructions to the system prompt (see "The system prompt" below). The instructions stay in the prompt through compaction.

## Agent Skills

omabrain implements the Agent Skills specification in full (`layer.LoadSkills`, `internal/layer/skills.go`).

- **Format.** A skill is a folder with a `SKILL.md`: YAML frontmatter, then Markdown. `name` and `description` are required. omabrain reads `license`, `compatibility`, and `metadata`, and ignores `allowed-tools`, because omabrain has no permission system.
- **Folders.** Each skills folder is scanned one level deep: a subfolder, or a link to one, that holds a file named exactly `SKILL.md` is a skill. Links are followed. Hidden folders (`.trash`) and `node_modules` are skipped. A skill nested deeper is not found, as in Claude Code: `~/.claude/skills/synced/<id>/<skill>` holds skills that Claude's own apps sync, and they are not the owner's.
- **Where.** In the project: `.agents/skills/` then `.claude/skills/` in every folder from the repository root down to the working folder (the same chain as the instructions; the guide suggests ancestors up to the git root for monorepos). For the user: `~/.agents/skills/` then `~/.claude/skills/`. The nearest folder wins over a farther one, `.agents` over `.claude` in the same folder, and a project skill over a user skill. The skill that loses gets a warning, except when it is the same file or has the same text (the owner has copies in both user folders).
- **Plugins.** The skills of Claude Code plugins load too, named `<plugin>:<skill>` (`/pstack:poteto-mode`; the plugin is the part of its key before `@`). omabrain reads `~/.claude/plugins/installed_plugins.json` and the `enabledPlugins` of `~/.claude/settings.json`, then of `.claude/settings.json` and `.claude/settings.local.json` in each folder of the project chain (the nearest file that names a plugin wins, and a plugin no file names is not loaded), and scans `<installPath>/skills/` as any skills folder. An install with scope `project` or `local` loads only in the project it names. The prefix makes a plugin skill never meet a folder skill of the same name. The name rules are checked on the skill's own name, not the prefixed one. A missing or unreadable file, or one of another shape, is skipped with no warning: the plugins are Claude Code's, and the person has nothing to fix here. omabrain writes none of these files. Not read: a plugin's `plugin.json` (a `skills` path of another place), its `commands/` and `agents/`, and a marketplace not installed.
- **Parsing.** omabrain is lenient. A name that does not match its folder (a folder `<prefix>-<name>` matches, see [Where omabrain departs](#where-omabrain-departs)), is longer than 64 characters or breaks the character rules, a description over 1024 characters, and a `compatibility` over 500 characters each give a warning, and the skill loads. A skill with no `name` takes its folder's name. A skill is skipped, with a warning, when its description is missing or empty, when the frontmatter is missing or has no closing `---`, or when the YAML cannot be parsed. A plain value with an unquoted colon (`description: Use when: asked`), which YAML refuses and other harnesses accept, is retried with such values quoted. A number or a boolean value is read as text. Descriptions have their white space made one space.
- **Catalog.** omabrain puts each skill's `name`, `description`, and the absolute path of its `SKILL.md` (as found, links not resolved) in the system prompt, ordered by name, after one sentence that tells the brain to `read` a `SKILL.md` when a request needs it (`Catalog.Render`). With no skill to show, nothing is added. Measured 2026-12-17 on the owner's machine (75 skills): 23,685 bytes with every skill, about 5,900 tokens (bytes divided by four); with the user-only skills left out (below), 17,517 bytes for the 43 left. Plugin skills add 2 shown skills (704 bytes, about 176 tokens) to that, so they list their descriptions like the rest (see [layers.md](layers.md) for how to keep the catalog small).
- **User-only skills.** A skill whose frontmatter has `disable-model-invocation: true` (Claude Code's field; YAML true, or the text `true` in any case) is left out of the catalog, so the brain never sees it, and still runs when you type `/name`. 32 of the owner's 75 skills carry it. The Agent Skills specification has no such field; its guide allows a client to filter the catalog. Claude Code's `user-invocable: false` (the opposite: hidden from `/`) is not read.
- **Activation.** The brain activates a skill with a `read` action on its `SKILL.md`. You activate a skill by typing `/skill-name request` in the terminal, or `--skill NAME` with `-p`: the first message of that turn then carries the skill's folder and the full text of its `SKILL.md`, before `# Request`, so the brain can read the skill's `scripts/`, `references/`, and `assets/` when it needs them. A skill run by name has no request text of its own when you type only `/name`: the request is then "Follow the skill NAME." The next turn of the task sees the line `/name request` in its record, not the skill text; the brain reads the `SKILL.md` again if it needs it.
- **Compaction.** The text of an active skill is never compacted away.

## Agent definitions

Reusable routed-child definitions (`layer.LoadAgents`) are Markdown files with YAML frontmatter followed by system instructions. Global roots are `~/.agents/agents/` and `~/.claude/agents/`; project roots are `.agents/agents/` and `.claude/agents/` at every folder from the repository root to the working folder. Project definitions override global ones, nearer folders override farther ones, and `.agents/agents/` wins in one folder. Files are scanned one level deep in filename order; the first valid file of a duplicate name in one folder wins.

`name` and `description` are required (the filename supplies a missing name); the body must not be empty. Optional `role` must name an existing router role, `brain` an existing brain, `effort` one of the defined effort levels, `model` a string (`inherit`, Claude Code's default, means no pin; without a `brain` the model applies only when the router picks a brain that lists it, otherwise it is dropped; a model no brain lists is a warning when the child starts, not a skipped file), `prompt` `full` (the default) or `lean`, in any case (the child gets the protocol and the body only, so the body must tell it to answer; see [data-model.md](data-model.md)), and `step_limit` an integer from 1 through the turn limit (`act.MaxRounds`, 500). Invalid files are skipped with a warning; unknown role and brain names are reported when the definition is selected. Only the name, description, and path go in the parent system catalog. The body and settings are applied to the selected child only.

## The system prompt

For each turn, the system text is `act.System` (the action protocol), then the instructions text, skill catalog and agent catalog, each only when it has text, built for the working folder (`layer.Composer`, `internal/layer/prompt.go`).

- **Stable.** A live claude process restarts when its system text changes, so the text is built once per working folder and kept. At the start of a turn, omabrain stats what the text came from and builds it again only when the folder is another one (`cd`; the terminal also builds it at once, so the folder's skills and agents are known to `/name`) or one of them changed: each file read, each name an instruction file could have (AGENTS.md, CLAUDE.md and CLAUDE.local.md in each folder of the chain, and the two global files), each skills and agent folder, and each skill or agent Markdown file in them, a skipped one too. A change is a different modification time or size, or a file that appeared or went away. A file that changes in the middle of a turn waits for the next turn.
- **Load problems.** A file that cannot be read, a bad import and a skipped or odd skill are warnings. They print once as a notice in the terminal (the same warning is not printed again after a rebuild) or on stderr with `-p`, and never fail a turn. A working folder that is not a folder gives the base text alone, with a warning.
- **Size.** `/context` in the terminal and `omabrain --context` print the instruction files read, the skill count (found, in the catalog, user-only), the size of the text in bytes and the estimate in tokens (bytes divided by four), and the warnings. Measured 2026-12-17, for `~/github/omabrain` on the owner's machine: 39,852 bytes, about 9,963 tokens (the protocol text 2,067, the four instruction files 20,264, the catalog 17,517), built in under 10 ms.

## Commands and mentions

omabrain uses the line syntax that other harnesses use.

| Syntax | Meaning |
|---|---|
| `/name` | An omabrain command, such as `/clear`, a role or brain, or a skill. See [terminal.md](terminal.md). |
| `/effort LEVEL` | The effort of the session, from the next request; `/effort default` undoes it. It is omabrain's own. |
| `/effort LEVEL text` | The request at that effort. It is omabrain's own, for one request. |
| `@path` | Attaches the file or folder at `path` to the turn |

A shell-like terminal needs one more rule, because `/` also starts an absolute path. A line is a command only when its first word is `/name`, with no other `/`, and `name` is a known command, role, brain or skill. Every other line goes to the dialect layer. So `/clear` is a command, and `/usr/bin/ls` runs as a shell command. A first word `/name` that is none of those, and is no file or folder that exists, is a mistyped command: omabrain prints `unknown command /name (see /help)` and asks no brain ([layers.md](layers.md)). A path is not a mistake: `/tmp is full` (a folder that exists) and `/etc/hosts has a typo` (more than one part) are requests.

The dialect also reads a paste: a line with a newline whose first word is a program is a request unless it starts with `!`, and a long sentence (12 or more words, 3 or more function words) is a request even with quotes, brackets or `=` in it (flags and operators still mean shell). The terminal's route marker, `queueable` and the slash parser all use `layer.Classify`, so they agree; the history only stores the raw line ([layers.md](layers.md)).

## Model Context Protocol

omabrain is an MCP client for stdio and HTTP servers.

- **Configuration.** omabrain reads the `mcpServers` object of `.mcp.json` in the project, and of `~/.config/omabrain/mcp.json` for the user. Both use the format that Claude Code and other harnesses use.
- **Tools.** An MCP tool reaches the brain as an action: `{"kind": "mcp", "server": "...", "tool": "...", "args": {...}}`. The catalog lists each server's tools.
- **Order.** MCP support comes after the first working slice. It is not part of the core loop.

## Headless mode

omabrain runs one prompt without the terminal, as `claude -p` and `codex exec` do.

```
omabrain -p "add a --verbose flag" --output-format text
omabrain -p /brains
```

A request that starts with `/` is read as the terminal reads it: a command of omabrain prints its output, and `/NAME`, `/skill-name` and `/effort` work ([terminal.md](terminal.md#-lines-with--p)).

`--output-format` takes `text`, `json`, or `stream-json`. Scripts, scheduled jobs, and other agents can then use omabrain.

The first slice has `text` and `json`; `stream-json` is refused with a message. It also has `--effort` (to whichever brain answers; a level not on the scale is exit code 2), `--model` (to a pinned brain, or one that lists the model), `--brain NAME` (pins a role or a brain; an unknown name is exit code 2), `--root DIR` with `--allow-read PATH` (repeatable) (confines the turn to a folder, which is also its working folder; edit, write, read and search refuse a path outside it, and run cannot write outside it; `--root` needs `-p`, and `--allow-read` needs `--root`: both exit code 2; [tool-loop.md](tool-loop.md), "Confined turns"), `--skill NAME` (runs the request with that skill, user-only ones too; an unknown name is exit code 2, and so is `--skill` without `-p`) and `--context` (prints what `/context` prints and exits, with no brain call). Load warnings go to stderr before the turn. `json` adds `brain`, the brain of the last answer. Text output prints each round's `say`, then one short line per action with its result (`run` also shows the last 8 lines of its output, after a line that counts the others). `json` prints one object at the end: `say` (the last one), `stop`, `rounds` (each with `say`, `actions`, and `repairs`), `model`, `tokens_in`, `tokens_out`, `cost_usd`, and `error` when the turn failed. The exit code is 0 when the brain finished, 1 when the turn failed (a stop by the loop guard too) or hit the round limit, and 2 for a bad command line.

## Agent Client Protocol

The Agent Client Protocol lets an editor drive a coding agent, through JSON-RPC over stdio. omabrain may later serve ACP, so that editors can use it as their agent. ACP would then be the answer to "other front ends" in [open-questions.md](open-questions.md). Only the protocol's introduction was read. Its file system and terminal methods need reading before a design.

## Where omabrain departs

| Convention | omabrain | Reason |
|---|---|---|
| Agent CLIs run their own tools | The `copilot` profile runs with its tools off, as a model transport; native brains run their own under omabrain's approval | With tools off omabrain is the only actor, so the task record stays true. See [brains.md](brains.md). |
| Native tool calling per provider | One JSON action protocol | One parser, and a task can move between brains. See [tool-loop.md](tool-loop.md). |
| Permission modes and approval prompts | None. Guards never ask; Claude Code `PreToolUse` hooks can block a call. | Full access is the design. See [safety.md](safety.md). |
| Only harness-neutral global files | Also reads `~/.claude/CLAUDE.md` | The owner's global rules live there. Moving them would change what every other harness reads. |
| AGENTS.md alone in a folder | Also reads CLAUDE.md when there is no AGENTS.md, and `CLAUDE.local.md` after either | The owner's repos use both; `CLAUDE.local.md` holds the private per-project notes that the owner's hub repo points to. |
| A skill's `name` is its folder's name (Agent Skills) | A folder `<prefix>-<name>` matches too, with no warning | Skill managers (skillpack) install a skill that way, and Claude Code accepts it. Any other mismatch is still a warning. |
| Every skill is in the catalog (the specification has no field to hide one) | `disable-model-invocation: true` hides a skill from the catalog; `/name` still runs it | Claude Code's field, which the owner's skills already carry. It cuts the catalog by 26 %, about 6,000 bytes. |
| A trust check before project skills load, from the Agent Skills guide | No trust check | A trust prompt is an approval. A malicious skill in a cloned repo is an accepted risk, covered by undo. |
| Full-screen interface with its own input box | Shell-like, inline | See [terminal.md](terminal.md). |
