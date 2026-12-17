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

## 2026-12-17 (second slice, the terminal)

**The line editor is Bubble Tea v2 in inline mode, with the bubbles v2 `textarea`.** Owner's coordinator, 75 %, from the bakeoff of 2026-12-17. Basis: it passed all six terminal requirements (prompt on the terminal's line, a stream above a half-typed line, a status line replaced in place, history, bracketed multi-line paste, handing the terminal to `less`, Ctrl+C and Ctrl+D). ergochat/readline has no bracketed paste and no status line. reeflective/readline needs a custom Ctrl+C bind, a config flip for paste, and printed from another goroutine unsafely. Cost: 30 modules in the build and a 6.9 MB binary, and the inline renderer's stale row when the input grows (open-questions.md).

**The dialect lives in `internal/layer`.** Slice agent, 85 %. Basis: docs/layers.md calls dialect a layer; the function is pure (a line and a lookup in, a kind out), so one package holds it and later layers can join it. Easy to move.

**A `/name` is a command only when its first word is `/name`, with no other `/`, and `name` is a known command; the check comes before the program check.** Slice agent, 90 %. It is the rule of standards.md. `?` and `!` come first of all, so `!/clear` is shell and `?/clear` is a request.

**The shell lines run as `bash -c LINE` through `tea.ExecProcess`; `cd` is omabrain's own.** Slice agent, 85 %. A child cannot change its parent's folder. Only `cd`, `cd DIR`, `cd ~`, and `cd -` without shell operators are handled; anything else goes to bash.

**One formatter for a round, `Round.Text`, in `internal/act`.** Slice agent, 90 %. `-p` and the terminal print the same lines. Basis: the owner's rule that one fact lives in one place.

**The task record is `act.Task`, kept by the terminal and passed to the loop.** Slice agent, 80 %. The loop adds each turn to it when the turn ends, including a failed or cancelled one (the request and the rounds that finished, with a note), so a follow-up of "try again" works. data-model.md says a cancelled round leaves no entry; it still does not. `-p` passes none. It keeps the request, the says, and the action lines, not the output. Limits: 20 requests, 300 characters a say, 30 action lines a request. Reverse by passing no Task.

**The status line shows the brain, the model, the round, the elapsed time, and the cost from the finished rounds.** Slice agent, 80 %. The cost of the round in flight is unknown until it ends. The model is the one of the last answer, and the requested one before it.

**Reverse search accepts into the prompt on Enter and does not run the line.** Slice agent, 70 %. Bash runs it. Basis: a line from the history deserves a look before it runs, with full access and no approvals. Easy to reverse.

**Ctrl+C is the terminal's own key, not a signal.** Slice agent, 85 %. Bubble Tea puts the terminal in raw mode, so `^C` arrives as a key. omabrain's signal context does not cancel turns in the terminal; `SIGTERM` still quits the program.

**The history keeps 1000 lines in a private file, one line each, with `\n` escaped.** Slice agent, 75 %. Plain text, so `grep` works.

**Streaming is out of this slice.** Slice agent, 85 %. A round's answer is a JSON object; showing it token by token shows JSON.

**The input uses the terminal's own cursor and no cursor-line colour.** Slice agent, 80 %. The textarea's default paints the cursor's line black, wrong on a light theme.

**A line's echo is printed first, and the line runs one message later.** Slice agent, 85 %. Basis: measured in tmux. When Enter reset the input and showed the status line in the same Update as the printed echo, the renderer left a stale copy of the input's row in the scrollback; with the echo first and the change after (`submitMsg`), it did not. Cost: one extra message per line, and a guard against a second Enter in between.

## 2026-12-17 (the dialect rule)

**A line that starts with a program runs as shell only when that is certainly what was meant.** Coordinator, 75 %. After `?`, `!` and `/name`: strong shell syntax in an argument (`-x`, `|` `&` `;` `<` `>` `$`, a backquote, a quote, `=`) runs it; otherwise a final `?` or an English function word from a fixed list sends it to a brain; otherwise it runs as shell. A first word alone runs as shell. Basis: the owner wants a shell feel, and tmk's dialect never guessed; the old rule ran `make a plan`, `find the bug in loop.go` and `test that it works` as `make`, `find` and `test`. Cost: `echo it works` goes to a brain (`!` forces the shell), and a request with no function word (`make coffee`) still runs. Tune the list from logged failures ([open-questions.md](open-questions.md)). Easy to reverse. See [layers.md](layers.md).

## 2026-12-17 (the router and the outcome log)

**Cost is in dollars, and a dollar costs 10000 score points.** Slice agent, 60 %. tmk logs cost in thousandths of a relative unit and subtracts the average from a 100000-point scale, so a typical call costs 1000 points. omabrain's `cost` is US dollars (data-model.md), so subtracting it as is would make cost vanish ($0.26 is 0.26 points). A dollar is about ten of tmk's typical calls, hence 10000 (`route.PointsPerDollar`). Basis: the trial in routing.md. At equal pass rates, claude ($0.26, 17 s) scores 30260 and qwen on the gx10 ($0, 462 s, capped at 300 s) scores 25000, so the fast paid brain wins; at 100000 a dollar the free one would win. Revisit with real logs. One constant.

**Scoring uses a brain's own role-and-task outcomes when it has any, else all of its outcomes.** Slice agent, 65 %. tmk switches the scope for every brain at once as soon as any brain has a line for the role and task. Per brain follows the wording of routing.md and lets a brain good at another task of the role carry a prior into a task it has not tried. Cost: two brains may be compared on different scopes. Easy to change in `tally`.

**A brain with no outcomes scores 0, as in tmk, and a tie goes to the fewer tries, then the cheaper, then the first.** Slice agent, 80 %. It loses to any brain with a passing record, beats a brain that has only failed, and gets its first outcomes from the one-in-ten exploration turn. Basis: tmk's pick.c, and the 1 pass in 1 try score of 33333 points against 0.

**A `down` line ends when the brain answers again.** Slice agent, 75 %. tmk drops a brain for any `down` line in the last 60 s even if the brain answered after it. Using only a brain's latest outcome costs nothing and returns a recovered brain at once.

**A role's pin wins over everything except a tried or a blocked brain; a pin of an unknown brain is an error.** Slice agent, 80 %. The pin has to give way to the tried list or a failed pinned brain would loop. Blocked means an account over its threshold, which omabrain promises to respect. An error on a typo shows the owner the mistake; a silent reroute hides it. The effort pin still applies to the brain the router picked. The model pin does not, since a model name belongs to one brain.

**Task types are `build`, `edit`, and `chat`; vision is a need.** Slice agent, 75 %. Basis: they are the three the quality signal grades, and tmk's ui and command were both requests for a change. The rules are in routing.md; an opening question word wins, so "why did the test fail" is chat.

**A build passes when the last build or test command exited 0.** Slice agent, 75 %. The docs say "a command exited 0". The last one decides, so a green run followed by a failing run after another edit fails. Which commands count is a short list by name (`route.IsBuildCommand`).

**`roles.toml` is parsed by `route.ParseRoles` from bytes; the caller reads the file.** Slice agent, 85 %. Route stays free of I/O. A missing file is no pins, which is the caller's one line.

**The outcome log is appended with one `write` on an `O_APPEND` file and read from its end in 64 KiB chunks.** Slice agent, 90 %. Basis: the log only grows and the router needs the last few hundred lines. A line cut by a crash is skipped.

## 2026-12-17 (third slice, the brains)

**A found brain from a pairing needs the host to run and share it now, when Omarchy's listing covers the host.** Slice agent, 80 %. Basis: read from `agent_local.py` and measured: `omarchy models network --json` lists only the models a host runs (`unit` active or loading) and shares, with `paired` set from the pairing, and the gx10's pairing file lists 10 recipes of which 2 run. A brain for a model the host does not run fails every call, and the router would learn that only by failing. Cost: a model that is stopped on the host is not a brain until it runs, the same rule as a local model. With no listing the pairing's `models` list is used with the catalog's kinds. Reverse by dropping the `Running` test in `RemoteSpecs`.

**The kind of a paired model comes from the catalog first, then from Omarchy's network listing.** Slice agent, 85 %. Basis: the catalog is on this machine and costs no call, but the gx10 runs `qwen3.8-27b-abliterated-tensorfold`, which the local catalog lacks. The listing carries `kind`, `input` and `ctx` for it. The remote's `/v1/models` was not tried: it needs the key and a call, and the listing needs neither. A model whose kind neither says is left out.

**A found local or paired brain is left out when its key file does not exist.** Slice agent, 75 %. Basis: Omarchy's pairing requires the key file (`load_remotes`), and a brain with no key would fail each call. Discovery only stats the file. The problem names the path. Reverse by leaving `api_key_file` empty instead.

**A brain's `efforts` empty means unrestricted for `openai` and `command`, and none for `agent-cli`.** Slice agent, 80 %. Basis: `reasoning_effort` is a plain parameter that a server can refuse, and the retry without it is the recovery (docs/brains.md); an agent CLI's flags come from its profile. The recipe's `reasoning_efforts` (qwen4 takes only low, high, xhigh) becomes the brain's list, so a `medium` request maps up to `high`.

**The effort a call used is a `Reply.Effort`, with `-` for "refused".** Slice agent, 85 %. The outcome log needs it, and docs/brains.md already said the outcome records `-`. The `openai` brain remembers a refusal for the rest of the process, as tmk's did.

**A 5xx and a 429 are `down`; every other non-200 status, including 401 and a redirect, is a bad answer.** Slice agent, 70 %. Basis: the same as the `is_error` decision of slice 1: a 401 means the server answered and said no, a 5xx means the server is not working. The router may want a 401 to count like `down` later. Easy to move.

**`command` is built, not left out.** Slice agent, 85 %. It is 70 lines on the same pattern as `AgentCLI`, and the data model already names it. Its stdin is the system text, a blank line, then the prompt.

**A found `agent-cli` brain has cost `0` and lists the profile's models and efforts.** Slice agent, 70 %. The CLI's reply carries `total_cost_usd`, so the router can use real cost after the first call. Cost `0` as a prior would favor it before any outcome; the router's rule 5 ("score from outcomes") may want a prior for it. Open for the router slice.

**Headroom is per provider, for the active signed-in account, with its highest limit.** Slice agent, 75 %. Basis: Omarchy's wrappers run the active account, and routing.md drops an account over its threshold until `resetsAt`. A provider with no shipped profile (grok, codex) still gets a Headroom when signed in, for later profiles. Only the highest limit is kept: every limit under the threshold means room, so the highest decides.

**Local key and paths are absolute in found specs.** Slice agent, 90 %. `~` is expanded by the reader, not stored. A declared brain may use `~/`, which `openai` expands at call time.

## 2026-12-17 (the wiring slice)

**The loop asks a chooser (`act.Chooser`) for a brain; the router is the chooser, per turn (`blend.Turn`).** Slice agent, 85 %. Basis: the owner's favourite part of tmk-os was one prompt reaching many models, with a failed brain moving to the next inside the turn. `Choose`, `Failed` and `Finished` are the whole interface, so `internal/act` stays free of routing and logging (the one change there is the retry of a round) and a test passes `act.Fixed` or its own chain. `internal/blend` is the one place that joins discovery, `brains.toml`, `roles.toml`, route and outcome.

**One outcome line for each brain attempt: `down` or `fail` for each brain that failed, and one graded line for the brain that finished.** Slice agent, 80 %. A brain that answered round 1 and was replaced in round 2 gets no line for round 1; the brain that finishes owns the grade, which looks at the whole turn's actions. Basis: the quality signal grades a turn, not a round, and the brain that failed already has its line. Cost: a brain that did good work before failing is only charged the failure. A turn that no brain can finish is not graded. Easy to change in `blend.Turn`.

**A bad answer, a tool event, and repairs exhausted are all `fail`; only a transport failure is `down`.** Slice agent, 80 %. Basis: docs/brains.md. A `fail` counts as a try, so a brain that keeps giving bad answers loses score; a `down` does not, and drops the brain for 60 s.

**A fallback pick never explores.** Slice agent, 70 %. The first pick of a turn takes the random int; later picks take 1, which is not a multiple of 10. Basis: exploration measures a new brain on a turn that can afford it, and a turn already in trouble needs the best brain left.

**An unpinned turn's role is its task type; a brain pin is the task role with that brain; a role pin logs under the role.** Slice agent, 70 %. routing.md's example tables (`[build]`, `[chat]`) are task names, so roles.toml works with no further rule. A brain pin keeps the task's role in the log, so its outcomes still count toward the task type.

**`--model` goes to a pinned brain, or to a brain that lists the model; other brains ignore it. `--effort` goes to whichever brain answers.** Slice agent, 65 %. A model name means nothing to another brain (routing.md says the same of a role's model pin), and a flag that crashed a fallback brain would defeat the fallback. Cost: `--model haiku` on a brain that does not list it is dropped without a message.

**`/NAME` and `--brain NAME` take roles and brains alike; brain names never hold `/`.** Slice agent, 90 %. `Spec.Validate` allows letters, digits, `.`, `_` and `-` only, so the `/name` rule (no other `/`) accepts every brain; nothing had to change in the dialect. A command of the same name wins and `/brains` says so. Unknown pin: an error that lists the names (exit code 2 in `-p`). A name found later than the first keypress is not yet a command; accepted for the first seconds.

**Discovery runs in the background at start and the first turn waits for it; `/brains refresh` re-runs it, and re-reads `brains.toml` and `roles.toml`.** Slice agent, 85 %. Discovery can take 4 s cold. A snapshot of the brain set is replaced whole, so a running turn keeps the one it began with. A broken `brains.toml` or `roles.toml` declares nothing, is printed at start (`omabrain: config: ...`) and listed by `/brains`; the found brains still work.

**`-p` prints the first brain and its reason on stderr, and each fallback line; stdout is unchanged.** Slice agent, 75 %. The person asked to see which brain runs; a script reads stdout only. `--output-format json` adds `brain`.

**The router's candidate cost is `Cost.For(spec.Model)`; the headroom of a provider blocks the brain of the same name.** Slice agent, 75 %. A model chosen later (a role's pin, `--model`) may cost differently; the tie-break is the only use. Found agent-cli brains still cost `0` as a prior, so with no outcomes the first found brain (a local model) takes unpinned turns until the log has a pass for another; the one-in-ten exploration turn gives claude its first outcomes. Revisit with real logs.

**The smoke test runs with a scratch `HOME` and a declared claude.** Slice agent, 90 %. Otherwise real discovery would add the owner's models, and the router could pick one over the fake claude.

## 2026-12-17 (the instructions and skills slice)

**A single `@path` on a line is an import; one inside a code fence or after other text is not; a bad import keeps its line and warns.** Slice agent, 80 %. Basis: docs/standards.md says "a line of the form `@path`". Claude Code also reads inline `@path` and ignores code spans; reading only whole lines means prose such as "ask @someone" never makes a warning, and a file that documents the syntax in a code block stays as written. Reversal is a change to `importTarget`.

**An imported file is wrapped in `<imported file="...">`, an instruction file in `<instructions file="...">`, and a file already in the result is dropped silently.** Slice agent, 75 %. Basis: the brief wanted each part's source visible; the tags cost a few tokens and cannot be mistaken for the files' own Markdown. The silent drop covers the hub's CLAUDE.md that imports AGENTS.md, a global read twice, and a diamond of imports: the same text twice is cost with no meaning. A loop is the only repeat that warns.

**HTML comments are dropped from instruction files, outside code blocks.** Slice agent, 80 %. Basis: Claude Code does the same, and Omarchy's `~/.agents/AGENTS.md` is one comment that would otherwise go into every prompt. A file with no text left is still in `Files`.

**With no `.git`, the chain starts at the home folder (inclusive) when the working folder is inside it, and is the working folder alone otherwise.** Slice agent, 70 %. Basis: the brief said "else stop at the home folder". Including the home folder lets a `~/AGENTS.md` apply to a loose folder; outside home a walk to `/` would read files that are not the person's. Easy to change in `Env.chain`.

**Skills are scanned one level deep, in every folder from the repository root down to the working folder, then in the home folder.** Slice agent, 75 %. Basis: Claude Code lists only direct children, and `~/.claude/skills/synced/<id>/<skill>` holds 15 skills synced by Claude's apps that the owner never wrote; a recursive scan would list them. The guide's ancestor scan is used for projects, so a monorepo's package folders can carry skills. Cost: a skill grouped in a subfolder is not found. Precedence: nearer folder, then `.agents` before `.claude`, then project before user. Shadowing warns unless the files are the same or have identical text (the owner's two user folders hold 11 shared skills).

**Skills load with the folder name when `name` is missing, and a name that breaks the character rules is a warning.** Slice agent, 80 %. Basis: the guide's lenient list names a mismatch and a long name; a missing name is the same kind of fault, and the folder name is what the person types after `/`. The real machine's only warning is `Rajvardhman05-claude-model-router`, whose name is `claude-model-router`: the skill is listed under `claude-model-router`.

**Frontmatter is parsed with `gopkg.in/yaml.v3`, with the guide's retry for an unquoted colon.** Slice agent, 85 %. Basis: real skills use folded (`>`) and literal (`|`) descriptions and nested `metadata`, which a hand parser would get wrong; the module was already in the build graph through another dependency. A number in `metadata` is kept as text (`version: 1.0` becomes `1`: the spec says values are strings, so an author who needs `1.0` quotes it).

**The catalog is one line per skill, `- name (path): description`, after one sentence.** Slice agent, 70 %. Basis: the guide's XML form costs about 60 bytes more per skill for the same data, and brains read a list as well. The path is the absolute path as found (a link is not resolved), so the brain can `read` it and the person sees the name they know. Measured 2026-12-17 on the owner's machine: 75 skills, 23,685 bytes, about 5,900 tokens. Proposals to shrink it are in layers.md; none is built.

## 2026-12-17 (the live-process slice)

**A request is messages; `Session` is one turn; a process keeps what it has seen.** Slice agent, 85 %. Basis: docs/brains.md already said the record is the truth and the process a cache (tmk's `_Live`, tmk 52-design.md). `brain.Request{System, Messages, Model, Effort, Session}` with `Message{Role, Text}` is the one shape every kind takes: openai sends it as messages, command as a transcript, the claude process sends only the new user message. The process tracks the messages it has seen (the ones sent and its own answers) and its command line (exe, system, model, effort); anything that does not extend them restarts it. Cost of the shape: every call carries the whole record, which only a brain with state avoids. `Session` is a loop turn, not the terminal's task: the terminal's `act.Task` keeps a compact record (one line per action, no outputs, on purpose), so a second request cannot extend the first turn's messages. A process per request costs one start-up per request, not per round, which is the measured cost (1 to 3 s) removed from the rounds; a process kept across requests needs the full messages in the task record, a later change with the composer. The loop releases the session of every brain it used when the turn ends, so no process idles.

**A replay is one transcript line.** Slice agent, 80 %. The stream-json input takes user lines only (not tried with assistant lines, and tmk's did the same). A process started in the middle of a task gets the record as "earlier messages" in one text, then the newest message: the same text slice 1 sent each round, now sent once. Risk: the brain sees its earlier answers as quoted text, not as its own turns; the first round after a restart can differ a little in style.

**A repair is two messages after the record and is not kept.** Slice agent, 75 %. Basis: the old rule ("the repair is not kept for later rounds") and a fallback brain starting from the round's own record. A live process takes the repair as a normal next message, so a failed answer costs no restart. Once the round has a valid answer the process holds two messages the record does not, and the next round restarts it and replays. Rare, one start-up. The other choice (keep the repair in the record) keeps the cache but puts a refused answer into every later prompt and into a fallback brain's, as if it were that brain's. Easy to change in `act.round`.

**Any error kills the process, and the next call replays.** Slice agent, 90 %. Basis: tmk's rule. An AnswerError (a CLI error result, a tool event) kills it too: after a doubtful answer the process is not trusted. A process that has a `result` or the end of its output waiting before a question is replaced (tmk's `in_step`, found by tmk's review).

**The self-check is cached per exe path and version, in one file, and runs before a brain's first use, inside `Choose`.** Slice agent, 80 %. Basis: docs/brains.md. The router decides which brain, so the check runs when a brain is picked and has no verdict, and a brain nobody picks is never checked (no calls spent on a CLI that is not used). A failed brain is out until its version changes (delete its entry to force a recheck); a failed verdict from a past run is trusted without a call. A check that cannot run is not a verdict and caches nothing. The turn waits for the check (once per version, about 3 s on claude haiku); the person is told. Cost: `--version` runs once for each brain per process start, and the check's two calls use the person's subscription (about $0.0004 on haiku).

**The self-check asks the first question up to twice.** Slice agent, 65 %. tmk asked up to five times because models word the answer differently. A tool in the `init` event or any tool event fails at once; only a wording other than `NONE` is retried. Not measured on other CLIs.

**The profile has a `cheapest` model for the check.** Slice agent, 80 %. The claude profile lists `sonnet, opus, haiku` in no cost order, and a list order is a thing to rely on by accident. One field, one place.

**`Loop.System` replaces `act.System` when set.** Slice agent, 90 %. The layers slice can extend the system text with instructions and skills without the loop knowing them.

**`total_cost_usd` is a sum since the process started; a call's cost is the difference.** Slice agent, 90 %. Measured on claude 2.1.345 (four rounds on one process: 0.000177, 0.000313, 0.000394, 0.000469), as tmk found. `usage` is the call's own.

## 2026-12-17 (the prompt slice, roadmap 1.2)

**The system text is built once for each working folder and rebuilt only when the folder or a file it came from changes.** Slice agent, 85 %. Basis: docs/brains.md says a live process restarts when its system text changes, so a text rebuilt on every turn would lose the prompt cache for nothing. The check is a stat of each file read, each name a file could have (AGENTS.md, CLAUDE.md, CLAUDE.local.md in each folder of the chain, the two global files), each skills folder and each `SKILL.md` in them, at the start of a turn. Measured: building the whole text for the owner's machine takes under 10 ms, and a stat of about 150 paths is far less. Cost: a file that changes in the middle of a turn waits for the next turn; a new `.git` or a changed link target in the chain is not noticed until `cd`.

**Load problems are warnings that print once, and never fail a turn.** Slice agent, 90 %. Basis: the owner's rule for omabrain is that full access has no approvals, and a broken skill must not block work. A warning is told once for the whole session, by its text, so a rebuild does not repeat it. In `-p` they go to stderr before the turn; in the terminal they print as one notice at the start, after `cd`, and at a turn.

**`disable-model-invocation: true` hides a skill from the catalog; `/name` and `--skill` still run it.** Slice agent, 90 %. Basis: it is Claude Code's field, 32 of the owner's 75 skills carry it, and the Agent Skills guide lets a client filter the catalog. YAML true and the text `true` (any case) count. It cut the catalog from 23,685 to 17,517 bytes, 26 %, not the 40 % that layers.md first estimated (the skills that carry the field have short descriptions); the estimate is corrected there. `user-invocable: false` is not read: nothing needs it yet.

**`CLAUDE.local.md` is read in each folder of the chain, after that folder's main file, and nowhere else.** Slice agent, 85 %. Basis: it is Claude Code's private per-project file, and the owner's hub repo points to its private notes through one. It comes after the main file, so the later-wins rule makes the private note the stronger. No global `CLAUDE.local.md` is read: Claude Code has none.

**A skill run by name goes in the first message of the turn, not in the system text.** Slice agent, 80 %. Basis: the system text must stay the same for the live process (the first decision above), and a skill is a property of one turn. The message carries the skill's folder and its full `SKILL.md` before `# Request`. Cost: the next turn's record holds only the line `/name request`, so a follow-up that needs the skill's steps makes the brain read the `SKILL.md` again. A skill's text is not kept in the task record because the record is bounded by design (data-model.md); keeping it would cost its size on every later turn.

**`/NAME` alone runs a skill with the request "Follow the skill NAME."; a role or brain alone still prints its usage.** Slice agent, 75 %. Basis: many of the owner's skills take no argument (`/wrap`, `/handoff`), and Claude Code runs them alone. Reversible: a one-line check.

**Clash order is command, then role or brain, then skill, and nothing is logged.** Slice agent, 80 %. Basis: the order terminal.md already stated; `/help` marks a skill that is hidden, which is where a person looks. The "omabrain logs a warning" of the earlier text was never built and a log nobody reads helps no one.

**`--context` prints `/context` without a terminal.** Slice agent, 70 %. Basis: the check of "which files were read" must be usable from a script, and it shares the one function (`Prompt.Context`) with `/context`. One flag, no new logic.

**Tokens are bytes divided by four, rounded up.** Slice agent, 80 %. Basis: the estimate standards.md already uses for the catalog. It is an estimate, labelled "about". The one real claude run of this slice reported 15,118 input tokens for a 39,852-byte system text (estimated 9,963) plus the request and the CLI's own overhead, so the estimate may be low for this text; it was not measured apart from the overhead. Reversible: one function.

## 2026-12-17 (the install)

**The stable binary comes only from a clean `main`; work runs with `go run` from its worktree.** Coordinator, 90 %. Basis: the owner's goal is to build omabrain inside omabrain, and a change that breaks the build must not break the tool doing the work. `--any` exists for a deliberate exception.

**Until the router has a log of real work, the owner's `roles.toml` pins `build` and `edit` to claude sonnet at effort high; `chat` stays routed.** Coordinator, 75 %. Basis: every brain starts at cost 0 with no outcomes, so the free gx10 model would take feature work on omabrain first, and a 27B local model is weaker at it. The owner's rule puts implementation on Sonnet at high effort. This is the owner's config, not a default in the code; 1.9 reviews it against the outcome log.

## 2026-12-17 (the long-turns slice, roadmap 1.4 and 1.5)

**The round limit is 100.** Slice agent, 85 %. Basis: the owner's rule is to raise cautious limits and keep only limits with a real reason; 20 was tmk's, and a feature takes more. The loop guard and the pruning now cover the reasons for a low limit (a spin, a full window), so the limit is only the last guard. Reversible: one constant.

**Pruning replaces the results of old rounds in the record itself, once, and keeps them replaced.** Slice agent, 80 %. Basis: crush prunes at 60 % and keeps a 15 % tail, and a cut that is redone from the full record every round would change the messages every round, so a live claude process would restart every round. A cut kept in the record changes them once for many rounds. The full results stay in the turn's rounds, so `-p`, the grade and the task record see everything. Cost: a brain that wanted an old result must read again, which the note in the first cut message tells it. Measured with the gx10's qwen3.8 27b at a 16,000-token window: the record fell from 12,375 to 11,273 tokens at the first cut and the turn finished with the right answer (see below).

**A results message is cut whole, to the lines `Result.Line` already shows the person.** Slice agent, 85 %. Basis: one line for each action with its status is what the brief asked for, and the function exists (`read x: 212 lines`, `run go test ./...: exit 1`, `edit x: failed: ...`). The brain's answers stay, so it still sees what it asked. A cut is made only when the line is shorter than the text.

**The window is the spec's `context`, else the profile's `window`, else 32,000.** Slice agent, 75 %. Basis: the found openai brains report `context` (the gx10's qwen3.8 reports 131,072; its MiniMax reports 0). Claude has no field in `omarchy` output, so the profile (data, not code) holds 200,000 for all claude models. 32,000 is a number a small local model usually covers; a window too low only cuts early. `Spec.Window()` is the one place that decides. Not measured: whether every claude subscription model has 200k; a 1M-token variant would prune too early, not overflow.

**Tokens come from `brain.EstimateTokens` (bytes over four), which `/context` now calls.** Slice agent, 85 %. Basis: the brief said reuse, and the earlier decision in the prompt slice noted the estimate may be low for the system text. The pruning counts the system text and every message. Reversible: one function.

**`OMABRAIN_TEST_WINDOW` replaces every brain's window.** Slice agent, 70 %. Basis: proving pruning on a real model with a small folder needs a window small enough to reach 60 %. It is read in `blend.DefaultOptions` only, and is documented as test-only (testing.md). A flag would show in `--help` for a thing nobody should use. Reversible: delete one variable.

**The loop guard compares the whole action set of a round, and stops at the third round before its actions run.** Slice agent, 80 %. Basis: the brief says "same action set (same kinds and arguments) three rounds in a row". Comparing the set (not each action) means `read a` then `read a` plus `read b` is not a repeat, which is progress. Stopping before the actions run means a repeated `run` is not run a third time. Empty sets count, because a brain asking for more rounds with nothing to do is a spin. The count restarts on a new brain, because the new brain has not repeated anything. The turn ends and the brain is logged `fail`. Not tried: a window larger than three, an `a b a b` pattern.

**A refusal is defined three ways, narrowly, and the nudge is the repair's twin.** Slice agent, 70 %. Basis: false positives cost a wasted call and, after the second, a fallback away from a brain that answered; false negatives cost what a refusal already costs (a failed turn, or two repairs). So the text test needs an opener (`I can't help`), a short text, and no action. The stop reason of the claude `result` event (`refusal`) is the one transport signal known; the openai transport's `finish_reason` was not read for it (`content_filter` is a filter, not a model's refusal, and no brain was seen to send it). The nudge is not kept in the record, as the repair isn't, so a fallback brain does not see the first brain's refusal. Not measured: how often real brains refuse a coding request in this protocol; the test phrases are the usual ones, written from the training data's habits, not from logged refusals. The outcome log has no line for a refusal that the nudge fixed.

## Proof of 1.4 on a real brain (2026-12-17)

Brain `gx10-f5f4-qwen3.8-27b-abliterated-tensorfold`, a scratch copy of `docs/` as the working folder, scratch XDG folders, `OMABRAIN_TEST_WINDOW=16000` (system text 9,639 tokens), a request to read eight files two at a time and report each one's line count. Five calls, no repair. The record was cut in rounds 3, 4 and 5 (12,375 to 11,273, 13,464 to 12,121, 14,819 to 12,707 estimated tokens); the turn ended `done`, and every line count in the answer (23, 36, 31, 56, 48, 67, and 40 and 52 counted from the text of the newest results) is right. An earlier run with a 20,000 window and a mistyped command (`-p` takes the request, so the request was `--brain`) read the docs for nine calls, cut once in each of seven rounds, and ended `done`.

**A cut goes down to 40 % of the window, not just under the 60 % trigger.** Coordinator, 85 %. Basis: the slice's gx10 proof cut in rounds 3, 4 and 5 in a row (12,375 to 11,273 tokens against a 16,000 window): with a fixed 15 % tail, a cut lands just under the trigger whenever the system text is large against the window, and every cut costs a live process a restart and an uncached call. The kept tail now shrinks until the record is under 40 % or only the newest results are whole, so the next cut is at least 20 % of the window away. `TestPruneGoesDownToTheLowShareOrCutsAllButTheNewest` fails without it.


## 2026-12-17 (what the brain believes and what ran: the second dogfood turn)

In the second dogfood turn (1.6 review notes, claude opus) the final answer said tool results had shown changes it had not made and results for actions it had not sent, and it claimed 4 commits and four docs updates that do not exist (2 commits, the rest uncommitted, docs untouched). The turn ran on one claude process from start to end (one session file, no restart), so neither a stream shift nor a replay was involved.

**The task record names the model that answered each earlier request, and keeps its newest 30 action lines, not its first 30.** Root-cause agent, 85 %. Basis: the record told opus "You said" over sonnet's turn, with action lines and their results, so opus took actions it never sent as its own; and it kept the first 30 of sonnet's 48+ actions, so the docs and commits at the end of that turn were missing while git and the files showed them. Turn 1's say "It is in 4 commits on `feat/m1-shell-bridge`, not pushed" fitted in the 300-character cut and reappears nearly word for word in turn 2's false claim. A turn's end (commits, docs, last checks) is what a follow-up needs; its first reads are the least. Reversible: one function.

**An answer with actions does not end the turn, whatever `more` says: their results go back, and the turn ends on an answer with no action and `more` false.** Root-cause agent, 80 %. Basis: a final answer's `say` is written before its actions run, so it describes results nobody saw; turn 2's final answer ran `rm -f /tmp/ob-check.log /tmp/ob-smoke.log` on logs no action had made, beside a say claiming checks that never ran. Cost: one more call for a turn that ends with a commit in its final answer, cache-warm on a live process. The repeat guard still stops a brain that keeps sending actions.

**The repair message says that none of the refused answer's actions ran.** Root-cause agent, 85 %. Basis: a refused answer is never shown to the person and its actions never run, but "Your last answer was refused" did not say so; a brain that packed several steps into one invalid answer could take them as done. Not proven to have happened in turn 2 (a repair in the last round leaves no trace); the line is true in every case and costs nothing.

## 2026-12-17 (the shell bridge, roadmap 1.6 part one)

**A shell line runs under util-linux `script`, which keeps its output and still gives it a terminal.** omabrain, 80 %. Basis: pipes would capture the output but make `isatty` false, which breaks pagers, editors and colours, against the rule that interactive programs get a real terminal. An own pseudo-terminal needs window-size handling and a reader of the keyboard that stops exactly when the child does; `script` does both and is part of every Arch install. Tried in tmux: keys, window size, `less`, exit codes and closing the window work. Costs: typed-ahead keys go to the running line, Ctrl+Z does nothing, and `sudo` is expected to ask on each line (not tried; changed below for a line that starts with it). Reversible: one function, `shellCmd`.

**A line with a background `&` runs without `script`, and a line under it ignores the hang-up signal.** omabrain, 75 %. Basis: the pseudo-terminal hangs up when the line ends, and a probe showed that this kills `sleep 9 &`. Ignoring the signal covers a job that a script leaves behind. Running an `&` line as before keeps its job on the real terminal. The test for `&` is a pattern: a quoted `& ` matches too, and that line only loses its output. A job left behind also survives the closing of the window, as with `nohup`.

**Without `script`, lines run as before and their output is not kept.** omabrain, 85 %. Basis: a missing helper must not stop the shell. The command and its exit code still reach the brain.

**4 KB of output for each line (its end), 32 KB in all (the newest lines), 1 KB of a command (its start).** omabrain, 80 %. Basis: the request gave the first two. The error of a build or a test run is at the end of its output. The command cap keeps a pasted script from taking the whole total. 64 KB of raw terminal bytes are held for each line before cleaning.

**What is kept is plain text: no escape sequences, no alternate screen, and only the last state of a redrawn line.** omabrain, 80 %. Basis: colour codes and the pages of an editor cost tokens and hide the error. Reversible: one function.

**Each shell line goes to one turn and is not added to the task record.** omabrain, 80 %. Basis: the request says lines from before the previous brain turn are not repeated, and the record is bounded by design. Cost: a second follow-up sees the line only through what the brain said or did.

**A turn that finished no round keeps its lines for the next one.** omabrain, 70 %. Basis: after Ctrl+C or a dead brain the person types "try again", which would otherwise have nothing to refer to. A line run during a turn goes to the next turn.

**The section follows the earlier requests and precedes the request, with the output indented and called data.** omabrain, 75 %. Basis: it is the newest context, and indented output cannot pose as a heading of the message. This is no defence against prompt injection ([safety.md](safety.md)).

**`cd` is a shell line; a `/command` is not.** omabrain, 80 %. Basis: a `cd` explains where the next lines ran, and a failed one is something to fix.

**Output that ends mid-line gets its newline.** omabrain, 85 %. Basis: found while testing, and also true of main before this change: the prompt was drawn over `printf abc`, and `^C` stuck to the prompt. Lines that run without `script` still have the fault, because omabrain does not see their output.

**Key values are not removed from shell output, for now.** omabrain, 55 %. Basis: a brain can already run `env` itself, with the same effect, and removing only omabrain's own keys would look like more protection than it is. It was left to the owner. Reversed the same day: see the next entry.

**Known secret values are replaced with `[redacted]` in shell lines.** Coordinator, in its review of part one (no confidence stated). This reverses the entry above. The values are the brains' keys and the variables of omabrain's environment whose name holds `KEY`, `TOKEN`, `SECRET` or `PASSWORD`. What this misses is listed in [safety.md](safety.md), so that it does not pass for more protection than it is.

**A value under 8 bytes is not replaced.** omabrain, 70 %. Basis: replacing a short value would also replace common words and numbers in the output, while API keys and tokens are far longer. Cost: a short password stays. Reversible: one constant, `MinSecret`.

**Only the first word of a line makes `sudo`, `doas` or `pkexec` run without `script`.** omabrain, 70 %. Basis: `sudo` remembers a password per terminal by default, and each `script` run is a new one. Finding it later in a line would take a shell parser, since a pattern would also match quoted text and `grep sudo`. Cost: the output of such a line is not kept, output that ends mid-line is not given its newline, and a later `sudo` asks each time. Not tried with a real `sudo`.

**The scrub also runs when a turn takes the lines, and drops the start of a cut output.** omabrain, 85 %. Basis: a found brain's key is not known until discovery ends, and a line can end before that. The terminal keeps only the end of a long output, so it can start with the rest of a secret, which no longer matches.

## 2026-12-17 (the offer and the route, roadmap 1.6 part two)

**The program's name in the dialect ends at a space, `;`, `|` or `&`.** omabrain, 85 %. Basis: the owner asked for it; an operator ends a word in bash too. The operator stays in the rest of the line, where it is strong shell syntax, so such a line always runs in the shell. Cost: a request whose first word is a program joined to one of the three, such as `make&model lookup`, runs as shell. Redirections (`ls>out`) were not asked for and still go to a brain.

**The route mark takes the place of `>`, an empty line keeps `>`, and the echo keeps the mark.** omabrain, 75 %. Basis: one character of the same width changes nothing else on screen; an empty line has no route; an echo that went back to `>` would redraw the line at Enter, and the mark tells later which lines went to a brain. `/NAME text` shows `/`, because the mark is the dialect's kind, not where the command then runs.

**The offer is the empty prompt's placeholder, not text in the input.** omabrain, 80 %. Basis: "any edit drops the offer" then needs no rule of its own, because what you type replaces it, and nothing has to be deleted first. Every key but Enter drops it, arrows too: one rule. It shows on one row, so the view does not change height when it appears.

**Every other non-zero exit is offered, a signal and a failed `cd` too.** omabrain, 75 %. Basis: the request names two exceptions, Ctrl+C and `!`. A `grep` with no match is offered as well, which costs nothing: typing drops it.

**The offered line is sent without the known secrets.** omabrain, 75 %. Basis: omabrain composes this request from a shell line, and shell lines reach a brain scrubbed. The screen and the history file keep the line as typed.

## 2026-12-17 (closing the terminal while a line runs, review of roadmap 1.6)

**omabrain ends every process of the running line itself; the line still ignores the hang-up.** omabrain, 85 %. Basis: measured with util-linux 2.42.4. Without the trap, a job that a line left behind died when the line ended, so the trap stays. SIGTERM or SIGHUP to `script` ended only the shell of the line, and a subshell in it went on, so passing the signal to `script`, as the review proposed, is not enough. The shell of the line writes its session on fd 3, and `/proc` gives the processes of that session. Cost: a `nohup` command in a running line ends too, and a process that traps SIGTERM goes on.

**A secret variable whose value is an existing path is not a secret.** omabrain, 85 %. Basis: the review found that `SSH_KEY_PATH` had its path replaced wherever it appeared, which hides what a brain needs and protects nothing: the path is not the key. Only an absolute path that exists counts, and a brain's own key is never passed over.

## 2026-12-17 (the trust slice, roadmap 1.6b to 1.6e)

The dogfood run showed that the person cannot check what a turn really did (the final answer claimed commits and docs that did not exist), and that a fix request went to chat, so the owner's build pin missed it and the claude CLI ran its own default, Opus (dogfood-friction.md 8, 11 and 12; root-cause-turn2.md).

**A request that opens with a question or reading word is still chat unless a later sentence opens with an order.** Slice agent (the rule itself is the coordinator's, 75 %), 75 %. Basis: the coordinator's rule was "an imperative build verb anywhere makes it build or edit; none stays chat", but "how do I add a brain" has a verb and must stay chat, so "anywhere" became "opening a sentence after the first": `Review notes on part one. Fix these` orders, `explain how to add and remove brains` does not. The verbs are one list (`changeVerbs`, plus the ones that run work); `editWords` is made from it. A question followed by an order ("does it compile? run go build") is now build, where it was chat. "and fix" inside one sentence is not an order: a miss costs a chat turn on an unpinned model, a false hit costs a less exact score, and the later sentence is what the real request did. Reversible: one regexp and one list.

**An agent-CLI profile has a `default_model`, and a call that names no model gets it.** Slice agent, 85 %. Basis: an unpinned claude call ran the CLI's own default, Opus, which the owner did not choose and which costs several times Sonnet. The order is the role's pin, `--model`, the brain's `model`, then the profile's `default_model` (claude: `sonnet`), so the call always names a model. The tools-off self-check still runs on `cheapest` (haiku). The default sits in `AgentCLI.Ask`, the one place every call passes through. Measured: `-p ... --brain claude` with no model answered on claude-sonnet-5-5.

**The transcript is one file for each turn, written from one hook (`act.Loop.OnCall`); the transport says whether it replayed (`Reply.Replayed`, `Reply.Fresh`).** Slice agent, 85 %. Basis: the root-cause report could not tell a repair, a restart or a replay from the scrollback. The loop is what sees repairs, nudges and fallbacks, so the hook is there, and a failed call is a call too. A call's `sent` is only what the brain had not seen (a live process is sent the newest message; a new process, a stateless brain and a failed call show all), so a file is about the size of the final record. The system text is written as its size and hash, not in full (about 39 KB a turn, and `--context` rebuilds it). `-p` names the file on stderr after every turn, not only with a flag: a person who wants to check a report should not have to know to ask first, and stderr costs a pipe nothing. Reversible: print on `--verbose` later.

**Transcripts keep the newest 200 files, private (0600 in 0700), and are redacted with `act.Secrets`.** Slice agent, 80 %. Basis: the owner's number from the root-cause report (about 100 MB at most); file contents and output already go to the providers, so the risk is a local file, handled by the mode and the redaction of key values. `act.Secrets` and `act.Redact` are taken as they are from `feat/m1-shell-bridge` (the same `redact.go`, and the same `Set.Keys`), so the two branches merge without a conflict; its test file stays on that branch, because it tests shell lines that this branch does not have. Not caught: a secret held in no brain key and in no variable named KEY, TOKEN, SECRET or PASSWORD.

**The outcome line gets `rounds`, `repairs` and `restarts`.** Slice agent, 85 %. Basis: a turn that went through repairs or live-process restarts looked the same as a clean one in the log, and a restart costs a cache rebuild the router should one day see. Counts only, so the log still holds no text. They count what the brain's part of the turn took, and are left out when 0.

**The git line is a fingerprint comparison, not a count of what git shows now.** Slice agent, 80 %. Basis: "N files uncommitted" counted at the end would include work that was there before the turn (the dogfood worktree always held some) and make the line wrong in the way it exists to fix. So the line prints only when HEAD or a fingerprint of the uncommitted changes (the status, the diff of tracked files, the size and time of the first 5,000 untracked ones) differs from the snapshot taken when the turn started, and then it shows git's own counts. Cost: a few short git calls at each end; not timed apart from the tests, and not measured in a large repository. The `-p` text mode prints it on stderr and not on stdout, which stays the answer alone; the JSON has it in a `git` field. The runner removes git's repository variables from the environment, so a hook that runs omabrain cannot point git at another repository.

## Proof of the trust slice on the real setup (2026-12-17)

A scratch git repository with `notes.txt` ("teh"), a scratch `XDG_STATE_HOME` holding a copy of the real tools-off verdict (so the check made no call), and the owner's real `~/.config/omabrain/roles.toml`. `omabrain -p "Fix the typo in notes.txt (teh -> the) and commit it"` with no `--brain`: classified `edit`, routed to claude `pinned`, ran on claude-sonnet-5-5 at effort high, 3 calls and 3 rounds (read and `git status`, edit and commit, final say), 44,794 tokens in, $0.067, 7.9 s. Git's line said `git: 1 new commit (Fix typo in notes.txt), nothing uncommitted` and the repository had that one new commit. The transcript (2.7 KB, mode 0600 in a 0700 folder) held a start line, the 3 calls (kind `round`, no replay, one message sent each) and the end line; the outcome line had `"rounds":3`. A second call, `--brain claude` with no model on a chat request, answered on claude-sonnet-5-5, not Opus. 4 real claude calls in all. Not run on a real brain: a repair, a nudge, a restart or a fallback in the transcript (fake brains only), and a turn in a large repository.

## 2026-12-17 (fixes after the review of the trust slice)

An independent review of `feat/m1-trust` found three blockers (git run with no deadline, a moved HEAD counted as commits, a transcript folder that kept its old mode) and six smaller defects. Each fix has a test that fails on the code before it.

**git runs under the turn's context and a 3-second deadline, and a line that git could not give in time is left out.** Slice agent, 85 %. Basis: the line is a check, not the answer, so a person must never wait on it for minutes (a folder inside a home-folder repository, a modified 1 GB file) and Ctrl+C must reach it. One constant, `gitfact.Deadline`, covers all the calls of the start and, separately, of the end; the child is killed with the context. Cost: in a repository too large for 3 s there is no line, silently. A cancelled turn shows no line, as the review asked, which reverses the earlier "a cancelled turn gets the line too": a cancel is the person saying stop, and the end-of-turn git calls should not run past it. Reversible: one constant, and `End` could run git on a fresh context.

**The fingerprint is `git status --porcelain=v1 -z` plus the size and time of each file it names; there is no `git diff` and no `ls-files` of the whole tree.** Slice agent, 80 %. Basis: the review's list was `-uall` overriding `status.showUntrackedFiles=no` (a dotfiles repository in `$HOME` walked the whole home folder), `ls-files -o` doing the same, a full diff of a 1 GB modified file, and a global `diff.external`. With no diff there is nothing for `--no-ext-diff` and `--no-textconv` to guard, so they are not added. The person's own `showUntrackedFiles` is honoured, so an untracked folder is one status line; `ls-files -o --exclude-standard` then lists only the folders the status names (never more than 5,000 files), so that "N files uncommitted" counts files and not folders, and git's ignore rules still apply. The fingerprint is the status, which covers the whole repository, so it and the count cover the same set (review item 8). Not measured: a large repository; `git status` itself may read a file whose time changed and whose size did not, and the deadline bounds that. Not caught: an edit that keeps the size and sets the time back.

**A HEAD that is no longer a descendant of the old one prints "HEAD moved from A to B", with no count.** Slice agent, 85 %. Basis: `old..HEAD` after a rebase or a checkout counts the other branch's commits as the turn's, the one thing the line exists not to do. `git merge-base --is-ancestor` decides; when git cannot tell (an object gone), the line says moved, the safe side. An amend and a reset read as moved too, which is true. Fast-forwards and merges that keep the old commit as an ancestor still count the commits HEAD gained, including the ones a merge brought in.

**The git snapshot leaves out omabrain's own state folder, by a pathspec, and the doc says "commits since the turn started".** Slice agent, 85 %. Basis: the transcript is created before the snapshot and grows during the turn, so with the state folder inside a repository (`~/.local/state/omabrain` under a home-folder repository) every turn would report one uncommitted file. A pathspec exclusion (`:(top,exclude,literal)`) also keeps git from walking it. The old doc said "the commits it made", but the person may commit from another terminal while a turn runs, and git cannot tell whose commit it is.

**An existing transcript folder is made 0700 and a link in its place is refused.** Slice agent, 90 %. Basis: `MkdirAll` keeps the mode of a folder that exists, so a 0755 folder from an earlier version or by hand left every turn's text readable. `Lstat` before `chmod`, so a link is not followed to some other folder; the turn goes on without a transcript and says why. Only the `transcripts` folder is checked, not the state folder above it.

**Transcript file names use UTC, and prune never removes the file just made.** Slice agent, 90 %. Basis: names sort oldest first, so a change of zone, or a clock set back, could make the new file the oldest of 200 and delete it while it is written. Either fix alone covers the case; both are one line each. Files made before this change have local-time names and sort among the new ones by their digits; that is untidy for one day and harmless.

**`--model` beats the model a role pins; the code was right and the doc was wrong.** Slice agent, 80 %. Basis: an explicit flag on one command line is what the person means now, a config file is what they meant in general, and the code already did this (`Turn.Choose`). `docs/brains.md` said the pin came first; it now says `--model`, the role's pin, the brain's `model`, the profile's `default_model`. A test (`TestModelFlagBeatsTheModelOfARolePin`) holds it. Cost: a pin on `build` and `edit` that the owner set to hold Sonnet is overridden by one `--model` on purpose; with no flag it holds.

**A line of pasted tool output is no order: a verb counts only when a space follows it, and a line with `***` or a capital status word at its end is skipped.** Slice agent, 70 %. Basis: after a question, `make: *** [all] Error 2` read as "make", and a question about an error became `edit`. The rule is on the text as typed (the status word is a capital), and it is a guess about output: `test x FAILED` is skipped, and `Fix the FAILED parser` is not (the word does not end the line). Output that looks otherwise is still taken for an order, which costs a less exact score, not a wrong action. `Why?\ntest_x FAILED`, one of the review's examples, was already `chat` (`test_x` is one word); it is in the table anyway. Both dogfood requests stay `build`.

**A relative `XDG_STATE_HOME` or `XDG_CONFIG_HOME` is ignored, in one function used by the options and the history path.** Slice agent, 90 %. Basis: the XDG specification says so; a relative path would put the logs, transcripts and history in whatever folder omabrain was started in, which can be the repository the turn works on. `blend.XDGDir`. The history path had its own copy of the rule, so it follows too.

## 2026-12-17 (the claude working window)

**omabrain works with a 200,000-token window for claude, though the CLI reports 1,000,000 for sonnet.** Coordinator, 80 %. Basis: the stream's `contextWindow` says 1,000,000, but pruning at 60 % of it would let a turn grow to 600,000 tokens, and every call resends the record: at 200,000 a turn prunes at 120,000, which keeps calls cheaper and the context sharper. Revisit when the replay harness (2.2) can compare pass rates at both sizes.

## 2026-12-17 (the screen keeps stale characters)

Both causes are in Bubble Tea's inline renderer, and no release fixes them ([open-questions.md](open-questions.md), "Bubble Tea reports to file").

**What omabrain prints above the prompt is plain text.** omabrain, 80 %. Basis: the renderer counts the rows of a printed line from its width, so a tab, a cursor movement or a wide character at the right edge leaves the view on the wrong rows. Tabs become spaces, to stops of 8; escape sequences and control characters go, by the function that cleans a shell line's output (`act.Plain`); a space fills the column a wide character leaves. Cost: colours in an action's output are not shown, and copied text has spaces for tabs. Keeping the colours would need a second cleaner that keeps only them.

**omabrain rewrites the renderer's erase on its way to the terminal.** omabrain, 75 %. Basis: Bubble Tea has no option for how it redraws, and the other ways are a fork or a view that never starts at the top of the screen, which the shell's `clear` would undo. `termOutput` replaces `\r ESC[J` with the erase Bubble Tea's own print path uses, which erases the same cells. It depends on the bytes the renderer writes: `scripts/smoke-term.sh` fails if a new version writes them another way.

## 2026-12-17 (terminal polish before the switch)

**A skill folder `<prefix>-<name>` matches the name `<name>`, with no warning.** omabrain, 90 %. Basis: skillpack installs skills that way (`Rajvardhman05-claude-model-router` holds `claude-model-router`), Claude Code accepts it, and the warning printed on every start (dogfood-friction.md, 4). The skill is still listed and run by its `name`. Cost: a folder that ends with the name by chance is not warned about. This changes what the earlier entry on skill names says of the real machine's one warning.

**A running turn is marked by a spinner at the start of the status line and `…` on the empty prompt.** omabrain, 75 %. Basis: the live prompt under the status line read as idle (dogfood-friction.md, 3). A spinner moves even when no round ends for a minute, and the prompt mark says it on the line the eye is on. Only the empty prompt changes: a typed line still shows where it will go. The frames are braille, one column wide in every terminal; `…` is one column outside East Asian wide-character settings. The view redraws five times a second while a turn runs; a tick carries its turn, so an old one ends.

**Effort for one request is `/effort LEVEL text`, in front like a pin.** omabrain, 80 %. Basis: it reads like the other `/` lines, composes with them (`/effort high /review ...`), and `/effort` alone has a natural meaning. A suffix would have to be told apart from the request's own last words. `/effort LEVEL` with no text does not set a session effort: the ask was for one request, and `--effort` sets the session's.

**`-p` reads a `/` line as the terminal does, and a command prints what a fresh terminal would.** omabrain, 80 %. Basis: one parser (`parseSlash`) for both, so they cannot drift. `/cost` and `/clear` are of little use there and are not special-cased. `/transcript` is the one exception: "no transcript yet" would be untrue when files exist, so it names the newest. Commands print text only, so `--output-format json` is refused rather than answered in another shape. With `--skill`, the text is left as written.

**An effort that is not on the scale is refused at the start.** omabrain, 90 %. Basis: found while adding `/effort`: a typo in `--effort` or in a `roles.toml` effort reached the brains, so each one failed in turn and was logged as a failure in the router's log. `--effort` is now exit code 2, and `roles.toml` with a bad effort, in `effort` or in an `effort_by_brain` entry, is a config error, as an unknown key is (none of its pins apply until it is fixed).

## 2026-12-17 (local brains as fair workers)

From the first trial of the gx10 (qwen3.8 27B, tensorfold) as a worker: its turn was marked down after 3 minutes and fell to claude, the server kept a GPU at 95 % on the abandoned request, a `high` pin ran as `xhigh`, and the transcript could not say who did the work.

**Each brain has its own call limit: the spec's `timeout`, else 10 minutes for a local or paired `openai` brain, else 180 s.** Slice agent, 85 %. Basis: a 27B model on a shared GPU took longer than 180 s (the trial's fourth call was 134 s for 5,685 tokens before the next timed out), and a slow free brain is not a dead one: marking it down costs a paid fallback. Owner rule: raise cautious limits generously. One function, `Spec.CallTimeout`; agent CLIs and commands keep 180 s. Cost: a truly hung local server holds a turn for 10 minutes before the fallback; `timeout` per brain lowers it. Reversible: one constant.

**Every `openai` call sends `max_tokens`: the spec's own, else 16,384.** Slice agent, 85 %. Basis: without it a thinking model can generate without end, and a server goes on after the client hangs up (the gx10 held a GPU at 95 % for over 10 minutes on one abandoned request, until its service was restarted). omabrain cannot cancel work on the server, so the cap is the only bound. 16k is about three times the largest answer seen (5,685 tokens) and a quarter of the model's 65,536 reply cap. The server honours it: the same call stopped at 8 tokens with `finish_reason: length`. `max_tokens`, not `max_completion_tokens`: the field of the compatible servers of Omarchy's local models. Cost: a very long answer is cut (`finish_reason: length`), which the loop repairs (the repair says the answer was cut off by the output limit, 2026-12-17 below); raise `max_tokens` on that brain.

**An effort maps to the highest accepted level at or below it, and to the lowest accepted level when none is that low.** Slice agent, 80 %. Basis: rounding up spent more thinking than the pin asked for, and on a slow local brain more thinking is minutes. The owner's pin was `high`; the gx10 server logged `effort=xhigh`. omabrain's transcript shows it sent `high`: this brain lists no efforts (its recipe has no `reasoning_efforts`, and the gx10's recipe is not in this machine's catalog), so omabrain sent the pin as asked and the server rounded it (checked 2026-12-17 with one call of `reasoning_effort: high` and `max_tokens: 8`: the reply's `tensorfold.reasoning_effort` is `xhigh`). The rounding of a listed brain was omabrain's: `MapEffort` took the lowest level at or above, now it takes the highest at or below. For a brain that lists none, the way to say what the server takes is `efforts` in `brains.toml`, or a per-brain effort in `roles.toml`. Cost: a brain that lists only high levels now gets its lowest for a `low` pin, as before, and `high` on a `[low, xhigh]` brain is `low`, which is a deviation from rounding up the earlier slices documented. Reversible: one function.

**`roles.toml` pins an effort for one brain with a `[ROLE.effort_by_brain]` table; `effort` stays the default.** Slice agent, 80 %. Basis: one effort for every brain meant `high`, chosen for claude, made the qwen think for minutes. The alternatives were `effort_BRAIN` keys (a brain name holds dots and hyphens, so every key would need quoting and the unknown-key check would need a pattern) and a table of tables; a sub-table of the role keeps `effort` working and the quoting rule is TOML's own. A name that matches no brain is not an error (brains come and go with discovery). `-` says that brain takes no effort. `--effort` and a request's `/effort` still beat the table. Cost: an older omabrain refuses a `roles.toml` that has the table (unknown key), so the owner's real file is not changed until this ships.

**`--no-fallback` (on `-p` and on the terminal's start line) fails a turn instead of passing it to another brain.** Slice agent, 90 %. Basis: a trial of one brain must know that the brain did the work; the first gx10 trial's work was finished by claude and the output looked the same. It covers a failed brain and a pin that cannot be served now (blocked, tools not off). The failure is still logged for the brain that failed. The terminal flag holds for every turn of the session; `--brain` stays `-p` only.

**A `write` over an existing file says so: `replaced PATH: 18,240 bytes -> 570 bytes, 96% removed; use edit to change part of a file`.** Slice agent, 85 %. Basis: in the live gx10 trial the qwen worker used `write` on `cmd/omabrain/main_test.go`, replacing about 18 KB with 570 bytes, and silently deleted 15 of its 16 tests; the result had said only `wrote 570 bytes`. A result message, not a refusal: rewriting a whole file is often right, and a refusal would need a rule for when. The brain reads the result in its next round and can restore the file. Cost: a brain that ignores the message still loses the content; a guard (refuse above N % removed, or keep a copy) is not built. Reversible: one function.

**A fallback after `--brain NAME` is asked at its own effort, not the failed brain's.** Slice agent, 90 %. Basis: an Opus review of the slice found that a brain pin rebuilt the role's pin as `{Brain, Effort}` and dropped `effort_by_brain`, so after the pinned gx10 qwen failed, claude was asked at the qwen's `low`. The pin now keeps the role's pin and changes only its brain (and clears its model, as before). The test for it failed on the earlier code (claude asked at `low`, wanted `high`). Cost: none.

**The output cap is cut to the window: `min(cap, window - estimated prompt tokens)`, not below 1,024.** Slice agent, 80 %. Basis: a server rejects a request whose prompt and `max_tokens` together pass its window, so a small-window brain given the 16,384 default failed the call outright once its prompt grew. The estimate is `EstimateTokens` (bytes / 4), the one the loop prunes by, which runs low on code, so a window nearly full can still be refused; the floor of 1,024 is the least that is an answer. The window is the brain's own (`Spec.Window`), not the test override, because the server's window is what rejects. Cost: a long answer near a full window is cut sooner. Reversible: one function.

**An answer cut by the cap, with text, is repaired with a message that says so, and the transcript records it.** Slice agent, 85 %. Basis: a cut answer is invalid JSON, and the plain "refused" repair text left the brain to repeat the same long answer. `Reply.Truncated` (from `finish_reason: length`) makes the repair say that the output limit cut it off, how many tokens it had, and to answer shorter or split the work over rounds; the transcript's call line gets `truncated: true`. No new repair budget: the two repairs per answer still apply. Cost: a brain that cannot shorten its answer still fails the brain after two repairs.

**The person sees a replacing `write` on the action line.** Slice agent, 85 %. Basis: the size message went to the brain only; the person saw `write PATH: ok` and could not tell that a file of 18,240 bytes became 570. `Result.Line` shows `replaced OLD bytes -> NEW bytes, P% removed` (without the advice, which is the brain's), in the terminal, in `-p` and in the task record, from one function. A new file stays `ok`. A cut under 1 % reads `<1% removed`, not `0%`; the new-file message uses the same thousands separator. Cost: a Tools implementation that words its result otherwise keeps `ok`.

**`roles.toml` refuses an `effort` or `effort_by_brain` value that is not on the effort scale.** Slice agent, 80 %. Basis: a typo such as `hgih` was sent to the server as a reasoning effort, or failed late as a bad answer of the brain; `MapEffort` already refuses it at the call. The check is one function in `route.ParseRoles` (`none` to `max`, or `-`), and the error names `roles.toml`, the role and the key. Two branches each added a check (`effort` on `feat/m1-polish`, 17ba300; both keys here); the merge keeps this one function, which covers `effort` and every `effort_by_brain` value. Reversible: one function.
