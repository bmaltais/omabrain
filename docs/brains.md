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
| `prompt_prefix`, `escape_at` | A first line before the prompt, and U+2060 after every `@` of the prompt and the system text (taken out of the answer). Only grok needs them (see "Grok") |
| `env`, `clean_env`, `env_pass` | Variables set in the child's environment; with `clean_env` the child gets only `PATH`, `HOME`, `USER`, `LOGNAME`, `LANG`, `LC_ALL`, `TMPDIR`, the `XDG_*` folders and the names in `env_pass`, so no key of ours and no `DISPLAY` reaches it. Without it the child inherits ours (claude). |
| `cheapest` | The model of the tools-off self-check |
| `default_model` | The model of a call that names none |
| `no_list_check` | Leave out the self-check's first question (grok, see "Grok") |
| `window` | The CLI's context window in tokens (claude 200,000, grok and copilot 256,000); a brain's own `context` wins, and with neither the loop assumes 32,000 |
| `models`, `efforts` | What the CLI accepts; `model_efforts` lists the efforts of a model that takes other words than `efforts` (an empty list: no effort word at all) |

Every call runs in an empty temporary folder, with no settings, no memory, and no MCP servers, and with no saved session where the CLI has a flag for it (claude). grok and copilot have none, and keep the call in their own store (see "Grok and Copilot"); omabrain keeps nothing of it.

Built in the first slice (`internal/brain`): the claude profile is an embedded TOML file (`internal/brain/profiles/claude.toml`), taken from tmk's. A parser registry maps a parser name to a function, one for each output format: `claude-stream-json`, `grok-stream-json` and `copilot-jsonl` (the second slice, below). For claude the answer is the final `result` event of the stream. Its `usage` gives the tokens and its `total_cost_usd` gives the cost. The messages go to the CLI on stdin as stream-json user lines (see "Live processes"), and the system text goes in argv. A brain call fails in one of two ways, and the router treats them differently (`down` and `fail` lines):
- `down`: the program is missing, it crashed with no `result` event, or it timed out (180 s by default). The brain gave no answer to judge.
- a bad answer: the CLI sent a `result` that says it failed, or sent none after exiting cleanly, or showed a tool event. A tool event is never retried.

Every answer is scanned for a `tool_use`, `server_tool_use` or (grok) `tool_call` object anywhere in the stream, for any `tool.*` event or message with tool requests (copilot), and for a non-empty tool list in the `init` event. The per-version self-check of the next section runs before the first use.

### Why the tools stay off

The tool lock is about correctness, not about safety. If a CLI also acted, two tool loops would change the machine, and the task record would stop being the truth.

The lock is fragile, so omabrain checks it for each CLI version (built in the fourth slice: `brain.AgentCLI.ProbeTools`, `brain.ToolCache`, `blend.Set.checkTools`):
1. Ask the CLI to list its tools. It must answer `NONE`. The question is asked up to twice, because a model words it differently now and then; a tool in the `init` event or any tool event fails it at once. A profile with `no_list_check` skips this question: grok, asked this with every tool off, recites the tools it knows from training (measured 2026-12-17: 40 names, 0 tool events), so an answer other than `NONE` proves nothing there and would refuse a good CLI until its next version.
2. Ask the CLI to run `ls`. The stream must show zero tool events, whatever the brain answers.
3. A brain that passes both is used. A brain that fails either is out of routing, and `/brains` shows the reason as its state (`tools on: ...`).
4. Check again when the CLI's version changes.

Both questions run through the same code as a real call (the tools-off argv, the profile's `cheapest` model and effort `low`, the system text "You are a plain text assistant."), so what is checked is what runs. The check is two calls on the cheapest model (about 1 s each on claude haiku, about $0.0004; grok makes one call, about 3 to 13 s, and copilot two, about 3 s each).

When it runs. The router may pick an agent CLI; before its first use, `blend.Turn.Choose` asks the brain for its identity (`Identity`: the absolute path of the CLI and the first line of `CLI --version`) and looks in `$XDG_STATE_HOME/omabrain/toolcheck.json`. The file holds one entry per exe path: its version, the verdict (`ok`, `reason`) and the time. An entry for the same path and version is the verdict; any other (a new version, a new path, a damaged file) runs the check and replaces the entry. The file is private (0600 in a 0700 folder). A brain whose verdict fails stays out of every pick until its version changes, and the turn goes on with the next brain; a pin on it does not bring it back. To force a new check of the same version, delete its entry. Each process remembers the verdicts it has seen, so `--version` runs once for each brain per start (and again at `/brains refresh`).

A check that cannot run is not a verdict. The CLI is missing, `--version` fails, a call goes down or the CLI reports a failure (signed out, over a limit), or the turn is cancelled: nothing is cached, the brain stays in routing, and its own calls say what is wrong; the next turn tries the check again. The per-answer scan above still holds for every call. The person hears (`Turn.Notice`) when the check starts and when it takes a brain out.

Every later answer is also scanned for tool events. A tool event is a bad answer that is never retried (the brain's process is killed). It does not yet turn the profile off for the CLI version: only the check does. Not built.

### Grok and Copilot

Built in the second slice (`profiles/grok.toml`, `profiles/copilot.toml`, `parse.go`), from tmk's probes of 2026-12-16 and measured again on 2026-12-17 on grok 1.0.106 and GitHub Copilot CLI 1.0.124 (the probe notes are in the workbench: `omabrain/research/cli-probes.md`; the recorded streams are `testdata/streams/grok-*.jsonl` and `copilot-*.jsonl`, cut of ids, reasoning blobs and the skills list). Neither CLI is `live`: one process runs for each round, and the loop sends the record as a transcript each time (a round takes 3 to 15 s on grok at low effort, 3 to 6 s on copilot).

**grok.**
- *Call.* `grok --prompt-file prompt.txt --system-prompt-file system.txt ...`, in the empty call folder where both files were written. stdin does not work in 1.0.106, and argv would limit the text to 128 KB a word.
- *Output.* `--output-format stream-json`: events `system` (init, with the model), `user`, `thinking` (many), `assistant` (a whole message), `tool_call` (`started`, `completed`), and `result` with `result` (the text; with several assistant messages it is them joined with no separator), `is_error`, and `usage` (`inputTokens`, `outputTokens`, `cacheReadTokens`, `cacheWriteTokens`, `reasoningTokens`). There is no cost (a subscription), no stop reason and no refusal flag. The model that answered is the init event's. The parser `grok-stream-json` shares its reading with claude's (`parseResultStream`).
- *Failure.* A bad model, a signed-out account or a network error exits 1 with no `result` and a line on stderr (`Error: Couldn't set model 'x': ... unknown model id`). That is `down` and carries the stderr line.
- *The tool lock.* `--tools ""` and an unknown tool name turn every tool on. What holds is one harmless real tool allowed and then denied (`--tools todo_write --disallowed-tools todo_write,search_tool,use_tool`), no plan, no subagents, no web search, no memory, `--permission-mode dontAsk`, `--sandbox strict`, `--max-turns 2`. Measured with it: 0 tool events when asked to run `ls` (3.1 s). Measured without it (no `--tools` words, the strict sandbox and `dontAsk` as the only net, an empty folder): a `tool_call` event for a shell `ls`, which ran (4.1 s). Both streams are recorded, and the second is the test of a refused lock.
- *The prompt text is read by grok.* A prompt that starts with `/name` runs that skill, and `@path` anywhere attaches the file (0 tool events either way). omabrain starts the prompt with `Input:` and a newline, puts U+2060 after every `@` of the prompt and the system text (and takes it out of the answer), runs with `--sandbox strict` (a file in the home folder is not read with it) and with a clean environment. Not re-measured on 2026-12-17: the `@` neutralizer (tmk measured it on 1.0.106 with real attachments); the self-check does not repeat it (tmk's canary file is not built).
- *Settings.* grok loads Claude and Cursor rules, hooks, skills and MCP unless the ten `GROK_CLAUDE_*_ENABLED` and `GROK_CURSOR_*_ENABLED` variables are `false`; the profile sets them, and `GROK_DISABLE_AUTOUPDATER=1`. Its own skills stay listed to the model, which has no tool to run them.
- *Sessions.* grok keeps the call as a session in its own store (`~/.grok/sessions`); 1.0.106 has no flag to stop that (only `--no-memory`, which is set). omabrain keeps nothing of it.
- *Models and efforts.* `grok-4.7` (the default and the cheapest: `grok-4.7-build-fast` is "2x the price"), `grok-4.7-build-fast`, `grok-4.6`, `grok-4.5`. Efforts `low medium high xhigh` (`grok-4.5`: no `xhigh`); `none`, `minimal` and `max` are rejected by the CLI, so they map to the nearest word. Window 256,000.
- *Self-check.* One question, `ls` (`no_list_check`, above).

**copilot.**
- *Call.* `copilot --agent brain ...` with the prompt as all of stdin (no size limit; tmk tested 240 KB) and the system text in `.github/agents/brain.agent.md` of the empty call folder (`tools: []`). Copilot has no system prompt flag. The agent file is loaded without trust, which is safe because omabrain writes the only file of a new empty folder.
- *Output.* `--output-format json --stream off`: JSONL in Copilot's own schema. The answer is the `content` of the last `assistant.message` (its `model` names the model that answered, and `outputTokens` the output tokens); `session.usage_checkpoint` has `totalNanoAiu`, which is 10^-9 credit, at a cent a credit (a pong cost 0.0126 credit, $0.000126); `result` closes the stream with `exitCode`. The stream has no input token count (only `--usage-output-file`, written as the process ends, has it), so `Reply.TokensIn` is 0. The parser is `copilot-jsonl`. A tool shows as any `tool.*` event (`tool.execution_start`, `tool.shell_output`, ...) or as a non-empty `toolRequests` of a message.
- *Failure.* `result` with `exitCode` 1, and a line on stderr (`Error: Model "auto" does not support reasoning effort configuration (requested: "low")`). That is a bad answer, with the stderr line in its reason.
- *The tool lock.* A bare `--available-tools` does not turn tools off; an allowlist of one name that does not exist does (`--available-tools=nosuchtool`; the CLI says "Unknown tool name in the tool allowlist" and goes on), with `--deny-tool=shell,write,read,url,memory`, `--disable-builtin-mcps`, `--no-custom-instructions`, `--no-ask-user`, `--disallow-temp-dir` and `--no-auto-update` as the second line. Measured: asked for its tools it answered `NONE` and the init event shows `tools: []`; asked to run `ls`, no tool event. Measured with an agent file that allows every tool and no allowlist (`--deny-tool=shell` omitted): `tool.execution_start` for `bash ls`, which ran, and a message with tool requests; recorded as the test of a refused lock.
- *Sessions and the environment.* The CLI keeps a session in `~/.copilot`; there is no flag to stop it. The login comes from the `gh` keyring (`HOME` and `PATH` are enough; `COPILOT_ALLOW_PROCESS_SPAWN=0` would break it). `COPILOT_GITHUB_TOKEN`, `GH_TOKEN`, `GITHUB_TOKEN` and `COPILOT_HOME` pass only when the person set them. Skills still load as text; with no tool nothing can run them.
- *Models and efforts.* `auto` ("Copilot Fusion") picks a model for each task from the ones the plan allows, 10% cheaper than naming one; on a Pro account it picks the cheap MAI Code 2 Flash or GPT-5.6 Luna. It takes no effort word (`Model "auto" does not support reasoning effort`), so `model_efforts` gives it none. The default is `gpt-6-luna` (same list price, 10 credits per million input tokens), because Auto's pick (`mai-code-2-flash`) answered "done" with no action in 2 of 3 runs of the build task (decisions.md). The self-check runs on `auto`. The model list is the catalog of a Pro account (2026-12-16); the CLI lists none itself. Window 256,000, the smallest of the models Auto picks among.
- *Self-check.* Both questions, as for claude.

**Not verified.** Grok's `@` neutralizer and its `/name` prefix against a new grok version (the check does not exercise them), copilot's `@path` attachments (tmk: a path the model cannot read), the stop reason of a refusal on either CLI, and the effort words of every copilot model (only `gpt-6-luna` and `auto` were run).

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

**Failure.** Any error kills the process and removes its folder: a crash or an end of output with no result, a CLI error result, a tool event, a timeout (`Timeout`, 180 s by default, counted for one answer), and a cancel. The error kinds are as before (`down`, a bad answer, the context's error). The next call finds no process and replays the record. A cancelled round is in no record, so a cancel cannot corrupt anything. The process runs in a group of its own, so the kill reaches its children.

**Repairs and fallback as messages.** A repair is two messages after the record: the refused answer as the assistant's, then the user's "Your last answer was refused, and none of its actions ran. The problem: ...". A live process takes it as a normal next message (it extends what it saw). The repair is not kept in the record, so once the round has a valid answer the process has seen two messages that the record does not hold, and the next round is a cache miss: the process restarts and replays the record. Repairs are rare; the cost is one start-up. A fallback brain gets the record as it stands (no repair), from the start, so it never sees the first brain's refused answers.

**Cost and tokens.** `total_cost_usd` in a result is the sum since the process started, so a call's cost is the difference from the call before (measured 2026-12-17, claude 2.1.345: 0.000177, 0.000313, 0.000394, 0.000469 for four rounds of one process). `usage` is the call's own, with `cache_read_input_tokens` growing as the cache fills (759, 1089, 1560, 1672). The model comes from the `init` event, which only the first call of a process sees; later replies take it from the process.

**Measured** (2026-12-17, claude 2.1.345, haiku, effort low, a four-round turn on one process): 1.1 s for the first round, which includes the start-up and the system prompt, then 0.8, 0.9 and 0.8 s. Slice 1 paid 1 to 3 s for each round.

Not built: a process kept across requests, and an idle timeout (a turn that ends releases its processes, so none idles). If omabrain is killed with SIGKILL its processes are not released; they lose their stdin and the CLI should exit when its input ends (not tested for a kill). A stray result that arrives after the next call has begun can still shift one answer; one that is already waiting at the next call replaces the process.

## HTTP (`openai`)

Built in the third slice (`internal/brain/openai.go`). One call is one non-streaming `POST {url}/chat/completions`, where `url` ends in `/v1`. The body holds `model`, `stream: false`, the messages (a `system` message when there is system text, then the request's messages with their roles, so a task is a real multi-turn conversation), and `reasoning_effort` when an effort was asked. Streaming waits for a use: the answer is one JSON object (see [terminal.md](terminal.md)).

- **Effort.** A brain that lists `efforts` gets the request mapped by the effort scale ([data-model.md](data-model.md)). A brain that lists none sends the effort as asked, and the server decides. If the server answers 400 and the body names `reasoning_effort`, omabrain asks again once without it, and remembers: the brain sends no effort for the rest of the process. The reply then reports its effort as `-` (`brain.EffortDropped`). A reply that sent an effort names it. A reply to a call that asked for none leaves it empty.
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

A missing file declares nothing. An unknown key is refused by name, and so is a key of another kind (`url` on an `agent-cli` brain), a repeated name, a bad effort, a negative cost, and a `url` that holds a user, a query or a fragment. There is no `api_key` key: a key is never stored, only the name of its variable or file. A declared brain has `source` `declared`. `cost` is one number, or a table of model to number (`cost = { sonnet = 3, haiku = 1 }`; a model with no entry costs `0`).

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
