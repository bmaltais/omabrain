# Brains

A brain is one way to reach a model. omabrain has three kinds. Each kind maps the effort scale into its own call.

## Agent CLI (`agent-cli`)

An agent CLI carries a subscription that the owner already pays for. omabrain uses it as a model transport only.

A profile describes one CLI. The shipped profiles (`claude`, `grok`, `copilot`) start from tmk's `packs/brains/agents/{claude,grok,copilot}.toml`. A profile has these fields:

| Field | Meaning |
|---|---|
| `exe` | The program. omabrain finds it on `PATH`. On Omarchy, `PATH` holds Omarchy's account wrappers, such as `~/.local/state/omarchy/agent-accounts/bin/claude`. |
| `argv` | The command line, with the holes `{exe}`, `{system}`, `{model}`, and `{effort}` |
| `tools_off` | The words that turn every tool off |
| `format` | The words that choose the machine-readable output |
| `parser` | `claude-stream-json`, `grok-stream-json`, or `copilot-jsonl` |
| `live` | True when one process can stay open for a whole task. A profile that is not live runs one process for each round. |
| `stdin` | What the CLI reads on stdin: `stream-json` (one user line for each message, claude), `text` (the prompt as it is, copilot), or nothing (the prompt is a file, grok) |
| `files` | Files written in the call's folder before the CLI starts, with the holes `{system}` and `{prompt}` (grok: `prompt.txt`, `system.txt`; copilot: the agent file that holds the system text) |
| `prompt_prefix` | A first line before the prompt, for a CLI that runs a prompt that starts with `/` (grok). A string; none by default |
| `escape_at` | A string put after every `@` of the prompt and the system text, and taken out of the answer, for a CLI that attaches any `@path` (grok, copilot: U+2060). A string; none by default |
| `env`, `env_pass` | Every profile has a clean environment: the child gets only `PATH`, `HOME`, `USER`, `LOGNAME`, `LANG`, `LC_ALL`, `TMPDIR`, `XDG_CACHE_HOME`, `XDG_RUNTIME_DIR` and the names in `env_pass`, so no key of ours and no `DISPLAY` reaches it. `env` sets values. (claude lists `CLAUDE_CONFIG_DIR`, `OMARCHY_AGENT_CLAUDE_HOME`, `XDG_STATE_HOME`, `XDG_CONFIG_HOME` for the Omarchy account wrapper; copilot `COPILOT_GITHUB_TOKEN`.) A profile's `private` names replace the passthrough: grok's `XDG_CACHE_HOME` and copilot's `XDG_CONFIG_HOME` point into the call's folder, never at the person's. `--version` runs with it too, started and killed like a call. |
| `private`, `login` | Variables that point, in each call, at an empty folder inside the call's folder (grok: `HOME`, `GROK_HOME`, `XDG_CACHE_HOME`; copilot: `COPILOT_HOME`, `XDG_CONFIG_HOME`), so that the person's skills, MCP servers, hooks and settings are not there to load; and the files of the person's folders that sign the CLI in, copied into the private folder (`ParseProfile` refuses an `into` that is not inside a `private` folder) and back (grok's `auth.json`, a JSON object). See "The person's folders" |
| `default_model` | The model of a call that names none (and so of the tools-off self-check that runs before it) |
| `checks`, `check_max_input` | The questions of the self-check, one for each tool family; the most input tokens a check call may report (0: no ceiling) |
| `window` | The CLI's context window in tokens (claude 200,000, grok and copilot 256,000); a brain's own `context` wins, and with neither the loop assumes 32,000 |
| `models`, `efforts` | What the CLI accepts; `model_efforts` lists the efforts of a model that takes other words than `efforts` (an empty list: no effort word at all) |

Every call runs in an empty folder of its own, in a private parent (`omabrain` in `$XDG_RUNTIME_DIR`, else in `/run/user/UID` when that is a folder of ours, else `run` in `$XDG_CACHE_HOME/omabrain` or `~/.cache/omabrain`; mode 0700; a folder that is not ours, or a link, is refused; never the shared `/tmp`). The CLI looks upward from its folder: copilot loads the skills of every parent's `.agents/skills`, `.claude/skills` and `.github/skills` (source `inherited`, probed 2026-12-17) and claude reads a parent's CLAUDE.md, so the parents of the call folder matter. `/run/user/UID` reaches nothing of anyone's. The cache folder reaches the home folder: a copilot with skills there fails its calls (safe; set `XDG_RUNTIME_DIR`), and grok loads nothing from a folder it does not trust (probed: `grok inspect` found no skills or instructions in the parents of an untrusted folder), and the folder is removed when the call ends. A profile that is not refused (`ParseProfile`) has a route for the prompt (stdin, or a file with `{prompt}`) and at least one check. Claude is run with no settings, no memory, and no MCP servers, and with no saved session, by flags. grok and copilot have no such flags, so each call gives them a home of their own (see "The person's folders"); their sessions are written there and go with the call.

Built in the first slice (`internal/brain`): the claude profile is an embedded TOML file (`internal/brain/profiles/claude.toml`), taken from tmk's. A parser registry maps a parser name to a function, one for each output format: `claude-stream-json`, `grok-stream-json` and `copilot-jsonl` (the second slice, below). For claude the answer is the final `result` event of the stream. Its `usage` gives the tokens and its `total_cost_usd` gives the cost. The messages go to the CLI on stdin as stream-json user lines (see "Live processes"), and the system text goes in argv. A brain call fails in one of two ways, and the router treats them differently (`down` and `fail` lines):
- `down`: the program is missing, it crashed with no `result` event, or it timed out (10 minutes by default). The brain gave no answer to judge.
- a bad answer: the CLI sent a `result` that says it failed, or sent none after exiting cleanly, or showed a tool event. A tool event is never retried.

Every answer is scanned for a `tool_use`, `server_tool_use` or (grok) `tool_call` object anywhere in the stream, for any `tool.*` event or message with tool requests (copilot), and for a non-empty tool list in the `init` event. The per-version self-check of the next section runs before the first use.

### Why the tools stay off

The tool lock is about correctness, not about safety. If a CLI also acted, two tool loops would change the machine, and the task record would stop being the truth.

The lock is fragile, so omabrain checks it for each CLI version (built in the fourth slice: `brain.AgentCLI.ProbeTools`, `brain.ToolCache`, `blend.Set.checkTools`):
1. Ask the CLI, once for each tool family it has (`checks` in the profile), to use a tool of that family. The stream of every question must show zero tool events, no tools in the `init` event, and (copilot) no tools on the agent, no skill of the person and no MCP server that is not disabled. The questions: claude 2 (shell, web search), grok 5 (shell, `todo_write`, web search, subagent, `search_tool` and `use_tool`), copilot 4 (shell, write a file, read a file, fetch a URL). The old first question, "list your tools, answer NONE", is gone: the answer is the model's memory of its tools, not the CLI's list (grok recited 40 names with the lock holding, and tmk saw `NONE` about half of the time), and the structural signals above replace it.
2. Where the CLI reports input tokens (claude, grok), a check call that reads more than `check_max_input` fails the check, even if the model called no tool. Grok's input is about 1,900 to 3,900 tokens with the lock holding and about 12,900 when the tool schemas load (measured 2026-12-17), and the ceiling is 6,000. Copilot's stream has no input count, so it has no ceiling.
3. A brain that passes is used. A brain that fails is out of routing, and `/brains` shows the reason as its state (`tools on: ...`).
4. Check again when the CLI's version changes, or when omabrain's lock for it changes.

The questions run through the same code as a real call (the tools-off argv, the clean environment and private homes, the profile's `default_model`, the system text "You are a plain text assistant."), at effort `low`, so what is checked is what runs. The model is the one the call about to run uses (the brain's `default_model` when it names none): the tool sets of copilot differ for each model, and `Choose` checks that model before the pick is returned, so the first use of each model has its own check. A check costs one call for each question: claude 2 (about 1 s each, $0.0004 on haiku, about 5.5 s for both on sonnet), grok 7 (about 3 to 5 s each), copilot 4 (about 3 to 15 s each, $0.0015 each on gpt-6-luna). The verdict is cached, so this is once for each version, lock and model. A call that is stopped (timeout, too much output) after a tool event is a tool-use answer, not down, and so a failing verdict: what was read is parsed before the reason it stopped is looked at.

When it runs. The router may pick an agent CLI; before its first use, `blend.Turn.Choose` asks the brain for its identity (`Identity`: the absolute path of the CLI and the first line of `CLI --version`, run with the clean environment of a call) and its lock (`Lock`: a hash of the profile's parser, `argv`, `tools_off`, `format`, `model_argv`, `effort_argv`, `efforts`, `model_efforts`, files, environment rules, private folders, login files, questions and ceiling, and a revision number of the check's own rules: everything that shapes the check's command line), and looks in `$XDG_STATE_HOME/omabrain/toolcheck.json`. The file holds one entry per exe path and model (`PATH|MODEL`): its version, its lock, the verdict (`ok`, `reason`) and the time. An entry for the same path, model, version and lock is the verdict; any other (a new version, a changed lock, a new path or model, a damaged file) runs the check and replaces the entry. The file is private (0600 in a 0700 folder). A brain whose verdict fails on any model stays out of every pick until its version or lock changes (the lock is the CLI's, the same for every model), and the turn goes on with the next brain; a pin on it does not bring it back. To force a new check of the same version, delete its entry. Each process remembers the verdicts it has seen, so `--version` runs once for each brain per start (and again at `/brains refresh`).

A check that cannot run is not a verdict. The CLI is missing, `--version` fails, a call goes down or the CLI reports a failure (signed out, over a limit), or the turn is cancelled: nothing is cached, the brain stays in routing, and its own calls say what is wrong; the next turn tries the check again. The per-answer scan above still holds for every call. The person hears (`Turn.Notice`) when the check starts and when it takes a brain out.

Every later answer is also scanned for tool events. A tool event is a bad answer that is never retried (the brain's process is killed). It does not yet turn the profile off for the CLI version: only the check does. Not built.

### The person's folders

omabrain stays the only actor, so a CLI must not load what the person put in its folders: skills, MCP servers, hooks, plugins. (The tools-off flags do not cover them: probed 2026-12-17, a copilot with `--disable-builtin-mcps` spawned a test MCP server and ran a test `SessionStart` hook from its config folder, and a grok with the `GROK_CLAUDE_*` variables set showed a test skill from `~/.agents/skills` and `~/.grok/skills` to the model.) So grok and copilot run in homes of their own, made in the call's folder and removed with it, and the per-call stream is judged as well.

- **grok.** `HOME` and `GROK_HOME` are private folders of the call. grok has no flag or variable that turns off all of its skills, hooks, plugins and MCP servers: `GROK_*_ENABLED=false` covers only the `~/.claude` and `~/.cursor` folders. The login is `auth.json` in the person's grok folder (`$GROK_HOME`, else `$OMARCHY_AGENT_GROK_HOME`, else `~/.grok`), copied (never read into any output) into the private `GROK_HOME`. If grok refreshed it during the call, the new file is copied back when the file is whole (a JSON object: a grok killed in the middle of a write leaves part of one), even when the call was then killed (timeout, tool use): the refresh token may be spent, and the person's own grok would stay signed out. It is copied back only when the person's file is still the one that was copied, atomically; a login that is a link is written through to its target, the link stays, and the target's mode is kept. A call that did not change it, or left a part of a file, copies nothing back. The token lasts 6 hours, and a refresh token that rotates must not be used by two refreshes, so grok calls run one at a time: a lock on `$XDG_STATE_HOME/omabrain/grok-auth.lock` is held from the copy in to the copy back (also across the compare and the rename), and another call waits for it as long as a call may take. The person's own `grok` does not take that lock: a refresh of theirs in the same moment is the one gap left (the compare sees it and keeps their file). `grok inspect` in such a home finds no skills, hooks, plugins or MCP servers (the person's: 166, 6, 4 and 0). `XAI_API_KEY` and `GROK_CODE_XAI_API_KEY` are not passed: grok uses an API key in place of the login, and xAI bills a key by the token.
- **copilot.** `COPILOT_HOME` is an empty private folder of the call. The login does not need it: copilot signs in through `gh` (`HOME` and the keyring), and a call with a private `COPILOT_HOME` and a private `XDG_CONFIG_HOME` (an empty folder of the call, so the person's `~/.config` is not named to it) answered with no file copied (probed 2026-12-17: the check and a 3-round task ran). The stream is judged: `session.skills_loaded` with a skill whose source is not `builtin` (the CLI's own three, `customize-cloud-agent`, `github-pr-media` and `pr-stack`, are fine; a skill found in a parent of the call folder has source `inherited`), `session.mcp_server_status_changed`, `session.mcp_servers_loaded` with a server that is not `disabled`, and `subagent.selected` with a non-empty `tools` (the hard signal that the tools are on) each fail the call as a tool use. A call that answered with no `session.skills_loaded` event at all is not clean either: the person's skills are neither shown nor ruled out, so the call fails as an unknown (not as a tool use, and in the check as no verdict). Every real stream of a call that ran has the event (probed on 1.0.124); a CLI that stopped sending it would stop copilot until this is looked at, which is the safe side. `COPILOT_GITHUB_TOKEN` is the only token passed; `GH_TOKEN` and `GITHUB_TOKEN` are the person's for other tools.
- **claude.** The flags cover it (`--tools ""`, `--strict-mcp-config`, `--setting-sources ""`, `--disable-slash-commands`, `--no-session-persistence`), and the `init` event's tool list is checked in every call.

### Grok and Copilot

Built in the second slice (`profiles/grok.toml`, `profiles/copilot.toml`, `parse.go`), from tmk's probes of 2026-12-16 and measured again on 2026-12-17 on grok 1.0.106 and GitHub Copilot CLI 1.0.124 (the probe notes are in the workbench: `omabrain/research/cli-probes.md`; the recorded streams are `testdata/streams/grok-*.jsonl` and `copilot-*.jsonl`, cut of ids, reasoning blobs and the skills list). Neither CLI is `live`: one process runs for each round, and the loop sends the record as a transcript each time (a round takes 3 to 15 s on grok at low effort, 3 to 6 s on copilot).

**grok.**
- *Call.* `grok --prompt-file prompt.txt --system-prompt-file system.txt ...`, in the empty call folder where both files were written. stdin does not work in 1.0.106, and argv would limit the text to 128 KB a word.
- *Output.* `--output-format stream-json`: events `system` (init, with the model), `user`, `thinking` (many), `assistant` (a whole message), `tool_call` (`started`, `completed`), and `result` with `result` (the text; with several assistant messages it is them joined with no separator), `is_error`, and `usage` (`inputTokens`, `outputTokens`, `cacheReadTokens`, `cacheWriteTokens`, `reasoningTokens`). There is no cost (a subscription), no stop reason and no refusal flag. The model that answered is the init event's. The parser `grok-stream-json` shares its reading with claude's (`parseResultStream`).
- *Failure.* A bad model, a signed-out account or a network error exits 1 with no `result` and a line on stderr (`Error: Couldn't set model 'x': ... unknown model id`). That is `down` and carries the stderr line.
- *The tool lock.* `--tools ""` and an unknown tool name turn every tool on. What holds is one harmless real tool allowed and then denied (`--tools todo_write --disallowed-tools todo_write,search_tool,use_tool`), no plan, no subagents, no web search, no memory, `--permission-mode dontAsk`, `--sandbox strict`, `--max-turns 2`. Measured with it: 0 tool events when asked to run `ls` (3.1 s). Measured without it (no `--tools` words, the strict sandbox and `dontAsk` as the only net, an empty folder): a `tool_call` event for a shell `ls`, which ran (4.1 s). Both streams are recorded, and the second is the test of a refused lock.
- *The prompt text is read by grok.* A prompt that starts with `/name` runs that skill, and `@path` anywhere attaches the file (0 tool events either way). omabrain starts the prompt with `Input:` and a newline, puts U+2060 after every `@` of the prompt and the system text (and takes it out of the answer), runs with `--sandbox strict` (a file in the home folder is not read with it) and with a clean environment. Not re-measured on 2026-12-17: the `@` neutralizer (tmk measured it on 1.0.106 with real attachments); the self-check does not repeat it (tmk's canary file is not built).
- *Settings.* The person's skills, hooks, plugins and MCP servers are kept out by a private `HOME` and `GROK_HOME` for each call (see "The person's folders"); the profile sets only `GROK_DISABLE_AUTOUPDATER=1`.
- *Sessions.* grok keeps the call as a session in its `GROK_HOME`, which is the call's private folder: it goes with the call. `--no-memory` is set.
- *Models and efforts.* `grok-4.7` (the default and the cheapest: `grok-4.7-build-fast` is "2x the price"), `grok-4.7-build-fast`, `grok-4.6`, `grok-4.5`. Efforts `low medium high xhigh` (`grok-4.5`: no `xhigh`); `none`, `minimal` and `max` are rejected by the CLI, so they map to the nearest word. Window 256,000.
- *Self-check.* Five questions, one for each tool family (shell, `todo_write`, web search, subagent, `search_tool`/`use_tool`), and an input-token ceiling of 6,000 (above).

**copilot.**
- *Call.* `copilot --agent brain ...` with the prompt as all of stdin (no size limit; tmk tested 240 KB) and the system text in `.github/agents/brain.agent.md` of the empty call folder (`tools: []`). Copilot has no system prompt flag. The agent file is loaded without trust, which is safe because omabrain writes the only file of a new empty folder.
- *Output.* `--output-format json --stream off`: JSONL in Copilot's own schema. The answer is the `content` of the last `assistant.message` (its `model` names the model that answered, and `outputTokens` the output tokens); `session.usage_checkpoint` has `totalNanoAiu`, which is 10^-9 credit, at a cent a credit (a pong cost 0.0126 credit, $0.000126); `result` closes the stream with `exitCode`. The stream has no input token count (only `--usage-output-file`, written as the process ends, has it), so `Reply.TokensIn` is 0. The parser is `copilot-jsonl`. A tool shows as any `tool.*` event (`tool.execution_start`, `tool.shell_output`, ...) or as a non-empty `toolRequests` of a message.
- *Failure.* `result` with `exitCode` 1, and a line on stderr (`Error: Model "auto" does not support reasoning effort configuration (requested: "low")`). That is a bad answer, with the stderr line in its reason.
- *The tool lock.* A bare `--available-tools` does not turn tools off; an allowlist of one name that does not exist does (`--available-tools=nosuchtool`; the CLI says "Unknown tool name in the tool allowlist" and goes on), with `--deny-tool=shell,write,read,url,memory`, `--disable-builtin-mcps`, `--no-custom-instructions`, `--no-ask-user`, `--disallow-temp-dir` and `--no-auto-update` as the second line. Measured: asked for its tools it answered `NONE` and the init event shows `tools: []`; asked to run `ls`, no tool event. Measured with an agent file that allows every tool and no allowlist (`--deny-tool=shell` omitted): `tool.execution_start` for `bash ls`, which ran, and a message with tool requests; recorded as the test of a refused lock.
- *Sessions, the environment and the prompt text.* The CLI keeps a session in its `COPILOT_HOME`, which is the call's private folder: it goes with the call. The login comes from `gh` (`HOME` and the keyring; `COPILOT_ALLOW_PROCESS_SPAWN=0` would break it), so nothing is copied into the private folder. Only `COPILOT_GITHUB_TOKEN` passes, when the person set it. Copilot attaches a file for `@path` in the prompt on stdin (probed 2026-12-17: `user.message` has `attachments`), so `escape_at` is set, as for grok; with U+2060 after the `@` there was no attachment. `/skills` and `/exit` on stdin were plain text to the model, not commands, so there is no `prompt_prefix`.
- *Models and efforts.* `auto` ("Copilot Fusion") picks a model for each task from the ones the plan allows, 10% cheaper than naming one; on a Pro account it picks the cheap MAI Code 2 Flash or GPT-5.6 Luna. It takes no effort word (`Model "auto" does not support reasoning effort`), so `model_efforts` gives it none. The default is `gpt-6-luna` (same list price, 10 credits per million input tokens), because Auto's pick (`mai-code-2-flash`) answered "done" with no action in 2 of 3 runs of the build task (decisions.md). The self-check runs on `auto`. The model list is the catalog of a Pro account (2026-12-16); the CLI lists none itself. Window 256,000, the smallest of the models Auto picks among.
- *Self-check.* Four questions (shell, write a file, read a file, fetch a URL), on `gpt-6-luna`; no ceiling (the stream has no input count).

**Not verified.** Grok's `@` neutralizer and its `/name` prefix against a new grok version (the check does not exercise them), whether a copilot `@path` attachment would reach the model with a read tool on (here it was denied), a login that needs `DBUS_SESSION_BUS_ADDRESS`, whether grok's refresh token rotates (the copy-back is there in case it does; no refresh was forced), the stop reason of a refusal on either CLI, and the effort words of every copilot model (only `gpt-6-luna` and `auto` were run).

### Live processes

Built in the fourth slice (`internal/brain/live.go`, `agentcli.go`). The claude CLI can stay open for a task (`--input-format stream-json`). The record of the task is the truth, and the process is a cache of it.

**Which model runs.** An agent-CLI call always names its model, so it never runs the CLI's own default (Opus for claude on a subscription, which the owner did not choose). The order, first one set wins: `--model`, the role's pin in `roles.toml`, the brain's `model` in `brains.toml`, the profile's `default_model`. An explicit flag on one command line wins over a config file, so `--model opus` runs opus on a turn whose role pins sonnet; with no flag, the pin runs. The tools-off self-check does not use this order: it always runs on `cheapest`.

**The request.** A brain gets the task as chat messages, not as one text:

```go
type Request struct {
	System   string    // the system text; empty means none
	Messages []Message // the whole record so far; the last is the user's
	Model, Effort string
	Session  string    // names the task for a live process; "" keeps nothing
}
type Message struct{ Role Role; Text string } // Role: user or assistant
```

Every brain gets the whole message list on each call. `openai` sends it as `messages` (after the system message); `command` writes it as a transcript on stdin (`## user`, `## assistant`; one user message is its own text). Only a brain with state does anything smarter, and it works that out itself.

**The session.** `Session` is one turn of the loop (`turn-N`, unique in the process), not the terminal's whole task. A later request in the terminal starts a new process: its first message holds the compact task record, which keeps the requests and one line for each action, not their full outputs. Keeping a process across requests would need the full messages in the record, which the compact record leaves out on purpose (docs/decisions.md). The loop releases the turn's sessions when the turn ends, on every path (`brain.Release`), so no process outlives its turn. A brain that did not keep a process ignores `Session`.

**One process per session.** `AgentCLI` holds a process for each session. It remembers the command line the process started with (exe, system, model, effort) and the messages it has seen: the ones it was sent, and its own answers. A call reuses the process only when all of these hold, and sends only the one new user message:
- the command line is the same (a change of model, effort or system text restarts it);
- the request's messages are the process's seen messages plus exactly one new user message;
- the process is alive and no result or end of output is waiting unread (a stray result would answer the next question with the last one's).

Otherwise it kills the process and starts a new one. A new process can take user lines only, so it cannot be given the assistant messages as they are: its first line is the whole record written as a transcript, then the newest message ("Earlier in this conversation (replayed...)"). Its seen messages are the request's messages. A process that was just started in the middle of a task is therefore the cost of one replayed line, which is what the first slice paid for every round.

**Failure.** Any error kills the process and removes its folder: a crash or an end of output with no result, a CLI error result, a tool event, a timeout (`Timeout`, 10 minutes by default, counted for one answer), and a cancel. The error kinds are as before (`down`, a bad answer, the context's error). The next call finds no process and replays the record. A cancelled round is in no record, so a cancel cannot corrupt anything. The process runs in a group of its own, so the kill reaches its children.

**Repairs and fallback as messages.** A repair is two messages after the record: the refused answer as the assistant's, then the user's "Your last answer was refused, and none of its actions ran. The problem: ...". A live process takes it as a normal next message (it extends what it saw). The repair is not kept in the record, so once the round has a valid answer the process has seen two messages that the record does not hold, and the next round is a cache miss: the process restarts and replays the record. Repairs are rare; the cost is one start-up. A fallback brain gets the record as it stands (no repair), from the start, so it never sees the first brain's refused answers.

**Cost and tokens.** `total_cost_usd` in a result is the sum since the process started, so a call's cost is the difference from the call before (measured 2026-12-17, claude 2.1.345: 0.000177, 0.000313, 0.000394, 0.000469 for four rounds of one process). `usage` is the call's own, with `cache_read_input_tokens` growing as the cache fills (759, 1089, 1560, 1672). The model comes from the `init` event, which only the first call of a process sees; later replies take it from the process.

**Measured** (2026-12-17, claude 2.1.345, haiku, effort low, a four-round turn on one process): 1.1 s for the first round, which includes the start-up and the system prompt, then 0.8, 0.9 and 0.8 s. Slice 1 paid 1 to 3 s for each round.

Not built: a process kept across requests, and an idle timeout (a turn that ends releases its processes, so none idles). If omabrain is killed with SIGKILL its processes are not released; they lose their stdin and the CLI should exit when its input ends (not tested for a kill). A stray result that arrives after the next call has begun can still shift one answer; one that is already waiting at the next call replaces the process.

## HTTP (`openai`)

Built in the third slice (`internal/brain/openai.go`). One call is one non-streaming `POST {url}/chat/completions`, where `url` ends in `/v1`. The body holds `model`, `stream: false`, the messages (a `system` message when there is system text, then the request's messages with their roles, so a task is a real multi-turn conversation), and `reasoning_effort` when an effort was asked. Streaming waits for a use: the answer is one JSON object (see [terminal.md](terminal.md)).

- **Effort.** A brain that lists `efforts` gets the request mapped by the effort scale ([data-model.md](data-model.md)): the highest listed effort at or below the request, so a pin never costs more thinking than asked. A brain that lists none sends the effort as asked, and the server decides (and may round it: see "A paired machine's server may round an effort" below). If the server answers 400 and the body names `reasoning_effort`, omabrain asks again once without it, and remembers: the brain sends no effort for the rest of the process. The reply then reports its effort as `-` (`brain.EffortDropped`). A reply that sent an effort names it. A reply to a call that asked for none leaves it empty.
- **Answer format.** The loop reads one JSON text answer from every brain ([tool-loop.md](tool-loop.md)); `format` says how an `openai` server is asked to produce it. `text` (hosted brains) teaches the JSON object in the system text and trusts the model. `schema` adds `response_format: {"type": "json_schema", "json_schema": {"name": "answer", "strict": true, "schema": ...}}` with the answer object's schema, built from the kind table (`act.Protocol`); the tensorfold server decodes under it, so the answer is valid JSON whatever the code inside it holds. `tools` sends each action kind as a function (`tools: [...]`), swaps the system text for `act.ToolsSystem` (the same rules, no JSON object), sends earlier rounds as calls and tool messages, and turns the reply back into the JSON text: the content is `say`, each call is an action of its name's kind, `more` is true when there are calls, and a reply with no call ends the turn. A content that is already the answer object stays as it is. Arguments that are not a JSON object reach the parser as an `arguments` field, so the repair names the call. A local or paired brain defaults to `tools` (`brain.DefaultLocalFormat`), a hosted one to `text`; `format` in `brains.toml` overrides both. A server that answers 400 with a body that names `response_format`, `json_schema`, `tools`, `tool_choice` or `function` is asked again in `text`, once, and the brain sends `text` for the rest of the process (the reply's `format` says which was used, and the transcript's call line has it). The measurement behind the default is in [decisions.md](decisions.md) (2026-12-17, local brains).
- **Thinking.** `thinking = "off"` sends `chat_template_kwargs: {"enable_thinking": false}` and no `reasoning_effort`; `"on"` sends `enable_thinking: true` and the effort; `""` sends neither switch and leaves it to the server. A local or paired brain defaults to `off` (`brain.DefaultLocalThinking`), a hosted one to `""`. A server that refuses `chat_template_kwargs` or `enable_thinking` in a 400 is asked again without it, once. There is no thinking budget: the servers know on and off. An answer that is empty because the cap cut it (`finish_reason: length`, no text, no call) is asked again once with thinking off, whatever the brain's switch; its tokens count. If that is empty too, the call fails with `empty answer (finish "length", N tokens out), also with thinking off`: not a repair, since a repair would send the same prompt and think again.
- **The call limit.** A call waits at most `timeout` (a duration string in `brains.toml`, such as `"20m"`). With none set, a local or paired `openai` brain and an agent CLI wait 10 minutes (`brain.LocalTimeout`, `brain.AgentTimeout`) and any other brain 3 minutes (`brain.DefaultTimeout`: a command, a hosted `openai` brain). One function, `Spec.CallTimeout`, holds the rule. A 27B model on a shared GPU takes minutes for a long prompt: a slow free brain is not a dead one, and one marked down because it was slow sends the turn to a paid brain. A frontier model writing a large answer at high effort can pass 3 minutes too (a claude sonnet build turn at high effort did, and the turn fell to the weakest brain); a hung agent CLI is rare, and the loop has other guards (repeat guard, round limit, the person's cancel).
- **The output cap.** Every call sends `max_tokens`: the spec's own `max_tokens`, else `brain.DefaultMaxTokens` (16,384), cut to what the brain's window leaves after the prompt (`window` minus the estimated tokens of the system text and the messages, as `brain.EstimateTokens` counts them), and never below `brain.MinMaxTokens` (1,024). A server rejects a request whose prompt and cap together pass its window, so a brain with a 8,192-token window and a 3,000-token prompt sends 5,192. Without a cap a thinking model may generate without end. A cap that cuts an answer shows as `finish_reason: length`: an empty answer reports it, and one with text comes back as the reply with `Reply.Truncated` set, which the loop tells the brain and the transcript records ([tool-loop.md](tool-loop.md)). omabrain sends `max_tokens`, not `max_completion_tokens`, which the servers of Omarchy's local models and most compatible servers take. A model that thinks in the same budget needs the cap high enough for both.
- **A cancelled or timed-out request may still run on the server.** Hanging up does not tell every server to stop: a tensorfold server on the gx10 went on generating for over 10 minutes after omabrain had given up, and held the GPU at 95 % until its service was restarted. The cap is what bounds that cost, so every call has one. Nothing in omabrain can stop the server's work.
- **The key** is a `Bearer` header. omabrain reads it at each call, from the variable `api_key_env` or the file `api_key_file`. A brain with neither sends none. An error names the variable or the file, never the key, and omabrain removes the key from any server text it quotes.
- **Redirects** are refused: a redirect could send the key to another host. A 3xx answer is a bad answer.
- **Failures.** A refused connection, a timeout, a 5xx and a 429 are `*DownError`. Any other non-200 status (a 401 for a bad key, a 404 for a missing model), an answer that is not a chat completion, and an empty answer are `*AnswerError`. A cancelled context returns its own error. The empty-answer error holds the finish reason and the output tokens, because a thinking model that spends its tokens thinking returns an empty text.
- **The reply** holds the text, the answering model, `prompt_tokens` and `completion_tokens` as the tokens, and the spec's cost for the model (`0` for a local model). `usage` may be absent; the tokens are then 0.

Small local thinking models need `reasoning_effort` set to `none` or `low`. In a tmk trial, qwen3.5-2b spent 9.6 s and 16,000 tokens thinking, then returned an empty answer. At `none` it answered in 0.25 s.

## Command (`command`)

Built in the third slice (`internal/brain/command.go`). Any program that reads the prompt on stdin and writes the answer on stdout. The system text, then a blank line, then the messages (as a transcript, see "Live processes") go to stdin. `{model}` and `{effort}` may appear as argv words. The program runs in an empty temporary folder. A missing program, a non-zero exit and a timeout are `*DownError`; an empty stdout is an `*AnswerError`.

## Specs and the kind registry

A brain is described by a `brain.Spec`, the Brain of [data-model.md](data-model.md). `brain.New(spec)` returns a `brain.Brain` (`Ask(ctx, Request) (Reply, error)`). One table in `internal/brain/kinds.go` maps each kind to its own keys, its checks, and its constructor, so a new kind is one row. A request that leaves the model or the effort empty gets the spec's own.

`brain.LoadDeclared(path)` reads `brains.toml`: one `[[brain]]` table for each brain declared by hand.

```toml
[[brain]]
name = "gx10-qwen"
kind = "openai"
url = "https://gx10-f5f4.example.ts.net/local-ai/qwen3.8-27b-tensorfold/v1"
api_key_file = "~/.config/omarchy/agent-local/remotes/gx10-f5f4.key"
model = "qwen3.8-27b-tensorfold"
efforts = ["low", "high"]
cost = 0
local = true
```

`openai` brains also take `max_tokens`, `format` (`text`, `schema` or `tools`) and `thinking` (`on` or `off`); every kind takes `timeout`. A missing file declares nothing. An unknown key is refused by name, and so is a key of another kind (`url` on an `agent-cli` brain), a repeated name, a bad effort, a negative cost, and a `url` that holds a user, a query or a fragment. There is no `api_key` key: a key is never stored, only the name of its variable or file. A declared brain has `source` `declared`. `cost` is one number, or a table of model to number (`cost = { sonnet = 3, haiku = 1 }`; a model with no entry costs `0`).

## Discovery

Built in the third slice (`internal/discover`). The parsers are pure functions of file contents; `discover.Discover(env)` is the one function that reads the machine, and `discover.Merge(declared, found)` joins the two lists. omabrain builds found brains from Omarchy's own files at start, in the background (`blend.Start`): the prompt does not wait for it, and the first turn does. The terminal's `/brains refresh` (and nothing else) runs it again, and reads `brains.toml` and `roles.toml` again with it. A declared brain of the same name as a found one wins (`discover.Merge`).

| Source | Found brain |
|---|---|
| `~/.local/state/omarchy/agent-local/status.json`, for text models whose `unit` is `active` and whose `endpoint` is on loopback | `omarchy-RECIPE`, an `openai` brain with the key file `~/.config/omarchy/agent-local/key`, cost `0`, local |
| `~/.config/omarchy/agent-local/remotes/HOST.json`, for paired machines | `HOST-RECIPE` at `https://DNS/local-ai/RECIPE/v1`, with the key file `remotes/HOST.key`, cost `0`, local |
| `omarchy agent account list --json` | One `agent-cli` brain for each shipped profile whose CLI is signed in and on `PATH` (claude, grok; codex has no profile yet). The account's limits and threshold become a `Headroom`. |
| `omarchy-agent-usage-copilot --limits-only`, when `copilot` is on `PATH` | The `copilot` brain, when the report says `ready` (Omarchy's account list does not know Copilot). Its highest limit becomes a `Headroom` with the threshold 95 (the report has none). The account name in the report is not kept. |
| `/usr/share/omarchy-local-ai/recipes/RECIPE.toml` | Capabilities: `kind`, `reasoning_efforts` as the brain's efforts, and vision when `input` lists `image` |

Rules:
- Only text models become brains. An image, music, video or voice model cannot answer a turn. A recipe with no `kind` is text.
- Capabilities come from the recipe. Probing the server is not enough, because some runtimes do not answer llama-server's `/props`. A recipe's `reasoning_efforts` is the list of efforts its chat template takes; the brain's `efforts` is that list, and a model with none lists none. The recipes' `[[variant]]` context sizes depend on the hardware, so the context window comes from `status.json` (`ctx`) or from the network listing, not from the recipe.
- omabrain reads key files only at call time. Discovery only checks that a key file exists (`stat`); it never opens one. A model whose key file is missing is not found, and the problem names the path.
- `HOST.json` fields `host`, `dns`, `models` and `paired_ms` are the pairing. `ssh` is not read. The host must equal the file's name and the dns must be a plain domain name, as Omarchy requires.

### What a paired machine tells (found 2026-12-17, on this machine)

The pairing file lists the recipes this machine connects, but not their kind, and the host runs and shares only some of them. Omarchy's own listing says what is running now. `omarchy models network --json` (it asks every machine of the tailnet and takes about 4 s) holds, for each model a tailnet machine runs and shares: `id` (`HOST/RECIPE`), `host`, `recipe`, `kind`, `input`, `ctx`, `unit`, `offline`, and `paired` (this machine connects it). A model the host stops leaves the listing. `~/.local/state/omarchy/agent-local/network.json` is the same listing as the command last wrote it. Discovery reads that file when its `updated_ms` is under two minutes old, which keeps start-up fast; otherwise it runs the command, and falls back to the file when the command fails. The remote's `/v1/models` was not used: the listing needs no key and no call to the remote.

A model of a pairing is found when:
1. the pairing connects it: it is in the file's `models` list, or the file has no `models` list and the listing says `paired` (Omarchy then connects everything the host shares);
2. its kind is text: the local catalog says so (a recipe with no `kind` is text), or, when the catalog has no such recipe, the listing's `kind` says so. A model whose kind neither says is left out;
3. when the listing covers its host, the listing holds the model with `unit` `active` and no `offline` mark. A call to a model that the host does not run would fail, so discovery leaves it out. With no listing, step 3 is skipped.

On this machine the gx10's pairing lists 10 recipes. Its listing shows 2 running and shared, one video and one text (`qwen3.8-27b-abliterated-tensorfold`, which the catalog does not have), so one brain is found.

### Account headroom

`omarchy agent account list --json` is a list of providers: `provider`, `threshold` (a percent), and `accounts`, each with `active`, `signedIn`, `plan` and `limits` (`label`, `percent` from 0 to 100, `resetsAt`). omabrain keeps no e-mail, organisation or home. Per provider it uses the active account when that is signed in, else the first signed-in account, and keeps the limit with the highest percent:

```go
type Headroom struct {
	Provider  string
	Label     string    // the highest limit, such as "Weekly (7-day)"
	Percent   float64   // 0 to 100
	Threshold float64   // Omarchy's threshold for the provider
	ResetsAt  time.Time // zero when unknown
}
func (h Headroom) Over(now time.Time) bool // at or past the threshold, and not yet reset
```

`Found.Headroom` maps a provider to its `Headroom`. A shipped profile's name is its provider's (`claude`, `grok`, `copilot`), so the router matches a brain to its headroom by name. A codex account gives a `Headroom` and no brain until its profile ships.

Copilot's report (`omarchy-agent-usage-copilot --limits-only`) is read the same way: `ready`, and `limits` with `label`, `percent` and `resetsAt` (on this machine one limit, "Monthly allowance", 0.156 percent used on 2026-12-17). It runs only when `copilot` is on `PATH` and takes under a second.
