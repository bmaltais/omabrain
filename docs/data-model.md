# Data model

Every core type is listed here. A field marked "optional" may be absent. Every other field is required.

## Brain

A brain is one way to reach a model.

| Field | Type | Meaning |
|---|---|---|
| `name` | string | Unique name, such as `claude` or `omarchy-qwen3.5-2b` |
| `kind` | `agent-cli`, `openai`, or `command` | The transport. See [brains.md](brains.md). |
| `models` | list of strings, optional | Models this brain can run |
| `model` | string, optional | The default model |
| `efforts` | list of efforts, optional | Efforts this brain accepts |
| `effort` | effort, optional | The default effort |
| `does` | set of `text`, `vision` | What the brain can take in |
| `context` | int | Context window in tokens. When unknown, the loop uses the profile's `window` (claude: 200,000) or `brain.DefaultWindow` (32,000) ([tool-loop.md](tool-loop.md), "Long turns"). |
| `cost` | number, or a table of model to number | Relative cost of one call, which only breaks a tie between equal scores. `0` means free. The router's price of a model is the catalog's ([Price](#price)). |
| `local` | bool | True when the model runs on a machine the owner controls |
| `timeout` | duration | Longest wait for one answer. `0` means 10 minutes for a local `openai` brain and for an agent CLI, else 3 minutes. |
| `source` | `declared` or `found` | Where the brain came from |

Each kind adds its own fields:
- `agent-cli` adds `profile` and `exe`.
- `openai` adds `url`, plus either `api_key_env` or `api_key_file`, and `max_tokens` (the cap on one answer; `0` means 16,384).
- `command` adds `command`, an argv list.

omabrain stores the name of a key's variable or file, never the key itself. It reads the key at call time.

In Go the Brain is `brain.Spec` (`internal/brain/spec.go`); `brains.toml` and the found brains use the same fields, with the TOML keys above. Details of the built type:
- `does` lists `text`, `vision`. An empty list means `text`.
- `context` is `0` when unknown; `Spec.Window()` then gives the profile's window or the default. `timeout` is a duration string in TOML (`"90s"`); `0` means `Spec.CallTimeout`'s default: 10 minutes for a local `openai` brain and for an agent CLI, else 180 s.
- `cost` is one number, or a table of model to number. A model with no entry in the table costs `0`.
- `efforts` empty means the brain lists none. An `agent-cli` brain then takes none, because its profile lists them. An `openai` or `command` brain sends the effort as asked and lets the server decide.
- `source` is set by omabrain, never by the file.
- A found `agent-cli` brain has cost `0`, because the CLI reports the real cost of each call in its reply.

A brain's `Reply` also names the effort the call used: the effort that was sent, `-` when the server refused it and the call ran without it, and empty when none was asked or the transport does not say.

A provider's account limits are not part of a brain. They are `discover.Headroom`, keyed by provider name ([brains.md](brains.md), "Account headroom").

## Price

The price catalog (roadmap 2.7, [routing.md](routing.md), "Prices"): the expected cost of a typical call of a brain on a model, in US dollars, known before the first call. `internal/brain/catalog.toml` is built in; `catalog.toml` in the config folder (`~/.config/omabrain/`) is merged over it, entry by entry and key by key. In Go: `brain.Catalog`, `brain.Price`.

| Key | Type | Meaning |
|---|---|---|
| `[BRAIN."MODEL"]` | table | One entry. The model name is quoted when it holds a dot. |
| `price` | number | Dollars of a typical call (45,000 tokens in, 1,500 out). Not negative. `0` is free. Required in the merged catalog. |
| `source` | string | A URL; `estimate` when no source states it; `local` for a local brain with no entry; `override` for an entry of the owner's file that names none. |
| `as_of` | string | The date the source was read. |
| `note` | string | What the price assumes. A subscription's says `weight`: its list API price, a quota weight in the same unit. |

An unknown key is an error. A brain or model with no entry has no known price.

## Effort

Effort is one ordered scale: `none` < `minimal` < `low` < `medium` < `high` < `xhigh` < `max`.

A brain accepts a subset. omabrain maps a requested effort to the highest accepted effort at or below it, so a pin never costs more thinking than asked: `high` on a brain that takes `low` and `xhigh` is `low`. If no accepted effort is that low, omabrain uses the lowest accepted effort (`none` on a brain that starts at `low` is `low`).

## Role

A role names a kind of work, such as `chat`, `build`, or `review`. A role may pin a brain, a model, and an effort. An unpinned part is left to the router. `roles.toml` holds one table for each role with the keys `brain`, `model`, and `effort` (`-` or a missing key means unpinned; a model needs a brain), and the table `effort_by_brain` (an effort for one brain, by name; `effort` is the default for the others). It is read by `route.ParseRoles` into a map of role name to `route.Pin`. The table `[arms]` (not a role) maps a brain's name to the array of models the router chooses among, read by `route.ParseArms`; a brain with no entry has the built-in list. See [routing.md](routing.md), "Arms".

## Agent definition

A reusable child-turn definition is one Markdown file in a global or project agent folder. Its YAML frontmatter has `name`, `description`, and optional `role`, `brain`, `effort`, `model`, `prompt`, and `step_limit`; the Markdown body is the child-only system instruction.

| Field | Type | Meaning |
|---|---|---|
| `name` | string | Unique agent name; defaults to the filename without `.md` or `.agent.md` |
| `description` | string | Short catalog description and default task description |
| `role` | string, optional | Existing router role to use; outcomes still count under `subagent` |
| `brain` | string, optional | Brain pin, combined with `role` when both are set |
| `effort` | effort, optional | Effort override for the child turn |
| `model` | string, optional | Exact model name for the child turn (`TurnOpts.Model`, the `--model` rule), or a class (`small`, `medium`, `large`, `top`) or `local`, which cuts the router's arms to that set ([routing.md](routing.md), "Classes"). With `brain`, the pinned brain gets a model as named; without, a brain that lists it takes it. A model no brain lists, or a class that selects no arm, does not stop the agent: the turn warns and routes as if unset. |
| `prompt` | `full` or `lean`, optional | `full` (the default): the child's system text is the parent's, then the body. `lean`: `act.System` (`act.NativeBase` for a native brain) then the body only, with no instructions text and no skill catalog, and the "return a concise summary" line is not added to the task (the body owns the output contract). |
| `step_limit` | integer, optional | Maximum child rounds, from 1 through the turn limit (`act.MaxRounds`, 500). Unset uses that limit. |
| body | Markdown | Appended to the child's system text (the parent's, or the protocol alone when `prompt: lean`); never added to parent turns |

A native `claude-native` parent is told every loaded definition (`--agents`: name, description, body as the prompt), and its own Agent tool then reaches it by name ([tool-loop.md](tool-loop.md), "Routed children").

Global definitions under `~/.agents/agents/` and `~/.claude/agents/` load before project definitions under the matching folders. Project definitions override global names, nearer folders override farther ones, and `.agents/agents/` wins a same-folder collision. Within one folder, the first valid filename in sorted order wins. Invalid files are skipped with a warning.

JSON child actions name a definition with optional `agent`; native child requests accept `agent`, `agent_name`, `agentName`, or (claude's Agent tool) `subagent_type`. Both retain the existing required task `prompt`.

## Task record

A task record is the truth about one task. A live CLI process is only a cache of the record.

A brain receives the record as messages (docs/brains.md, "Live processes"). The loop builds them for each turn:
1. a user message: the working folder, the task's earlier requests (the compact form below), the shell lines since the previous request (below), a skill run by name, and this request;
2. for each round, the brain's answer text as an assistant message, then a user message with the results of its actions (`Results:` and one numbered entry for each action, or `No action ran.`) and "Continue: answer with one JSON object, as before." (after an answer that set `more` to false but held actions, a line that says they ran only now). The message also keeps each result apart (`brain.Message.Parts`) and the words after them for a brain that takes functions (`Next`), so a tools brain pairs each result with its call and is worded for its own format, whichever brain made the round

A repair is two more messages for that round only (the refused answer, then the refusal, both marked `Repair`) and is not in the record; a nudge after a refusal is the same. The record is pruned in place when it passes 60 % of the brain's window: the results of old rounds become one line for each action and the newest 15 % of the window stays whole ([tool-loop.md](tool-loop.md), "Long turns"). The brain's own answers are never changed, and the turn's rounds keep every result in full. A brain that fails is replaced by the next, which gets the same messages. In the interactive terminal, a held CLI session spans requests and receives only the new prompt, newly accrued shell output or invoked skill text, and round results; the compact task record remains the replay source after a process/session restart. A `-p` call uses one session for one turn.

| Field | Type | Meaning |
|---|---|---|
| `id` | string | Task id |
| `entries` | list of entries | Every request, answer, action, and result, in order |
| `recap` | string, optional | The compacted summary of older entries |
| `seen` | map of brain name to entry index | The last entry each brain has received |

An entry is recorded only after its turn finishes. A failed or cancelled round leaves no entry. The terminal's record across requests (`act.Task`) keeps a shorter form: for each request, the request, the model that answered, its says, and one line for each of the newest 30 actions. A request whose turn failed or was cancelled stays in it, with a note, so that "try again" has something to refer to.

## Shell lines

The terminal keeps the shell lines that ran since the last brain turn (`act.ShellLog`, part of `act.Task`). A held interactive CLI gets newly accrued shell lines alongside the new request; a new or restarted CLI gets them in the replay message. Shell lines are not kept in the task record. See [terminal.md](terminal.md), "Shell lines and the brain".

| Field | Type | Meaning |
|---|---|---|
| `command` | string | The line, at most 1 KB of its start |
| `exit` | int | The exit code; 128 plus the signal when a signal ended it, 126 when it did not run |
| `output` | string, optional | stdout and stderr together, as plain text, at most 4 KB of its end |

Known secret values are replaced with `[redacted]` in both `command` and `output` ([safety.md](safety.md), "Secrets").

The log holds at most 32 KB, counted as the prompt shows the lines; the oldest are dropped and counted. The first message of a turn is never pruned, so a full log stays in it for the whole turn, about 8,000 tokens.

## Answer

A brain answers with exactly one JSON object.

```json
{"say": "text for the person", "actions": [], "more": false}
```

`say` and `actions` are both optional. `more` asks for another round after the actions run; an answer with actions gets one whatever `more` says, and the turn ends on an answer with no action and `more` false. See [tool-loop.md](tool-loop.md) for each action.

## Outcome

omabrain appends one JSON line to `outcomes.jsonl` for each brain attempt of a turn (`outcome.Append`, in `internal/outcome`; see [routing.md](routing.md), "What a turn logs"): a `down` or `fail` line for each brain that failed, and one graded line for the brain that finished the turn. The file and its folder are private (0600 and 0700). The router reads only the tail of the log (`outcome.Recent(path, n)`, newest `n` lines, oldest first), so a long log costs nothing; a line cut short by a crash is skipped.

| Field | Type | Meaning |
|---|---|---|
| `time` | RFC 3339 time | When the call ended |
| `role` | string | The role of the turn (`retro` for the calls of `omabrain retro`, which have no `turn`) |
| `task` | string | The task type |
| `brain`, `model`, `effort` | strings | Who answered. `model` and `effort` are left out when the brain's own default ran. |
| `turn` | string | The turn's id: the name of its transcript without `.jsonl`. On every line of the turn, and on the `later` lines about it. Left out on lines from before turn ids and on a turn that kept no transcript. |
| `result` | `ok`, `fail`, `down`, `later`, `corrected`, or `asked` | `down` means the transport failed, or the CLI said its quota or rate limit is spent (`brain.ErrQuota`, for every CLI brain: a JSON-RPC error, an `is_error` result or an "Error:" notice; the reason is the CLI's own text, and the router does not retry that brain at higher effort). `fail` is also a turn stopped by the loop guard (the same actions three rounds in a row), a brain that refused twice, and a build or edit turn the person stopped after 5 rounds with no file changed (`why` `stopped`, tool-loop.md, Cancel). `later` is evidence about an earlier turn, found after it ended (below). `corrected` with no `turn` means you corrected an answer (it takes a pass back; old logs only); with a `turn` it is the same evidence as `later` with `corrected`, which the terminal writes. `asked` is a call outside the loop (`omabrain retro`) that reached its brain: nothing grades it, the router and the replay skip it, and `/usage` counts its cost. |
| `evidence` | `build_ok`, `build_fail`, `reverted`, or `corrected` | On a `later` line only: what was found about the turn named in `turn`. See [routing.md](routing.md), "Later evidence". |
| `why` | `pinned`, `fallback`, `sticky`, `sampled`, or `stopped` | Why the router picked this brain for this attempt (`Choice.Why`). Left out on lines from before router v2 and on `later` lines. The replay counts exploration from it. `stopped` is not a pick: it marks the `fail` line of a stopped runaway (`result` above), and the replay does not count it as exploration. |
| `secs` | number | Wall time of the call |
| `tokens_in`, `tokens_out` | ints | Token counts, when the transport reports them. Left out when 0. |
| `cost` | number | Cost of the call in US dollars, 0 for a free brain |
| `rounds`, `repairs`, `restarts` | ints | What the brain's part of the turn took: the rounds it answered, the corrected answers it was asked for, and the times its live process was started again and sent the record. Left out when 0. A turn with repairs or restarts has a transcript that shows where. |

A `later` line holds only `time`, `result`, `turn` and `evidence`: `{"time":"...","result":"later","turn":"20261217-100000-ab12cd","evidence":"build_ok"}`. It is appended after the turn, never merged into the turn's line. A reader gives each graded line its value from the `later` lines with the same `turn` (`route.Value`); a turn's id is unique, and a line whose turn has no `later` line keeps its grade.

The log holds no prompt text and no answer text, and no file content or hash.

## Transcript

One file for each turn, `$XDG_STATE_HOME/omabrain/transcripts/YYYYMMDD-HHMMSS-RANDOM.jsonl` (`internal/transcript`), mode 0600 in a 0700 folder; the time in the name is UTC. A folder that already exists is made 0700 too, and a link in its place is refused (the turn goes on without a transcript, and says so). omabrain keeps the newest 200 files and removes the older ones when a turn starts, never the file it has just made, even when a set-back clock makes that one sort oldest. It is the one place that shows what a brain was really sent and answered: the task record is compact, and the outcome log holds no text. Each line is a JSON object with a `type`:

| `type` | When | Fields |
|---|---|---|
| `start` | The turn begins | `time`, `dir` (the working folder), `root` and `allow_read` (only for a turn started with `--root`: the work root and the extra paths it could read, [safety.md](safety.md)), `request`, `system_bytes` and `system_sha256` (the system text's size and a short hash; the text itself is not written, `omabrain --context` rebuilds it) |
| `call` | After every ask of a brain, whether it answered or failed | `time`, `round` (from 1), `kind`, `brain`, `model`, `effort`, `replayed`, `sent`, `raw`, `error`, `secs`, `tokens_in`, `tokens_out`, `cache_read` and `cache_write` (the parts of `tokens_in` the CLI says were read from the prompt cache and written to it, left out when it says neither; the rest of `tokens_in` is new input), `cost`, `truncated` (true when the output cap cut the reply off; left out otherwise), and `format` and `thinking` (the answer format and the thinking switch the call used, [brains.md](brains.md); left out when the brain has none). For a brain in the `tools` format, `raw` is the JSON text the brain made from the calls |
| `tools` (on a `call` of a native brain) | A native brain made calls | A list, in order, of `{id, kind, title, paths, input, status, denied, output, exit, secs}`, with the output whole up to 16 KiB and no key value; also on a failed ask, for the calls it made before failing. A `call` of a native brain has `format` `native`, and its `raw` is the brain's words. |
| `end` | The turn ends | `stop`, `rounds`, `brain`, `model`, tokens and `cost` of the whole turn, `error` |

A call's `kind` says why it was made: `round` (the first ask of a round), `repair` (after an answer that did not parse, with the refusal sent back), `nudge` (after an answer that declined the request) or `fallback` (the first ask of a brain that took over after a failure). `sent` is the messages (`role` and `text`) the brain was sent that its process had not seen: with a live claude process only the newest message, and with a new process, a stateless brain or a failed call, every message of the request. `replayed` is true when a live process was started in the middle of the task and sent the earlier messages as one text, which is the restart the outcome line counts. `raw` is the reply text as it came, `error` is why a failed call failed, and an empty field is left out. The loop reports each call through `act.Loop.OnCall`; `brain.Reply` carries `Truncated`, `Replayed` and `Fresh` (how many of the request's last messages the transport sent; 0 is all of them).

The files hold file contents and command output, which already go to the brains. They stay on this machine, and every value that `act.Secrets` finds (the values of the brains' keys and of the environment variables whose name holds KEY, TOKEN, SECRET or PASSWORD) is replaced by `[redacted]` in the request, the sent messages, the raw replies and the errors before it is written. `/clear` does not remove them; the keep-200 rule does.

`omabrain retro` reads these files into a digest ([retro.md](retro.md)); it writes none. Its report is a Markdown file in `$XDG_STATE_HOME/omabrain/retro/`, 0600 in a 0700 folder, named like a transcript.

## Memory fact

A memory fact is one JSON line in `memory.jsonl`: `{"text": "...", "said": true, "time": "..."}`. `said` is true when you stated the fact. Facts you stated never fade.

## Saved task

One JSON file for each task in `$XDG_STATE_HOME/omabrain/tasks/`, mode 0600 ([terminal.md](terminal.md), "Session resume"). Name: 12 hex digits of the SHA-256 of the absolute working folder, `-`, the task's id, `.json`. Fields: `format` (1; a file of another format is skipped), `id`, `dir` (the absolute folder; a file whose `dir` is not the folder asked for is skipped), `updated` (Unix nanoseconds, rising within a process), `task` (`act.TaskRecord`: `dropped` and `entries`, each with `request`, `by`, `says`, `actions`, `note`) and `watch` (`blend.WatchState`: the turns that wait for evidence, with `id`, `dir`, `before` (absolute path to the hash of the file before the turn), `checked` and `built`). It holds no file text and no key.
