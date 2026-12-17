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

**The smart parts around the brains are called layers.** Owner. The coordinator offered "glia", the support cells around neurons, and the owner kept "layers": the plain word needs no definition.

**The test suite has a time budget.** Coordinator, from the owner's complaint about tmk's slow tests. See [testing.md](testing.md).

## 2026-12-17 (first slice)

**The first slice starts one claude process per round.** Slice agent, 85 %. A live process kept open is an optimization of the same record replay, and it adds process lifetime to get wrong. Easy to reverse: the profile already says `live = true`.

**A code fence around the answer is tolerated.** Slice agent, 80 %. Basis: it costs 8 lines, and it saves a repair round on a common claude habit. Everything else outside the one JSON object is refused. Reverse it if the fence ever hides a real format problem.

**Unknown fields and missing fields are found by omabrain's own check, not by the JSON decoder's.** Slice agent, 85 %. Basis: the message names the action number, the kind, and the field in a form that omabrain controls, so a test can pin it. The decoder's text can change with Go.

**A failed answer is not a retry reason for the loop.** Slice agent, 75 %. A `down` error, a bad answer from the CLI, and a tool event all end the turn with an error. Choosing another brain is the router's job, and there is no router yet.

**A result with `is_error` is a bad answer, not `down`.** Slice agent, 75 %. Basis: the CLI ran and said it failed (a bad sign-in, a bad model name). `down` is for when no `result` event exists and the process failed. The router may want to treat a sign-in error like `down` later.

**`run` shows its output under its line in text mode.** Slice agent, 70 %. The spec said one short line per action. The person asked "show its contents with cat", and a line that says `exit 0` hides the answer. Only `run` has a detail, capped at 10 lines.

**The profile's `env`, `files`, and `stdin` fields are left out of the first slice.** Slice agent, 90 %. No shipped profile uses them. A profile with an unknown field fails to load, so a later profile cannot use one silently.

**The check script's budget is 5 s.** Coordinator, 80 %, revising the slice agent's 1 s. The suite measured 0.45 to 0.55 s. A 2x budget fails falsely when other jobs load the machine, as tmk's timing tests did. 5 s still catches a real slowdown and stays under the 10 s aim.
