# omabrain

omabrain is a native terminal for Omarchy that blends many AI models into one coding agent. You type one line. omabrain decides which model answers, acts on your machine with its own tools, falls back to another model when one fails, and learns from each outcome which model suits which task.

It takes the model layer of [tmk-os](https://github.com/bmaltais/transformer-microkernel) out of tmk's operating system and rebuilds it as one Go binary that runs directly on Linux.

**Status:** usable, not finished. `omabrain` is an interactive terminal and `omabrain -p "request"` runs one turn headless. Both route between the claude CLI (tools off, one live process per turn), Omarchy's local and paired models, and any brain in `brains.toml`, fall back inside a turn, log each outcome, and send your AGENTS.md rules and skills with every turn. The brain also sees the shell lines you ran since your last request. Milestone 1 of the [roadmap](docs/roadmap.md) is omabrain working on omabrain.

## Install and develop

To install or update omabrain on Omarchy the same way every time (needs git and Go; it clones the repo if it is missing and builds `main` into `~/.local/bin/omabrain`):

```
gh api repos/bmaltais/omabrain/contents/scripts/get.sh -H 'Accept: application/vnd.github.raw' | bash
```

While the repo is private this goes through `gh`, which is signed in. Once it is public, the same script runs with `curl -fsSL https://raw.githubusercontent.com/bmaltais/omabrain/main/scripts/get.sh | bash`. Run it again to update.

`scripts/install.sh` builds a clean `main` into `~/.local/bin/omabrain` (or `$PREFIX`). Work on omabrain in a worktree and run that change with `go run ./cmd/omabrain`, so a broken change never breaks the omabrain you are working in. Run `scripts/check.sh` before calling work done.

Configuration lives in `~/.config/omabrain/`: `brains.toml` adds brains and `roles.toml` pins a role to a brain, a model, or an effort ([routing](docs/routing.md)).

Start with the [specification index](docs/README.md).
