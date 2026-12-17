# Decisions

Each decision has its date, its maker, a confidence, and its basis. A decision with a confidence can be overturned. Record the reversal here, with its reason.

## 2026-12-17

**The name is omabrain.** Owner. It follows Omarchy's `Oma` naming and tmk's word "brains". No GitHub project used the name on 2026-12-17. The names Switchboard and Chorus were rejected because projects close to this idea already use them.

**omabrain runs its own tool loop.** Owner. The agent CLIs are model transports with their tools off, and omabrain is the only actor. The alternative was a dispatcher that sends each task to a coding agent in its auto mode. The owner wants to depend on the other coding agents as little as possible. Cost: omabrain builds the core of a coding agent itself.

**The language is Go.** Owner, from the coordinator's recommendation (65 %). Basis: the work is I/O-bound, with many child processes and streams; builds and tests take seconds; agents write simple Go with fewer rounds; goroutines fit many concurrent streams; the owner already keeps skillpack in Go. Rust was the alternative. It models states better with its enums, but builds more slowly and costs agents more rounds. A bakeoff of both was offered and declined.

**Full access, with no approvals.** Owner. The tmk-os approvals and trust rules were the main friction. The coordinator added three guards that never ask: undo, a spending cap, and a never-do list (75 %).

**One text action protocol for every brain.** Coordinator, 70 %. Basis: one parser and one set of tests, and a task can move between brains in the middle. tmk's trials showed the protocol works with claude. Native tool calls for HTTP models stay possible later.

**The tool lock stays.** Coordinator, 80 %. The reason is correctness, not safety: two actors would make the task record false.

**Layers kept and dropped.** Coordinator, 75 %. Kept: composer, skills, dialect, memory, and undo. Dropped: reflex, sleep, grown kernel tools, the desktop layers, and every gate. Basis: tmk's friction bench and friction inventory. See [layers.md](layers.md).

**omabrain reads Omarchy instead of reimplementing it.** Coordinator, 85 %. Omarchy already owns sign-ins, account limits, local models, and pairing.

**The outcome log is JSON Lines.** Coordinator, 70 %, easy to reverse. tmk used space-separated fields because its Tiny C tools had to parse them. Go has no such limit.

**omabrain is a line-oriented terminal program.** Owner. It uses the terminal's own prompt line and scrollback, with no full-screen layout and no separate input field. tmk-os's separate input bar was wrong. The coordinator read "a proper terminal app" as "behaves like a shell" (75 %). See [terminal.md](terminal.md).

**omabrain follows the usual harness standards.** Owner: "as much as possible, unless it hinders what omabrain is". The coordinator's choices: AGENTS.md with a CLAUDE.md fallback and `@path` imports (85 %); the full Agent Skills specification, with the brain activating skills (85 %); `/name` for commands, skills, and roles, and `@path` for file mentions, replacing tmk's `:` and `@role` (75 %); MCP as a client after the first slice (75 %); a headless `-p` mode (80 %); no trust check for project skills, because a trust prompt is an approval (70 %). See [standards.md](standards.md).

**omabrain also reads `~/.claude/CLAUDE.md`.** Owner. The owner's global rules live there, and `~/.agents/AGENTS.md` holds only Omarchy's comment. Reading both changes no config and leaves every other harness as it is.

**The test suite has a time budget.** Coordinator, from the owner's complaint about tmk's slow tests. See [testing.md](testing.md).
