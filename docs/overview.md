# Overview

## The goal

The owner wants to develop faster by letting several AI models work as one. In tmk-os, one prompt line reached Claude, Grok, Copilot, local models on the RTX 3090, and models on the gx10. A router chose who answered, and a failed answer moved to the next model in the same turn. omabrain keeps that experience and drops the operating system around it.

## What omabrain is

- **One coding agent with many models behind it.** omabrain runs its own tool loop. The models only think. omabrain reads, edits, searches, and runs commands for them.
- **A router that learns.** Each turn's outcome goes into a log. The router scores models per task type from that log.
- **Built on Omarchy.** Omarchy already handles sign-ins, usage limits, and local and paired models. omabrain reads those files and commands. It does not reimplement them.
- **Autonomous.** omabrain runs with your user's full access and never asks for approval. Git is the way back (undo is deferred: roadmap, "Later"); a spending cap and a short list of forbidden commands are planned in place of approvals. See [safety.md](safety.md).
- **Standard.** AGENTS.md, Agent Skills, MCP, and the usual `/command` and `@file` syntax work as in other harnesses. See [standards.md](standards.md).
- **Fast to develop.** The test suite runs in seconds. See [testing.md](testing.md).

## What omabrain is not

- **Not a wrapper around coding agents.** The agent CLIs (`claude`, `grok`, `copilot`) are model transports only. omabrain turns their tools off, so they never act on the machine. See [brains.md](brains.md).
- **Not an operating system.** There are no weights kernel, no virtual filesystem, and no desktop. Omarchy is the desktop.
- **Not a gatekeeper.** There are no trust levels, no approval prompts, and no gate on web text. In tmk-os those caused most of the friction.

## What it keeps from tmk-os

| From tmk-os | In omabrain |
|---|---|
| Brains of three kinds: agent CLI, OpenAI-style HTTP, and stdin command | Same three kinds |
| One effort scale, from `none` to `max` | Same scale |
| Discovery of Omarchy models, paired machines, and signed-in CLIs (`tmk/omarchy.py`) | Same sources |
| The `pick` scoring over an outcome log (`packs/brains/pick.c`) | Ported to Go as the starting rule |
| Fallback to the next brain within a turn | Same |
| The task record as the truth, and a live CLI process as a cache of it (`tmk/conversation.py`) | Same |
| Context composing, skills, dialect, and memory | Kept as layers. See [layers.md](layers.md). |
| Undo as the answer to "it could break something" | Kept as filesystem undo |
| The JSON action protocol (`tmk/actions.py`) | Kept, with a small tool set |

The full review behind these choices is in the owner's workbench, at `transformer-microkernel/native-brains-review.md`.
