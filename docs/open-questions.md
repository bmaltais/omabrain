# Open questions

Each question names what would settle it.

## Undo mechanism

Undo needs a checkpoint before each task. There are three candidates:
- **A btrfs subvolume per workspace.** Snapshots are instant. Making a folder a subvolume is a one-time step, and deleting snapshots as a plain user needs the `user_subvol_rm_allowed` mount option.
- **snapper with a config for `/home`.** It needs a one-time setup as root. Today, snapper has only a `root` config on this machine.
- **Git checkpoints in a hidden ref.** They cover only files inside a repo.

Settle it with a prototype of each on this machine, timed.

## Quality signal

How does omabrain grade a turn beyond "it answered"? [routing.md](routing.md) proposes grading by task type. Settle it by running the router over a week of real use and comparing its picks with the owner's corrections.

## Task classification

Can a small local model classify task types better than keywords, in under about 200 ms? Settle it with a labeled set of 50 real requests and a measurement of both methods.

## Model and effort ladder

Should the router choose the model and the effort inside a brain, raising effort before it changes the model? Settle it after the outcome log has enough data.

## Plugins for grown layers

What hook points and what format? Claude Code's hook format is a candidate, because the owner's hub hooks use it. Build nothing until a first real plugin needs it.

## Tuning the dialect's function words

The rule for a line that starts with a program's name is in [layers.md](layers.md). It is a guess: one list of English function words (`functionWords` in `internal/layer/dialect.go`) and a set of strong shell syntax. It errs toward the brain, so the failure is a shell line such as `echo it works` that goes to a model, which the person fixes with `!`. The other failure, a request that runs as shell, is possible when no function word appears (`make coffee`, `find bugs`). Settle both by logging the lines that ran as shell and then failed within a second, and the lines the person re-sent with `!`, over a week of use, then change the list. Nothing logs them yet.

## A stale row when the input grows

In tmux, with Bubble Tea v2.4.1, an input that grows from one row to two while the person types (a line longer than the terminal is wide, pasted or typed fast) sometimes leaves a copy of its first row in the scrollback, once. The prototype of `term-proto` does it too, so it is the library's inline renderer, not omabrain's view. It depends on timing: `term-proto/grow-repro.sh` in the workbench reproduces it about half the time. The same defect appeared when Enter changed the view's height in the same moment as the printed echo; omabrain now prints the echo first and changes the view after (`submitMsg`), which removed that case, and `scripts/smoke-term.sh` checks it. Settle the rest by trying a real emulator, then a newer Bubble Tea, then a fixed-height input.

## Keys in shell output

Shell output reaches a brain, so `env` sends every key in the environment with the next request. [safety.md](safety.md) says that omabrain removes known key values from task records and logs before writing them; nothing is written for the task record today, and nothing removes them from shell lines. Should omabrain replace the values of the keys its brains use (`api_key_env`, `api_key_file`) in shell lines? It would cover those keys and no other secret. Settle it with the owner.

## Other front ends

Should omabrain serve the Agent Client Protocol, so that editors can drive it? An Omarchy bar widget or a GUI could use the same protocol. Decide when a second front end is wanted, after reading ACP's file system and terminal methods.

## Images and other media

tmk planned image generation through Omarchy's image models (`/v1/images/generations`). omabrain leaves media out until a use appears.

## tmk-os reuse

tmk-os plans to rewrite its host as a single binary. Could that binary reuse omabrain's transports? Decide when tmk's host rewrite starts.
