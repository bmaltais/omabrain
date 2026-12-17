# Layers

A layer does something smart around the brains, so that each brain call is smaller, better, or not needed at all. Layers were the part of tmk-os that made it feel smart. The weights kernel under them was not.

## Kept layers

| Layer | What it does | Evidence from tmk-os |
|---|---|---|
| Composer | Builds each prompt from only what the task needs: the system text, the AGENTS.md instructions, the skill catalog and the active skills, memory facts, and the record entries this brain has not seen | On tmk's friction bench (2026-12-16), three dev tasks took 13.2 s inside tmk and 36.6 s with plain `claude -p`. Context sizing, a skill, and a read tool made the difference. |
| Skills | Lists every skill in the prompt. A brain reads a skill's full text only when a request needs it. Every brain gets the same skills. | Same bench. A brain-written `edit-app` skill removed the file-layout hints from later prompts. |
| Dialect | Runs a line that is a shell command directly, with no brain | "List the files in /etc" ran as `ls /etc` in 9 ms. |
| Memory | Keeps facts you told it, shared by every brain | Each agent CLI keeps its own memory. A shared memory follows the task across brains. |
| Undo | Lets every change be taken back | tmk's main rule: the answer to "it could break something" is undo, not a rule that forbids it |

### Dialect rules

Applied in this order (`layer.Classify` in `internal/layer`, a pure function):

- A line that starts with `?` always goes to a brain.
- A line that starts with `!` always runs as a shell command.
- A line whose first word is `/name`, with no other `/`, and `name` is a known command is a command for omabrain ([standards.md](standards.md)).
- A line whose first word is a shell builtin or a program on `PATH` runs as a shell command. `/usr/bin/ls` is a program.
- Every other line goes to a brain.

A request that starts with a program's name, such as `make a plan`, runs that program. See [open-questions.md](open-questions.md).

### Skills format

omabrain implements the Agent Skills specification. The brain decides which skill to activate, so omabrain does not guess. tmk matched skills on the host instead. See [standards.md](standards.md) for the folders, parsing, and activation.

## Dropped layers

| tmk layer | Why it is dropped |
|---|---|
| Reflex and sleep | They replay answers to repeated lines. No hit rate was ever measured, and development work rarely repeats a line. |
| Grown kernel tools and evolve | They compile C into weights. A brain that writes a script to `~/.local/bin` does the same natively. |
| ui, style, apps, desktop, and components | They built tmk's own desktop. Omarchy is the desktop. |
| policy, gate, trust levels, the web mark, and `:approve` | These were the main source of friction. The owner's friction inventory of 2026-12-15 lists a Settings button that was refused because it was not a typed line. One click cost up to 3 brain calls. |

## Layers a brain grows

In tmk, a brain could grow new features inside the OS. omabrain may allow the same through plugins: programs that speak JSON on stdin and stdout at fixed hook points, such as before routing, before composing, and after a turn. No plugin system gets built until a first real plugin needs one. See [open-questions.md](open-questions.md).

## Smarter layers with local models

A small model on the RTX 3090 or the gx10 could do layer work for free:
- classify each request's task type for the router;
- judge whether a turn did what was asked;
- write the recap when a task record grows too long.

Each one waits on a measurement. In tmk's trials, a 2B model failed at building, but classifying and judging are smaller jobs.
