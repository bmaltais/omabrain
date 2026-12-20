# omabrain: the terminal look

The spec of the terminal's look, approved by the owner. It is built in units ("Build order"); where a unit is not built yet, [terminal.md](terminal.md) says what the terminal does now. Built so far: of unit 0, `fit` and its property test (the palette, its plain twin and the colour downsampler check moved to unit 2); of unit 1, demo mode and `smoke-look.sh` with its goldens; unit 2, the brain blocks (`internal/look`), the palette with its plain twin, and the downsampler check; unit 3, the diff view of an edit; unit 4, the markdown of an answer; unit 5, the live area, widened to the whole frame ("The frame"); unit 6, Esc stops a turn, Ctrl+O opens the transcript pager, and the clickable links ("Links"); unit 7, thinking display. The pager now attributes each round to its model, routed child results show their summary and evidence, and active model-run commands show a bounded live output tail. A running turn also lists its subagents under the working line ("Subagents").

`[exit N]` of a shell line is not red, since shell lines were left untouched in unit 2.

Written 2026-12-17 as a design against omabrain `main` f777a4a and `feat/m1-polish` b8bf7f5 (spinner). Owner: "It does not look very harness like at all... more like a console output... nothing like a claude cli TUI".

## Why it reads as console output (the dogfood pane, 2026-12-17)

- Every round is `Round.Text` printed through `printable()`: plain text with no colour, so the brain's words, the actions, the output and omabrain's own notices all look the same.
- The brain's markdown is printed raw (`**`, `` ` ``, `#`).
- An action is a bare `  run gofmt ...: exit 0` line, and its output is a `[40 more lines]` tail that can't be opened.
- The prompt is a bare `>` with nothing under it: you can't see the brain, effort, context or cost until a turn runs.

What the owner lacks is structure the eye can scan: what the brain said, what it did, what failed, and what it cost. That is what the design adds, and it adds nothing else.

## The reference: Claude Code (inline renderer)

Checked against Claude Code's official documentation on 2026-12-19:
- [Interactive mode](https://code.claude.com/docs/en/interactive-mode): Ctrl+O opens a detailed transcript with tool execution and model information; Ctrl+B backgrounds Bash commands and agents; `/tasks` opens the background-work list.
- [Subagents](https://code.claude.com/docs/en/sub-agents): background subagents have a live row, and `/tasks` can open their transcript; completed work remains discoverable briefly.
- [Commands](https://code.claude.com/docs/en/commands#run-work-in-parallel): `/tasks` lists background work, including completed subagents.

The display takes these lessons without claiming feature parity:
- `●` opens each assistant message and each tool call, such as `● Bash(go test ./...)`.
- The result goes under it on a dim `⎿` line. Long output folds to `… +N lines (ctrl+o to expand)`.
- Edits show a numbered red and green diff. Markdown is rendered.
- The spinner line reads `✻ Verb… (41s · ↓ 1.2k tokens · esc to interrupt)`. The input sits between two horizontal rules, with a hint line under it showing the mode and the context left.
- Keys: `Esc` stops the turn and keeps the work. `Ctrl+O` opens the transcript viewer with every fold opened and the model shown on each message. `Ctrl+T` shows the todo list. `Alt+T` toggles extended thinking. `Shift+Tab` cycles the permission modes.

Matching it is the floor. omabrain departs from it in three places, each because of what omabrain is:
1. **Shell lines are not tool blocks.** They are your own terminal.
2. **The brain is shown on every turn, with its cost.** Many brains answer here, and each is billed differently.
3. **A git fact line after the turn.** A brain's claim of what it did is checked against git.

Omabrain shows the route, summary, changed files and commands of a completed child turn in its action block; Ctrl+O unfolds that result and labels each round with its brain/model. While a child runs, the live area lists it under the working line and opens the first one, so its rounds can be watched as they finish. The turn still waits for the child. A running `Run` action exposes only a bounded, sanitized output tail in the live area, then prints the captured result when it finishes. Unlike Claude Code's Ctrl+B and `/tasks`, this does not detach the command or the child: the action protocol needs the exit and output before the brain can continue, and there is no independent task manager yet.

## The frame

Added 2026-12-17 on the owner's feedback: "it is hard to differentiate what is a normal terminal vs when omabrain is engaged... make it look more like a claude cli look so I can tell I am in omabrain", and "the whole omabrain should feel and look like I am in an omabrain TUI". It stays inline, with the terminal's scrollback; it is not a full screen. Everything omabrain prints carries one look: a rounded box of the accent colour for the banner and the input, a dim accent gutter at the left of the brain's blocks, and a side line with a corner for what omabrain says of its own. A shell line's output is left as it came. This overturns two choices of the first design: two dim rules around the input, and no welcome box (coordinator, 75 %).

## Palette

Only the 16 terminal colours by index, so Omarchy's theme recolours everything. No 256-colour or truecolor values. The accent is blue, which is the `accent` of most Omarchy themes.

| Name | SGR | Used for |
|---|---|---|
| dim | 2 (faint) | ⎿ lines, line numbers, the footer, rules, hints, thinking, quotes, the URL of a link |
| bold | 1 | action verbs, headings, bold text, the echoed request |
| accent | 34 blue | the boxes, `✻ omabrain`, `›`, `●`, the spinner, the brain mark `?` |
| edge | 2;34 | the gutter `▎`, and the side `│` and corner `╰` |
| green | 32 | `$` mark, `+` diff lines, exit 0, new commits |
| red | 31 | `-` diff lines, a non-zero exit, `✗` errors |
| yellow | 33 | `!` notices, fallbacks, files left uncommitted |
| cyan | 36 | `/` mark, inline code, paths in action heads |

Thinking is dim plus italic (3). Diffs use no background colour, because a red or green background looks harsh in half the themes.

## Elements (each sketch at 80 columns, colours in «»)

An empty line stands before the request echo and before the turn footer. Between two brain blocks, and between the echo and the first block, one line of the gutter alone (`▎`) stands, so that the gutter runs unbroken from the first `●` to the last. Every brain block is indented 2 cells under its `●`, behind a gutter `▎` (the sketches of blocks below leave it out). A line of a diff or of code that is wider than the screen is wrapped by the terminal and goes on without the gutter, so that it copies as one line. The folded output of a run is not: it is a preview, and each of its lines is cut with `…` (see "Folded output").

**Request echo.** `›` in the accent, then the line in bold: it is the block that starts a turn. It has no background colour, which looks harsh in half the themes. The folder is on the status line and is not repeated, but for a shell line, which keeps its prompt. A line wider than the screen is broken at spaces and hangs under its text (after `› `, or under the prompt of a shell line, at most half the screen in), and a word wider than the line is cut by cells, so the terminal never wraps it back to the first column.
```
› fix the failing slash test                              «› accent, text bold»
› ~/github/omabrain$ ls -l                                «prompt dim, $ green»
```

**Answer.** The `say` text, with its markdown drawn by omabrain itself (`internal/look/markdown.go`), with no library. The marks are taken out in the plain style too, so both styles have the same glyphs. Line breaks are kept: two lines of a paragraph are not joined.

| Written | Drawn |
|---|---|
| `# Heading` to `###### Heading` | bold, without the `#`, in a list item too |
| `**bold**` | bold |
| `` `code` `` | cyan, without the backticks |
| A fenced block (```` ``` ```` or `~~~`) | each line whole behind a dim `│`, no syntax colour, no fence lines; tabs as spaces to stops of 8. A fence that is never closed runs to the end. A line wider than the screen is wrapped by the terminal, so that it copies as one line |
| `-`, `*`, `+`, `1.`, `1)` | the marker as written; a wrapped item hangs under its text, and nesting keeps its indent. An indented line hangs under its own indent. A number marker has 1 to 3 digits (CommonMark allows 9): an answer that starts "14833. Placing" is a sentence and hangs 2 cells like any answer |
| `> quote` | dim, with `>` on every row |
| `[text](url)` | the text, then the URL dim; once when they are the same. An http or https URL is a link ("Links"), and so is a bare one |

All else is printed as it came: tables and `---` lines (whole, so that their columns stay), code that is indented and not fenced (whole), `*italic*`, `__x__`, images, HTML. So is a mark that may be something else: `**` opens bold only after a space, a bracket or a quote and not before `/`, so that `src/**/*.go` and `2**10` stay; `[..](..)` right after a letter or a digit is an index and a call, not a link.

An answer may be hostile, and drawing it must not hold up the terminal: the tests draw 200 KB of repeated marks, each kind in under 100 ms. For that, quotes are drawn 8 deep and a `>` past them is text; the text of a link holds no further link; and once a `**` finds no end, no later one in its text opens bold.
```
● The test expected no newline after the message. Two changes:   «● accent»
  1. The assertion trims the trailing newline.
  2. `/effort` alone prints the current level.                   «`…` cyan»
```

**Action blocks**, one per action. The head is the verb in bold plus its target. The `⎿` line is the result in dim. The text comes from data (`Result`), not from parsing `Line()`.
```
● Read internal/term/model.go                            «Read bold, path cyan»
  ⎿ 770 lines
● Search "func fitLine" in internal/
  ⎿ 2 matches
● Write docs/terminal-look.md
  ⎿ 212 lines, new file          (or "1 line, was 18,240 bytes, 99% removed")
● Run go test ./internal/term
  ⎿ exit 0 · 1.0s                «exit 0 green»
    ok   github.com/bmaltais/omabrain/internal/term  1.028s
● Run scripts/check.sh
  ⎿ exit 1 · 4.2s                «exit 1 red»
    … +38 lines (ctrl+o)        «dim»
    --- FAIL: TestHeadlessSlashRequests (0.02s)
        command_test.go:82: ["-p" "/beta say hi"]: effort ""
    FAIL
```
A long head wraps beside the gutter and hangs under its text (2 cells in from the gutter, never at the first column); a word wider than the line is cut by cells into pieces that hang. A head of more than 3 lines ends in one `…` (one cell, after the wrap, so it never splits a word); the full text is in the transcript. A write over a file shows the old size in bytes and the share removed, not the old line count: the share removed is what shows that a file was replaced, not changed in part. A failed action reads `⎿ failed: old text matches 2 times` in red.

**Folded output.** A run shows the last 8 lines, because the error and the summary come last, and a line `… +N lines (ctrl+o)` above them. Run output is the action's own captured text after `act.Plain`, so it has no colour. -p shows the same lines: one function, `Result.Tail`, makes the output plain and folds it for both. The note of cut bytes is not counted among the hidden lines. The shown lines are a preview (Ctrl+O shows every line whole), so the block cuts each of them, and the `… +N lines` line, to the room it has (the width less the gutter and the 4-cell indent) and ends a cut line in `…`. Tabs are expanded to stops of 8 before the cut, so the cut is by cells and a deep tab indent cannot wrap. -p prints its lines whole.

**Diff view (edit).** The result of an edit carries the line where `old` began (`Result.Edited.At`; `Result.Line` is already the method that makes the `-p` line) and the whole lines around the change, as they were and as they are now. So an `old` that is a part of a line still shows as whole lines. Trim the lines the two share at the start and at the end, then print the removed lines, then the added ones, each with its line number dim. No unchanged line is shown. Edits are small hunks, so this needs no diff library.
```
● Edit internal/term/print.go
  ⎿ +1 −1
    42 -         if w > 1 && cols >= w {                     «42 dim, the rest red»
    42 +         if w > 1 && cols >= w && at%cols+w > cols { «42 dim, the rest green»
```
At most 20 diff lines are shown, removed and added together, from the top. The rest go into `… +N lines (ctrl+o)`. In a line, a control character other than a tab shows as `�`, so that a carriage return or an escape sequence hides nothing that was written; the line ending is not shown. `-p` prints `edit PATH: ok` and no diff.

**Thinking** (built with roadmap 2.6). By default it is one dim line per round, `✻ thought for 12s`. With thinking shown (`Alt+T` or `/thinking`), the text prints in dim italic under the `✻`, indented, before the round's `●`.

**Notices**, omabrain's own lines. Each is one line with a mark, behind the side `│`.
```
│ ! claude failed (rate limited), trying grok...            «yellow»
│ ! omabrain: skill review: name does not match its folder  «yellow»
│ ✗ omabrain: no brain answered (claude down, grok down)    «red»
│ ⎿ stopped (esc) after round 3                             «dim»
```

**Command output** (`/help`, `/brains`, `/context`, `/cost`, `/usage`, `/effort`, `/transcript`). It stands behind the side `│`, so it has 2 cells less than the screen. `look.Text` breaks each line at spaces to that width, so that no word that fits is split by the terminal. A continuation line hangs: under the text that follows a gap of two spaces or more (`/cost     this session's spending`), else 2 cells in from the line's own indent. A word wider than its line is cut by cells into pieces that fill whole lines, each hanging. The one exception is the path `/transcript` prints, which is left whole for the terminal to wrap, so that it can be copied. The table of `/brains` is not wrapped, since a broken row has no columns: `look.Table` cuts a row wider than the screen with `…`. The hints that follow the table ([brains.md](brains.md), "What a paired machine tells") are dim. `/usage` prints its header with `look.Text`, its table with `look.Table` like `/brains`, and its notes dim. `/cost` has a table of its own under its total line (`look.Costs`): the headings are dim, the brain's name is magenta as in the `/` menu, the figures are right-aligned, and a name wider than the room is cut with `…` (the model first, then the brain, never below 10 and 14 cells); where the table still does not fit, each row is two lines, the names and the dim figures under them.
```
BRAIN   KIND     SOURCE  WHERE   STATE  PASSED  HEADROOM
claude  command  found   remote  ready  1/1     -
gx10-f5f4 also shares inkling-2-mini-tensorfold; to use it: omarchy models pair gx10-f5f4 inkling-2-mini-tensorfold   «dim»
```

**Turn footer and the git line.** Two dim lines after the final say, behind the side of the frame, the last one with its corner. The footer names every brain the turn used. It is the per-brain cost the status line shows today, kept in the scrollback.
```
│ claude sonnet · 4 rounds · 52s · 18.2k in / 1.4k out · $0.0310
╰ git: 1 new commit (Fix the slash test), 2 files uncommitted   «git: bold, numbers green/yellow»
```
After a fallback, the footer reads `grok-4 after claude (rate limited) · ...`.

**Shell lines.** This is the rule that must hold. The echo line is `›` and the prompt, `$` in green. Everything after it is the program's own output, written by the pty straight to the terminal, untouched: colours, `less` and `vim` behave as in bash. omabrain then adds only `[exit 1]` in red when the line fails. It never folds, indents or restyles shell output.

**Start banner.** Printed once, before all else, as wide as its longest line and no wider than the terminal or 60 columns (it stays in the scrollback, and a narrower window rewraps a wider box into stacked rules, #98).
```
╭──────────────────────────╮
│ ✻ omabrain dev · 9fd4457 │        «box and name accent, the rest of the line dim»
│ ~/github/omabrain        │
│ claude · grok            │        «dim»
╰──────────────────────────╯
```
The brains are named only; those that do not fit are counted (`+3`). When the width is short, the commit goes, then the version, and the folder is shortened to `…/name`. Under 30 columns it is one line, `✻ omabrain`. It waits up to 5 s for discovery to name the brains; a line sent before then prints it at once, and the banner then leaves the brains line out (no placeholder stays in the scrollback). The version is `dev` unless the build has a tagged one, the commit ends in `+` when the build had changes, and `go run` records none. Problems found at the start come under it.

### The live area (redrawn by the view, never printed)

While a turn runs:
```
⠹ claude sonnet (sampled) · round 3 · Run go test ./... · 41s · ↓ 1.2k
╭──────────────────────────────────────────────────────────────────────────╮
│ ~/github/omabrain… ▌                                                     │
╰──────────────────────────────────────────────────────────────────────────╯
  ✻ omabrain · … running · auto · effort high · ctx 23% · session $0.4200
```
- **Working line**, above the box while a turn runs: the spinner in the accent, the brain and model, the router's reason, the round, the action now running (the loop event `OnAction`, so that a 3-minute `go test` is named), the time, the tokens out of the finished rounds, and `esc to stop`. While the subagent list has the keys, that hint is `esc back` or `enter open · esc back` instead. When the width is short the reason goes first, then the key, then the tokens, then the action is cut.
- **Streamed text**, under the working line while a round runs: the words of the answer's `say` as they arrive, drawn as the round will draw them (behind the gutter, `●`, markdown), cut to the last rows that fit (the row-count rule, at most 8). A small incremental reader (`act.SayReader`) takes the `say` string out of the half-written JSON reply and decodes its escapes; a reply that is not an object yet shows nothing, and raw JSON is never shown. The round that ends replaces the text: it prints rendered, as before. When `/thinking` is on, the brain's thinking streams first, dim, in the same rows, and is kept dim in the scrollback above the round. A brain that cannot stream shows nothing until its round ends. `-p` is unchanged.
- **A running model command**, in place of streamed answer text while a `Run` action executes: the live area shows a short `⎿ running` label and its recent, sanitized output tail. The preview is bounded in memory and rows; it does not change the command's synchronous result or the final action block. User-entered shell lines keep their existing direct terminal output.
- **Input.** The same textarea in a rounded box of the accent, with only `›` as its prompt, as Claude Code shows `>`. The `›` is in the colour of the route (`$` green, `?` accent, `/` cyan; no colour for an empty line or while a turn runs), and the status line spells the route out. The folder is not in the box: it is on the status line. The box grows up to the terminal height less 5 rows (at most 10) and then scrolls inside; the number of lines is not limited. The keys, the history, paste and the scrollback are as before. A Ctrl+R search shows in the box, and so does the `/model` picker ([terminal.md](terminal.md), "`/model`"): a dim title and its rows, the row under the cursor bold. A `/` as the first character opens the menu of [terminal.md](terminal.md), "The `/` menu", under the box: at most 8 rows, kept to the terminal height less the working line, the box, the status line and one spare row. Under 30 columns there is no box.
- **Status line**, always under the box, dim, after `✻ omabrain` in the accent:
  - the working folder, right after the name, shortened as the prompt was (`~` for home, `.../parent/dir` over 40 cells, cut to leave the input room);
  - what Enter will do: `> ready`, `… running`, `$ shell`, `? brain`, `/ command`, `? busy` or `/ busy` for a line that must wait, `$ exit omabrain` for a bare `exit`, or `take the match` in a search;
  - the brain (`auto` or the pin, which `/model` sets for the session), the effort, the context share (the input tokens of the call that gave the last round's answer, `Round.ContextIn`, over `Round.Window`, the window the prune used for the brain that took the round (the pick's, or the smaller one the brain reported); repairs, nudges and failed brains do not count; `ctx -` before a round and after `/clear`), and the session cost with that of the running turn;
  - on the right, one key hint: `ctrl+r history`, `esc to stop`, `esc back`, `enter open · esc back`, `esc to leave` or `esc drops the offer`. Keys not built yet are not named. The subagent hints replace `esc to stop` only while that list has the keys.
  - The hint goes first when the width is short, then the fields from the right. It never says `? for help`, because `?` is the brain prefix.

The view is blank while a shell line has the terminal. Rows in the view are counted by Bubble Tea's cell renderer, which is fine with styled text. When the window changes width the box is drawn again at the new width: a narrower window reflows the old border first, and the redraw climbs the extra rows so the old border does not stay. A frame wider than the terminal is now is not written, so a drag cannot wrap it into pieces. Only printed lines hit the bug (below).

## Subagents

While a turn has a routed child, the list replaces the streamed answer under the working line. The input and the status line stay. The first child opens as it starts. The list is drawn until the turn ends, including after Esc has given the keys back to the prompt. After the turn, `/agents` draws the last children again, above the input, in the same form; the title then reads `0 running`, the status line shows `enter open · esc back`, and Esc removes it. Nothing of it is printed into the scrollback. The list and the `/` menu share the rows left after the working line, the input and the status line, so the view stays within the terminal. A short screen drops the older rows first, then the footer, and keeps the header.

Each piece is one row. What does not fit is cut at the right.

- **Title.** `subagents · N running · click a row` when the prompt has the keys. When the list has them: `subagents · N running · ↑↓ move · enter open · esc back`.
- **Row.** `▸` on the cursor row, then `●` running, `✓` done, `✗` failed or `■` stopped, the number and the name (`subagent` when the action named none), then the task, the brain and model, the state with its time, and the round count.
- **Header** of an open child: `‹ back`, which child it is (`1/2`), the name, the same mark, the brain and model, the state and the rounds. A click on it returns to the list.
- **Body.** The rounds so far, a protocol action that is about to run, a native call in progress, and the words arriving (thinking too, when `/thinking` is on). A child that has not been routed yet says `choosing a brain…`. The newest rows are shown. Up shows older ones.
- **Menu**, under the body after a right-click: `stop this subagent` (only while it runs), `whole transcript`, `back to the list`, each with the key that does the same.
- **Footer.** The keys that work now: on the list, `↑↓ move · enter open · esc back` (only while the list has the keys); on a child, `↑↓ scroll · ctrl+s stop · right-click menu · esc back`, without `ctrl+s stop` once it has ended.

A left click on a row opens that child. A left click on the prompt leaves the open child for the list. The mouse capture (`MouseModeCellMotion`) is set only while the list is up (a turn's, or one that `/agents` brought back), and a click is mapped through the cursor report because the click's row is on the screen and the view is inline.

## Links

Added 2026-12-17 on the owner's ask for mouse clicks like Claude Code (coordinator decision, 80 %, [decisions.md](decisions.md)). omabrain captures the mouse only while a turn is showing its subagent list, so a click can open a row ("Subagents"). The rest of the time it does not, so selection, copy and scrolling stay the terminal's own. It writes terminal hyperlinks, OSC 8 (`ESC ] 8 ; ; URI ESC \` before the text, the same with no URI after it), and a terminal that knows them makes the text clickable.

- **Where.** Only in the terminal view and its coloured style: the path of a Read, Edit, Write or Search block, the path that `/transcript` prints, and the http and https URLs of an answer (a markdown link's text and its URL, and a bare URL). Never in `-p` output, never in the plain style (`NO_COLOR`, or output that is not a terminal), never around shell output, the head or output of a Run block, a code span or block, or the path of an action that failed.
- **Where it points.** A path link is `file://` and the absolute path: `Result.Abs`, which `FS.Abs` sets from the working folder when the action runs. Tools that cannot tell leave it empty, and then there is no link; neither has a search of the working folder with no path. A URL link needs the scheme `http` or `https` and a host.
- **Escape safety.** The URI is built from what a brain or a path gave, percent-encoded: every byte but letters, digits and `-._~/` for a path, and for a URL also the marks of a URL (`:?#[]@!$&'()*+,;=`, and a `%` that begins an escape). So no ESC, BEL, C1 or other control character, space, quote, backslash or non-ASCII byte can end the sequence early. A URI of more than 2000 bytes is no link. The print seam is the second guard: `fit` keeps one shape of link only (`act.LinkPrefix`: no parameters, ended by ESC and a backslash, a printable ASCII `file:///`, `http://` or `https://` URI) and drops every other OSC, so text from outside cannot name a link.
- **Bare URLs.** A word that starts `http://` or `https://` (any case) and does not follow a letter, a digit or `_`. It ends at a space, a control character, `<`, `>`, `"` or a backtick, and loses the trailing `.,;:!?'*` and a closing bracket that has no opening one inside it. One pass over the text, so a hostile text cannot hold the terminal up.
- **Width and wrapping.** A link takes no cell: `ansi.StringWidth` counts OSC 8 as 0 (a test pins it), so the row-count rule below is unchanged. A link cut by wrapping is closed before the end of its line and opened again on the next, because the link belongs to the span and each line is joined by itself; `fit` closes a link that a line leaves open, and opens it again after a break of its own (rule 8).

## The row-count rule

Bubble Tea counts a printed line's rows as `1 + (StringWidth(line)-1)/width` (`insertAbove`). That count is right for SGR colour codes and soft wrap. It is wrong in three cases:
- a tab, which it counts as 0 cells;
- a wide character that moves to the next row at the right edge;
- any escape sequence that moves the cursor.

So every byte printed above the view goes through one function, `fit(s, cols)`, which replaces `printable()`. It is aware of escape sequences:
1. It keeps only SGR (`ESC[...m`) and the links of "Links" (OSC 8, of its one strict shape, which take no cell), and drops every other escape and control character (`act.Plain`, with those kept).
2. It expands tabs to stops of 8, counting cells, not bytes. Package `look` expands the tabs of a brain's words before it wraps them, so that code keeps its columns behind its indent.
3. It puts a space in the last column of a row when a wide character would not fit there.
4. It trims trailing spaces.
5. It ends every line with `ESC[m`, so no colour runs into the next line or the scrollback.
6. It writes an emoji sequence as its parts: it drops the variation selector U+FE0F, the skin tones, and a joiner before a symbol. Bubble Tea counts a sequence by its parts and tmux draws it 2 cells wide, so only the parts are counted and drawn alike ([decisions.md](decisions.md)).
7. It drops the characters that Bubble Tea counts as 0 cells and a terminal draws in 1 (the soft hyphen, the number signs of Arabic and other scripts, some format characters), and writes U+2028 and U+2029 as spaces.
8. It breaks a line that holds a symbol of disputed width (tmux draws ☝ ✌ ✍ and a few more in 2 cells, Bubble Tea counts 1) before the line fills the width at 2 cells for each, and takes the colour up again.

Text that omabrain did not write (a brain's words, a command's output, git's subjects) is made plain before it is styled or printed, so it cannot colour or hide a line.

`fit` does not hard-wrap, but for rule 8. The soft wrap is counted right and keeps terminal reflow and whole-line copy. Styles are applied after the text is wrapped, one line at a time, so a wrapped line needs no colour reopened.

Tests:
- **A property test of `fit`.** Random strings mixing tabs, CJK, emoji, joiners, variation selectors, skin tones, carriage returns, backspaces, SGR, cursor moves and OSC, at widths 1 to 120. Every output line must have no tab, no escape other than SGR and a link of the strict shape, leave no link open, and end in a reset. The random pieces include links of the good shape and of bad ones (a `javascript:` URI, BEL as the end, parameters, a space). Its row count must equal the count from a cell-by-cell model of the terminal (a 20-line helper that walks cells the way a terminal wraps). The visible text must be unchanged except for tabs, the filled spaces, trailing spaces and the characters that rules 6 and 7 leave out.
- **Golden files per element** at 40 and 100 columns, coloured and plain (`testdata/look/NAME.golden` holds the four, `go test ./internal/look -update` rewrites them). The `links` golden holds one of each linked block, and a link text that wraps.
- **Smoke.** The two existing checks ("tabbed output", "wide characters" leave the status line and prompt whole) also run on the demo's styled output.

## Colour switch

Colour is on when stdout is a terminal and `NO_COLOR` is not set. When it is off, every element renders with the same glyphs and no SGR. This is one `Style` table with a plain twin, chosen once at start. -p text output is unchanged: `Round.Text`, plain. Checked in unit 2 (Bubble Tea 2.4.1, with a forced ASCII profile): what `tea.Println` prints does not pass through the colorprofile downsampler, so the plain twin is what honours `NO_COLOR` for printed lines.

## Libraries

The look adds none. The design proposed glamour for markdown; measured 2026-12-17 (`go build`), it takes the binary from 15.3 MB to 26.9 MB, goldmark alone adds 0.8 MB and chroma alone 3.8 MB.

## Keys (changes to terminal.md)

| Key | Does |
|---|---|
| Esc | Stops a running turn and keeps the finished rounds (Claude parity). While a subagent's view or its list has the keys, it goes back one level instead, and does not stop the turn until the keys are back with the prompt. Idle, it still drops an offer. Ctrl+C keeps cancelling the turn (shell habit), including while a subagent is open. |
| Ctrl+O | Opens the last turn in full in `$PAGER`, `less -R` when it is unset (built): every fold open. While a subagent's view is open, it opens that subagent's rounds. Thinking and the brain of each round come with unit 7. The scrollback stays a readable conversation. |
| Ctrl+S | While a subagent's view is open and it still runs, stops that subagent. The turn keeps running. |
| Alt+T, `/thinking` | Shows or hides thinking from the next round on (2.6). |

## Demo mode: `omabrain --demo [--demo-speed N]`

The screen can be looked at without a paid call, and smoke tests can check it. `--demo` takes no flag but `--demo-speed`: `N` times a person's speed (1 by default), and 0 for no waits.

- **Scratch home.** A new folder under `$TMPDIR` holds the fixture repository `demo` (`greet.sh` with a wrong default, `test.sh`, `git init`, one commit). `HOME`, `TMPDIR` and the XDG config, state, data and cache folders point into it, git reads no configuration of the machine, and `GIT_*`, `BASH_ENV`, `ENV`, `HISTFILE`, `LESSHISTFILE` and `ZDOTDIR` are removed. So the history, the transcripts and the outcome log are the demo's own. The folder is removed at exit, also when the window is closed or omabrain is killed (not by `kill -9`).
- **Brains.** Two in-process fakes, `claude` and `grok` (`internal/demo`). No discovery runs and no model is called. They answer in the JSON action protocol with scripted tokens and cost. `claude` costs less, so it is asked first; its first call fails on a rate limit, and `grok` plays the turn.
- **The script** types two lines into the prompt: the shell line `ls --color=always`, then a request. The turn reads, searches, runs a test that fails with long output, edits, runs it again, commits, writes a file that stays uncommitted, and answers in markdown with a list, a code block and a table; then the git line shows. A key or a paste ends the script.
- **The actions are real.** They run in the fixture, so the look is what real work prints.
- **What shows.** The banner, the echoes, the gutters, the footer, the boxed input and the status line, and the working line while the turn runs (with `--demo-speed 0` it is over too fast to see).
- **After the script** the prompt stays live. Shell lines run for real, in your own shell with the scratch home, and a later request gets `end of demo`.
- **Checks.** `internal/demo` plays the turn through the loop; `scripts/smoke-term.sh` plays it in the built binary; `scripts/smoke-look.sh` compares `capture-pane -p -e` with goldens at 60 and 100 columns, with and without `NO_COLOR` ([testing.md](testing.md)); the scratch folder in the links of the demo's paths is replaced by `DEMO`. Scripted thinking text comes with unit 7.

## Build order (each unit ends with a check, and the owner can look through `--demo` from unit 1)

0. **The rule first.** `fit` and its property test. Printed text still looks the same. Check: unit tests and `smoke-term.sh` pass.
1. **Demo mode** showing the current plain look, plus `smoke-look.sh` and its goldens. Check: the goldens record today's look. Every later unit is a golden diff the owner can see.
2. **Brain blocks.** A pure renderer, `look.Round(round, cols, style) []string`: `●` and `⎿`, each action kind, run folds by their tail (`Result.Detail` changed for -p too), notices, the footer, the git line. The palette and its plain twin ("Colour switch") come with this unit, and so does the downsampler check. `Result` today holds only `Action`, `Output` and `Err`. It gains `Elapsed` for `exit 0 · 1.0s`, and a `Write` over a file shows the old size and the share removed. Check: goldens; -p output tests updated for the tail.
3. **Diff.** Add `Result.Edited` (the line where `old` began and the lines around it), plus the trim-and-print diff. Check: goldens with an edit at the top, middle and end of a file.
4. **Markdown.** Our own renderer, no library ("Answer"). Check: a golden for each element (`testdata/look/md-*.golden`), and the smoke screens.
5. **Live area and frame.** The banner, the boxed input, the status line, the working line and its `OnAction` event, the gutters. Check: goldens (`banner`, `input`, `status`, `working`, `echo`; the first four at 30, 60 and 100 columns), model tests on the view string, and smoke.
6. **Keys.** Esc stops a turn (built), Ctrl+O opens the pager (built). Check: model tests, and a smoke test where Esc stops a fake slow brain.
7. **Thinking display**, with roadmap 2.6.

Each unit updates `docs/terminal.md`, and its decisions go in `docs/decisions.md`. The current entry "printed text is plain" is replaced by the `fit` rule.

## Deliberately left out

- **Todo list (Ctrl+T).** The action protocol has no todo action. Adding one changes every brain's prompt, so it waits for a long task that needs it.
- **Permission modes (Shift+Tab).** omabrain has none by design (standards.md).
- **A full-screen transcript viewer and rewind (Esc Esc).** `less` covers viewing, and rewind waits for undo (1.8).
- **Background commands and a `/tasks` panel.** Claude Code's Ctrl+B backgrounds a running command or agent and `/tasks` lets you inspect or stop it. Omabrain keeps model-run commands synchronous until it has task IDs, polling, result delivery and cleanup; live output is shown instead. Queued brain requests are implemented in [terminal.md](terminal.md#what-shows-while-a-request-runs).
- **Raw JSON streaming.** The live area shows the `say` text only (roadmap 2.6, built), never the half-written JSON.
- **Per-brain colours, truecolor diff backgrounds, themes, emoji.** They add noise, break the theme, or have uncertain widths. `●`, `⎿`, `✻`, `✗` and `!` are 1 cell each by `ansi.StringWidth`. `⚠` was avoided because some terminals draw it 2 cells wide.

## Open choices (recommendation, confidence)

1. **Markdown: glamour or an own renderer.** Decided with unit 4: an own renderer with no library, without syntax colour and without drawn tables ([decisions.md](decisions.md)).
2. **Rules around the input.** Overturned 2026-12-17 on the owner's feedback: a box of the accent colour, with a welcome box at the start ("The frame"; coordinator, 75 %).
3. **Fold by tail (last 8) instead of head (first 10), in -p too.** Errors and summaries come last. **Tail, 70 %.**
4. **What Ctrl+O shows.** The whole last turn in a pager, or the last fold printed into the scrollback. The pager keeps the conversation readable and searchable. **Pager, 65 %.** Built in unit 6 ([decisions.md](decisions.md)).
5. **Esc stops a turn.** It costs Esc's role as a plain way to drop an offer while a turn runs, which is rare. **Yes, 80 %.**
