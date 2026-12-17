# Terminal

omabrain is a line-oriented terminal program, like a shell. It has no full-screen layout and no separate input field. tmk-os drew its own input bar inside a full-screen interface, and the owner found that wrong.

Plain `omabrain` starts the terminal. `omabrain -p "request"` runs one request without it ([standards.md](standards.md)). `--model` and `--effort` apply to both. `--brain NAME` pins a `-p` turn to a role or a brain; in the terminal the same is `/NAME text`. `--skill NAME` runs a `-p` request with a skill; in the terminal the same is `/NAME text` when NAME is a skill. `--context` prints `/context` and exits. Every turn in both is routed, falls back, and is logged ([routing.md](routing.md)). `-p` prints the first brain and its reason on stderr (`omabrain: claude (best score)`), and each fallback line; after the turn it prints the transcript's path (`omabrain: transcript PATH`) and git's line ([The git line](#the-git-line)) on stderr; the answer is on stdout alone.

## How it behaves

- **The prompt is the terminal's own line.** You type after a prompt, as in bash. The prompt is the working folder and `> `, such as `~/github/omabrain> `. A folder that does not fit is shortened to `.../parent/folder`.
- **Output goes to the terminal's scrollback.** Each finished round prints above the prompt: what the brain said, then one line for each action with its result. A run's output goes under its line, cut to 10 lines. These are the same lines that `-p` prints, from one function (`Round.Text` in `internal/act/format.go`). Selection, copy, search, and scrolling are the terminal's own features.
- **No streaming yet.** The answer prints when its round ends, not token by token. A brain's answer is one JSON object ([tool-loop.md](tool-loop.md)), so a half-written answer would show half a JSON text. Streaming waits until `say` can be read out of a half-written answer.
- **No alternate screen.** omabrain never switches to the terminal's alternate screen. When you quit, everything stays in the scrollback.
- **Interactive programs get the real terminal.** A shell line runs as `bash -c LINE` in omabrain's working folder. omabrain hands the terminal to the program, so `less`, `vim`, and `git rebase -i` work, then takes it back when the program exits. A non-zero exit prints `[exit N]`.
- **`cd` is omabrain's own**, because a child cannot change its parent's folder. `cd`, `cd DIR`, `cd ~`, and `cd -` change the working folder, which the prompt, shell lines, and the brain's tools then use. A line such as `cd a && ls` runs in bash.
- **It works in any terminal.** omabrain uses no feature of one terminal emulator. On Omarchy, it runs in the default terminal.

Which lines go where is the dialect of [layers.md](layers.md) and [standards.md](standards.md): `?` forces the brain, `!` forces the shell, and a known `/name` is a command. A line that starts with a program or builtin runs as shell only when it has shell syntax (`-x`, a pipe, a quote, `$`, `=`) or no sign of a request; a function word such as `the` or `to`, or a final `?`, sends it to the brain. So `make test` and `ls ./src` run, `make a plan` and `find the bug in loop.go` go to the brain, and `echo it works` goes to the brain too, so write `! echo it works` to force the shell.

## Keys

| Key | What it does |
|---|---|
| Enter | Runs the line |
| Alt+Enter, Ctrl+J | Adds a line to the input. Shift+Enter does too, in a terminal that reports it. |
| Paste | A bracketed paste arrives as one input, with its newlines. Enter runs it. |
| Up, Down | Walk the history. Up on the first row of the input recalls the line before. The line being typed comes back at the end. |
| Ctrl+R | Searches the history, newest first. Type to narrow. Ctrl+R again goes to an older match. Enter or any other key puts the match in the prompt without running it. Esc, Ctrl+C, or Ctrl+G leaves. |
| Ctrl+C | While a request runs, cancels it. omabrain stays, and what you typed stays. On an idle prompt, clears the line. |
| Ctrl+D | On an empty line, exits (and cancels a running request). |

The history is kept in `$XDG_STATE_HOME/omabrain/history`, or `~/.local/state/omabrain/history`. It holds the last 1000 lines, one per file line, with newlines written `\n`. A blank line and a repeat of the last line are not kept. The file is private to the user (mode 0600).

## What shows while a request runs

- One status line above the prompt names the brain, the model, the router's reason (`pinned`, `best score` or `exploring`), the round, the elapsed time, and the cost so far, such as `[claude haiku | best score | round 2 | 14s | $0.0210]`. It reads `[choosing a brain | ...]` while the first discovery runs, and follows the turn to the next brain after a fallback, which also prints its one line. The status line is part of the view, which is redrawn in place, so it never fills the scrollback. It changes every second and at each round.
- A failed request prints one line that starts with `omabrain:` and gives the error. A cancelled one prints `^C request cancelled`.
- You can type while a request runs. A shell line runs at once. A brain line prints `busy: ...` and stays in the prompt, so you can run it when the request ends.

## Commands

A line of the form `/name` is a command for omabrain, a skill, or a role. [standards.md](standards.md) gives the rule that tells `/clear` from `/usr/bin/ls`.

| Command | What it does | Built |
|---|---|---|
| `/clear` | Starts a new task record | yes |
| `/cost` | Shows this session's requests, tokens, and cost | yes |
| `/brains` | Lists each brain: name, kind, source, local or remote, whether it is down, blocked or has its tools on (the state, with the reason a failed tools-off check gave), passes and tries from the log, and its account's headroom. Also the roles, and what discovery could not read. | yes |
| `/brains refresh` | Runs discovery again, and reads `brains.toml` and `roles.toml` again | yes |
| `/context` | Prints the instruction files read for this folder, the skill count (found, in the catalog, user-only), the size of the system text in bytes and the estimate in tokens, and the load warnings | yes |
| `/transcript` | Prints the path of the last request's transcript file ([data-model.md](data-model.md), "Transcript") | yes |
| `/help` | Lists the lines and keys, then the skills by name | yes |
| `/undo` | Restores the files the last task changed | no, waits for undo |
| `/NAME text` | Runs the turn on the role or brain `NAME`, or when `NAME` is a skill, with that skill | yes |

Every role of `roles.toml` and every brain is a `/NAME` too. Brain names cannot hold a `/` (a name is letters, digits, `.`, `_` and `-`), so every brain name passes the `/name` rule. When a command has the same name, the command wins and `/brains` says that `/NAME` cannot pin it. A pin whose brain fails still falls back. `/NAME` alone prints its usage. The names known are those at the moment of typing: a brain that discovery has not found yet is not a command, so a `/NAME` typed in the first seconds goes to a brain as an ordinary line. An unknown `/name` goes to the dialect like any other line, so it reaches the brain. `/clear` while a request runs prints `busy`. The set grows only when a use appears. Command names, role names, brain names, and skill names share one space. On a clash, the command wins, then the role or brain, then the skill. `/help` marks a skill that a command, role or brain hides (`/brains` says the same of a brain that a command hides); omabrain does not log a warning.

**`/SKILL text`.** `NAME` is a skill of the working folder, found in the folders of [standards.md](standards.md), user-only ones too. The turn is an ordinary routed turn, and its first message holds the working folder, the earlier requests, then the skill (its folder and the full text of its `SKILL.md`), then `# Request` and your text. `/SKILL` alone runs the skill with the request "Follow the skill NAME." There is no way to pin the brain of a skill turn yet. The skills known are those of the last build of the system text: at the start, after each `cd`, and at each turn, so a skill added in the middle of a session is `/name` after the next turn. The task record shows the turn as `/SKILL text`.

**Notices.** A problem found while loading the instructions and skills (at the start, after `cd`, or when a file changed) prints once as `omabrain: ...` lines, and never fails a turn.

## The task record

A task record lasts across requests, so a follow-up such as "show that file" knows what came before. For each earlier request it keeps the request, the model that answered it, what that model said, and one line for each action with its result. It leaves out the actions' output, because a brain that needs a file reads it again. It keeps the last 20 requests, cuts each say to 300 characters and each request to its newest 30 action lines (a turn ends with its commits, docs and checks), and tells the brain how many it left out. Its first line tells the brain that another model may have answered and that the files may have changed since, because the next turn may be on another brain, which must not take that work for its own. A request that failed or was cancelled stays in the record with a note, with the rounds that finished before; a cancelled round leaves nothing. `/clear` starts a new record. The code is `Task` in `internal/act/task.go`; `-p` has no record.

## The git line

A brain's report of what it did can be wrong, so after a turn whose working folder is in a git repository, the terminal prints one line under the final say, from git itself and not from the brain: the commits HEAD gained since the turn started (their count and up to 3 subjects, newest first) and the files changed and not committed (a count, untracked files included), such as `git: 2 new commits (Fix the typo; Add a test), 1 file uncommitted`, `git: 1 new commit (Fix the typo), nothing uncommitted` or `git: no new commits, 3 files uncommitted`. It counts commits since the turn started, whoever made them: the person may commit from another terminal meanwhile.

When HEAD is no longer a descendant of the commit it named at the start (a rebase, a switch of branch, a reset, an amend), the commits on it are not the turn's, so the line does not count them. It says `git: HEAD moved from abc1234 to def5678, nothing uncommitted` (`to no commit` when HEAD names none).

The line is left out outside a repository, and when the turn changed nothing git can see: HEAD and a fingerprint of the uncommitted changes are as they were when the turn started, so a folder that was already dirty says nothing until the turn changes it. The fingerprint is `git status --porcelain -z` (so a repository that hides untracked files, such as a dotfiles repository in the home folder, is not walked for them) and the size and time of each file it names; no file is read and nothing is diffed. An untracked folder is one line of the status, so its files are listed (never more than 5,000, and only inside that folder) for the count and the fingerprint. The whole repository is covered, not only the working folder. omabrain's own state folder is left out, because the turn writes its transcript there.

Git runs under the turn's context and a deadline of 3 seconds (`gitfact.Deadline`) for all the calls of the start and of the end. A repository that is too slow for that (a folder inside a huge home-folder repository, a 1 GB file modified in place) gets no line, and Ctrl+C stops git. A cancelled turn shows no line. `-p` prints the line on stderr in text mode, and holds it in the `git` field of `--output-format json`, which also names the transcript in `transcript`. A failed turn gets the line too. The code is `internal/gitfact` (`Format` is pure; `Begin` and `Watch.Line` run `git`, with the repository variables of omabrain's own environment removed).

## The transcript

Every turn writes one JSON-lines file under `$XDG_STATE_HOME/omabrain/transcripts/` (`~/.local/state/omabrain/transcripts/`), so that what a brain was told and said can be read when its report and the files disagree. `/transcript` prints the file of the last request, and `-p` prints it on stderr after every turn, so a person who checks a turn always knows where to look. The file's lines are in [data-model.md](data-model.md), "Transcript".

## The program

`internal/term` is a Bubble Tea v2 program in inline mode, with the `textarea` of bubbles v2 as the line editor. Finished output goes through `tea.Println`, and a shell line through `tea.ExecProcess`. A turn runs in a goroutine and sends each round to the program. Tests drive the model's `Update` with key and result messages, with the three outside calls (print, run a child, tick) as fields they replace. `scripts/smoke-term.sh` drives the built binary in a headless tmux server.

[layers.md](layers.md) lists the line prefixes `?` and `!`. [standards.md](standards.md) describes `@path` mentions, which are not built yet.
