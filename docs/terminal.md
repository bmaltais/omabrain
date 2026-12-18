# Terminal

omabrain is a line-oriented terminal program, like a shell. It has no full-screen layout: its input is a box in the inline view, under the scrollback ([terminal-look.md](terminal-look.md), "The frame"). tmk-os drew its own input bar inside a full-screen interface, and the owner found that wrong.

Plain `omabrain` starts the terminal. `omabrain --demo` shows it on a scripted turn, with no real model ([terminal-look.md](terminal-look.md), "Demo mode"). `omabrain -p "request"` runs one request without it ([standards.md](standards.md)). `--model` and `--effort` apply to both. `--brain NAME` pins a `-p` turn to a role or a brain; in the terminal the same is `/NAME text` for one request and `/model NAME` for the session ([`/model`](#model)), and `-p` reads `/NAME text` too ([`/` lines with `-p`](#-lines-with--p)). `--no-fallback` keeps every turn on its first brain: a brain that fails, or a pin that cannot be served, fails the turn and no other brain answers ([routing.md](routing.md), "Fallback"). `--skill NAME` runs a `-p` request with a skill; in the terminal the same is `/NAME text` when NAME is a skill. `--context` prints `/context` and exits. Every turn in both is routed, falls back, and is logged ([routing.md](routing.md)). `-p` prints the first brain and its reason on stderr (`omabrain: claude (best score)`), and each fallback line; after the turn it prints the transcript's path (`omabrain: transcript PATH`) and git's line ([The git line](#the-git-line)) on stderr; the answer is on stdout alone.

The look the terminal is being built to (colour, blocks for what the brain said and did, markdown, a live area) is [terminal-look.md](terminal-look.md). This page says what it does now.

## How it behaves

- **A banner at the start** names omabrain, its version and commit, the folder and the brains found ([terminal-look.md](terminal-look.md), "Elements").
- **A status line is always under the input**: what Enter will do, the brain, the effort, the context share, the session cost and a key hint ([terminal-look.md](terminal-look.md), "The live area").
- **The input is a line in a box.** You type after a prompt, as in bash, in a rounded box at the end of the scrollback (under 30 columns, without the box). The prompt is the working folder, such as `~/github/omabrain> `. A folder that does not fit is shortened to `.../parent/folder`.
- **The prompt shows where the line will go.** The last character follows what you type, key by key: `$` shell, `?` brain, `/` command, and for an empty line `>`, or `…` while a request runs ([What shows while a request runs](#what-shows-while-a-request-runs)). It comes from the same dialect function that Enter uses, so `/NAME text` for a role, brain or skill shows `/`. All four are one column wide, so the line does not move. In the scrollback a line is echoed after `›`: a shell line with its prompt, any other in bold alone.
- **A failed shell line is offered to a brain.** When a line ends with a non-zero exit, `command not found` too, the next empty prompt shows `? LINE`, unsent. Enter sends it: the brain gets the line as the request, and the shell lines with their output as below, so it sees what failed. Any other key drops the offer, and so does a paste; what you type then is your own line. There is no offer after Ctrl+C (exit 130), after a line forced with `!`, or when you already have text in the prompt. The offer takes one row, cut with `...`, and Enter sends the whole line. Known secrets are replaced in what is sent ([safety.md](safety.md), "Secrets").
- **Output goes to the terminal's scrollback.** Each finished round prints above the input as blocks, with an empty line before each and a gutter `▎` at its left ([terminal-look.md](terminal-look.md), "Elements"):
  - What the brain said, under `●`, indented 2 cells and wrapped at spaces, with its markdown drawn ([terminal-look.md](terminal-look.md), "Elements", "Answer"): headings and `**bold**` are bold, `` `code` `` is cyan, both without their marks; a fenced block stands behind a dim `│`, its lines whole and with no syntax colour; a list item hangs under its text when it wraps; a `>` quote is dim; a link is its text and then its URL, dim. A table, and all else, is printed as it came.
  - One block for each action: `● Read PATH` with `⎿ N lines`; `● Search "PATTERN" in PATH` with `⎿ N matches` or `⎿ no matches`; `● Edit PATH` with `⎿ +A −R` and under it the diff: the removed lines with `-` (red), then the added ones with `+` (green), each whole and with its line number, at most 20 of them before `… +N lines (ctrl+o)` ([terminal-look.md](terminal-look.md), "Diff view"); `● Write PATH` with `⎿ N lines, new file` or, when it replaced a file, `⎿ N lines, was 18,240 bytes, 96% removed`, so that a person sees that a file was replaced, not changed in part; `● Run COMMAND` with `⎿ exit 0 · 1.0s` (red when not 0) and under it the last 8 lines of its output, after `… +N lines (ctrl+o)` when there were more (the note of cut bytes is not counted). A failed action reads `⎿ failed: ...` in red. `+` after a count means the middle of the output was cut. Ctrl+O is not built yet (unit 6).
  - omabrain's own notices start with `!` (a fallback, a warning), `✗` (a request that failed) or `⎿` (a request you stopped). They stand behind a `│`, as the output of a command does.
  - A line of output, of a diff or of code that is wider than the screen is wrapped by the terminal and goes on without the gutter, so that it copies as one line.
  - After the turn, behind `│` and, on the last line, `╰`, the footer: one line for each brain it used, such as `claude sonnet · 4 rounds · 52s · 18.2k in / 1.4k out · $0.0310`, and after a fallback `grok grok-4 after claude (rate limited) · ...`. The time is that of asking the brain and running its actions. Then [the git line](#the-git-line).
- **Colour.** The terminal uses only the 16 terminal colours, so its theme recolours everything ([terminal-look.md](terminal-look.md), "Palette"). With `NO_COLOR` set to anything, or when its output is not a terminal, it prints the same glyphs with no colour. `-p` is always plain: it prints each round's say, then one line for each action with its result, a run's output under its line folded the same way (`Round.Text` in `internal/act/format.go`), with no footer. What a brain, a command or git wrote is made plain first in both: no colours or other escape sequences, no control characters, of a redrawn line only its last state. The JSON output of `-p` keeps the text as it came. Everything printed above the view goes through the row-count rule of [terminal-look.md](terminal-look.md) ("The row-count rule"), which writes tabs as spaces. In the coloured style the paths of Read, Edit, Write and Search blocks, the path that `/transcript` prints and the http and https URLs of an answer are terminal hyperlinks (OSC 8, [terminal-look.md](terminal-look.md), "Links"), so a click opens them where the terminal supports that. omabrain does not capture the mouse. `-p`, the plain style and shell output have none. Selection, copy, search, and scrolling are the terminal's own features. The output of your shell lines is not touched by any of this.
- **No streaming yet.** The answer prints when its round ends, not token by token. A brain's answer is one JSON object ([tool-loop.md](tool-loop.md)), so a half-written answer would show half a JSON text. Streaming waits until `say` can be read out of a half-written answer.
- **No alternate screen.** omabrain never switches to the terminal's alternate screen. When you quit, everything stays in the scrollback.
- **Interactive programs get a real terminal.** A shell line runs as `bash -c LINE` in omabrain's working folder, under util-linux `script`. `script` gives it a pseudo-terminal, passes the keys and the window size through, and shows its output as it comes, so `less`, `vim`, and `git rebase -i` work, and omabrain keeps a copy of the output ([Shell lines and the brain](#shell-lines-and-the-brain)). A non-zero exit prints `[exit N]`; a line that a signal ends counts 128 plus the signal, as in bash, so Ctrl+C gives `[exit 130]`. Output that ends in the middle of a line gets its newline, so the prompt does not cover it.
- **`cd` is omabrain's own**, because a child cannot change its parent's folder. `cd`, `cd DIR`, `cd ~`, and `cd -` change the working folder, which the prompt, shell lines, and the brain's tools then use. A line such as `cd a && ls` runs in bash. A program given by its path (`./x.sh`, `scripts/check.sh`, `~/bin/x`) is looked up from that folder and your home.
- **It works in any terminal.** omabrain uses no feature of one terminal emulator. On Omarchy, it runs in the default terminal.

Which lines go where is the dialect of [layers.md](layers.md) and [standards.md](standards.md): `?` forces the brain, `!` forces the shell, and a known `/name` is a command. A line that starts with a program or builtin runs as shell only when it has shell syntax (`-x`, a pipe, a quote, `$`, `=`) or no sign of a request; a function word such as `the` or `to`, or a final `?`, sends it to the brain. So `make test` and `ls ./src` run, `make a plan` and `find the bug in loop.go` go to the brain, and `echo it works` goes to the brain too, so write `! echo it works` to force the shell.

## Keys

| Key | What it does |
|---|---|
| Enter | Runs the line. On an empty prompt with an offer, sends the offer to a brain |
| Esc | While a request runs, stops it and keeps the finished rounds. Idle, drops an offer |
| Alt+Enter, Ctrl+J | Adds a line to the input. Shift+Enter does too, in a terminal that reports it. |
| Paste | A bracketed paste arrives as one input, with its newlines. Enter runs it. |
| Up, Down | Walk the history. Up on the first row of the input recalls the line before. The line being typed comes back at the end. |
| `/` | As the first character of the input, opens the menu of what `/NAME` reaches ([The `/` menu](#the--menu)). Up, Down, Tab, Enter and Esc work on it while it is open. |
| Ctrl+O | Shows the last request whole in `$PAGER` (`less -R` when it is unset): every action head, each output and diff unfolded, the answers. While a request runs, it shows the request so far. It writes the text to a private file (mode 0600) in the state folder, removed when the pager ends; with `NO_COLOR` the file has no colour, and it never has links. With no request yet, or a pager that fails, it prints a notice. |
| Ctrl+R | Searches the history, newest first. Type to narrow. Ctrl+R again goes to an older match. Enter or any other key puts the match in the prompt without running it. Esc, Ctrl+C, or Ctrl+G leaves. |
| Ctrl+C | While a request runs, cancels it. omabrain stays, and what you typed stays. On an idle prompt, clears the line. |
| Ctrl+D | On an empty line, exits. A running request is cancelled, and omabrain waits for it to end, at most 5 s, so that its transcript and outcome lines are whole. |

`/exit`, `/quit`, and a line that is exactly `exit` (nothing else on it) do the same as Ctrl+D, by the same code, and work while a request runs. `exit 3`, `exit;` and `! exit` stay shell lines, which end only their own shell.

The history is kept in `$XDG_STATE_HOME/omabrain/history`, or `~/.local/state/omabrain/history`. It holds the last 1000 lines, one per file line, with newlines written `\n`. A blank line and a repeat of the last line are not kept. The file is private to the user (mode 0600).

## What shows while a request runs

- **A running request does not look idle.** A line above the box starts with a spinner that moves five times a second, the empty prompt ends in `…` in place of `>`, and the status line says `running`. The input stays live, and a typed line keeps the mark of its route. All are part of the view, so none adds a line to the scrollback.
- That working line names the brain, the model, the router's reason (`pinned`, `fallback`, `sticky` or `sampled`), the round, the action now running, the time and the tokens out, such as `⠹ claude haiku (sampled) · round 2 · Run go test ./... · 14s · ↓ 1.2k · esc to stop`. It reads `choosing a brain` while the first discovery runs, and follows the turn to the next brain after a fallback, which also prints its one line. It changes with the spinner, at each action and at each round. The cost is on the status line.
- A failed request prints `✗ omabrain:` and the error. A cancelled one prints `⎿ stopped (esc)` or `⎿ stopped (ctrl+c)`, with `after round N` when rounds finished. The footer then names what it used.
- You can type while a request runs. A shell line runs at once. A brain line prints `! busy: ...` and stays in the prompt, so you can run it when the request ends.

## Commands

A line of the form `/name` is a command for omabrain, a skill, or a role. [standards.md](standards.md) gives the rule that tells `/clear` from `/usr/bin/ls`.

| Command | What it does | Built |
|---|---|---|
| `/clear` | Starts a new task record | yes |
| `/cost` | Shows this session's requests, tokens, and cost | yes |
| `/brains` | Lists each brain: name, kind, source, local or remote, whether it is down, blocked or has its tools on (the state, with the reason a failed tools-off check gave), passes and tries from the log, and its account's headroom. Also the roles, what discovery could not read, and the text models a paired machine shares that no pairing connects, with the command that pairs each ([brains.md](brains.md)). | yes |
| `/brains refresh` | Runs discovery again, and reads `brains.toml` and `roles.toml` again | yes |
| `/context` | Prints the instruction files read for this folder, the skill count (found, in the catalog, user-only, and how many came from plugins), the size of the system text in bytes and the estimate in tokens, and the load warnings | yes |
| `/transcript` | Prints the path of the last request's transcript file ([data-model.md](data-model.md), "Transcript") | yes |
| `/help` | Lists the lines and keys, then the skills by name | yes |
| `/exit`, `/quit` | Leave omabrain, as Ctrl+D does. A line that is exactly `exit` does too ([Keys](#keys)) | yes |
| `/effort` | Shows the effort the next request asks for, and where it comes from ([Effort](#effort)) | yes |
| `/effort LEVEL text` | Runs one request at effort `LEVEL` | yes |
| `/undo` | Restores the files the last task changed | no, waits for undo |
| `/model` | Opens the picker of brains and models in the live area ([`/model`](#model)) | yes |
| `/model NAME` | Pins the session to a brain, a role or a model that a brain lists; `/model auto` clears the pin | yes |
| `/NAME text` | Runs the turn on the role or brain `NAME`, or when `NAME` is a skill, with that skill | yes |

Every role of `roles.toml` and every brain is a `/NAME` too. Brain names cannot hold a `/` (a name is letters, digits, `.`, `_` and `-`), so every brain name passes the `/name` rule. When a command has the same name, the command wins and `/brains` says that `/NAME` cannot pin it. A pin whose brain fails still falls back. `/NAME` alone prints its usage. An unknown `/name` (no command, role, brain or skill of that name, and no file or folder) prints `unknown command /name (see /help)` and sends nothing, so a mistyped command or one of another tool, such as Claude Code's `/model` was, never reaches a brain as a request. It prints at once, even while a request runs. A line that starts with a path is not one: `/tmp is full` and `/etc/hosts has a typo` are requests, and `/usr/bin/ls` runs. The names known are those at the moment of typing, so a brain that discovery has not found yet is unknown for the first seconds. `/clear` while a request runs prints `busy`. The set grows only when a use appears. Command names, role names, brain names, and skill names share one space. On a clash, the command wins, then the role or brain, then the skill. `/help` marks a skill that a command, role or brain hides (`/brains` says the same of a brain that a command hides); omabrain does not log a warning.

**`/SKILL text`.** `NAME` is a skill of the working folder, found in the folders of [standards.md](standards.md) or in an enabled Claude Code plugin (named `plugin:skill`, so `/pstack:poteto-mode request`), user-only ones too. The turn is an ordinary routed turn, and its first message holds the working folder, the earlier requests, then the skill (its folder and the full text of its `SKILL.md`), then `# Request` and your text. `/SKILL` alone runs the skill with the request "Follow the skill NAME." In the terminal there is no way to pin the brain of a skill turn yet; with `-p`, `--brain` pins it. The skills known are those of the last build of the system text: at the start, after each `cd`, and at each turn, so a skill added in the middle of a session is `/name` after the next turn. The task record shows the turn as `/SKILL text`.

### The `/` menu

Typing `/` as the first character of the input opens a menu **under the input box**, in the live area (never the scrollback). It lists everything `/NAME` reaches, each name in the colour of its kind and a dim kind word at the right edge, so the kind reads without colour (`NO_COLOR`): commands of omabrain (blue, `command`), skills (green, `skill`: those of folders and of plugins, `plugin:skill`, and the user-only ones that the brain's catalog leaves out; the list `/help` gives), brains (magenta, `brain`) and roles of `roles.toml` (yellow, `role`). A name two kinds share is listed once, for the kind that wins ([Commands](#commands)). Each row has the name and its one-line description, cut to the width, dim. It is not drawn with `-p`.

- **Each letter after `/` filters,** by name only, ignoring case. Best first: the name starts with the query; a word of the name starts with it (words end at `-`, `_`, `:` and `.`); the query is the start of the initials of the words (`ica` is improve-codebase-architecture); the query is made of the starts of some of the words, in order (`pmo` is `pstack:poteto-mode`: `p` of `pstack`, `mo` of `mode`); its letters are in the name in order (`impcode`). A tie goes to a command, then a skill, a brain, a role, then the shorter name, then the alphabet. No match shows one dim row, `no match`.
- **At most 8 rows,** the one under the cursor marked `▸` and bold, with `↑ N more` and `↓ N more` when the list is cut. A terminal with room for fewer than 3 rows shows no menu, so the view always fits ([terminal-look.md](terminal-look.md), "The row-count rule").
- **Keys.** Up and Down (or Ctrl+P and Ctrl+N) move and stop at the ends. Tab puts the name and a space in the input and closes the menu. Enter on a command that takes no text runs it (`/hel` then Enter runs `/help`); on a skill, a brain, a role or `/effort` it completes as Tab does, because they need text after them. When the whole name is already typed, Enter submits the line as it stands. Esc closes the menu and keeps the text; typing again opens it. The menu is closed by a space, a newline, a second `/` (a path), or text that no longer starts with `/`, and a line recalled from the history or by Ctrl+R does not open it. With no row, Enter submits the line, which prints `unknown command` as before.
- **The status line** says `↑↓ move · tab complete · esc close` in place of the route (`/ unknown`) while the menu has rows.

Nothing about how a submitted line is read changes: the menu only edits the input.

### `/model`

`/model` is the session-level form of `/NAME text` and of `--model` and `--brain`. It keeps a pin for the session, which every later request takes until another `/model` or `/model auto`; a `/NAME text` on one request replaces the pin for that request whole (a role or brain `NAME` and the `--model` of the session, not the model that `/model` chose), and the next request has the pin again. The pin is a `Selection` (`blend.Selection`: the `Pin` and `Model` of a turn's options), so a pinned brain that fails still falls back ([routing.md](routing.md), "Fallback"), and `--no-fallback` holds.

- **`/model` alone opens a picker** in the live area in place of the input, as Ctrl+R's search does, and prints nothing into the scrollback. The first row is `auto  omabrain picks per request`. Then one row for each brain and each model it lists, in the order the brains were found (`blend.Set.Choices`): a brain that lists no model has one row, `(default)`. Each row has the brain's state as `/brains` tells it (`ready`, `blocked`, `down`, `tools on: ...`), its headroom when the account reports one (short: `weekly 1%`, `monthly 0%`), and its bench rating when there is one, in that order, so a narrow terminal cuts the rating first; a column no row has is left out. A brain takes at most 12 cells, cut with `…`, and a network brain `HOST-MODEL` shows as its host with its model in the model column. A list taller than the terminal shows `↑ N more` as its first row and `↓ N more` as its last, dim, and the cursor row stays in view. The status line says `↑↓ move · enter pin · esc cancel`. `✓` marks the pick in force and `▸` the cursor, which starts on the pick. Up and Down (or Ctrl+P and Ctrl+N) move, Enter pins the row (or clears the pin on `auto`) and prints one line that says what is pinned, Esc, Ctrl+C or Ctrl+G leaves it, and no other key reaches the prompt. The view always fits the terminal ([terminal-look.md](terminal-look.md), "The row-count rule").
- **`/model NAME` pins without the picker.** `NAME` is `auto`, a role, a brain, or a model that a brain lists (`opus`, `sonnet`, `inkling-2-mini-tensorfold`). A role or a brain pins as `/NAME` does. A model pins the first brain found that lists it, with that model. Read by `blend.Set.Select`, which tells a role from a brain as a turn's pin does (`snapshot.pinKind`). A name that is none of these prints the problem and the names known, and changes nothing.
- **The status line shows the pin** in its brain field: `auto`, a role, a brain, or a brain and its model (`claude opus`).
- **Ratings.** The bench rating is read from `~/github/omabrain-bench-results/ratings.json` (the `OMABRAIN_RATINGS` variable names another file), a list of `{brain, model, style, level}`. It is optional and read only: a row shows `standard 3 · worker 1` (each style's level) when an entry has its brain and model (`""` for a brain's default), and shows nothing otherwise. A missing or unreadable file shows no rating.
- **With `-p`**, `/model` is a command of omabrain like the others of [`/` lines with `-p`](#-lines-with--p): it prints and exits 0, and asks no brain. Alone it prints the pick (auto, and the `--model` given), the same rows as text and the usage. `/model NAME` has no session to pin, so it reads the name, says what the terminal would pin and that `-p` has no session (`--brain` or `--model` pins a `-p` request), and exits 0; a name that is not known is exit code 2.

### Effort

`/effort LEVEL text` asks for effort `LEVEL` for that one request. It goes in front, like a pin, and the text may itself start with the `/NAME` of a role, brain or skill: `/effort high /review check the diff`. `LEVEL` is a name of the effort scale of [data-model.md](data-model.md): `none`, `minimal`, `low`, `medium`, `high`, `xhigh` or `max`. It replaces `--effort`, the role's `effort_by_brain` entry and its `effort` for that request, whichever brain answers (a fallback too), and the next request is as before. The brain maps it to what it accepts ([brains.md](brains.md)). An unknown level, a level with no request, or a command of omabrain after it prints one line, and no brain is asked. It waits for a running request, as any brain line does.

`/effort` alone shows the `--effort` of this session, or, with none, the roles of `roles.toml` that pin an effort. A role with no effort takes the brain's own default.

### `/` lines with `-p`

`-p` reads a request that starts with `/` as the terminal reads the line, after discovery has finished:

- **A command of omabrain** prints its output on stdout and exits 0. No brain is asked and nothing is logged. The output is that of a terminal that has just started, so `/cost` counts nothing and `/clear` has nothing to forget. `/transcript` names the file written last, by any omabrain. `--output-format json` with a command is exit code 2. `/exit` and `/quit` have no terminal to leave, so they print nothing and exit 0.
- **`/model`** prints its rows as text, and **`/model NAME`** is read and told, with nothing pinned ([`/model`](#model)).
- **`/NAME text`** pins a role or brain, **`/skill-name text`** runs a skill (`--brain` may pin its brain), and **`/effort LEVEL text`** sets the effort, over `--effort`. A line that cannot run (a role or brain with no text, an unknown level, `/NAME` together with `--brain`) is exit code 2.
- **An unknown `/name`**, such as `/nosuch fix it`, is exit code 2 with `omabrain: unknown command /nosuch (see /help)`; no brain is asked.
- **Any other line**, such as `/etc/hosts has a typo` (a path), is a request as it stands.

With `--skill`, the text is that skill's request and is not read this way.

**Notices.** A problem found while loading the instructions and skills (at the start, after `cd`, or when a file changed) prints once as `omabrain: ...` lines (at the start, under the banner), and never fails a turn.

## The task record

A task record lasts across requests, so a follow-up such as "show that file" knows what came before. For each earlier request it keeps the request, the model that answered it, what that model said, and one line for each action with its result. It leaves out the actions' output, because a brain that needs a file reads it again. It keeps the last 20 requests, cuts each say to 300 characters and each request to its newest 30 action lines (a turn ends with its commits, docs and checks), and tells the brain how many it left out. Its first line tells the brain that another model may have answered and that the files may have changed since, because the next turn may be on another brain, which must not take that work for its own. A request that failed or was cancelled stays in the record with a note, with the rounds that finished before; a cancelled round leaves nothing. `/clear` starts a new record. The code is `Task` in `internal/act/task.go`; `-p` has no record.

## The git line

A brain's report of what it did can be wrong, so after a turn whose working folder is in a git repository, the terminal prints one line under the footer, from git itself and not from the brain: the commits HEAD gained since the turn started (their count and up to 3 subjects, newest first) and the files changed and not committed (a count, untracked files included), such as `git: 2 new commits (Fix the typo; Add a test), 1 file uncommitted`, `git: 1 new commit (Fix the typo), nothing uncommitted` or `git: no new commits, 3 files uncommitted`. It counts commits since the turn started, whoever made them: the person may commit from another terminal meanwhile.

When HEAD is no longer a descendant of the commit it named at the start (a rebase, a switch of branch, a reset, an amend), the commits on it are not the turn's, so the line does not count them. It says `git: HEAD moved from abc1234 to def5678, nothing uncommitted` (`to no commit` when HEAD names none).

The line is left out outside a repository, and when the turn changed nothing git can see: HEAD and a fingerprint of the uncommitted changes are as they were when the turn started, so a folder that was already dirty says nothing until the turn changes it. The fingerprint is `git status --porcelain -z` (so a repository that hides untracked files, such as a dotfiles repository in the home folder, is not walked for them) and the size and time of each file it names; no file is read and nothing is diffed. An untracked folder is one line of the status, so its files are listed (never more than 5,000, and only inside that folder) for the count and the fingerprint. The whole repository is covered, not only the working folder. omabrain's own state folder is left out, because the turn writes its transcript there.

Git runs under the turn's context and a deadline of 3 seconds (`gitfact.Deadline`) for all the calls of the start and of the end. A repository that is too slow for that (a folder inside a huge home-folder repository, a 1 GB file modified in place) gets no line, and Ctrl+C stops git. A cancelled turn shows no line. `-p` prints the line on stderr in text mode, and holds it in the `git` field of `--output-format json`, which also names the transcript in `transcript`. A failed turn gets the line too. The code is `internal/gitfact` (`Format` is pure; `Begin` and `Watch.Line` run `git`, with the repository variables of omabrain's own environment removed).

## The transcript

Every turn writes one JSON-lines file under `$XDG_STATE_HOME/omabrain/transcripts/` (`~/.local/state/omabrain/transcripts/`), so that what a brain was told and said can be read when its report and the files disagree. `/transcript` prints the file of the last request, and `-p` prints it on stderr after every turn, so a person who checks a turn always knows where to look. The file's lines are in [data-model.md](data-model.md), "Transcript".

## Shell lines and the brain

The brain sees what you ran, so "fix that" after a failed command has a meaning.

- **What is kept.** Each shell line, `cd` too, with its exit code and the end of its output (stdout and stderr together). The `/commands` of omabrain are not shell lines.
- **Where it goes.** The first message of the next brain turn has a section `# Shell lines since the previous request`, after the earlier requests and before the request. Each line goes once: it is not added to the task record. A line run while a turn runs goes to the next turn. A turn that finished no round (cancelled, or no brain answered) keeps its lines for the next one. `/clear` drops them.
- **Caps.** 4 KB of output for each line, its end (`MaxShellOutput`), and 32 KB for all of them, the newest lines (`MaxShellTotal`); the brain is told how many were left out. A command line longer than 1 KB is cut at its end.
- **What is kept is text.** Escape sequences and control characters are removed. What a pager or an editor draws on the alternate screen is not kept. Of a redrawn line, such as a progress bar, only the last state is kept. Known secret values are replaced with `[redacted]` ([safety.md](safety.md), "Secrets").
- **A line with a background job** (`sleep 9 &`) runs without `script`, so that the job keeps the real terminal. Its output is not kept, and the brain reads `[output not kept]`. A line under `script` ignores the hang-up signal, so a job that a script leaves behind survives the end of the line. Closing the terminal still ends a line that runs ([Closing the terminal](#closing-the-terminal)).
- **A line that starts with `sudo`, `doas`, or `pkexec`** runs without `script` too, so that the password is remembered for your terminal. Its exit code is kept and its output is not (`[output not kept]`). Only the first word counts: a `sudo` later in a line (`cd x && sudo make install`, `time sudo ls`) or called by its path (`/usr/bin/sudo ls`) runs under `script` and asks each time.
- **Without `script`** every line runs that way, and omabrain says so when it starts.

The pseudo-terminal costs three things. Keys typed while a line runs go to that line, not to the next prompt. Ctrl+Z does nothing to a line. `sudo` ties a password to the terminal session, so a `sudo` later in a line is expected to ask each time (not tried with a real `sudo`). What you print goes to the next brain, a secret too unless omabrain knows its value: see [safety.md](safety.md).

The section is built in `internal/act/shell.go` (pure), and the capture is in `internal/term/shell.go`. `-p` has no shell lines.

## Closing the terminal

Closing the window, or `kill` of omabrain, ends the line that runs. While a line runs under `script`, omabrain catches SIGHUP and SIGTERM. It sends SIGTERM to every process of the line, those with a process group of their own (`timeout`) too, then to `script`, and then ends by the same signal. It does this itself because the line ignores the hang-up (above), and because `script` on a signal ends only the shell of the line: a subshell or a script it started would go on.

- A job that an earlier line left behind stays.
- A process that traps or ignores SIGTERM goes on, and so does one that made a session of its own (`setsid`). `nohup` does not keep a process of a running line: it guards against the hang-up only.
- A line without `script` (a background job, `sudo`) is on your terminal itself and gets its hang-up as in any shell. `kill` of omabrain does not end it.

The code is `internal/term/hangup.go`. It reads `/proc`, so it is Linux only.

## The program

Package `look` (`internal/look`) draws the banner, the box, the echo, the status and working lines, rounds (and the markdown in them), notices, the footer and the git line from data, and is pure. `internal/term` is a Bubble Tea v2 program in inline mode, with the `textarea` of bubbles v2 as the line editor. Finished output goes through `tea.Println`, and a shell line through `tea.Exec`. A turn runs in a goroutine and sends each round to the program. Tests drive the model's `Update` with key and result messages, with the outside calls (print, run a child, tick, the wait of the demo's replay) as fields they replace. `scripts/smoke-term.sh` drives the built binary in a headless tmux server.

Three things work around Bubble Tea's inline renderer ([open-questions.md](open-questions.md), "Bubble Tea reports to file"):

- **Printed text** holds nothing that takes more rows than its width says: `fit` (`internal/term/print.go`) is the one way to print above the view. It keeps SGR colour and the links of one strict shape (`act.LinkPrefix`; each line closes its own) and drops every other escape sequence and control character, writes tabs as spaces to stops of 8, fills the last column of a row where a wide character does not fit (so copied text has that space too), trims trailing spaces, and ends each line with a reset. It breaks no long line: the terminal wraps and reflows them. An emoji sequence is written as its parts (no variation selector, skin tone or joiner), because the renderer and the terminal count a sequence differently. A character that the renderer counts as 0 cells and a terminal draws in 1, such as the soft hyphen, is left out, and the line and paragraph separators are spaces. A line with one of the few symbols that tmux draws wider than counted (☝ ✌ ✍) is broken before the edge, the one case where `fit` breaks a line. What a brain, a command or git wrote is made plain before it reaches `fit`.
- **The output** (`internal/term/output.go`) rewrites the renderer's erase of the view, so that a view at the top of the screen is not copied into tmux's scrollback at each change of height. A shell line is given the terminal itself, not this writer.
- **The cursor** is left at the top of the view by a print, and the renderer writes nothing for a view that has not changed. So each print is followed by an unseen change of the view (`prints`, `internal/term/view.go`), which puts the cursor back in the input.

[layers.md](layers.md) lists the line prefixes `?` and `!`. [standards.md](standards.md) describes `@path` mentions, which are not built yet.
