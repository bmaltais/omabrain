# Safety

omabrain runs with your user's full access, and it never asks for approval. The owner chose this on 2026-12-17. A turn that runs unattended can be confined to one folder ("A confined run"). The approvals and trust rules of tmk-os were the friction the owner disliked most.

## Three guards that never ask

Each guard works without a prompt. A guard either undoes, counts, or blocks.

| Guard | What it does |
|---|---|
| Undo | omabrain takes a checkpoint before each task. `/undo` restores the files the task changed. The mechanism is open. See [open-questions.md](open-questions.md). |
| Spending cap | omabrain counts the cost of every brain call. Past the daily cap, it uses only free brains. Omarchy's account limits also apply to subscription brains. |
| Never-do list | `~/.config/omabrain/never.toml` lists command patterns that omabrain refuses to run. A refused action fails, and the brain gets the reason. |

The shipped never-do list starts from the owner's working rules:
- deleting or moving anything under `/mnt/windows/models`;
- `rm -rf` of `/`, of `$HOME`, or of a whole home folder;
- `git push --force` to `main`;
- printing a file under `~/.config/omarchy/agent-local/` that ends in `.key`.

## A confined run

The full access above is for the owner's own turns. An unattended turn, such as a bench or a worker of the chain, starts with `omabrain -p ... --root DIR` and cannot reach outside the folder `DIR` (a worktree of its own). The rule, for a worker model that may confuse paths:

| Action | Under `--root DIR` |
|---|---|
| `edit`, `write` | Refused when the path, after symlinks, `..` and absolute paths, is outside `DIR`. |
| `read`, `search` | Refused outside `DIR`, except the paths given with `--allow-read PATH` (repeatable; a folder or a file). |
| `run` | Starts in `DIR` (or a `cwd` inside it). It runs in bubblewrap with the whole file system read-only (at the same paths) except `DIR`, its scratch folder (`TMPDIR`) and the Go caches: it can read everything and change nothing else, not even a mode. If bubblewrap is missing or cannot start, `run` is refused. |

A refusal is a failed action, `outside the work root DIR: refused (PATH)`: the brain sees it and goes on, the person sees it in the action line, and the transcript's start line holds `root` and `allow_read` (the refusal is in the results the next call sends). omabrain prints the confinement on its first line.

It stops confusion, not an adversary: a `run` can still read any file, the network is open, and a linked git worktree cannot commit (its `.git` is outside `DIR`). The reasons and the measurements are in [decisions.md](decisions.md), "worker confinement".

## Agent CLIs are transports only

omabrain stays the only actor: the CLIs behind `claude`, `grok` and `copilot` are model transports with every tool off, and everything omabrain does goes through its own actions. The safety model rests on that, so the lock is checked, not trusted ([brains.md](brains.md), "Why the tools stay off"):

- every call is judged by its stream (a tool event, tools on the agent, or the person's skills or MCP servers fail it);
- each CLI version, lock and model gets a self-check, one question for each tool family, before its first use on that model; a call stopped after a tool event is a tool-use answer, not a down one;
- grok and copilot run in homes of their own in the call's folder, so the person's skills, MCP servers, hooks and plugins are not there to load. The only file of the person's that is copied is grok's login, copied back when grok refreshed it, even if the call was then killed (calls that use it run one at a time, under a lock of ours);
- the CLI gets a clean environment: no key of ours, none of `GH_TOKEN`, `GITHUB_TOKEN`, `XAI_API_KEY`;
- the call's folder is private (0700), in the runtime folder or the cache folder and never in the shared `/tmp`, and the CLI's whole process group is killed at the end of the call, before its leader is reaped.

## Secrets

- Keys stay in the omabrain process. omabrain stores only the name of a key's variable or file.
- The outcome log holds no text.
- omabrain removes known key values from task records and logs before writing them. A turn's transcript ([data-model.md](data-model.md), "Transcript") holds file contents and command output, so it is private (0600), kept for 200 turns, and written with every value of `act.Secrets` replaced by `[redacted]`. A secret that is not a brain's key and not in a variable named KEY, TOKEN, SECRET or PASSWORD is not caught, as for any log.
- Known secret values are replaced with `[redacted]` in the shell lines you run, before a brain gets them. So is a failed line that you send from its offer ([terminal.md](terminal.md)). A `? ...` line that you type yourself is sent as typed.

### What the scrub catches

In a shell line and in its output, it replaces these values wherever they appear unchanged:

- the value behind each brain's `api_key_env` or `api_key_file`, when it can be read;
- the value of each variable of omabrain's environment whose name holds `KEY`, `TOKEN`, `SECRET` or `PASSWORD`, in any case. A variable whose value is the absolute path of a file or folder that exists, such as `SSH_KEY_PATH`, names where a secret is and is left as it is.

Values are trimmed of spaces, and only those of 8 bytes or more count. The scrub runs when a line is recorded, before anything is cut, and again when a turn takes the line, with the keys known by then: discovery or `/brains refresh` may have found more.

Three cuts can split a secret, and a piece of one matches no value: the start of a long output that was never held (beyond 64 KB), the start of the 4 KB of output that is kept, and the end of a command longer than 1 KB. At each cut omabrain drops as many bytes as the longest known secret, less one, both when the line is recorded and when a turn takes it, counting what it dropped before. So no piece of a secret known at the turn is left at a cut. The price is that this much text next to a cut is lost, secret or not: with a very long value, such as a private key in a variable, that can be all of the line or output. A key learned after its line was recorded that holds another secret inside it is only partly replaced.

### What it does not catch

- A secret under a name without those words, such as `PASSWD`, `CREDENTIALS`, or a password inside `DATABASE_URL`.
- A secret that is only in a file, such as `cat ~/.ssh/id_ed25519` or a `.env`.
- A value under 8 bytes.
- A value that omabrain's own environment does not have, such as one a line sets: `export GH_TOKEN=...` is kept as typed.
- A value in another form: encoded, printed in part, or broken up by the program that prints it.
- Anything else that reaches a brain: your request, the files it reads, and the output of the commands it runs itself. A brain that runs `env` sees every key.

The scrub changes only what a brain gets. Your terminal shows the output as it is, and the history file keeps the line as you typed it. It also replaces some values that are no secret, such as a key's name or a path that does not exist yet under such a variable.

## Risks the owner accepts

- **Prompt injection.** A brain that reads a web page or a file can be steered by the text in it. The steered brain can then run commands with your access. Undo is the answer, not a gate.
- **Data sent to providers.** Anything a brain reads goes to that brain's provider. Local brains keep data on your machines.
- **Secrets in shell output.** The output of the shell lines you run goes to the brain of your next request ([terminal.md](terminal.md), "Shell lines and the brain"). omabrain replaces the values it knows to be secret, and no others ([Secrets](#secrets)). A line that prints another one sends it to that provider. `/clear` before the request drops the lines.
- **Mistakes outside the checkpoint.** Undo covers files. It cannot take back a `git push`, a sent message, or a package install.
