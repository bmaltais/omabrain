# Tool loop

omabrain is the only actor. A brain proposes actions in its answer, and omabrain runs them.

## One protocol for every brain

Every brain answers in the same JSON text protocol, including HTTP models that support native tool calls. With one protocol, omabrain needs one parser and one set of tests, and a task can move between brains in the middle.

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

## Actions

The first version has five actions.

| `kind` | Fields | What omabrain does |
|---|---|---|
| `read` | `path`, `from` (optional), `lines` (optional) | Returns the file's lines |
| `edit` | `path`, `old`, `new` | Replaces the one exact match of `old` with `new`. If `old` matches zero times or more than once, the action fails. |
| `write` | `path`, `text` | Writes the whole file |
| `search` | `pattern`, `path` (optional) | Runs `rg` and returns matches, with a bounded size |
| `run` | `cmd`, `cwd` (optional), `timeout` (optional) | Runs `bash -c cmd` and returns the exit code and the output, with a bounded size |

An unknown action kind or an unknown field fails with a message that names it, and so does a missing field. omabrain never drops a field silently, because a dropped field is a change the brain believes it made. The answer object itself takes only `say`, `actions`, and `more`. One thing is tolerated: a single code fence around the whole JSON object, because claude adds it often.

The kind table in `internal/act/action.go` is the one place that lists the kinds. Each kind has one concrete Go type, and each row lists the fields it requires and the fields it may have.

Paths are relative to the working folder, and an absolute path is used as it is. Output is bounded:

| Action | Bound |
|---|---|
| `read` | 2,000 lines by default, at most 64 KB. A cut is announced with the line to read from next. |
| `search` | 32 KB, with the file name and line number on each match. No match returns `no matches`. |
| `run` | 32 KB, 60 s by default and 10 min at most. A cut keeps the head and the tail. A non-zero exit is a result, not a failure. A timeout fails the action with the output so far. |

The tools run through the `Tools` interface in `internal/act/tools.go`. `FS` is the real one, rooted at a folder. A test roots it at `t.TempDir()`.

## Rounds

0. omabrain asks the chooser for a brain (once, and again after a failure).
1. omabrain sends the messages of the record (the request, then each earlier round's answer and results).
2. The brain answers.
3. omabrain parses the answer. If the answer is not valid, omabrain adds the refused answer (as the brain's message) and the parse error (as the user's), and asks for a corrected answer. A turn allows at most 2 repairs per answer.
4. omabrain checks each action against the never-do list, then runs the actions in order. A blocked action fails with the reason. The other actions still run.
5. If `more` is true, the results go back to the brain as the next user message.

A turn stops after 20 rounds. The limits are tmk's (`tmk/prompting.py`). A measurement can change them.

What each round sends is the record as messages ([data-model.md](data-model.md), "Task record"): the working folder, the earlier requests of the task, the skill when the person ran one by name (`Loop.Skill`), and the request, then for each earlier round the brain's answer and a message with the results of its actions. Results are in full. A brain that keeps a live process sends only the messages the process has not seen ([brains.md](brains.md)); the others get all of them (the composer will cut this later). A repair is two messages after the record: the refused answer and the refusal. It is not kept for later rounds. The fixed system text is `internal/act/system.md`; `Loop.System` replaces it when set: the terminal and `-p` set it to the text of the working folder, with the instructions and the skill catalog ([standards.md](standards.md)).

A brain that is down, a bad answer, or an answer that stays invalid after the repairs does not end the turn: the loop tells its chooser, asks it for the next brain, and sends the same round, from the round's own messages (no repair), to that brain ([routing.md](routing.md), "Fallback"). The turn ends with an error only when no brain is left, or on a cancel.

## Lines beside a turn

While a turn waits for a brain, you can still type a shell command. The dialect layer runs it at once. A second request for a brain waits until the turn ends.

## Cancel

`Ctrl+C` cancels the turn. omabrain kills the brain's process (a live process is dropped, and the next call replays the record into a new one) and stops any running command. The cancelled round leaves no entry in the task record.
