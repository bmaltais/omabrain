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

Applied in this order (`layer.Classify` in `internal/layer`, a pure function). The terminal runs it on each key too, to show the route in the prompt ([terminal.md](terminal.md)):

- A line that starts with `?` always goes to a brain.
- A line that starts with `!` always runs as a shell command.
- A line whose first word is `/name`, with no other `/`, and `name` is a known command is a command for omabrain ([standards.md](standards.md)).
- A line whose first word is `/name`, no other `/`, made of letters, digits and `. _ - :`, that is no command, role, brain or skill and no file or folder that exists (and no executable, see the next rule) is an **unknown command**: omabrain prints `unknown command /name (see /help)` and sends nothing; with `-p` it is exit code 2. A first word that is a path (`/tmp`, `/etc/hosts`, `/usr/bin/ls`) is never one: an executable path runs by the next rule, any other goes to a brain.
- A line that contains a newline (a paste, or text with several lines) never runs as shell unless it starts with `!`: a person types one command, and a pasted answer that starts with `read` or `make` is a request.
- A first word that ends as a picture file does (`.png`, `.jpg`, `.jpeg`, `.webp`, `.gif`) is no program: `shot.png explain this` is a request, also where the file could be run. A command with a picture as its argument (`ls x.png`) is judged by its first word as ever.
- A line whose first word is a shell builtin or a program on `PATH` (`/usr/bin/ls` is a program) runs as a shell command only when that is certainly what the person meant. That word ends at a space, `;`, `|` or `&`, so `ls|wc -l` and `env; pwd` run ls and env. The rest of the line decides, in this order:
  0. **A long sentence** is a request whatever its marks: at least 12 argument words with at least 3 function words (`isProse`). Quotes, brackets and `=` are common in prose, so they prove nothing there; flags and `| & ; < > $` backquote still mean shell, so a long `git commit -m "..."` or `echo "..." >> f` runs.
  1. **Strong shell syntax** means shell: a flag (a word that is `-` or `--` followed by at least one more character; a lone `-` is not one), a single or double quote that is the first or last character of a word (paired quotes surround words: `'*.go'`, `"it works"`; an apostrophe inside a word, as in `what's` or `don't`, is not syntax), any of `|` `&` `;` `<` `>` `$`, a backquote, or `=` anywhere after the first word, or a word that starts with `(`, `{` or `[` (a subshell, a brace group or a command group: `(echo hi)`, `!(cmd)`, `[[ -f x ]]`). Paths and plain words are not strong syntax.
  2. Otherwise the line goes to a brain when it ends with `?`, or when any argument word (lowercased, cut at its first apostrophe so `what's` is `what`, trailing `.,!?:` trimmed) is an English function word: a fixed list in `functionWords` (`internal/layer/dialect.go`), such as `a`, `the`, `that`, `to`, `in`, `it`, `please`, `what`, `how`.
  3. Otherwise the line runs as shell. A first word alone (`make`) runs as shell.
- Every other line goes to a brain.

The stance is tmk's: run a line as shell only when that is certainly what was meant, and when unsure, the brain gets it.

| Line | Goes to | Why |
|---|---|---|
| `ls`, `git status`, `make test`, `make install` | shell | no strong syntax and no function word |
| `go test ./...`, `cat ./src/main.go`, `kill %1` | shell | paths and plain words do not count, and no function word |
| `grep -r the .`, `find . -name '*.go'` | shell | an argument starts with `-` (rule 1 beats the word `the`) |
| `find my files (create a new project)`, `echo (hello)`, `make (test)` | shell | a word starts with `(` (rule 1) |
| `echo "it works"`, `grep 'foo bar' .`, `git commit -m "fix it"` | shell | a quote at the edge of a word |
| `find what's wrong` | brain | the apostrophe is inside a word, so it is not syntax; `what's` counts as the function word `what` |
| `make a plan - now` | brain | a lone `-` is not a flag; `a` is a function word |
| `ls -`, `echo don't` | shell | no strong syntax and no function word |
| `make a plan`, `kill the server`, `time to refactor` | brain | function words `a`, `the`, `to` |
| `find the bug in ./src`, `test that it works` | brain | function words, and a path is not syntax |
| `which python?` | brain | ends with `?` |
| `read this and make it work:` plus a pasted multi-line answer | brain | it has a newline; `! read ...` forces shell |
| `read the notes and make the thing work in a new folder (see the list) now = please` | brain | 12 or more words with 3 or more function words (rule 0) |
| `echo it works` | brain | `it` is a function word. Documented: write `! echo it works` to force the shell. |

`?` and `!` still decide a line first: `? make test` is a request and `! make a plan` runs `make`. What stays open is in [open-questions.md](open-questions.md).

### Skills format

omabrain implements the Agent Skills specification. The brain decides which skill to activate, so omabrain does not guess. tmk matched skills on the host instead. See [standards.md](standards.md) for the folders, parsing, and activation.

### Instructions and skills, as built

`internal/layer` holds both as pure loaders (`instructions.go`, `skills.go`, `frontmatter.go`, `catalog.go`). They take an `Env` (the home folder and a small `FS` interface, the real file system when nil) and a working folder, and return data: `LoadInstructions` gives the prompt text, the files read, and warnings; `LoadSkills` gives a `Catalog` (skills ordered by name, warnings; it includes the skills of the enabled Claude Code plugins, `plugins.go`, named `<plugin>:<skill>`) whose `Render` is the prompt text. They call no model and write nothing. The composer joins their text into the system prompt and the terminal and `-p` show the warnings to the person.

The composer is `layer.Composer` (`prompt.go`): `For(folder)` gives the `Prompt` of the working folder, kept until the folder or a file it came from changes ([standards.md](standards.md), "The system prompt"). Order in the system prompt: the system text, the instructions, the skill catalog. The terminal and `-p` set `Loop.System` to it. A skill that the person runs by name (`/skill-name`, `--skill`) is not in the system text: its folder and its text go in the first message of the turn (`Loop.Skill`), so the system text, and the live process, stay the same.

### The catalog's size

Measured 2026-12-17 with the owner's 75 skills (74 in `~/.claude/skills`, 12 in `~/.agents/skills`, 11 of them in both): 23,685 bytes, about 5,900 tokens, sent with every call. With the 32 user-only skills left out (built, number 4 below), the catalog is 17,517 bytes, about 4,400 tokens. It is not large for a 200k window, but it is the largest part of the prompt after the instructions, and a small local model with a 32k window would spend an eighth of it. Plugin skills (built, 2026-12-17): the 60 skills of the owner's four enabled plugins (pstack 59, impeccable 1) add only 2 to the catalog, 704 bytes (about 176 tokens), because 58 of them are user-only. The catalog went from 17,517 to 18,221 bytes (about 4,380 to 4,555 tokens). That is far under the 2,000 tokens a call at which they would be listed by name and path only, so they carry their descriptions like the others. If a plugin with many model-invoked skills pushes it past that, list `ScopePlugin` skills by name and path in `Catalog.Render`. Proposals, in the order of the saving per effort:

1. **Cap each description in the catalog** at about 200 bytes, cut at a sentence or word, and keep the full text in the `SKILL.md` the brain reads. It would give about 16,900 bytes (4,200 tokens); at 120 bytes, 13,700 (3,400 tokens). The risk is a cut trigger phrase ("Use when ..."), which usually comes last.
2. **A budget per brain.** Render within a token budget set per brain (its context size): skills the owner's outcome log shows as read recently keep their description, the rest are listed by name and path only (5,400 bytes for all 75).
3. **Write the home folder as `~`** in the paths and say so once in the intro: 900 bytes.
4. **Built:** a `disable-model-invocation: true` field (Claude Code's own) hides a skill from the catalog while `/name` still runs it, as the Agent Skills guide describes for filtering. 32 of the 75 skills carry the field. It removed 6,168 bytes, 26 % of the catalog (the skills with the field have short descriptions).

Number 1 costs a few lines and no new state. Do it when a measured prompt size, not a guess, becomes a problem.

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
