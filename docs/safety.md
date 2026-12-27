# Safety

omabrain runs with your user's full access, and it never asks for approval. The owner chose this on 2026-12-17. A turn that runs unattended can be confined to one folder ("A confined run"). The approvals and trust rules of tmk-os were the friction the owner disliked most.

## Guards that never ask

Each guard works without a prompt. A guard either undoes, counts, or blocks.

| Guard | What it does | State |
|---|---|---|
| Your hooks | omabrain runs your Claude Code `PreToolUse` hooks before a tool call, and a hook that blocks makes the call fail with its reason ([Hooks](#hooks)). | Built |
| Undo | A checkpoint before each task and `/undo` ([open-questions.md](open-questions.md)). Until it exists, git is the way back: committed work is safe, and uncommitted work is the person's to commit or stash before a large request. | Deferred (owner, 2026-12-17: git already gives an easy rollback; roadmap, "Later") |
| Spending cap | Past a daily cap, only free brains are used. Every call's cost is counted today, and nothing is capped. | Not built (roadmap 2.7) |
| Never-do list | `~/.config/omabrain/never.toml` lists command patterns that omabrain refuses to run. | Not built (roadmap, "Later"). Until it is, a hook is the way to block a command. |

The never-do list, when built, starts from the owner's working rules:
- deleting or moving anything under `/mnt/windows/models`;
- `rm -rf` of `/`, of `$HOME`, or of a whole home folder;
- `git push --force` to `main`;
- printing a file under `~/.config/omarchy/agent-local/` that ends in `.key`.

## Hooks

The `PreToolUse` hooks in `~/.claude/settings.json` guard every brain's tool calls, so a hook that blocks a command in Claude Code blocks it here, whichever model runs it (`internal/hook`, issue #160). The contract is Claude Code's ([its hooks reference](https://code.claude.com/docs/en/hooks)).

**Which settings.** The user's file only: a cloned repository's `.claude/settings.json` must not run commands on your machine without a trust step, which does not exist. The file is read once, when omabrain starts, so a change takes a restart. A missing file means no hooks, `disableAllHooks: true` turns them off, and a file that cannot be read as settings is a warning at the start, with no hook run.

**Which calls.**

- A brain that answers with actions: each `run`, `read`, `edit`, `write` and `search`, before it runs.
- A native brain: each call its CLI asks permission for. A call that asks none cannot be blocked: claude's reads and searches inside the folder and its read-only tools, and agy's web search, fetch and sub-agents ([Native brains](#native-brains)). copilot-native is not checked (its quota was spent on 2026-12-27): it may run commands it takes for read-only unasked, as grok did before its ask rule, so do not count on a hook there. The other calls of those CLIs are judged as they ask.
- omabrain's `subagent` action, and a child turn it routes for a CLI's own sub-agent call, run no `Agent` hook: the router picks the child's model, so there is nothing to judge. The child's own calls are judged. An `Agent` call claude runs itself is judged like any other.
- Shell lines you type yourself are not judged.

**What a hook is told.** Claude Code's payload on stdin: `session_id`, `transcript_path` (omabrain's transcript of the turn, not in Claude Code's format), `cwd` (where the call runs), `permission_mode` (always `bypassPermissions`: omabrain never asks), `hook_event_name`, `tool_name`, `tool_input`, `tool_use_id`, and `agent_id` with `agent_type` for a call of a child turn or of claude's own sub-agent. claude's calls keep their own names and input. The rest are put in Claude Code's words, with absolute file paths:

| omabrain action, or an ACP CLI's kind of call | `tool_name` and `tool_input` |
|---|---|
| `run`; execute | `Bash` `{command, timeout}` (timeout in milliseconds, when given) |
| `read` | `Read` `{file_path, offset, limit}` |
| `edit`; edit | `Edit` `{file_path, old_string, new_string}` (a patch is `new_string`, asked once for each file) |
| `write`; an edit that gives the whole file | `Write` `{file_path, content}` |
| `search` | `Grep` `{pattern, path}` |
| delete, move | `Edit` `{file_path}` for each path: Claude Code has no such tool, and a hook that guards a path must hear of it |
| fetch | `WebFetch`, the CLI's input |
| any other | the CLI's own tool name and input |

A hook runs as `sh -c command`, or as `command` with `args` when `args` is set, in the working folder, with omabrain's environment and `CLAUDE_PROJECT_DIR`. Its matcher and timeout (600 s by default) are read as Claude Code reads them: a matcher of plain names (`Edit`, `Edit|Write`) means exactly those tools, so `Edit` does not cover `NotebookEdit`, and any other is an unanchored regular expression. All matching hooks of a call run at once, the same handler once, and a block wins.

**What it answers.**

| Answer | The call |
|---|---|
| exit 2 | blocked; stderr is the reason |
| `permissionDecision: deny`, or the older `decision: block` | blocked, with its reason |
| `ask`, `defer` | blocked: omabrain has no prompt |
| `updatedInput` that changes the input | blocked, and the reason holds the input the hook wants: running the call as asked would be wrong |
| `allow`, or exit 0 with no decision | runs |
| another exit code, a timeout, a command that does not start, broken JSON | runs, with a notice to you; blocked when the handler says `"onFailure": "block"` |

The brain reads the whole reason (up to 10,000 characters): claude in the refusal itself, a brain that answers with actions in the action's result, and a CLI that speaks ACP, whose refusal carries no words, in the next round.

**Left out, with a warning at the start:** a handler with `if`, of another type than `command`, or `async`, and a matcher Go cannot read as a regular expression (a lookahead).

**Known limits.**

- Only `PreToolUse`. `continue: false` and `additionalContext` in an answer are not read.
- A hook guards against mistakes, not against a brain that means to get round it: a shell command can be written in many ways.
- **No hook runs in a confined turn** (`--root`), nor in its child turns. A hook runs with your rights and in the working folder, which a confined worker can write to, so one that runs anything from there (`git` in the repository, a script under `$CLAUDE_PROJECT_DIR`) would run what the worker left, outside the sandbox. The sandbox is the guard there.

## A confined run

The full access above is for the owner's own turns. An unattended turn, such as a bench or a worker of the chain, starts with `omabrain -p ... --root DIR` and works in the folder `DIR` (a worktree of its own). The aim is a worker model that may be confused, or hostile, and that must not change anything outside `DIR`, a scratch `TMPDIR` of the turn and the Go build cache, must not read the owner's home folder, and must not act on the owner's session. `NewConfine` refuses a `DIR` that is `/`, the home folder, or a folder that holds the home folder.

| Action | Under `--root DIR` |
|---|---|
| `edit`, `write` | Refused when the path, after symlinks, `..` and absolute paths, is outside `DIR`. The change goes through an `os.Root` of `DIR`, so a folder swapped for a link after the check cannot redirect it. |
| `read`, `search` | Refused outside `DIR`, except the paths given with `--allow-read PATH` (repeatable; a folder or a file). `search` looks at the path as it was judged. |
| `run` | Starts in `DIR` (or a `cwd` inside it), in bubblewrap. If bubblewrap is missing or cannot start, `run` is refused. |

A refusal is a failed action, `outside the work root DIR: refused (PATH)`: the brain sees it and goes on, the person sees it in the action line, and the transcript's start line holds `root` and `allow_read` (the refusal is in the results the next call sends). omabrain prints the confinement on its first line.

What the sandbox of `run` does:

- The whole file system is read-only, at the same paths, except `DIR`, the scratch folder (`TMPDIR`) and the worker's own Go build cache (`$XDG_CACHE_HOME/omabrain/worker-gocache`, mode 0700, not the owner's `GOCACHE`). A mode, a time, a rename or a hard link outside fails too.
- `/tmp`, `/run` and the home folder are empty and read-only. Connecting to a unix socket needs no write access, and the owner's session lives in them: X11, tmux, ssh-agent, the session and system buses, the compositor, the Docker daemon in `/tmp` and `/run`; the terminal host's and the drive's control sockets and a browser's singleton sockets in the home folder, which also holds the owner's keys. Bound back into the home folder, and only these: `DIR` (it may be under it), the worker's Go build cache (writable), the Go module cache and the Go toolchain (read-only; mise keeps the toolchain in the home folder), the `--allow-read` paths (read-only), and, when `DIR` is a linked git worktree, the main repository's git folder (read-only, so that `git status` works; the commit still fails). Read-only binds are mounted first, so a writable path inside one (an `--allow-read` folder that holds `DIR`) stays writable. The git folder is bound only when `DIR/.git` has git's own shape for a linked worktree: a regular file naming `<common>/worktrees/<name>` outside `DIR`, whose `gitdir` back-link names `DIR/.git` and whose `commondir` is `<common>`, with `<common>` holding a git folder's `HEAD`, `objects` and `refs` and not holding the home folder, `/run` or `/tmp`. Any other `.git` file (a worker can write one) binds nothing, and git finds no repository in the sandbox; so does a submodule's. What the sandbox could not read of the owner's git config is passed as `GIT_AUTHOR_*` and `GIT_COMMITTER_*`, read by omabrain before the worker starts, so a commit in `DIR` has the owner's name. No other folder on this machine holds a unix socket (`/var`, `/srv`, `/opt` and `/mnt` have none).
- The network namespace has no interface, which also closes abstract unix sockets (X11's too). `GOPROXY=off`: a module that is not in the cache fails at once.
- Its own process, IPC and session namespaces. `/proc` shows only its processes, `kill` reaches nothing else, nothing outlives the run (`--die-with-parent`, and the namespace ends with its first process), and there is no controlling terminal, so `/dev/tty` cannot be opened and TIOCSTI cannot push keys into the owner's terminal.
- The environment is a list, not what omabrain had: `PATH`, `HOME`, `USER`, `LOGNAME`, `SHELL`, `TERM`, `TZ`, `LANG*`, `LC_*`, the Go (`GOCACHE`, the worker's own, and `GOMODCACHE` named, because the Go config in the home folder is hidden), Cargo and XDG folder variables, and a `TMPDIR` of the turn. The session variables (`DBUS_SESSION_BUS_ADDRESS`, `SSH_AUTH_SOCK`, `DISPLAY`, `WAYLAND_DISPLAY`, `XAUTHORITY`, `HYPRLAND_INSTANCE_SIGNATURE`, `TMUX`, `XDG_RUNTIME_DIR`) and the keys of the brains are not in it.

The git line after the turn is git's own account of `DIR`, and the worker can plant a `core.fsmonitor`, a hook or a filter in its `.git`. omabrain's git calls run in the same sandbox, read-only, with the same environment list (`bwrap --clearenv`), so the keys of the brains are not in what a planted hook sees; with no sandbox there is no git line.

What the worker leaves in `DIR` is not trusted by the next run that reuses the folder. Besides `.git` (above): an instruction file in `DIR` (`AGENTS.md`, `CLAUDE.md`, `CLAUDE.local.md`) and every `@path` it imports, at any depth, must resolve (symlinks followed) inside `DIR` or an `--allow-read` path, or it is skipped with a warning, so an import or a link cannot read a file of the owner's into the system prompt; a skill whose `SKILL.md` links out is skipped the same way. The owner's own instruction files (`~/.agents/AGENTS.md`, `~/.claude/CLAUDE.md`, a parent folder's) load as in an unconfined run, with their imports. `read` and `edit` refuse a FIFO or any other file that is not a regular one (opening a FIFO waits for a writer for ever), and `write` refuses to replace one.

What is not confined, by design:

- **Reads outside the home folder.** A `run` can read any file the owner can that is not in the home folder, `/tmp` or `/run`: `/etc`, `/mnt/windows`, other users' world-readable files, and the main repository's git folder of a linked worktree (config, history of every branch). `read` and `search` refuse outside `DIR`, but that is a guard against confusion, not a seal. The network is closed, so a secret read cannot be sent out from a `run`; it can still be printed into the transcript and the next prompt to the brain, which is a network.
- **The worker's Go build cache is writable.** A worker can poison it, and a later confined run would run that code, in the sandbox. It is not the owner's `GOCACHE`, so a poisoned entry never reaches the owner's own builds. The price is a cold cache for the first confined run, measured 2026-12-17 on this machine (12 cores): 3.5 s for `go test` of a one-file module, 8.7 s for compiling every package and test of omabrain (163 MB), then 0.5 s warm. The module cache is read-only, so it cannot be poisoned.
- **Unix sockets on disk elsewhere** than `/tmp`, `/run` and the home folder can still be connected to (none exists on this machine now). A socket under an `--allow-read` path is reachable too. No seccomp filter is installed.
- **A tool that lives in the home folder** (node from mise, `~/.cargo/bin`) is not there: the worker is made for Go projects.
- **`DIR` itself.** The worker changes it freely, including `.git`, so what it leaves there is untrusted: do not run its hooks or scripts outside the sandbox. A linked git worktree cannot commit: its `.git` is outside `DIR`.
- **Running outside the sandbox.** `edit`, `write`, `read` and `search` run in omabrain, not in bubblewrap; `search` runs `rg` there.

The reasons and the measurements are in [decisions.md](decisions.md), "worker confinement".

## Agent CLIs: transports or native brains

One exception, the native brains `copilot-native`, `grok-native`, `agy-native` and `claude-native` ("Native brains", below). For every other profile: omabrain stays the only actor: the CLI behind `copilot` is a model transport with every tool off (the `claude` and `grok` ones were removed: [brains.md](brains.md), "Removed"), and everything omabrain does goes through its own actions. The safety model rests on that, so the lock is checked, not trusted ([brains.md](brains.md), "Why the tools stay off"):

- every call is judged by its stream (a tool event, tools on the agent, or the person's skills or MCP servers fail it);
- each CLI version, lock and model gets a self-check, one question for each tool family, before its first use on that model; a call stopped after a tool event is a tool-use answer, not a down one;
- copilot runs in a home of its own in the call's folder, so the person's skills, MCP servers, hooks and plugins are not there to load (the native brains have homes of their own too, and their logins are copied in and back under a lock of ours);
- the CLI gets a clean environment: no key of ours, none of `GH_TOKEN`, `GITHUB_TOKEN`, `XAI_API_KEY`;
- the call's folder is private (0700), in the runtime folder or the cache folder and never in the shared `/tmp`, and the CLI's whole process group is killed at the end of the call, before its leader is reaped.

## Native brains

A profile with `mode = "native"` (`copilot-native`, `grok-native`, `agy-native` and `claude-native`, owner's decision 2026-12-17) lets its CLI use its own tools, in the working folder, and omabrain stops being the only actor on purpose: it is the one that approves. The rule is `brain.Approve`, a pure function with no model:

- every call is allowed and logged (action log, transcript, task record), except a delete or move of the working folder itself, and `switch_mode` (the CLI changing its own permission mode). Each is refused. Files anywhere are allowed (owner, 2026-12-18): the person starts omabrain in the hub and works on other projects from there;
- a path is resolved before the check (relative ones against the folder, the symlinks of the existing part followed), so a link to the folder is the folder. A multi-file patch's files are all read (the tool call's patch and the permission request together), since a request may name only the first. Every permission request, allowed or not, is told to the loop (`OnTool`) before it is answered, so the file about to change is hashed first;
- the CLI's home (memory, sessions, its agent file) is `$XDG_STATE_HOME/omabrain/homes/<brain>`, owned by omabrain, never `~/.copilot`. The person's `XDG_CONFIG_HOME` is not hidden from its shells (their git identity and config must work), and the person's own `GH_TOKEN` and `GITHUB_TOKEN` still are;
- the CLI itself refuses file access outside its working folder before any request (probed 2026-12-17: a sub-agent asked to create a file in the scratch folder beside the repo got "I can't create or write to /tmp"), so the profile passes `--allow-all-paths`; a real edit and read of a file in another folder then worked (2026-12-18). Sub-agents' edits do reach permission requests (probed 2026-12-18);
- `grok-native` differs in these (built 2026-12-18): its `HOME` is private too, inside the brain's home (the person's `~/.grok`, `~/.agents`, `~/.claude` and `~/.cursor` skills, hooks and MCP servers are not loaded; the person's git identity is passed as variables instead of `~/.gitconfig`), the login is copied in and back as the JSON `grok` brain does but its lock is held only for those two steps, and `use_tool` (the meta-tool that calls MCP servers and the account's hosted connectors, such as gmail) is refused by name, since it asks permission as an `other` call that the rule allows. A sub-agent's edits and commands reach the rule like the main session's (probed). A `permission.ask` rule in its private config makes every shell command ask, read-only ones too (2026-12-27); a read or a search with its own tools asks nothing. grok's own sandbox is not on: its shell is unconfined like copilot's;
- `agy-native` differs in these (built 2026-12-20): its `HOME` is private (the person's `~/.agents`, `~/.gemini` and `~/.config` skills, plugins, hooks and MCP servers are not loaded), the login is the person's keyring entry written into the private home and never back (the keyring itself is put out of reach), file writes and edits are made to ask by `permissions.ask` in the private home's settings so that the rule and the checkpoint hear of them first, and a call of its web search, fetch or sub-agent asks nothing and is shown, not gated. `deny_tools` is a net there. An edit outside the folder is allowed like the others'. Details and limits: brains.md, "Native tools: `agy-native`";
- `claude-native` differs in these (built 2026-12-20): the CLI asks over the stdio permission prompt (`control_request` `can_use_tool`, answered by `{behavior: allow}` or `{behavior: deny, message}`), and an ask rule in its `--settings` makes every shell command ask, so a command is judged, told to the loop and recorded before it runs, as an edit is; a read inside the folder asks nothing and is shown from the stream; an Agent call asks too, and one naming an omabrain agent definition is run as a routed child (the definition's brain pin and model) instead of by the CLI. Its config folder is private (`CLAUDE_CONFIG_DIR` inside the brain's home: the person's agents, skills, hooks, plugins, MCP servers and CLAUDE.md are not loaded, nor the working folder's: `--setting-sources ""`); the login file is copied in at the start (not over a newer refreshed copy that another session of the same home made) and, when the CLI refreshed it, back when the process ends, each step under the login lock taken for that step only (the lock is not held while the process lives; a lock not got within 5 s leaves the login uncopied, and the person's own file is never left holding a spent token by our start). `--tools` leaves out the cron, push, remote-trigger, worktree, skill and message tools, with `deny_tools` as a net. A sub-agent's calls come as requests too and pass the same rule, recorded and shown, not routed; a request that arrives with no prompt waiting (a background sub-agent's) is denied. A refused call comes back to the model as a tool error and the file is untouched. Claude has no delete or move tool (those are shell commands, logged and not confined). Details and limits: brains.md, "Native tools: `claude-native`";
- skills and MCP servers that the CLI loads from the working folder and its parents are allowed (the lock is gone, and every call is approved and shown); a skill of source `personal` fails the call, since only the CLI's own home can bring it and the home is omabrain's. The CLI's built-in MCP servers are off, and `--no-ask-user` is set.

**Known limits, accepted by the owner.** A shell command is logged, not confined: it can write outside the folder, read anything, and use the network. Reads, searches and web fetches are not limited to the folder. The persistent home keeps the CLI's session state (its logs, its session store, the conversations' words, tool outputs and thinking) unredacted and unpruned: unlike the transcript, nothing there is cleaned of secrets, and nothing removes it. Shells the CLI starts in a session of their own may outlive a cancel (the process group is killed, but a command that left it is not; not verified). grok's hosted connectors are cut by refusing `use_tool`, not by a setting: a connector tool that a future grok runs under another tool name is not refused. A native brain is not picked in a confined turn (`--root`): the router blocks it (`TurnOpts.Confined`), and the loop leaves it for the next brain if it is asked anyway (`act.ErrNativeConfined`). A refused call ends the CLI's prompt (copilot answers a rejection with "Operation cancelled by user"), so the loop tells it in the next round which call was refused and that it is not to be tried again.

## Retro

`omabrain retro` sends a brain a digest of past turns ([retro.md](retro.md)), which quotes requests, commands, errors and file names that anyone may have worded as an order. The call therefore gets nothing to act with, in code and not by the prompt (`agy` is the one exception: contained, below):

- it is made outside the loop (`blend.Set.AskText`), so no action of an answer is parsed or run, and the request has no tool hook, no subagent hook, no working folder and no protocol;
- the router may pick only an `openai` brain, which is sent no tools, `copilot` with its tools off under the same lock and stream judging as a turn (below), or the **text-only form** of a native brain ([brains.md](brains.md), "Text-only forms"), never the native brain itself. A `command` brain is a program whose reach nobody knows: it is not asked, whatever `roles.toml` pins;
- `copilot`, `claude` and `grok` are asked only once their self-check has **passed**. A turn keeps a CLI whose check could not run or ran out of time; a retro does not;
- a tool event in an answer fails the call, and that brain is not sent the text again;
- an agent CLI whose `brains.toml` entry names its own program (`exe`) is not asked: only the shipped one can be vouched for.

**Known limit, accepted by the owner: `agy` is contained, not locked** (2026-12-21). The CLI has no flag that turns its tools off, and its web search and sub-agents ask no permission. Its text-only form runs in an empty folder with a private home, both removed after the call, with a `PreToolUse` hook that denies every tool before it runs, deny rules for files, commands, URLs and MCP (the only kinds agy has rules for), every permission request denied, and the process killed at the first tool event, whose answer is dropped. Probed 2026-12-21 on agy 1.6.1: with the hook, a shell command, a file write, a file read, a web search and a sub-agent were all refused, and nothing was written. What is left:

- **No rule names the other tools.** `send_message`, `manage_inbox`, `schedule` and `browser_subagent` have no permission rule: agy drops a rule of such a name ("unknown action", seen in its log, 2026-12-21). Only the hook refuses them before they run, and the kill at a tool event comes after. `call_mcp_tool` falls under the MCP rule.
- **The hook fails open.** agy logs a hook that errors and lets the call go on, and a new version may stop reading `hooks.json`. Then the deny rules still refuse files and commands, but **a web search and a sub-agent run** (probed with the rules alone), with no question asked. A digest that talks the model into a search can put digest text (file contents, command output) into the query. omabrain kills the process at the first tool event, which is after the call has begun: it cannot take a sent query back.
- There is no self-check of this: nothing in the CLI shows its tools are off. `go test -tags live ./internal/brain -run LiveTextOnly` probes it again, after a new agy version. It asks for no message, inbox, schedule or browser tool, so those are not probed: take it that they would run without the hook.
- The token the CLI signs in with is a file in the private home, inside the folder it works in. Only the hook and the deny rule keep a read tool from it.

The retro prints one line saying so whenever `agy` is the brain asked. It can be picked like any other brain. To keep a retro away from it, pin `[retro]` in `roles.toml` to another brain with `fallback = []` (or a `fallback` list without `agy-native`: a pin alone falls back to any brain, agy included), or pass `--model` a selector that matches no agy model, such as `local`.

**Known limit: the tools-off lock of `grok` is fragile.** `--tools ""` turns every tool on, so the lock is one harmless tool allowed and then denied ([brains.md](brains.md), "Text-only forms"), checked for each CLI version and model. A model with no tools may still **say** it used one (probed 2026-12-21: it gave a made-up uuid as fetched; its session listed no tool and no call), so a retro's claims are read as claims.

**Known limit: an `openai` brain is trusted to be a model.** omabrain sends it no tools, but it cannot see what the server does with the words. A hosted model behind the API with a search (or other tool) built in could reach the network on what the digest says, and so could carry some of it out. Pin `[retro]` in `roles.toml` to a local model with `fallback = []` (a pin alone falls back to any brain), or run `--model local`, to rule it out.

The digest and the report are redacted like a transcript. A brain can still be talked into a bad proposal, so a person reads each before it changes anything.

## Secrets

- Keys stay in the omabrain process. omabrain stores only the name of a key's variable or file.
- The outcome log holds no text.
- omabrain removes known key values from task records and logs before writing them. A turn's transcript ([data-model.md](data-model.md), "Transcript") holds file contents and command output, so it is private (0600), kept for 200 turns, and written with every value of `act.Secrets` replaced by `[redacted]`. A secret that is not a brain's key and not in a variable named KEY, TOKEN, SECRET or PASSWORD is not caught, as for any log.
- Known secret values are replaced with `[redacted]` in the shell lines you run, before a brain gets them. So is a failed line that you send from its offer ([terminal.md](terminal.md)). A `? ...` line that you type yourself is sent as typed.

### What the scrub catches

In a shell line and in its output, it replaces these values wherever they appear unchanged:

- the value behind each brain's `api_key_env` or `api_key_file`, when it can be read;
- the value of each variable of omabrain's environment whose name holds `KEY`, `TOKEN`, `SECRET` or `PASSWORD`, in any case. A variable whose value is the absolute path of a file or folder that exists, such as `SSH_KEY_PATH`, names where a secret is and is left as it is.

Values are trimmed of spaces, and only those of 8 bytes or more count. The scrub runs when a line is recorded, before anything is cut, and again when a turn takes the line, with the keys known by then: discovery or `/brains refresh` may have found more.

Three cuts can split a secret, and a piece of one matches no value: the start of a long output that was never held (beyond 64 KB), the start of the 4 KB of output that is kept, and the end of a command longer than 1 KB. At each cut omabrain drops as many bytes as the longest known secret, less one, both when the line is recorded and when a turn takes it, counting what it dropped before. So no piece of a secret known at the turn is left at a cut. The price is that this much text next to a cut is lost, secret or not: with a very long value, such as a private key in a variable, that can be all of the line or output. A key learned after its line was recorded that holds another secret inside it is only partly replaced.

### What it does not catch

- A secret under a name without those words, such as `PASSWD`, `CREDENTIALS`, or a password inside `DATABASE_URL`.
- A secret that is only in a file, such as `cat ~/.ssh/id_ed25519` or a `.env`.
- A value under 8 bytes.
- A value that omabrain's own environment does not have, such as one a line sets: `export GH_TOKEN=...` is kept as typed.
- A value in another form: encoded, printed in part, or broken up by the program that prints it.
- Anything else that reaches a brain: your request, the files it reads, and the output of the commands it runs itself. A brain that runs `env` sees every key.

The scrub changes only what a brain gets. Your terminal shows the output as it is, and the history file keeps the line as you typed it. It also replaces some values that are no secret, such as a key's name or a path that does not exist yet under such a variable.

## Risks the owner accepts

- **Prompt injection.** A brain that reads a web page or a file can be steered by the text in it. The steered brain can then run commands with your access. The answer is git and, later, undo, not a gate.
- **Data sent to providers.** Anything a brain reads goes to that brain's provider. Local brains keep data on your machines.
- **Secrets in shell output.** The output of the shell lines you run goes to the brain of your next request ([terminal.md](terminal.md), "Shell lines and the brain"). omabrain replaces the values it knows to be secret, and no others ([Secrets](#secrets)). A line that prints another one sends it to that provider. `/clear` before the request drops the lines.
- **Mistakes outside the checkpoint.** Git, and later undo, cover files. It cannot take back a `git push`, a sent message, or a package install.
