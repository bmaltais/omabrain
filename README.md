# omabrain

omabrain is a native terminal for Omarchy that blends many AI models into one coding agent. You type one line. omabrain decides which model answers, acts on your machine with its own tools, falls back to another model when one fails, and learns from each outcome which model suits which task.

It takes the model layer of [tmk-os](https://github.com/bmaltais/transformer-microkernel) out of tmk's operating system and rebuilds it as one Go binary that runs directly on Linux.

**Status:** the first two slices work: `omabrain -p "request"` runs a turn with the claude CLI as the only brain, and plain `omabrain` is an interactive terminal on the same loop. Run `scripts/check.sh` before calling work done. Everything else in the specification is not built yet.

Start with the [specification index](docs/README.md). The build order is in the [roadmap](docs/roadmap.md).
