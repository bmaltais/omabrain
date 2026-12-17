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

## Global instructions

omabrain reads `~/.agents/AGENTS.md`, which holds only Omarchy's comment on this machine. The owner's global rules are in `~/.claude/CLAUDE.md`. Either `omarchy agent instructions` links them, or omabrain also reads `~/.claude/CLAUDE.md`. The owner decides.

## Plugins for grown layers

What hook points and what format? Claude Code's hook format is a candidate, because the owner's hub hooks use it. Build nothing until a first real plugin needs it.

## Line editor library

Which Go library gives the line editor: Bubble Tea in inline mode, or a readline library? Settle it with a short prototype of streaming output under an editable prompt.

## Other front ends

Should omabrain serve the Agent Client Protocol, so that editors can drive it? An Omarchy bar widget or a GUI could use the same protocol. Decide when a second front end is wanted, after reading ACP's file system and terminal methods.

## Images and other media

tmk planned image generation through Omarchy's image models (`/v1/images/generations`). omabrain leaves media out until a use appears.

## tmk-os reuse

tmk-os plans to rewrite its host as a single binary. Could that binary reuse omabrain's transports? Decide when tmk's host rewrite starts.
