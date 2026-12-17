# Terminal

omabrain is a line-oriented terminal program, like a shell. It has no full-screen layout and no separate input field. tmk-os drew its own input bar inside a full-screen interface, and the owner found that wrong.

## How it behaves

- **The prompt is the terminal's own line.** You type after a prompt, as in bash. The line editor supports history, search through history, cursor movement, and multi-line paste.
- **Output goes to the terminal's scrollback.** A brain's answer streams into the scrollback as it arrives. Selection, copy, search, and scrolling are the terminal's own features.
- **No alternate screen.** omabrain never switches to the terminal's alternate screen. When you quit, everything stays in the scrollback.
- **Interactive programs get the real terminal.** When a line runs a program such as `vim`, `htop`, or `git rebase -i`, omabrain hands the terminal to that program, then takes it back when the program exits.
- **It works in any terminal.** omabrain uses no feature of one terminal emulator. On Omarchy, it runs in the default terminal.

## What shows while a turn runs

- One status line under the streaming output names the brain, the model, the effort, the round, and the cost so far. The status line is replaced in place, so it never fills the scrollback.
- Each action prints one short line as it runs, such as `edit cmd/main.go` or `run go test ./cmd/...`, followed by its result.
- A failed brain prints one line, such as `claude failed (timeout), trying grok`.

## Commands

A line of the form `/name` is a command for omabrain, a skill, or a role. [standards.md](standards.md) gives the rule that tells `/clear` from `/usr/bin/ls`.

| Command | What it does |
|---|---|
| `/undo` | Restores the files the last task changed |
| `/clear` | Starts a new task record |
| `/brains` | Lists the brains, their state, and their scores |
| `/cost` | Shows today's spending |
| `/NAME text` | Runs the turn on the role or brain `NAME` |

The set grows only when a use appears. Command names, role names, and skill names share one space. On a clash, the command wins, then the role, and omabrain logs a warning.

[layers.md](layers.md) lists the line prefixes `?` and `!`. [standards.md](standards.md) describes `@path` mentions.
