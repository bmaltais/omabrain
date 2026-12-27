# Glossary

The words omabrain's code and docs use for one thing each. A page that needs a term defines it here, not again.

| Term | Meaning |
|---|---|
| **brain** | A model or CLI omabrain can ask: a name in the catalog ([brains.md](docs/brains.md)). |
| **arm** | One model of a brain with its effort, the unit the router draws, prices and falls back on ([routing.md](docs/routing.md)). |
| **native brain** | A brain whose CLI runs its own tools (`mode = "native"`: claude-native, copilot-native, grok-native, agy-native). omabrain approves each call by a fixed rule, records it and shows it ([tool-loop.md](docs/tool-loop.md), "Native brains"). |
| **dialect** | The wire protocol a native brain's CLI speaks on its stdin and stdout: `claude` (stream-json) or `acp` (the Agent Client Protocol, with variants for grok, agy and copilot). A dialect decodes the CLI's lines into neutral events and encodes verdicts back; it holds the wire state of one prompt. It does not own the process (spawn, kill, login, idle), which is the transport (`liveProc`). Decided 2026-12-20 ([decisions.md](docs/decisions.md)); built in #126, #127 and #128. |
| **event** | What a dialect hands the shared policy step: a call update, or a call needing a decision (with its subagent request, when it starts a child turn). Neutral: it does not say which dialect it came from. A text delta is no event: the dialect gives it to the call's hook. |
| **hook** | A command of the person's, from the `PreToolUse` hooks of their Claude Code settings, that omabrain runs before a tool call and that may block it ([safety.md](docs/safety.md), "Hooks"). The `hooks` of a dialect in the code are something else: the functions a prompt calls back. |
| **verdict** | What the shared policy step returns for a call: allow, deny with a reason, or a routed child's result. The dialect encodes it. |
| **protocol arm** | A brain that answers in omabrain's JSON action protocol ([tool-loop.md](docs/tool-loop.md)) instead of running its own tools. Only copilot's remains, until #106. |
