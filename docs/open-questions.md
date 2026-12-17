# Open questions

Each question names what would settle it.

## Undo mechanism

Undo needs a checkpoint before each task. There are three candidates:
- **A btrfs subvolume per workspace.** Snapshots are instant. Making a folder a subvolume is a one-time step, and deleting snapshots as a plain user needs the `user_subvol_rm_allowed` mount option.
- **snapper with a config for `/home`.** It needs a one-time setup as root. Today, snapper has only a `root` config on this machine.
- **Git checkpoints in a hidden ref.** They cover only files inside a repo.

Settle it with a prototype of each on this machine, timed.

## Quality signal

How does omabrain grade a turn beyond "it answered"? [routing.md](routing.md) proposes grading by task type. Settle it by running the router over a week of real use and comparing its picks with the owner's corrections.

## Task classification

Can a small local model classify task types better than keywords, in under about 200 ms? Settle it with a labeled set of 50 real requests and a measurement of both methods.

## Model and effort ladder

Should the router choose the model and the effort inside a brain, raising effort before it changes the model? Settle it after the outcome log has enough data.

## Plugins for grown layers

What hook points and what format? Claude Code's hook format is a candidate, because the owner's hub hooks use it. Build nothing until a first real plugin needs it.

## Tuning the dialect's function words

The rule for a line that starts with a program's name is in [layers.md](layers.md). It is a guess: one list of English function words (`functionWords` in `internal/layer/dialect.go`) and a set of strong shell syntax. It errs toward the brain, so the failure is a shell line such as `echo it works` that goes to a model, which the person fixes with `!`. The other failure, a request that runs as shell, is possible when no function word appears (`make coffee`, `find bugs`). Settle both by logging the lines that ran as shell and then failed within a second, and the lines the person re-sent with `!`, over a week of use, then change the list. Nothing logs them yet.

## A pasted request shown with only the ends of its lines

Dogfood of 1.6 reported a pasted multi-line request echoed as its first line and then only the wrapped ends of the later lines. It was not reproduced on 2026-12-17: in tmux 3.8a, pasted requests of 3 to 18 lines came out whole, at 100 and 173 columns, on a full and an empty screen, after tabbed output, during a turn, and across a window resize. The kept scrollback of that session holds the lines whole. `scripts/smoke-term.sh` checks a pasted request. It may have been one of the two renderer defects below. Settle it by keeping a capture (`tmux capture-pane -p -S -`) and the window size when it is seen again.

## Bubble Tea reports to file

A third, found the same day and not written up as a report: after `Println` the cursor stays on the view's first row until the view changes (before the input had a box, it sat at column 0 of the prompt). omabrain changes the view after each print.

Two defects of Bubble Tea's inline renderer, found on 2026-12-17 with v2.4.1 (the latest release, and `main` then) and ultraviolet `39a2990`, and still there with ultraviolet `4a8c41a`. omabrain works around both (`internal/term/print.go`, `output.go`); drop a workaround when a release fixes its defect. Neither is filed, and a search of the issues found no report of either (#1885, closed, is another miscount). Filing them is the owner's call. The text:

> **v2 inline: `Println` of a line with tabs, or with a wide character at the right edge, leaves the view drawn over the wrong rows**
>
> `cursedRenderer.insertAbove` works out the rows a printed line takes as `1 + (WidthMethod().StringWidth(line)-1)/width`. The terminal uses more rows in two cases: a tab counts as width 0 but moves to the next tab stop, and a wide character that does not fit in the last column moves whole to the next row. The renderer then believes the view is higher than it is, and since it draws only changed cells, a status line is left half overwritten, with a few characters of it (a counter, the seconds) on other rows.
>
> To reproduce, at 100 columns, with a two-row view at the bottom of a full screen: `tea.Println("a\tb\tc\td\te\tf\tg\th\ti\tj\tk\tl\tm some more text")`, or `tea.Println("x" + strings.Repeat("漢", 97) + "y")` after four spaces.
>
> Suggested fix: expand tabs and count rows cell by cell, as the terminal wraps.

> **v2 inline: a view at the top of the screen is copied into tmux's scrollback each time its height changes**
>
> When the view's height changes, `flushLocked` erases and redraws it with `\r` and `ESC[J`. If the view starts in the screen's top left cell (the program was started right after `clear`), tmux (`scroll-on-clear`, on by default) takes an erase from there for a clear and first copies the screen into its scrollback. Each growth or shrink of the view leaves one more copy of it there. `insertAbove` already avoids this in its redraw path ("Erase the frame without starting in its top left cell"); the frame's own redraw needs the same, and `close` erases the same way.
>
> To reproduce, in tmux 3.8a: `clear`, start an inline program with a `textarea` of dynamic height, type a line longer than the window is wide, and look at the scrollback. With `set -g scroll-on-clear off` there is no copy.

## A narrowed window leaves a border behind

Each time the window is made narrower than the input box was, one stray top border of the box stays in the scrollback. The terminal reflows the full-width line above the cursor onto two or more rows, and Bubble Tea erases from one row up. Measured 2026-12-17 in tmux 3.8a: three narrowings left three borders; widening left none. Alacritty, ghostty, foot and kitty were not tried. The choices are to keep it, or to take the top border off the input (two sides and a bottom, or rules only below), so that nothing wide stands above the cursor. Kept for now, because the box is what the owner asked for; it is the owner's call. Rewriting the renderer's cursor movement was not tried: it would have to guess how each terminal reflows, and a wrong guess erases scrollback.

## Other front ends

Should omabrain serve the Agent Client Protocol, so that editors can drive it? An Omarchy bar widget or a GUI could use the same protocol. Decide when a second front end is wanted, after reading ACP's file system and terminal methods.

## Images and other media

tmk planned image generation through Omarchy's image models (`/v1/images/generations`). omabrain leaves media out until a use appears.

## tmk-os reuse

tmk-os plans to rewrite its host as a single binary. Could that binary reuse omabrain's transports? Decide when tmk's host rewrite starts.

## Characters Bubble Tea counts wider than a terminal draws them

`fit` mends the undercounts, which draw the view over text. Two overcounts are left, found by drawing each code point from U+00A0 (without planes 4 to 13) in tmux 3.8a: the old Hangul letters that have no composed syllable, and unassigned code points in the CJK blocks and planes. A line with them can be counted a row more than it takes. Neither is expected in real output. Alacritty, ghostty, foot and kitty were not measured.
