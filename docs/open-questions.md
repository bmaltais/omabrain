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

## A request that starts with a program's name

The dialect runs any line whose first word is on `PATH` as a shell command, so `make a plan for the cache`, `find the bug in loop.go`, and `test that it works` run `make`, `find`, and `test`. The escape is `? text`. A better rule needs evidence: the shell's own answer (a "command not found" is never wanted, but `make: *** No targets` is), or a check of the second word. Settle it by logging the lines that ran as shell and then failed within a second, over a week of use.

## A stale row when the input grows

In tmux, with Bubble Tea v2.4.1, an input that grows from one row to two while the person types (a line longer than the terminal is wide, pasted or typed fast) sometimes leaves a copy of its first row in the scrollback, once. The prototype of `term-proto` does it too, so it is the library's inline renderer, not omabrain's view. It depends on timing: `term-proto/grow-repro.sh` in the workbench reproduces it about half the time. The same defect appeared when Enter changed the view's height in the same moment as the printed echo; omabrain now prints the echo first and changes the view after (`submitMsg`), which removed that case, and `scripts/smoke-term.sh` checks it. Settle the rest by trying a real emulator, then a newer Bubble Tea, then a fixed-height input.

## Other front ends

Should omabrain serve the Agent Client Protocol, so that editors can drive it? An Omarchy bar widget or a GUI could use the same protocol. Decide when a second front end is wanted, after reading ACP's file system and terminal methods.

## Images and other media

tmk planned image generation through Omarchy's image models (`/v1/images/generations`). omabrain leaves media out until a use appears.

## tmk-os reuse

tmk-os plans to rewrite its host as a single binary. Could that binary reuse omabrain's transports? Decide when tmk's host rewrite starts.
