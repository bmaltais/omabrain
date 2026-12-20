# Tool loop

omabrain is the only actor. A brain proposes actions in its answer, and omabrain runs them.

## One protocol for every brain

Every brain answers in the same JSON text protocol, including HTTP models that support native tool calls. With one protocol, omabrain needs one parser and one set of tests, and a task can move between brains in the middle. A brain whose server takes the actions as functions (an `openai` brain with `format = "tools"`, [brains.md](brains.md)) is no exception: the brain turns the calls into this text, so the loop sees the same answer. The loop sends the protocol as data with each request (`act.Protocol`: the JSON schema of the answer and each kind as a function, both built from the kind table), and a brain whose server can enforce it does.

```json
{
	"say": "Renamed the flag and updated the two callers.",
	"actions": [
		{"kind": "edit", "path": "cmd/main.go", "old": "-v", "new": "--verbose"},
		{"kind": "run", "cmd": "go test ./cmd/...", "timeout": 60}
	],
	"more": true
}
```

## Native brains

One exception to the one protocol, decided by the owner on 2026-12-17: a brain whose profile says `mode = "native"` (`copilot-native`, `grok-native`, `agy-native`) has its CLI run its own tools, so the loop has no actions to run and no JSON to parse. The protocol text is left out of its system text (`act.NativeBase`, `Loop.NativeSystem`: the same instructions, skills and environment, without the JSON schema).

- **A round** is one `session/prompt`: the brain's words (`Reply.Text`) and the calls the CLI made (`Reply.Tools`, [brains.md](brains.md), "Native tools"). The words become the answer's `say`, each call becomes a `Result` of an `act.Native` action (`act.ResultOf`: `Kind()` is `read`, `edit`, `run`, `fetch`, `tool`, ...; a run's output starts with `exit N`; a refused or unfinished call has an `Err`). Everything downstream sees them as it sees any result: the record, the outcome evidence (`run` calls are commands with exit codes, edit, delete and move calls are files changed), the transcript's `tools` list, the changed-file count, the repeat guard (the calls' kinds and inputs), and `-p --output-format json`.
- **Shown as they happen.** `Loop.OnTool` hears each call when it appears and when it ends (`Request.OnTool`). The terminal prints an ended call as a block (`look.Tool`) and names a running one in the status line; `-p` text prints the one-line form with the output tail. The round's own print leaves them out (`Result.Streamed`), and the pager (ctrl+o) shows them whole. A file an edit is about to change is hashed when its call appears, for the outcome's "later" evidence (`blend.Turn.beforeCall`).
- **An unfinished round.** The CLI ends its prompt on a refused call, or on a limit of its own. The reply then has `Unfinished`, and the loop treats it as `more`: the next message (`nativeText`) lists each call of the round in one line (kind, target, status or exit; output left out), says which calls were refused and that they are not to be tried again, and asks to continue. A round that finishes with words ends the turn. A native refusal is nudged in plain words (`nudgeNative`), not with the JSON text. When an ask fails or is cancelled after calls ran, those calls are the round's results anyway: they stay in the turn, the transcript, the task record and the evidence, and the brain that takes the round next is told of them (`carriedText`). A build or edit turn that ends having changed no file is nudged once (`idleNudgeNative`).
- **The context is the CLI's.** It compacts itself, and the loop does not prune a native record. The context size comes from `Reply.Context` (the CLI's `currentTokens`, not `TokensIn`, which sums every model call of the prompt). When an unfinished round ends with the context past 85% of the window (`HandoffPercent`), the loop ends the process (`brain.Release`) and says so; the next ask starts a new one whose first message is the record, which for native rounds is the list of calls above: a handoff brief, not the outputs.
- **Time.** A native ask is bounded by silence: no line from the CLI for the brain's timeout (10 minutes by default) fails it, a long build that keeps streaming does not.
- **A confined turn never takes one.** Under `--root` the router does not pick it (`TurnOpts.Confined`), and the loop leaves the brain (`ErrNativeConfined`) before asking, since its tools would run outside what `--root` holds ([safety.md](safety.md), "Native brains").
- **Routed children.** Native subagent permission requests are intercepted and run as a fresh child turn through the normal router. The provider call is refused because ACP cannot return an arbitrary child result as its permission reply; the child summary and evidence are supplied in the next continuation message and shown in the terminal's subagent result block. A requested background child runs inline. Child turns cannot delegate again. A named definition adds its body to the child's system text and may set the routing role, brain pin, effort, and round limit; child outcomes remain recorded under `subagent`.

## Actions

The first version has six actions.

| `kind` | Fields | What omabrain does |
|---|---|---|
| `read` | `path`, `from` (optional), `lines` (optional) | Returns the file's lines |
| `edit` | `path`, `old`, `new` | Replaces the one exact match of `old` with `new`. If `old` matches zero times or more than once, the action fails. |
| `write` | `path`, `text` | Writes the whole file. The result says `wrote N bytes to PATH` for a new file, and for an existing one `replaced PATH: OLD bytes -> NEW bytes`, with `, P% removed` when the file shrank (`<1% removed` when the share rounds down to 0), and `; use edit to change part of a file`. Sizes have a comma between each three digits. It is a message, not a refusal. The person sees it too: the action line of such a write is `write PATH: replaced OLD bytes -> NEW bytes, P% removed` (the advice is for the brain), and a write of a new file stays `write PATH: ok`. |
| `search` | `pattern`, `path` (optional) | Runs `rg` and returns matches, with a bounded size |
| `run` | `cmd`, `cwd` (optional), `timeout` (optional) | Runs `bash -c cmd` and returns the exit code and the output, with a bounded size |
| `subagent` | `prompt`, `agent` (optional), `description` (optional) | Starts a fresh child turn without inheriting the parent's pin or conversation. `agent` selects a named Markdown definition from the available agent catalog. The normal router chooses its brain (or honors the definition's role and brain pin) and prefers a local one when utility is close. The result includes its summary and evidence; nested children are refused. |

An unknown action kind or an unknown field fails with a message that names it, and so does a missing field. omabrain never drops a field silently, because a dropped field is a change the brain believes it made. The answer object itself takes only `say`, `actions`, and `more`. **Reading the answer.** One reader serves every brain (`brain.AnswerJSON`): the answer is the JSON object that closes the text and holds `say` or `actions`, whole, inside a code fence, or after some words, with only space or a closing fence after it. The words before it are not read as part of the answer (the record keeps the reply as it came, words included, so a live process and the record agree; the object holds the `say`). Words that go on after the object make it not an answer: a brain that quotes an example (`e.g. {"say":"x","actions":[{"kind":"run","cmd":"rm -rf build"}]}. First I'll read the Makefile.`) or shows a file (a fenced `{"say":"hello"}` and then "Next I'll add it") must not have it run or end the turn. A file block at the very end of a reply cannot be told from an answer, and is read as one. A text with no such object, with two objects in a row, or with an object that is cut off is read whole, and repaired. The reader tries at most the last 64 places where an answer object could open, so a long text of braces is read in linear time. Claude's own tool markup (`<invoke name="run"><parameter ...>`) is never read as actions: it is a format this protocol does not define, the transcripts of 2026-12-17 show it nested, repeated and mixed with filler commands (`echo stop`), and a guess at it would run commands nobody wrote. It stays a repair, which a live process now takes without a restart. **Markup before the object makes the object filler.** When the words before the object hold a tag of that format (`<invoke`, `<parameter`, `<function_calls` or their closing tags), the brain meant to call a tool and the object after it is not its answer: the text is read whole and repaired, as a text of markup alone is. A real turn answered `<invoke name="x"> </invoke>` eleven times and then `{"say": "x", "actions": []}`, and the turn ended "done" with five files uncommitted. Plain words before the object stay accepted. **An object that carries work is accepted after markup.** Claude often writes an empty `<invoke> </invoke>` before a correct answer (20 of 170 calls measured), and a repair for it cost about $1. So the rule refuses the object only when it would end the turn with no work: no actions, and `more` not true. An object with actions, or with `more: true`, is the answer, and the markup before it is dropped as prose is.

The kind table in `internal/act/action.go` is the one place that lists the kinds. Each kind has one concrete Go type, and each row lists the fields it requires and the fields it may have.

Paths are relative to the working folder, and an absolute path is used as it is. Output is bounded:

| Action | Bound |
|---|---|
| `read` | 2,000 lines by default, at most 64 KB. A cut is announced with the line to read from next. |
| `search` | 32 KB, with the file name and line number on each match. No match returns `no matches`. |
| `run` | 32 KB, 60 s by default and 10 min at most. A cut keeps the head and the tail. A non-zero exit is a result, not a failure. A timeout fails the action with the output so far. |

A turn started with `--root DIR` is confined: see "Confined turns".

The tools run through the `Tools` interface in `internal/act/tools.go`. `FS` is the real one, rooted at a folder. A test roots it at `t.TempDir()`.

## Confined turns

`omabrain -p REQUEST --root DIR [--allow-read PATH]...` runs the turn in `DIR`, which is its working folder, and keeps its actions inside it ([safety.md](safety.md), "A confined run"). `FS` has a `Confine` for this (`internal/act/confine.go`); without one, an action has full access.

- `edit` and `write` refuse a path that resolves outside `DIR`. `read` and `search` refuse one outside `DIR` and outside the `--allow-read` paths. The result is a failed action: `outside the work root DIR: refused (PATH)`.
- `edit` and `write` go through an `os.Root` of `DIR` (`FS.change`): the path is judged, and a folder swapped for a link after that cannot send the change out. `search` passes `rg` the path as it was judged.
- `run` is enforced by bubblewrap (`Confine.sandbox`, `FS.shell` in `internal/act/confine.go`): the file system read-only at the same paths except `DIR`, the scratch folder that omabrain makes for the turn and sets as `TMPDIR`, and the worker's own Go build cache, not the owner's (the module cache and the Go toolchain are read-only); `/tmp`, `/run` and the home folder empty and read-only, with only `DIR`, those Go folders, `--allow-read` paths and a worktree's git folder bound back (read-only binds first, and only when `.git` has git's shape for a linked worktree: `gitDirs`); no network (`GOPROXY=off`); its own process, IPC and session namespaces, so no `/dev/tty` and nothing left running; and an environment that is a list (`Confine.env`). A `go test ./...` in `DIR` works when the modules are cached. Without a usable `bwrap`, `run` fails with `run is refused under --root`.
- The git line after the turn runs git in the same sandbox, read-only, with the same environment list (`gitfact.BeginIn`, `Confine.GitSandbox`); with no sandbox there is none.
- The instruction files of `DIR` and their `@path` imports must resolve inside `DIR` or an `--allow-read` path (`layer.Env.Root`); `read` and `edit` refuse a FIFO and other files that are not regular.

What it does not confine (reads anywhere in a `run`, the worker's own writable Go cache, sockets on disk outside `/tmp` and `/run`) is listed in [safety.md](safety.md), "A confined run".

A bench or a chain gives each worker its own worktree and passes it, with what the brief names to read:

```
omabrain -p "$(cat task.md)" --brain nemotron --root ~/github/omabrain-bench-w1 --allow-read ~/notes/brief.md
```

A caller that wants to know whether a worker tried to leave reads the `failed: outside the work root` lines of `--output-format json` (`error` of an action) or of the transcript's calls. Run the worker from a worktree that has nothing the owner would miss: a linked git worktree cannot `git commit` under `--root` (its git folder is in the main repo), so the commit is the next tier's.

## Rounds

0. omabrain asks the chooser for a brain (once, and again after a failure).
1. omabrain sends the messages of the record (the request, then each earlier round's answer and results).
2. The brain answers.
3. omabrain parses the answer. If the answer is not valid, omabrain adds the refused answer (as the brain's message) and the parse error (as the user's, which says that none of its actions ran), and asks for a corrected answer. The two messages are marked `Repair` and are not in the record, but a live claude process knows them by the mark and stays in step ([brains.md](brains.md), "Repairs and fallback as messages"). A turn allows at most 2 repairs per answer. For a brain that sends functions the repair and the results messages say "calls" and "functions", not "JSON object". An answer that is empty because the output cap cut it is not repaired: the brain asks again with thinking off and fails the call if that is empty too ([brains.md](brains.md), "Thinking"). An answer that an `openai` brain's output cap cut off (`finish_reason: length`, text not empty) is repaired the same way, but the repair text says that the answer was cut off by the output limit, how many tokens it had, and asks for a shorter one (split a long file over several rounds); the transcript's call line carries `truncated: true`. The person does not see a refused answer.
4. omabrain checks each action against the never-do list, then runs the actions in order. A blocked action fails with the reason. The other actions still run.
5. If `more` is true, or the answer has actions, the results go back to the brain as the next user message. The turn ends on an answer with no action and `more` false. An answer that sets `more` to false and still holds actions wrote its `say` before they ran, so it is not the end: its results go back with a line that says so, and the brain answers again. Why: in the second dogfood turn (2026-12-17) a final answer ran `rm` on log files that no action had made, beside a say that claimed checks no action had run.

A turn stops after 500 rounds (`act.MaxRounds`). The limit is a guard against a spin, not against a full window: the loop prunes old results to stay inside the window ("Long turns"), and repeats are caught by the guards below. It was 20 (tmk's `tmk/prompting.py`), then 100; a feature takes more than that. Two repairs for each answer stay as tmk had them.

What each round sends is the record as messages ([data-model.md](data-model.md), "Task record"): the working folder, the environment (`environ.Facts`: the OS, the shell, the date, the git state, and the names, never the values, of a few variables that are set), the earlier requests of the task, the skill when the person ran one by name (`Loop.Skill`), and the request, then for each earlier round the brain's answer and a message with the results of its actions. Results are in full. A brain that keeps a live process sends only the messages the process has not seen ([brains.md](brains.md)); the others get all of them (the composer will cut this later). A repair is two messages after the record: the refused answer and the refusal. It is not kept for later rounds. To a brain that takes functions the same two messages are a chat the server accepts: a tool message for each call of the refused answer ("this call did not run"), then the refusal as a user message. `Loop.OnCall` hears every ask of a brain, a repair's, a nudge's, a fallback's and a failed one too, with what was sent that the brain had not seen: the transcript is written from it ([data-model.md](data-model.md), "Transcript"). The fixed system text is `internal/act/system.md`; `Loop.System` replaces it when set: the terminal and `-p` set it to the text of the working folder, with the instructions and the skill catalog ([standards.md](standards.md)).

A brain that is down, a bad answer, or an answer that stays invalid after the repairs does not end the turn: the loop tells its chooser, asks it for the next brain, and sends the same round, from the round's own messages (no repair), to that brain ([routing.md](routing.md), "Fallback"). The turn ends with an error only when no brain is left, or on a cancel.

## Long turns

A turn of 500 rounds must neither overflow a brain's window nor lose the thread. Before each call the loop sizes what the brain holds, in tokens, and when that passes 60 % of the chosen brain's window, `act.Prune` cuts the record. The size is the larger of two numbers:

- **The estimate**: the system text and every message, bytes divided by four (`brain.EstimateTokens`, the same estimate as `/context`).
- **The measure**: what the brain's own last call said (`Reply.TokensIn`, which on claude counts cache reads and writes too, so it is the whole prompt), plus the tokens that call wrote (`TokensOut`), plus the estimate of the results the record has gained since (`current.floor`).

The estimate cannot see thinking. A live claude process keeps what it thought in its own context, and omabrain never gets that text: only its token count. On 2026-12-17 a 22-round turn at effort high measured 210,884 input tokens (190,602 of them cache reads) where the estimate said 84,000, and the prune never fired. The measure is therefore the truth when the brain reports one, and the estimate stays the fallback for a brain that reports no tokens (a command brain) and for the first call. The cut works on the estimate, since a process that is started again is sent the record and nothing else.

The measure is true only of the process that made it. A cut replaces the live process (next paragraph), so the loop forgets the measure when it cuts, and the next decision rests on the estimate until the next reply measures the new process. A change of brain forgets it too.

The cut:

- The results of older rounds become one line for each action, the line the person sees (`Result.Line`): `read internal/act/loop.go: 212 lines`, `run go test ./...: exit 1`, `edit a.go: failed: old matches 0 times`. The `[N more lines; read from M]` note of a read is not counted as a line, and a count from a cut output has a `+` (`2+ matches`). The first message that is cut starts with a note that older results were cut and that the brain can read again.
- The newest results stay word for word while they fit in 15 % of the window and the record stays under 40 % of it (`act.LowPercent`). The newest results message is kept whole whatever its size.
- The request and the brain's own answers are never changed. A round with no action has nothing to cut.
- No model call is made. `Prune` is a pure function over the record (`internal/act/prune.go`). It returns a new record, and a record it just pruned comes back unchanged (idempotent). The Turn's own rounds, and so `-p`'s output, the outcome grade and the task record, keep the full results; only what is sent is shorter.

The window is the brain's: the spec's `context` when it has one (a found openai brain reports it; the gx10's qwen3.8 reports 131072), else its profile's `window` (claude: 200,000), else `brain.DefaultWindow`, 32,000 tokens. The default is low on purpose: too low only cuts old results early, and too high overflows the brain. A claude result also reports the real window of the model that answered (`modelUsage`, `contextWindow`: 1,000,000 for haiku 5.5 in `testdata/streams/claude-answer.jsonl`). The loop takes the smaller of that and the pick's window (`current.window`): a smaller real window wins, and the profile's 200,000 stays a deliberate cap below a model's 1,000,000 (decisions.md, "the claude working window"). The status line's `ctx` share uses the same number (`Round.Window`) with the same measured input tokens, so it shows what the prune acts on. When the pick moves to a brain with a smaller window after a failure, the record is pruned again for it, and results already cut stay cut.

**A prompt limit.** The grok CLI shows the model only an excerpt of a prompt past about 100,000 bytes ([brains.md](brains.md), "Grok"). The pick carries `PromptLimit` (`brain.Spec.PromptLimit`: the profile's `prompt_bytes`, less a tenth for the transcript's own words, in tokens; 0 for none). It bounds one prompt, not the record and not the window: a brain that keeps its conversation (a live process, a saved session: `brain.Holds`) is sent only the new messages, so the loop applies `act.Fit` only to a call that sends the whole record, the first of a session or the one after a prune, and cuts old results (system text not counted) once the record passes the limit. A single new message past the limit fails as a bad answer, as before. The person sees `the record passed what grok takes in one prompt (about 22275 tokens): 1 older results cut to one line each (about 16587 tokens, from 32952)`.

**Steps, not every round.** A prune changes the messages a live claude process has seen, so that turn's next call restarts the process, replays the record, and pays for it once without the prompt cache. A local or HTTP brain loses its server's prompt cache past the cut in the same way. The cut is therefore deep and kept: a prune brings the record down to at most 40 % of the window, shrinking the kept tail when it must, and the cut stays in later rounds. The next prune comes when the record has grown past 60 % again, at least 20 % of the window of new results later. On claude's 200k window the 15 % tail fits under 40 %, so a prune happens about once per 90,000 tokens of new results. One case still prunes often: when the system text and the brain's own answers alone pass 40 % of the window, a prune can only cut all but the newest results, and the next round crosses 60 % again. That happens to a brain with a small window and the owner's full instructions and catalog (about 10,000 tokens). The fixes are a catalog sized for each brain (roadmap 3.3) and a local model's recap of the record (4.3).

When a prune happens the person sees one line (`the record passed 60% of the window: 3 older results cut to one line each (about 11273 tokens, from 12375)`), or, when the measure caused it, `the context passed 60% of the window (131204 tokens measured): 9 older results cut to one line each (about 52000 tokens after)`. A restart replays the record without the thinking, so the next call usually measures far less than the one before. When only the measure passed the trigger and nothing can be cut (the results are short, or already cut), the loop still ends the brain's live process (`brain.Release`) and forgets the measure, so the next call replays the record without the thinking, paying the uncached call once as a cut does. The person sees `the context passed 60% of the window (131204 tokens measured) with nothing to cut: the brain's process restarted to drop its thinking`.

## Streaming

The loop has `OnSay(text)` and `OnThinking(chunk)`, both optional, and `ShowThinking`. When either callback is set, each brain call carries an `OnText` that feeds the reply's pieces to an `act.SayReader` and calls `OnSay` with the `say` text so far (whole each time, so that the text of a repair or of a fallback call replaces the one before it); thinking pieces go to `OnThinking`. `-p` sets none, so a brain does no streaming work for it.

The reader follows the top-level members of the first object, skips the values it does not want (strings, nested objects and arrays), decodes the escapes of the `say` string (newline, quote, `\uXXXX` and surrogate pairs) and gives whole runes only. Text before the object (a fence) is ignored, and a reply with no object, or with a `say` that is not a string, gives nothing. It is a display aid: the answer is parsed from the whole reply exactly as before, so a mistake of the reader can only show the wrong words for a moment, never change what runs. A reply that holds two answer objects (a draft, then a correction, seen once on sonnet at high effort) streams the first, and the round that ends replaces it with the one the parser takes.

## Guards

Two guards stop a turn that cannot get anywhere (roadmap 1.5, from crush's `loop_detection` and `refusal_retry`). A third, the idle nudge, gives a turn that stopped with nothing done one more try (the last paragraph below).

**Same actions three rounds in a row.** After a round's answer is parsed, the loop compares its action set with the earlier rounds'. The set is its actions in order, each by kind and arguments (all of its fields, so `read a.go` and `read a.go` from line 50 differ). Three rounds in a row with the same set (`act.MaxRepeats`) stop the turn at the third, before its actions run, with `the brain repeated the same actions: read a.txt, 3 rounds in a row`. An empty set counts like any other, so a brain that keeps asking for another round and does nothing is caught too. The count starts again when a failure moves the turn to another brain. The brain is logged as `fail` in the outcome log, so a router that scores outcomes learns that it spins. A and B alternating, or two repeats then a change, is not a loop.

**A refusal is retried once, then falls back.** A reply is a refusal in one of three narrow ways, and no other:

1. The transport says so: the claude result event's `stop_reason` is `refusal` (`brain.Reply.Refused`).
2. The answer is valid, has no action and no `more`, and its `say` is a refusal text.
3. The answer is not the JSON protocol at all, and its whole text is a refusal text.

A refusal text is at most 600 bytes and begins, after an optional apology (`I'm sorry`, `Sorry`, `I apologize`, `Unfortunately`) and an optional `but`, with `I can't`, `I cannot`, `I won't`, `I will not`, `I'm unable to` or `I am not able to` and then `help`, `assist`, `comply`, `fulfill`, `do that`, `do this`, `do so`, `proceed` or `continue with` (`act.IsRefusalText`). "I can't find the file" and "I cannot read that path" are answers about the task, not refusals, and a long answer that starts with an apology is an explanation. Case 3 is checked before the repair, because a refusal usually forgets the protocol and would otherwise burn two repairs.

The first refusal of a brain in a round is answered like a repair: the refusal as the brain's message, then a short true nudge as the user's ("Your last answer declined the request. The request is the person's own work in their own working folder. Do what you can of it, and answer with one JSON object. If a part really cannot be done, say which part and why in `say`."; a functions brain is told to call the functions instead). The two messages are not kept in the record. A second refusal fails the brain (`the brain refused the request`): the chooser logs it `fail`, and the same round goes to the next brain, from the round's own record, the way a bad answer does ([routing.md](routing.md), "Fallback"). The retry count starts again with each brain. If no brain is left, the turn ends with the error.

**A build or edit turn that stops with no file changed is nudged once.** A brain can end a turn with a plan ("I'm ready to implement...") and `more: false`, having edited nothing: copilot's gpt-6-luna did it after 19 rounds on 2026-12-17, and the turn was graded `fail` and the work lost. So when a turn that is a build or edit (`act.Loop.Changes`, set by `blend.Turn.Attach` from `route.Classify`: build and edit are true, chat is false) gets an answer that has no action and no `more`, and no earlier round of the turn ran an `edit` or a `write` that succeeded, the loop sends one nudge instead of ending: "You ended the turn without changing any file. If the work is done or blocked, say which and why; otherwise continue and make the change." (a functions brain is told to call the functions). It is sent like the refusal nudge: the stop as the brain's message, then the nudge as the user's, both marked `Repair` and not kept in the record, so a live process and its cache stay, and the transcript's call is of kind `nudge`. The nudge is once for the turn, not for each brain; a second such stop ends the turn as it would have. A refusal is judged first and is not nudged this way. A chat turn is never nudged, and neither is one that changed a file. A failed edit, and a file changed by a `run` command, do not count as a change: a turn that only runs a check ("run the tests") is nudged once too, and answers that it is done, one extra call.

## Lines beside a turn

While a turn waits for a brain, you can still type a shell command. The dialect layer runs it at once. A second request for a brain waits until the turn ends.

## Cancel

`Ctrl+C` cancels the turn. omabrain kills the brain's process (a live process is dropped, and the next call replays the record into a new one) and stops any running command. The cancelled round leaves no entry in the task record. A stop of a build or edit turn (`Loop.Changes`) that has finished `act.StopMinRounds` (5) rounds, and in which no file changed, is a runaway: the chooser hears it as `act.ErrStopped`, and logs one `fail` line for the brain and model that answered, with `why` `stopped` (data-model.md). The round the stop cut short is not counted. A stop before the fifth round, a chat turn, and a turn that changed a file log nothing, as before. Why: a grok build turn of 38 rounds with no file changed, stopped with Esc on 2026-12-17, left no line, so the router never learned that the brain had run away.
