# omabrain specification

Read the overview first. Every other page covers one area.

| Page | Mode | What it covers |
|---|---|---|
| [overview.md](overview.md) | Explanation | Goal, scope, and what omabrain keeps from tmk-os |
| [architecture.md](architecture.md) | Explanation | The process, the packages, and the path of one turn |
| [data-model.md](data-model.md) | Reference | Every core type and file format |
| [brains.md](brains.md) | Reference | How omabrain calls each model, and how it finds them |
| [routing.md](routing.md) | Explanation | How a turn picks a brain, falls back, and learns |
| [standards.md](standards.md) | Reference | AGENTS.md, Agent Skills, MCP, and other conventions omabrain follows, and where it departs |
| [terminal.md](terminal.md) | Explanation | How omabrain looks and behaves in the terminal |
| [terminal-look.md](terminal-look.md) | Reference | The look of the terminal, its row-count rule, and `--demo`; built in units |
| [tool-loop.md](tool-loop.md) | Reference | The action protocol, the tools, and the rounds of a turn |
| [layers.md](layers.md) | Explanation | The smart layers that work around the brains |
| [retro.md](retro.md) | Reference | `omabrain retro`: proposals from the transcripts |
| [safety.md](safety.md) | Explanation | Full access, your hooks, and the other guards that never ask |
| [testing.md](testing.md) | Explanation | How the test suite stays fast |
| [../GLOSSARY.md](../GLOSSARY.md) | Reference | The terms the code and docs use for one thing each |
| [decisions.md](decisions.md) | Reference | Each decision with its date, confidence, and basis |
| [prior-art.md](prior-art.md) | Explanation | How omabrain compares with similar projects, and what it took from them |
| [roadmap.md](roadmap.md) | Reference | The build order: what makes omabrain usable first, then what is added |
| [open-questions.md](open-questions.md) | Reference | What is not decided yet |

The spec started from a review of tmk-os at commit `55c8489` (2026-12-17). Where a page cites tmk code, the path is relative to that repo at that commit.
