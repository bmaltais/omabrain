# Safety

omabrain runs with your user's full access, and it never asks for approval. The owner chose this on 2026-12-17. The approvals and trust rules of tmk-os were the friction the owner disliked most.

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

## Secrets

- Keys stay in the omabrain process. omabrain stores only the name of a key's variable or file.
- The outcome log holds no text.
- omabrain removes known key values from task records and logs before writing them. A turn's transcript ([data-model.md](data-model.md), "Transcript") holds file contents and command output, so it is private (0600), kept for 200 turns, and written with every value of `act.Secrets` replaced by `[redacted]`. A secret that is not a brain's key and not in a variable named KEY, TOKEN, SECRET or PASSWORD is not caught, as for any log.

## Risks the owner accepts

- **Prompt injection.** A brain that reads a web page or a file can be steered by the text in it. The steered brain can then run commands with your access. Undo is the answer, not a gate.
- **Data sent to providers.** Anything a brain reads goes to that brain's provider. Local brains keep data on your machines.
- **Mistakes outside the checkpoint.** Undo covers files. It cannot take back a `git push`, a sent message, or a package install.
