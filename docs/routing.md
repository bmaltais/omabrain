# Routing

The router answers one question for each turn: which brain, model, and effort. It is a pure function of the turn's role and task type, the brains, the outcome log, the account limits, and the time.

## The starting rule

The rule is tmk's `pick` (`packs/brains/pick.c`), ported to Go.

1. If the turn's role pins a brain, use that brain. A typed `/NAME text` pins the role or brain `NAME` for that turn.
2. Otherwise, keep the brains that can take the turn's input, such as vision for an image.
3. Drop each brain that was `down` in the last 60 s, and each brain already tried in this turn.
4. Drop each account whose usage is over its Omarchy `threshold`, until its `resetsAt` time.
5. Score each remaining brain from its outcomes for this role and task type. If there are none, use all of its outcomes.

	```
	score = 100000 * passes / (tries + 2) - average cost - average seconds * 1000 / 36
	```

	A `corrected` outcome takes one pass back. The average time is capped at 300 s.
6. Take the brain with the best score. On one turn in ten, take the brain with the fewest tries instead, so that new brains get measured.

## Fallback

When a brain fails, the router runs again with that brain added to the tried list. The turn continues on the next brain. The person sees one answer.

## Task type

tmk guessed the task type from keywords (`classify_task` in `tmk/brains.py`): vision, build, ui, or command. omabrain starts with the same guess. A small local model may replace the guess later. That change waits on a measurement of its accuracy and its latency. See [open-questions.md](open-questions.md).

## What tmk's trials taught

- **The log scores answers, not correct answers.** Asked "17 times 23", a 2B model answered `echo "17*23"`, which printed the question. The log counted a pass. A free and weak brain then keeps winning on cost.
- **The router does learn per task type.** After one qwen failure on `ui`, the next `ui` request went straight to claude.
- **A large local model can do real work, slowly.** On one edit task, Qwen3.8 27B on the gx10 took 11 calls and 462 s for $0. Claude took 2 calls and 17 s for $0.26.

## The quality signal

omabrain grades a turn by what its task type asks for, not by whether the brain answered.

| Task type | Pass when |
|---|---|
| build | The build or the tests that the turn ran pass |
| edit | The turn changed at least one file |
| chat | The brain answered, and you did not correct it |

A turn that only says something when its type asks for a change is a fail. A correction from you appends a `corrected` outcome to the last turn.

## Not yet decided

- A ladder of models and efforts inside one brain, raising effort before changing model. tmk designed it but never built it.
- Whether to keep a task on one brain for its prompt cache, as OpenRouter's auto router does.
