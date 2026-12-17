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

An unknown action kind or an unknown field fails with a message that names it. omabrain never drops a field silently, because a dropped field is a change the brain believes it made.

## Rounds

1. omabrain sends the prompt.
2. The brain answers.
3. omabrain parses the answer. If the answer is not valid, omabrain sends back the parse error and asks for a corrected answer. A turn allows at most 2 repairs per answer.
4. omabrain checks each action against the never-do list, then runs the actions in order. A blocked action fails with the reason. The other actions still run.
5. If `more` is true, the results go back to the brain as the next prompt.

A turn stops after 20 rounds. The limits are tmk's (`tmk/prompting.py`). A measurement can change them.

## Lines beside a turn

While a turn waits for a brain, you can still type a shell command. The dialect layer runs it at once. A second request for a brain waits until the turn ends.

## Cancel

`Ctrl+C` cancels the turn. omabrain kills the brain's process and stops any running command. The cancelled round leaves no entry in the task record.
