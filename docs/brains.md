# Brains

A brain is one way to reach a model. omabrain has three kinds. Each kind maps the effort scale into its own call.

## Agent CLI (`agent-cli`)

An agent CLI carries a subscription that the owner already pays for. omabrain uses it as a model transport only.

A profile describes one CLI. The shipped profiles start from tmk's `packs/brains/agents/{claude,grok,copilot}.toml`. A profile has these fields:

| Field | Meaning |
|---|---|
| `exe` | The program. omabrain finds it on `PATH`. On Omarchy, `PATH` holds Omarchy's account wrappers, such as `~/.local/state/omarchy/agent-accounts/bin/claude`. |
| `argv` | The command line, with the holes `{exe}`, `{system}`, `{model}`, and `{effort}` |
| `tools_off` | The words that turn every tool off |
| `parser` | `claude-stream-json`, `copilot-jsonl`, or `text` |
| `live` | True when one process can stay open for a whole task |
| `models`, `efforts` | What the CLI accepts |
| `env` | Variables to set or clear in the child's environment |

Every call runs in an empty temporary folder, with no saved session, no settings, no memory, and no MCP servers.

### Why the tools stay off

The tool lock is about correctness, not about safety. If a CLI also acted, two tool loops would change the machine, and the task record would stop being the truth.

The lock is fragile, so omabrain checks it for each CLI version:
1. Ask the CLI to list its tools. It must answer `NONE`.
2. Ask the CLI to run `ls`. The output must show zero tool events.
3. Enable the profile only when both checks pass.
4. Check again when the CLI's version changes.

Every later answer is also scanned for tool events. A tool event turns the profile off for that CLI version.

Known traps, from tmk's probes on 2026-12-16:
- `grok --tools ""` turns every tool on. So does an unknown tool name.
- grok attaches any `@path` in the prompt, and expands a leading `/name` into a skill. omabrain prefixes the prompt with `Input:` and neutralizes `@` in every text it sends to grok.
- grok loads Claude and Cursor settings unless `GROK_CLAUDE_*_ENABLED=false` and `GROK_CURSOR_*_ENABLED=false` are set.
- A bare `copilot --available-tools` turns every tool on.
- copilot has no system prompt flag. omabrain writes the system text as an agent file in the temporary folder.

### Live processes

The claude CLI can stay open for a task (`--input-format stream-json`). omabrain keeps one live process per brain and task. Any failure, cancel, or timeout kills the process. The next call starts a new one and replays the task record into it.

## HTTP (`openai`)

omabrain sends `POST /v1/chat/completions` with streaming, `model`, and `reasoning_effort`. If the server rejects `stream` or `reasoning_effort`, omabrain retries once without it. The outcome then records `effort` as `-`. omabrain refuses redirects and sends the key as a `Bearer` header.

Small local thinking models need `reasoning_effort` set to `none` or `low`. In a tmk trial, qwen3.5-2b spent 9.6 s and 16,000 tokens thinking, then returned an empty answer. At `none` it answered in 0.25 s.

## Command (`command`)

Any program that reads the prompt on stdin and writes the answer on stdout. `{model}` and `{effort}` may appear as argv words.

## Discovery

omabrain builds found brains from Omarchy's own files at start, and again when those files change.

| Source | Found brain |
|---|---|
| `~/.local/state/omarchy/agent-local/status.json`, for running models on loopback | `omarchy-RECIPE`, an `openai` brain with the key file `~/.config/omarchy/agent-local/key`, cost `0` |
| `~/.config/omarchy/agent-local/remotes/HOST.json`, for paired machines | `HOST-RECIPE` at `https://DNS/local-ai/RECIPE/v1`, with the key file `remotes/HOST.key` |
| `omarchy agent account list --json` | One `agent-cli` brain for each shipped profile whose CLI is signed in. The account's `limits` and `threshold` go to the router. |
| `/usr/share/omarchy-local-ai/recipes/RECIPE.toml` | Capabilities: `kind`, `reasoning_efforts`, and vision when the command has `--mmproj` |

Rules:
- Only text models become brains. An image or music model cannot answer a turn.
- Capabilities come from the recipe. Probing the server is not enough, because some runtimes do not answer llama-server's `/props`.
- omabrain reads key files only at call time. It never prints them, logs them, or puts them in a record.
