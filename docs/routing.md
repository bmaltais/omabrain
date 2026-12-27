# Routing

The router answers one question for each turn: which brain, model, and effort. It is a pure function of the turn's role and task type, the brains, the outcome log, the account limits, and the time.

## The starting rule

Router v2 (roadmap 2.3), `route.Pick` in `internal/route`. It started as tmk's `pick` (`packs/brains/pick.c`, a fixed score and one turn in ten exploring; the Go port stays as `route.PickV1`, the baseline of `omabrain replay --policy v1`, and its rule is kept in [decisions.md](decisions.md), 2026-12-17, "Router v1"). It is a pure function of its `Input`: the role, the task type, the need (text or vision), the candidate brains, the recent outcome lines, the time, a random int, the brains already tried this turn, the brain that answered the task's last request, and the roles table. The caller reads the log and the clock and builds the candidates, so a test replays a pick with no file and no sleep. Route does not import `internal/brain`.

1. If the turn's role pins a brain, use that brain, with the pin's model and effort. A pin of a brain with no model means that brain, and the router picks among its arms ([Arms](#arms)); a pin with a model is exact. The pin wins over the draw, a `down` brain, and stickiness. It yields to a brain already tried this turn, to a blocked brain, and to a brain that cannot take the turn's input ([Images](#images)), so a failed pin falls back: to the role's `fallback` list in order when it has one ([Fallback list](#fallback-list)), else to the next brain by score. A pin whose brain is not a candidate is an error, not a silent reroute. A typed `/NAME text` pins the role or brain `NAME` for that turn (the caller puts it in the roles table).
2. Otherwise, keep the brains that can take the turn's input: a `vision` need keeps the brains that list `vision` in `Does`; text keeps all. The caller lists it only for a brain that can really see ([Images](#images)).
3. Drop each brain whose latest outcome is `down` within the last 60 s (a later answer ends that early), and each brain already tried in this turn.
4. Drop each candidate the caller marked `Blocked`, such as an account whose usage is over its Omarchy `threshold`, until its `resetsAt` time.
5. Drop each brain whose context window is too small for the turn's prompt ([Context size](#context-size)), unless none is left.
6. Draw once for each remaining arm (a brain and one of its models, [Arms](#arms)) from what the log says of it, and keep the draw's utility:

	```
	utility = draw - dollars - seconds / 3600 - 0.25 * use^2
	```

	- **The belief.** Each arm has a Beta distribution over its value for this role and task type, at the turn's effort (its cell). The cell's outcomes give passes `s` (the sum of the values of the graded lines, [Later evidence](#later-evidence)) and tries `n`; failures are `n - s`. A `down` line is no try. A `corrected` line from before turn ids takes one pass back (never below zero) and is not a try.
	- **Shrinkage.** An arm that has little in this cell borrows from wider evidence, nearest first: effort level, then arm, then brain, then the global prior. (1) The rest of the brain's record, its outcomes in other roles and task types and, at half weight (`SiblingWeight`), those of its other arms, under the global prior Beta(1,1), gives a mean `m1 = (s_rest + 1) / (n_rest + 2)`. (2) The arm's own outcomes in this cell at other efforts move it: `m2 = (2 m1 + s_other) / (2 + n_other)`. (3) The cell, the arm's outcomes at the turn's effort, starts from 2 pseudo-turns (`PriorWeight`) at `m2`, so it is Beta(`2 m2 + s`, `2 (1 - m2) + n - s`). An arm with nothing elsewhere starts from Beta(1,1). Each level leaves out the nearer ones so that a thin cell's few tries are not counted twice. With one effort in the log, level 2 is empty.
	- **Fading.** Each outcome counts `0.5 ^ (age / 30 days)` (`HalfLife`) in its sums (`s`, `n`, cost and seconds). Time, not the number of newer turns: a brain's model or account changes with the calendar, and a brain that is rarely asked must not lose its record because others are busy.
	- **The draw** is one sample of the Beta, from a random source seeded by the pick's random int and the arm's brain and model, so a pick repeats, and an arm's draw does not depend on which other arms are in the turn. Exploration is the spread of the draws: an arm with little evidence draws widely, and sometimes wins. There is no exploring rule.
	- **Cost and time**, in passes (a whole pass is 1): `dollars` is the arm's average cost of a turn: the catalog price of a turn (a call's price times the expected rounds of a turn, [Prices](#prices)) blended with the arm's own turns when the arm has a price ([Prices](#prices)), else the cell's sums shrunk through the same levels (the cell's own average when it has no other record, 0 with no outcomes), times 0.1 per dollar (v1's 10000 points a dollar, at 100000 points a pass); `seconds / 3600` is the average seconds of a turn, capped at 300 (v1's 1000/36 points a second). A brain with no outcomes costs nothing, so it is not penalised for being new.
	- **Headroom.** `use` is how much of its Omarchy threshold a subscription has used, 0 to 1 (`discover.Headroom.Use`: percent over threshold; 0 when the account reports none or has no threshold). The price `0.25 * use^2` is zero at 0, 0.06 at half the threshold, 0.2 at 90 % of it, 0.25 at the threshold, where step 4 blocks the brain. It prices the last drops of a limit, so the router moves work to another brain before the account is blocked. The account is the brain's: its arms share the `use`.
7. Take the arm with the highest utility. A tie goes to the cheaper `Cost`, then to the earlier candidate. **Stickiness:** when an arm answered the task's previous request and did not fail it (`Input.Sticky` and `StickyModel`: the terminal's task, [Fallback](#fallback); `-p` has none) and it is still left after steps 2 to 5, it keeps the turn unless another arm's utility beats its own by more than 0.15 (`StickyMargin`). Switching brains or models inside a task costs the prompt cache's rebuild, and the margin keeps a draw from moving a task for nothing. **Local preference:** after stickiness, when at least one remaining arm is local (`Spec.Local`) and the best local arm is within 0.05 utility of the best arm (`LocalMargin`), the local arm takes the turn. This shifts near ties to local models while clear quality wins still stand.

The result is the brain and the arm's model (empty for a brain with one arm: it runs its own default), plus an effort when the role pins it. A role's effort pin also applies to a brain the router chose (its own entry of `effort_by_brain`, else `effort`); a model pin applies only to its own pinned brain, because a model name means nothing to another brain, and `--model` overrides it for one turn. `Choice.Why` says `pinned`, `fallback`, `sticky`, or `sampled`, for the status line, and the same word is the `why` of every outcome line the turn writes ([data-model.md](data-model.md)). When nothing is left, `Pick` returns an error that wraps `route.ErrNoBrain` and says how many candidates it dropped and why.

A brain with no outcomes draws from Beta(1,1), so it beats a brain with a long passing record now and then (measured: 2 % of the turns against a brain that passed 42 of 42, both costing nothing), and wins more often the less the others have proved. A brain that has only failed draws low, and is tried again as its failures fade. The first outcomes of a new brain come this way.

### Arms

The router learns and chooses per **arm**: a brain on one model. Why: a brain's first turn on its default model (copilot's `gpt-6-luna` failing a build) must not count against its other models, which were never tried, and a brain must be able to run a cheaper or stronger model of the same account. `route.Arm` is `{Brain, Model}`; a `Candidate` lists a brain's models (`Models`), its default model (`Model`), its default effort (`Effort`) and its window (`Window`).

- **Which arms.** For a brain, the models of its list that the brain itself lists (discovery may not have found one: a model it does not list is dropped). The list is `[arms]` in `roles.toml` (below), else the built-in one (`blend.DefaultArms`): claude `sonnet`, `opus`, `haiku`; copilot `gpt-6-luna`, `gpt-5.3-codex`, `claude-sonnet-5.5`; grok `grok-4.7`. A brain with no list, or whose list leaves only its default model, has one arm that runs on its own default (the model of a Choice is empty), as a brain did before arms.
- **Which line is whose.** A line belongs to the arm of its `model`; a line with no model is the brain's default model's. A CLI may name the model by its long id (`claude-sonnet-5-5` for the arm `sonnet`), so a model that is not an arm's name goes to the arm whose name is a dash-bounded part of it, the longest. A line that fits no arm still counts in the brain's record. A brain with one arm takes every line of the brain, whatever its model.
- **Learning.** Shrinkage above: a thin arm starts from its brain's record, so a brain that has only failed on one model starts its other models low but wide, and they are tried. Siblings count half, since a failing model says less about another model than about itself.
- **Effort.** The log keeps each line's effort (a line with none ran at the brain's default effort). An arm's cell is at the effort the turn will run at (the role's `effort` or `effort_by_brain`, else the default); its outcomes at other efforts are the next level of shrinkage. The router does not choose an effort: the effort of a turn is the role's, as before. The seam is `armRecords` (an arm's record at an effort for a role and task), so a later policy can order arms by price and read each at a level, or raise the effort before it changes the model.
- **Tried and down are the brain's.** A brain that failed the turn or is down is out with all its arms in the turn, and so is a blocked one. The next pick is another brain's.
- **Pins.** A role or `/model` pin of a brain alone: the router picks among that brain's arms (`why` stays `pinned`). A pin with a model, or `--model`, is exact. A `/model` pin stays for the session across `/clear`; `/model auto` clears it.
- **Replay.** A candidate's arms are the models the log has shown the brain on, so the replay sees arms the same way.

### Prices

The catalog (roadmap 2.7) gives each arm a price before its first call: what a typical call of the brain on the model is expected to cost, in US dollars. The log's costs are of a turn, not a call, so the router and the screens multiply the price by the rounds of a turn (below). It is data, `internal/brain/catalog.toml` (built in), with the owner's `~/.config/omabrain/catalog.toml` merged over it entry by entry and key by key (`brain.LoadCatalog`; a file that is missing is no override; one that is not valid is a config error shown by `/brains` and the built-in prices still serve). Keys of an entry `[BRAIN."MODEL"]`: `price` (required unless the entry has a `class`; not negative), `source` (a URL, `estimate`, `local` or `override`), `as_of` (the date the source was read), `note`, `class` (`small`, `medium`, `large` or `top`: [Classes](#classes)). A local brain (`Spec.Local`, a gx10) with no entry is free (`source = "local"`). A brain or model with no entry has no known price, which is not free: the router uses its record alone, as before, and ordering by price puts it last. `copilot-native` is a separate arm, learned as its own, but it runs on the Copilot account, so its entry carries copilot's price for the same model.

What the price means. It is the cost of one reference call, 9,000 fresh and 36,000 cached input tokens and 1,500 output tokens (the mean of omabrain's own claude chat and edit turns, 2026-12-17), at the model's list prices. It tells the order of arms and their ratio, not a bill: a build turn runs 20 to 40 times that, which is why it is never set beside a turn's cost as it is. Copilot bills by tokens (AI credits, $0.01 each) now, not by a premium-request multiplier, so its price is that sum at the list price GitHub states, which is also the unit its CLI reports in `totalNanoAiu`. A claude or grok subscription has no price per call: its entry is a weight, the list API price of its model (claude reports exactly that in `total_cost_usd`), in the same unit, and says so in its note.

Per turn. `route.ExpectedRounds(lines, role, task, now)` is how many rounds a turn of the role and task is expected to take: the mean of `rounds` over the ok and fail lines of that cell, every brain and model pooled (it says how long the work is, not who does it), each line faded by `HalfLife`; with no line in the cell, the mean of the whole log (`route.LogRounds`); with none at all, `DefaultRounds` (15). The price of a turn on an arm is the catalog price of a call times that. Without the factor an untried arm (price 0.002) looked 20 to 40 times cheaper than a tried one whose log cost is 1.72 a turn; with it, two arms of the same rounds differ by the ratio of their prices.

In the pick. The arm's dollars are the price of a turn, worth `PriorWeight` (2) pseudo-calls, shrunk toward the arm's own record level by level: its calls in other cells, then at other efforts, then in its cell, each `(sum + 2 * above) / (calls + 2)`. A sibling model's calls do not count: they say nothing of this model's price, which is why the catalog exists. With no turns the arm costs its price; after 2 turns half of its cost is the price; after 100, 2 %. An arm with no price keeps the old rule (the brain's record, siblings at half weight). Two untried arms with equal belief are told apart by their price, the cheaper first.

`route.ByPrice(in, pin)` lists every arm of the candidates, the cheapest expected cost first, by the same blended dollars, with an unpriced arm that has no calls last. It is the order for the cascade to try arms in (the smallest model that can do the work); the cascade is not built, and neither is the spending cap.

Shown. `omabrain replay` has an `ARM` section: a row for each brain and model the log names, with its tries, `down` lines, mean value, `mean cost/turn` (measured) and `price/turn` (the catalog's call price times the log's mean rounds, said under the table; a long model id in the log, `claude-sonnet-5-5`, finds the entry `sonnet`). `/brains` lists each arm with its `CLASS` (`-` when it has none), `PRICE/TURN`, the `TURNS` the log holds of it and their `MEAN COST/TURN`, and a note says the rounds used. The `/model` picker has a price column per turn, the same figure as `PRICE/TURN` (its title says "prices are per turn"; `~` before an estimate, `-` when unknown, `free`).

### Classes

A class is the rung of a model on a ladder, `small`, `medium`, `large`, `top`, in that order: one fact in the catalog entry of the arm (`class`), next to its price. The shipped classes are an estimate from the model's size and list price, not a measure; the owner's `catalog.toml` overrides one key at a time (`[claude-native."sonnet"]` with `class = "medium"` keeps the price). An entry with a class and no price is allowed, and gives the arm no price.

**`local` is a flag, not a rung.** A local brain's models are classed like any other, and the selector `local` means every arm of a brain with `Spec.Local`, whatever its class. A local brain is named for its host (`omarchy-RECIPE`, `HOST-RECIPE`), so the table `[local."MODEL"]` gives a class to that model on every local brain with no entry of its own (`brain.Catalog.Class`); the shipped one classes `qwen3.8-27b-tensorfold` as `medium`.

**A selector is a set of arms.** `brain.Catalog.Resolve(selector, specs, armsOf)` is pure: data in, set out. A turn gives the arms the router draws from (`armsOf`: the models of `roles.toml` `[arms]`, else the built-in list, else the default model), not every model a brain lists, so a class that only a left-out model has selects nothing and is an empty set, below. `local` is every arm of a local brain; a class is every arm the catalog gives it; any other name is a model, with each brain that lists it. A class or `local` is read in `--model`, `/model NAME`, `/NAME text` and the agent field `model:`; a role or a brain of the same name keeps the name, and a class beats a model of the same name. The arm of "the brain's default model" has the class of that model.

**A class is a filter, not a second router.** A turn with a selector (`TurnOpts.Model`) leaves each candidate only the arms in the set (`Turn.cut`), and a brain with none left is blocked. The pick, the prices, the record, the window rule, the headroom and the fallback run as ever, among what remains. A brain pin (`--brain`, `/NAME`, a role's brain) keeps its brain, and the set is that brain's arms alone. **The router stays inside the set**: a brain the cut leaves arms (`Candidate.Only`) runs on none other. A role that pins a brain and a model (`brain = "x"`, `model = "m"` in `roles.toml`) with a model outside the set leaves the model to the router, which draws among the brain's arms in the set (a model in the set is kept); a brain of the role's `fallback` list whose default model is outside the set (copilot's `auto` has no class) takes the turn on an arm drawn from the set, and on its default model when that is in the set. A turn with no class keeps both as they were: a role's model and a fallback brain's default model need not be arms. An exact model name keeps its older rule (it goes to the chosen brain that lists it, [Arms](#arms)): it filters nothing.

**An empty set.** A class a person asked for in `--model`, `/model NAME` or `/NAME text` that selects no arm is an error that names the selectors that do exist (`"large" selects no arm (classes that exist: small, top, local)`), and nothing is called (`ErrNoArms`). The same class in an agent file warns (`agent NAME: model "large" selects no arm (...); the turn is routed as if no model was set`) and the child routes unfiltered, because files outlive models, as a stale `fallback` name does.

**Shown.** `/brains` has a `CLASS` column in its arm table, and the `/model` picker has one after the model (left out when no row has a class).

### Context size

A brain whose window cannot take the turn is not asked. The loop tells the chooser the prompt's size before each pick (`act.PromptSizer`): the system text and the record as they will be sent, in tokens by `modelfact.EstimateTokens`, the estimate that prunes. A brain is dropped when that size passes 60 % of its window (`route.PrunePercent`, the share at which the loop starts to cut the record), because it would cut at once. An unknown window is never dropped, and a pin wins over it. When no brain is left the brains of the largest window keep the turn, and the loop prunes. The window is the brain's (`brain.Spec.Window`): the models of one brain share it.

### Roles

`roles.toml` has one table for each role with the keys `brain`, `model`, `effort` and `fallback`, and the sub-table `effort_by_brain`. A key left out, or set to `-`, is unpinned. A model needs a brain, and so does a `fallback`. `fallback` is an array of brain names (see [Fallback list](#fallback-list)); anything else is an error. An unknown key is an error, and so is an `effort` or an `effort_by_brain` entry that is not on the effort scale (`none` to `max`, [data-model.md](data-model.md); `-` is allowed), with a message that names `roles.toml`, the role and the key. `route.ParseRoles` reads the bytes; the caller reads the file, and a missing file means no pins.

`effort` is the effort for whichever brain answers, which is the wrong shape when two brains differ: `high` meant for claude makes a local qwen think for minutes. `[ROLE.effort_by_brain]` maps a brain's name to its own effort, in place of `effort` for that brain; `-` says the brain takes none and runs on its own default. A brain's name holds dots and hyphens, so quote it.

```toml
[build]
brain = "claude-native"
model = "sonnet"
effort = "high"

[build.effort_by_brain]
"gx10-f5f4-qwen3.8-27b-abliterated-tensorfold" = "low"

[chat]
effort = "low"
```

`[arms]` is a table in the same file that is not a role (a role cannot be named `arms`): for a brain's name, the array of models the router chooses among. A brain with no entry has the built-in list. A model the brain does not list, or a name that is not a brain, is skipped without an error; a value that is not an array of non-empty strings is an error (`route.ParseArms`).

```toml
[arms]
claude-native = ["sonnet", "opus"]
```

The effort the router returns is `Pin.EffortFor(brain)` for the brain it picked, so a fallback to another brain takes that brain's entry. `--brain NAME` takes the entry of its brain in the task's role too, and changes nothing else of the role's pin: when that brain fails, the fallback is asked at the fallback brain's own entry (or `effort`), never at the failed brain's. `--effort` and `/effort` still beat every table, for one turn, whichever brain answers.

`omabrain retro` asks one question outside the loop with the role `retro` ([retro.md](retro.md)). Its candidates are only the brains with no tools of their own, a native brain in its text-only form ([brains.md](brains.md), "Text-only forms"; `agy-native`'s still has tools, every call denied), and it waits for an agent CLI's check instead of leaving the arm out. An answer it cannot read sends it to the next brain (or to a higher effort), but its lines are `asked`, not `ok` or `fail`, so they move no brain's score; only a `down` counts, as for a turn.

## Images

A request that names an image file has the `vision` need: a word or a quoted part that ends in `.png`, `.jpg`, `.jpeg`, `.webp` or `.gif` and is a regular file, given by an absolute path, one under `~/`, or one relative to the working folder (`blend.NamedImage`). Punctuation around the word does not count. A path written some other way (with `\ ` for a space) is missed, and the turn is a text turn. A child turn whose prompt names a picture has the need too.

Only a native brain that lists `vision` can see: it opens the file with its own read tool, so only the path travels. The `read` action of another brain returns text, so such a brain would answer from the path alone, whatever its recipe lists. Today that is claude-native, grok-native and agy-native; copilot-native is not probed.

- A pinned brain that cannot see (a role, `/NAME`, `--brain`, the session's `/model` pin), or with no pin the brain that answered last, is passed over aloud: `codex cannot see images, so claude-native takes this turn: the request names PATH`. The pick's `why` is `fallback` for a pin.
- With `--no-fallback` that brain takes the turn anyway: no other was asked for. The person is told, as below.
- With no brain that can see left (none is there, or each failed), and under `--root` (which refuses the native brains), the turn goes on as a text turn, because the request may only mention the picture (`resize logo.png`). The person is told: `qwen cannot see images and no brain that can may take this turn: it answers without seeing PATH`.

The need is of the request alone. A later request that names no picture is a text turn, though stickiness tends to keep the brain that saw it.

## Fallback

Built (`internal/act`, `internal/blend`). The loop asks a chooser (`act.Chooser`) for a brain instead of holding one; the router is the chooser (`blend.Turn`), and `-p` and the terminal share it. A brain fails a turn when it is down, gives a bad answer (an `*AnswerError`, a tool event included), or stays invalid after its two repairs. After a non-down answer failure, when the chosen model takes effort words and is below its top effort, the chooser retries the same brain and model once at the next higher effort it accepts. That attempt gets its own `fail` outcome line and transcript call; the person sees, for example, `claude failed (bad answer), retrying at high effort...`. A down failure, the person's stop, a model with no effort words, or an effort already at the top skips the retry. Once no retry remains, the chooser records the brain as tried and picks again; the same round goes to the next brain with a fresh repair count. A fallback pick never explores. When nothing is left, the turn fails with the failure and the router's reason: `brain claude is down: ... (no other brain: no brain left to take the turn: 2 candidates (2 already tried))`.

**`--no-fallback`.** A trial of one brain needs to know that the brain did the work. With `--no-fallback` (on `-p`, and on the terminal's start line, where it holds for every turn), a turn takes its first brain and no other. It still permits the one same-brain/model effort retry after an answer failure; if that retry fails, or no higher effort is available, the turn ends with an error that wraps `blend.ErrNoFallback`, such as `brain gx10-... is down: timed out after 10m0s (no other brain: fallback is off: gx10-... failed)`. A pin that cannot be served now (its account is over its limit, or its tools are not off) still fails without asking another brain. Each failed attempt's `down` or `fail` line is logged. Without a pin the first pick is the router's, and a failure ends the turn all the same.

A brain that refuses the request twice in a round (once, then again after the nudge) fails the same way ([tool-loop.md](tool-loop.md), "Guards"). A brain that sends the same actions three rounds in a row ends the turn, and is logged `fail`; no other brain is tried. Later rounds of the turn stay on the brain that took over. A cancelled turn writes no line.

### Fallback list

A role that pins a brain may also say which brains take over when it fails or cannot serve (it is down, its answer is bad or invalid after its repairs, its account is over its limit, its tools are not off, or its call passed the limit of [brains.md](brains.md)):

```toml
[build]
brain = "claude-native"
model = "sonnet"
effort = "high"
fallback = ["copilot", "grok-native"]
```

Why: the router's pick after a failure goes by score, and a free local model with a good record can beat a frontier model that just timed out, on a build that needs the best brain. The list says which brains may take the turn, in what order, and no others.

- The turn tries the pinned brain, then, after an eligible answer failure, its same-model effort retry; only after that does it walk each name of the list in order, and no other brain. A name is skipped when it is not a brain here, was already tried this turn, is blocked, or cannot take the input. A brain that was `down` in the last minute is still asked, as the pin is.
- When the list is spent the turn fails with `no brain left to take the turn: the fallback list of role "build" is spent (claude tried, copilot tried, grok blocked)`, with the failure of the last brain before it.
- Without the key the router scores the brains that are left, as before. `fallback = []` says that no other brain may take over.
- Each brain of the list is asked at its own `effort_by_brain` entry, else the role's `effort`, and on its own default model. The role's `model` belongs to the pinned brain alone (a model name means nothing to another brain); there is no model for one fallback brain. `--effort` still beats every table.
- `--brain NAME` pins that brain with the role's list: when it fails, the list is walked from its start (NAME is skipped, as tried). `--no-fallback` beats the list: the turn fails with the first brain.
- A name that is not a brain now is a warning, not an error (brains come and go with discovery): `/brains` prints it (`warning: roles.toml: role "build" lists fallback "gone", which is not a brain here (it is skipped)`), and so does `-p` on stderr. A list that is not an array of non-empty strings is an error at parse time. `/brains` shows the list as `fallback: copilot, agy-native` on the role's line.

`Choice.Why` is `fallback` for such a pick. A pin with no list whose brain is blocked before the turn (its tool check failed, or its account is over its limit) is `fallback` too, never `sampled`: the router takes the turn, and a failed tool check gets a notice that names the brain left out. A pin whose brain already failed in this turn keeps the router's label; its failed attempt is logged as `fail` or `down`.

### What a turn logs

One line for each failed attempt that ended a brain's part of the turn: a `down` or `fail` line for each failed effort (including both the original and raised-effort attempt), and, when the turn ends, one graded line (`ok` or `fail`, from `route.Grade`) for the brain that finished it. The grade looks at the whole turn's actions, whichever brain ran them. A turn that fails with no brain left is not graded. The line holds the turn's id (the name of its transcript, without `.jsonl`; the same id is on every line of the turn), the role, the task type, the brain, the model and effort that ran, the seconds, tokens and cost of that brain's calls in the turn (repairs included), and no text. The `secs` is the time of the brain's calls, not of the tools. A failed write of the log shows one line (`outcome log: ...`) and does not stop the turn.

### Role and task of a turn

An unpinned turn's role is its task type (`build`, `edit`, `chat`), so a `[chat]` table in `roles.toml` applies to every chat turn. `/NAME text` and `--brain NAME` pin a role or a brain: a role name sets the turn's role to that name; a brain name makes the task's role pin that brain, so the line still counts toward the task type. The role table's effort for that brain still applies to a brain pin. A session pin from `/model` (a brain and its model) is kept by a request that names a role: the turn runs on that brain with the role, and its outcome says `pinned`. A request that names a brain replaces the session's pin for that request only, and the session keeps its pin after it. A name that is neither is an error that lists the known names. `--effort` goes to whichever brain answers, and `/effort LEVEL text` does the same for one request, over `--effort` ([terminal.md](terminal.md#effort)); either beats the role's `effort_by_brain` and `effort`, and a fallback brain gets the same value. `--model` goes to a pinned brain (and replaces the model its role pins), and otherwise to a brain that lists the model in `models` or `model`; a brain that does not list it ignores it.

## Task type

tmk guessed the task type from keywords (`classify_task` in `tmk/brains.py`): vision, build, ui, or command. omabrain keeps the keyword guess and changes the types to the three that the quality signal below can grade: `build`, `edit`, and `chat`. Vision is a need of the input, not a task. A ui request and a command request were both asks for a change, so they are `edit`. `route.Classify` applies four rules in order:

1. A request that opens with a question or reading word (what, why, how, is, does, explain, show, list, describe, compare, review, ...) is `chat`, after a polite opening such as "can you" or "please", unless a later sentence opens with an order: a verb that changes or builds (add, fix, change, write, rename, commit, ...) or runs work (run, test, lint, compile, ...). "Review the notes. Fix these on the same branch" is a request to fix, so it is not `chat`. A verb inside a sentence ("explain how to add a brain") is not an order, and neither is a line of pasted tool output: a verb counts only when a space follows it (not `make:`, `make[1]:` or `test_x`), and a line that holds `***` or ends in a capital status word after at most one word (`test x FAILED`) is skipped, so "What does this mean?" followed by make's `make: *** [all] Error 2` stays `chat`. This is a guess about output; output that looks otherwise is taken for an order. The verbs are one list in `internal/route/classify.go`.
2. A request that names a build, a test run, a compile, a lint, or a check is `build`. "Build me a tool" and "build a new feature" create something and are not.
3. A request with a verb that changes files (add, fix, change, write, rename, ...) is `edit`.
4. Anything else is `chat`.

A wrong guess costs only a less exact score. A small local model may replace the guess later. That change waits on a measurement of its accuracy and its latency. See [open-questions.md](open-questions.md).

## What tmk's trials taught

- **The log scores answers, not correct answers.** Asked "17 times 23", a 2B model answered `echo "17*23"`, which printed the question. The log counted a pass. A free and weak brain then keeps winning on cost.
- **The router does learn per task type.** After one qwen failure on `ui`, the next `ui` request went straight to claude.
- **A large local model can do real work, slowly.** On one edit task, Qwen3.8 27B on the gx10 took 11 calls and 462 s for $0. Claude took 2 calls and 17 s for $0.26.

## The quality signal

omabrain grades a turn by what its task type asks for, not by whether the brain answered. `route.Grade(task, evidence)` does it. The caller fills `Evidence` from the turn's actions: the commands run with their exit codes, how many files changed, and whether the brain answered.

| Task type | Pass when |
|---|---|
| build | The last build or test command the turn ran exited 0 |
| edit | The turn changed at least one file |
| chat | The brain answered, and you did not correct it |

A turn that only says something when its type asks for a change is a fail. `Grade` decides once, at the turn's end, and says `ok` or `fail`. What happens after the turn can change what the pass is worth: see [Later evidence](#later-evidence). A correction is such evidence (`corrected`): the terminal writes it when the next turn is asked as a fix of the same files (see below), and the router reads it.

### Later evidence

A grade is a number from 0 to 1, `route.Value(line, later)`, once the later evidence about the turn is known. An edit passes for good only when later events agree. Evidence is appended to the log as new lines that name the turn; no old line is rewritten:

```json
{"time":"2026-12-17T10:05:00Z","result":"later","turn":"20261217-100000-ab12cd","evidence":"build_fail"}
```

| `evidence` | When | Effect on the pass |
|---|---|---|
| `build_ok` | The first build or test command (`route.IsBuildCommand`) run in the turn's folder after the turn passed | Confirms it: stays 1 |
| `build_fail` | The same, and it exited non-zero (or did not run) | Halves it: 0.5 |
| `reverted` | At the next request of the task, every file the turn changed has the content it had before the turn | 0 |
| `corrected` | The next turn that changed files was asked as a fix and changed a file this turn changed | 0 |

A `fail` stays 0 under any evidence. When a turn has several lines the worst counts, so the order of the lines does not matter: a revert or a correction gives 0, else a failed build gives 0.5. Old lines with no turn id count as they did: 1 or 0, and a `corrected` line with no turn takes a whole pass back.

What the terminal follows. A turn is followed when it passed and changed at least one file (a `write` or an `edit` that left different content; a turn that rewrote a file with its old text changed nothing and is not followed). The first build after it settles `build_ok` or `build_fail`, once, whoever runs it: your shell line (`$ go test`), or the actions of a later turn, whichever comes first. A build in a folder of the project, or in a folder that holds the turn's, counts. The turn's own builds are already in its grade. The next request of the task looks once at the turn's files: if every one is back as it was, the line is `reverted`, and a partial revert writes nothing. Correction. When a turn that changed files (passed or not) ends, and its request reads as a fix, the turn it follows is `corrected` if the two changed at least one file in common. It is written once, since the following ends there. A request reads as a fix when it holds one of the words or phrases of `fixPhrases` (`internal/blend/fixrequest.go`) as whole words, in any case: fix, fixes, wrong, broken, bug, fail, fails, failing, failed, error, doesn't, does not, didn't, did not, still, again, instead, undo, redo, revert, not what, and a few inflections. Both signs are needed: the files alone cannot tell a fix from an extension of the same files, and the words alone say nothing of which turn they are about. The words are a guess without a model, and a wrong one (a request such as "add error handling" over the same files) costs one pass of one arm. A turn that changed no file corrects nothing. A later turn that changed files (passed or not) ends the following of the turns before it, after its own builds have been counted for them, because a build after it says something about its changes too; a chat turn does not. `/clear` ends the task and so the following. `-p` follows nothing: no request comes after it.

The hashes of the files before and after a turn are kept in memory for the length of the task, as the task record is, and never written; the log holds only the turn's id, the evidence and the time. A task that ends with the process leaves its last edits at their grade.

`route.IsBuildCommand` decides which commands count as a build or test: `go build|test|vet|install`, `make`, `cmake`, `ninja`, `npm|pnpm|yarn|bun test|build|check|lint|typecheck`, `cargo build|test|check|clippy`, `pytest`, `python -m pytest|unittest`, `tsc`, `eslint`, `ruff`, `mypy`, `golangci-lint`, `shellcheck`, `mvn`, `gradle`, `dotnet build|test`, and `scripts/check.sh`, anywhere in the line. The list is by name. Add a tool when a turn that used it was misgraded.

## Replay

`omabrain replay [--log PATH] [--policy NAME] [--roles PATH] [--no-pins] [--seed N]` judges a router by the owner's real outcome log (roadmap 2.2). Every router change is read through it, not guessed. It asks no brain and only reads the log (`internal/replay` holds the logic as pure functions; the command prints `replay.Format`). `--log` defaults to the real `outcomes.jsonl`; `--policy` is `v2` (`route.Pick`, the default), `v1` (`route.PickV1`, the router before v2), `greedy` (v1 with exploration off), or `mean` (v2 with every draw replaced by the posterior's mean: v2 that never explores). A new router is a `replay.Policy`, a function from `route.Input` to `route.Choice`, added to `replay.Policies`. `--roles` is the `roles.toml` to replay under (the real one by default, no file is no pins); `--no-pins` replays with no role pinned, to see what a policy would pick on its own. `--seed` seeds the random int of each pick, so a run repeats.

**Turns.** The lines that share a turn id are one turn, in the order the turn first shows in the file. The brain asked first is the turn's brain; the last `ok` or `fail` line finishes it and sets its value (`route.Value` with every later line of the log, so the grade is the one the evidence ended at); the cost is the cost of every brain's calls in the turn. A line from before turn ids is a turn of its own. A turn with only `down` lines never finished and is left out (the report counts them).

**The report** has, for all turns and for each role and task type: the turns, the mean value, the cost per value (dollars per whole pass: the cost over the sum of the values), the brain switches per turn (the brains tried after the first), the exploring tries and how many failed, and the turns the policy matched. Then, for each brain, line by line as the router counts them: tries, `down` lines, mean value, mean cost, mean seconds.

**Exploration** is read from the `why` of the turn's first line when it has one. A `pinned`, `fallback` or `sticky` turn is never exploring; a `sampled` turn is exploring when `mean` on the log before it, under the pins, would have asked another brain. Lines from before v2 have no `why`, so for them it is inferred as it was: a turn is an exploring try when `greedy` would have asked another brain. That guess is wrong when the pins differ from those of the day the turn ran, and the report labels it. The report counts the turns by `why` (`picked by: ...`).

**The counterfactual** takes each turn in file order and asks the policy for its first brain on the log as it stood before the turn: the lines before it (the last 500, as the router reads them), the brains the log has shown by then as candidates (a brain with its first turn is one from that turn), the turn's role and task, and the time of the turn. A turn is matched when the policy chose the brain the log asked first. Only matched turns say what the policy would have got, because the log holds the outcome of the logged brain alone: the estimate is the mean value (and cost per value) of the matched turns, next to the mean of all turns, with the count of matched turns. Below 10 matched turns the report says there are too few to judge and leaves the estimate out. The log was made by one policy, mostly pins, so a policy that differs from it matches few turns and the estimate says nothing of where they differ. A policy that finds no brain is counted apart, not as a match.

**Regret.** In each role a brain's record is the mean value of the turns that asked it first. A brain is ranked only with 5 turns or more in the role. The best ranked brain in hindsight sets the bar: the regret of a turn is that brain's mean minus the mean of the brain that took the turn, and the report prints the mean per turn for the log and for the policy. The best brain counts as separate from the runner-up only when its lead is more than two standard errors of the difference. Without that, the verdict says `cannot separate brains`, the regret is marked `noise` (with fewer than two ranked brains it is not printed), and a note at the head of the report says the numbers describe what ran and do not compare brains. The log of 2026-12-17 is such a case: almost every turn ran claude, which the pins send there.

### v1 against v2

The simulator (`replay.Simulate`, `internal/replay/simulate.go`) runs a policy over a synthetic world: each brain has a true pass rate for a task type, each turn is picked from the log so far, its outcome is drawn, and the line, with its `why`, joins the log. A request counts as the first of its task (nothing is sticky). The case that matters: claude has answered 42 chat turns (32 passed), nothing is known of copilot, and copilot truly passes 0.92 of chat turns against claude's 0.75. Over 40 seeds and 150 turns (`TestV2LearnsThatCopilotIsBetterAtChat`):

| | v1 | v2 |
|---|---|---|
| first run of 10 turns with 8 on copilot, median | turn 87 | turn 8 |
| the same, 90 % of seeds by | turn 150 | turn 27 |
| copilot's share of the last 75 turns | 64 % | 98 % |

So v2 learns it within a bounded number of turns: median 15 or less, and 90 % of seeds by 50 (the test's bounds; over 200 seeds the measured median is 8 and the 90 % point 34). The tail is the cost of drawing: when copilot's first tries happen to fail, v2 leaves it alone for a while, and a seed can need over 100 turns. v1 finds it only through its one-in-ten exploring turn, which takes the least tried brain and so spends tries on every poor brain too.

On the real log of 2026-12-17 (45 turns, 42 of them claude, the rest of the lines `down` from the local model) the two cannot be told apart: both report `cannot separate brains`, 0.93 mean value, and under the owner's pins v1 matches 44 of 45 turns and v2 42 of 45. With the pins off, v1 matches 40 and v2 33 (it draws other brains for the cells that never saw them), and the estimate on the matched turns is 0.93 and 0.91: that is a count of where they differ, not a measure of which is better. The log holds one brain's outcomes, so only the simulator, or a log that has been made by v2, can show v2 beating v1.

## Not yet decided

- A ladder of models and efforts inside one brain, raising effort before changing model. tmk designed it but never built it.
- Raising effort before changing the brain (OpenRouter's stickiness) waits for the ladder above.
- Whether the Beta of a cell should split by effort and model: today one brain's outcomes at every effort share a cell.
