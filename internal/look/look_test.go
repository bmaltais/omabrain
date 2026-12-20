package look

import (
	"context"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/charmbracelet/x/ansi"

	"github.com/bmaltais/omabrain/internal/act"
	"github.com/bmaltais/omabrain/internal/brain"
	"github.com/bmaltais/omabrain/internal/gitfact"
)

var update = flag.Bool("update", false, "rewrite the goldens")

func acted(results ...act.Result) func(int, Style) []string {
	return func(cols int, st Style) []string { return Round(act.Round{Results: results}, cols, st) }
}

// edited is the result of a real edit of a file that holds text.
func edited(t *testing.T, path, text, old, new string) act.Result {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, path), []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
	res := act.Execute(context.Background(), act.FS{Root: dir}, act.Edit{Path: path, Old: old, New: new})
	if !res.OK() {
		t.Fatal(res.Err)
	}
	// The folder is a scratch one: the goldens name a fixed root instead.
	res.Abs = filepath.Join("/work/omabrain", path)
	return res
}

// edits is an edit at the top, in the middle and at the end of a file, a pure
// insertion, a pure deletion, lines with wide characters and tabs, and a diff
// longer than is shown.
func edits(t *testing.T) []act.Result {
	var file, block, changed strings.Builder
	for i := 1; i <= 120; i++ {
		fmt.Fprintf(&file, "line %d\n", i)
		if i >= 90 && i <= 103 {
			fmt.Fprintf(&block, "line %d\n", i)
			fmt.Fprintf(&changed, "row %d\n", i)
		}
	}
	wide := "func greet() {\n\tfmt.Println(\"こんにちは、世界。こんにちは、世界。こんにちは\")\t// 👋 greeting\n}\n"
	return []act.Result{
		edited(t, "top.txt", file.String(), "line 1\nline 2\n", "first line\nline 2\n"),
		// old is a part of a line, and the line is shown whole.
		edited(t, "middle.txt", file.String(), "e 60", "e sixty"),
		edited(t, "end.txt", file.String(), "line 120\n", "the last line\n"),
		edited(t, "insert.txt", file.String(), "line 9\n", "line 9\nnew 1\n\nnew 2\n"),
		edited(t, "delete.txt", file.String(), "line 10\nline 11\n", ""),
		edited(t, "wide.go", wide, "。こんにちは\")\t", "!\")\n\t\treturn\t"),
		edited(t, "long.txt", file.String(), block.String(), changed.String()),
	}
}

func said(say string) func(int, Style) []string {
	return func(cols int, st Style) []string {
		return Round(act.Round{Answer: act.Answer{Say: say}}, cols, st)
	}
}

// Each element of markdown that an answer can hold, by golden file.
var markdowns = map[string]string{
	"md-heading": "# One\n## Two with `code` and **bold** ##\n" +
		"### A long heading that has to wrap because it is wider than forty columns\n" +
		"#30 is no heading\n\nSetext is not known\n---\n" +
		"- ## A heading inside a list that also wraps at forty columns\n  ### A heading under the item",
	"md-inline": "**Bold**, `code` and **bold with `code` inside**, in a sentence that is long enough to wrap, " +
		"with ``a ` tick`` too.\n" +
		"**never closed, `nor this\n" +
		"src/**/*.go and docs/**/*.md, 2**10, **kwargs\n" +
		"*italic*, __init__ and ***three*** stay",
	"md-code": "Run it:\n```sh\n" +
		"for name in Ada Grace Barbara Dennis Edsger Ken Linus Margaret Niklaus Radia Tony; do greet \"$name\"; done # wider than the screen\n" +
		"\tgreet **not bold** `not code`\n\n# not a heading\n```\n" +
		"~~~~\n```\na fence inside a fence\n```\n~~~~\n" +
		"```a line of code```\n" +
		"1. A step:\n\n   ```\n   in the item\n     further in\n   ```\n" +
		"- ```\n  from the line of the marker\n  ```\n- next\n\n" +
		"Never closed:\n```go\nfunc main() {\n\tprintln(\"**hi**\")",
	"md-list": "  - an indented first line, a bullet that is long enough to wrap at forty columns\n" +
		"    - nested, and also long enough to wrap at forty columns and keep its indent\n" +
		"      - third level\n" +
		"* star\n+ plus\n\n" +
		"10. The tenth step, long enough to wrap, hangs under its text and not under the number\n" +
		"11) The eleventh\n" +
		"    goes on in an indented line, which is long enough to wrap once more\n" +
		"Done.\n\n" +
		"    indented code **stays** as it came, and however long it is it is not wrapped",
	"md-quote": "> A quote long enough to wrap at forty columns, with **bold**, `code` and [a link](https://example.com).\n" +
		">\n> - a list in a quote, long enough to wrap under its own text\n" +
		"> > a quote in a quote\n" +
		"> ```\n> **code** in a quote\n> ```\n" +
		"after it",
	"md-link": "See [the spec](docs/terminal-look.md) and [**Go** the game](https://en.wikipedia.org/wiki/Go_(game)).\n" +
		"[https://example.com](https://example.com)\n" +
		"Not links: handlers[name](ctx), ![image](a.png), [1], [a](b c), <https://example.com>",
	"md-unknown": "| Call | What it prints, in a row that is wider than forty columns |\n|---|---|\n| `greet` | **Hello** |\n\n" +
		"~~struck~~ <b>html</b> \\*escaped\\*\n\n* * *\n- [ ] a task",
}

// elements is one of each thing package look draws, by golden file.
func elements(t *testing.T) map[string]func(int, Style) []string {
	long := "ok  1\tgreet Ada\nok  2\tgreet Alan\nok  3\tgreet Barbara\nok  4\tgreet Dennis\nok  5\tgreet Edsger\n" +
		"ok  6\tgreet Grace\nok  7\tgreet Ken\nok  8\tgreet Linus\nok  9\tgreet Margaret\nFAIL\t10\tgreet : got \"Hello, word\", want \"Hello, world\"\ntest failed\n"
	// Tabs that go deep, a path wider than a narrow screen, and a line of wide characters.
	var tabbed strings.Builder
	for i := 1; i <= 10; i++ {
		fmt.Fprintf(&tabbed, "pkg%d\t\t\tFAIL\tgithub.com/bmaltais/omabrain/internal/pkg%d\t0.%02ds\n", i, i, i)
	}
	tabbed.WriteString("日本語の長い行日本語の長い行日本語の長い行日本語の長い行\t\tend\n")
	return map[string]func(int, Style) []string{
		"answer": func(cols int, st Style) []string {
			say := "The test expected no newline after the message, and `/effort` alone did not print the current level. Two changes:\n" +
				"  1. The assertion trims the trailing newline.\n\n```sh\nfor name in Ada Grace; do greet \"$name\"; done # this line is wider than forty cells\n\tgreet\n```"
			return Round(act.Round{Answer: act.Answer{Say: say}}, cols, st)
		},
		// An answer of 3 lines at 100 columns that starts with a number and a full stop.
		"answer-number": func(cols int, st Style) []string {
			say := "14833. Placing 8 non-attacking rooks on an 8x8 board with every rook off the main diagonal can be counted " +
				"by inclusion and exclusion over the rooks that sit on the diagonal, which gives the sum that the code below computes."
			return Round(act.Round{Answer: act.Answer{Say: say}}, cols, st)
		},
		"read": acted(
			act.Result{Action: act.Read{Path: "internal/term/model.go"}, Output: strings.Repeat("x\n", 770)},
			act.Result{Action: act.Read{Path: "a.go"}, Output: "x"},
		),
		"search": acted(
			act.Result{Action: act.Search{Pattern: "func fitLine", Path: "internal/"}, Output: "a:1:x\nb:2:x"},
			act.Result{Action: act.Search{Pattern: "absent"}, Output: act.NoMatches},
		),
		"edit": acted(edits(t)...),
		"links": func(cols int, st Style) []string {
			return Round(act.Round{Answer: act.Answer{Say: linkedSay}, Results: linkedResults(t)}, cols, st)
		},
		"write": acted(
			act.Result{Action: act.Write{Path: "docs/terminal-look.md", Text: strings.Repeat("x\n", 212)}, Output: "wrote 424 bytes to docs/terminal-look.md"},
			act.Result{Action: act.Write{Path: "main_test.go", Text: "x\n"}, Output: "replaced main_test.go: 18,240 bytes -> 2 bytes, 99% removed; use edit to change part of a file"},
		),
		"run": acted(
			act.Result{Action: act.Run{Cmd: "go test ./internal/term"}, Output: "exit 0\nok  \tgithub.com/bmaltais/omabrain/internal/term\t1.028s\n", Elapsed: 1028 * time.Millisecond},
			act.Result{Action: act.Run{Cmd: "./test.sh"}, Output: "exit 1\n" + long, Elapsed: 4200 * time.Millisecond},
			act.Result{Action: act.Run{Cmd: "true"}, Output: "exit 0\n", Elapsed: 75 * time.Second},
			// A long head with a word wider than a narrow screen, and tabbed output wider than it.
			act.Result{Action: act.Run{Cmd: "go test ./internal/look/testdata/a/very/deeply/nested/package/directory"}, Output: "exit 1\n" + tabbed.String(), Elapsed: 2300 * time.Millisecond},
			act.Result{Action: act.Run{Cmd: `for f in internal/*/*.go; do wc -l "$f"; done | sort -n | tail -5`}, Output: "exit 0\n", Elapsed: 300 * time.Millisecond},
		),
		"failed": acted(
			act.Result{Action: act.Edit{Path: "a.go"}, Err: "old text matches 2 times in a.go; give more text so it matches once"},
			act.Result{Action: act.Run{Cmd: "sleep 90"}, Err: "timed out after 1m0s; output so far:\n"},
		),
		"echo": func(cols int, st Style) []string {
			out := Echo("~/github/omabrain", "?", "fix the failing slash test\nand say what was wrong", cols, st)
			out = append(out, Echo("~/github/omabrain", "?", "run the command: echo this-is-a-very-long-argument-to-test-the-wrapping-of-a-request-echo and then say what it printed", cols, st)...)
			out = append(out, Echo("~/github/omabrain", "/", "/cost", cols, st)...)
			out = append(out, Echo("~/github/omabrain", "$", "for f in *; do\n\techo $f\ndone", cols, st)...)
			return append(out, Side(Text("this session: 1 requests\nsecond line", cols-2, false, st), st)...)
		},
		"notice": func(cols int, st Style) []string {
			out := Notice(Warn, "claude failed (rate limited), trying grok...", cols, st)
			out = append(out, Notice(Warn, "omabrain: skill review: name does not match its folder\nomabrain: a second warning", cols, st)...)
			out = append(out, Notice(Fail, "omabrain: no brain answered (claude down, grok down)", cols, st)...)
			return append(out, Notice(Stopped, "stopped (ctrl+c) after round 3", cols, st)...)
		},
		"footer": func(cols int, st Style) []string {
			sonnet := act.Use{Brain: "claude", Model: "sonnet", Rounds: 4, Time: 52 * time.Second, TokensIn: 18200, TokensOut: 1400, CostUSD: 0.031}
			failed := act.Use{Brain: "claude", Model: "sonnet", Failed: "rate limited", Time: time.Second}
			grok := act.Use{Brain: "grok", Model: "grok-4", Rounds: 1, Time: 65 * time.Second, TokensIn: 900, TokensOut: 80, CostUSD: 0.002}
			left := sonnet
			left.Failed = "answers stayed invalid"
			out := End([]act.Use{sonnet}, nil, cols, st)
			out = append(out, End([]act.Use{failed, grok}, nil, cols, st)...)
			out = append(out, End([]act.Use{left, grok}, nil, cols, st)...)
			out = append(out, End([]act.Use{grok, failed}, nil, cols, st)...)
			return append(out, End([]act.Use{sonnet}, &gitfact.Facts{NewCommits: 1, Subjects: []string{"Fix the slash test"}}, cols, st)...)
		},
		"command": func(cols int, st Style) []string {
			help := "A line is run as a shell command when its first word is a program or a shell builtin, and goes to the brain otherwise.\n" +
				"  /brains          the brains and their state\n" +
				"  /context         the instruction files read, the skills and the size of the system text\n" +
				"  /effort LEVEL request   run one request at that effort; /effort alone shows the current one"
			roles := "role build: brain gx10-f5f4-qwen3.8-27b-abliterated-tensorfold, effort high, effort by brain: claude low, grok -\n" +
				"role chat: brain claude"
			table := "BRAIN  KIND    SOURCE  WHERE  STATE  PASSED  HEADROOM\nclaude  command  found   remote  ready  1/1     Weekly (7-day) 41% (limit 90%), resets Tue 10:00"
			hint := "gx10-f5f4 also shares inkling-2-mini-tensorfold; to use it: omarchy models pair gx10-f5f4 inkling-2-mini-tensorfold"
			out := Text(help, cols, false, st)
			out = append(out, Table(table, cols)...)
			out = append(out, Text(hint, cols, true, st)...)
			return append(out, Text(roles, cols, false, st)...)
		},
		"git": func(cols int, st Style) []string {
			var out []string
			for _, f := range []gitfact.Facts{
				{NewCommits: 1, Subjects: []string{"Fix the slash test"}, Uncommitted: 2},
				{NewCommits: 5, Subjects: []string{"five", "four", "three"}},
				{Uncommitted: 1},
				{MovedFrom: "abc1234", MovedTo: "def5678"},
			} {
				out = append(out, End(nil, &f, cols, st)...)
			}
			return out
		},
	}
}

// golden compares what draw gives at each width, coloured and plain, with the
// golden of that name.
func golden(t *testing.T, name string, widths []int, draw func(int, Style) []string) {
	t.Helper()
	var b strings.Builder
	for _, cols := range widths {
		for _, st := range []struct {
			name  string
			style Style
		}{{"colour", Colour}, {"plain", Plain}} {
			fmt.Fprintf(&b, "== %d columns, %s ==\n", cols, st.name)
			for _, line := range draw(cols, st.style) {
				b.WriteString(strings.ReplaceAll(line, "\x1b", `\e`) + "\n")
			}
		}
	}
	path := filepath.Join("..", "..", "testdata", "look", name+".golden")
	if *update {
		if err := os.WriteFile(path, []byte(b.String()), 0o644); err != nil {
			t.Fatal(err)
		}
		return
	}
	want, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if got := b.String(); got != string(want) {
		t.Errorf("%s differs (-update rewrites it):\n%s", path, got)
	}
}

func TestElements(t *testing.T) {
	all := elements(t)
	for name, say := range markdowns {
		all[name] = said(say)
	}
	for name, draw := range all {
		golden(t, name, []int{40, 100}, draw)
	}
}

// The banner, the status line and the spinner line, at the widths of the frame.
func TestTheFrame(t *testing.T) {
	brains := []string{"claude", "codex", "grok", "copilot", "qwen-local", "gemma-local", "nemotron"}
	start := Start{Version: "dev", Commit: "9fd4457", Dir: "~/github/omabrain", Brains: brains}
	golden(t, "banner", []int{24, 30, 60, 100}, func(cols int, st Style) []string {
		out := Banner(start, cols, st)
		out = append(out, Banner(Start{Version: "dev", Dir: "~/a/very/long/way/down/to/the/folder/of/omabrain", Looking: true}, cols, st)...)
		return append(out, Banner(Start{Dir: "~"}, cols, st)...)
	})
	golden(t, "status", []int{30, 60, 100}, func(cols int, st Style) []string {
		return []string{
			StatusLine(Status{Enter: "> ready", Brain: "auto", Effort: "default", Hint: "ctrl+r history"}, cols, st),
			StatusLine(Status{Enter: "? brain", Brain: "grok", Effort: "high", TokensIn: 46_000, Window: 200_000, Cost: 0.42, Hint: "esc to stop"}, cols, st),
		}
	})
	golden(t, "working", []int{30, 60, 100}, func(cols int, st Style) []string {
		busy := Working{Spin: "⠹", Brain: "claude", Model: "sonnet", Why: "sampled", Round: 3, Elapsed: 41 * time.Second, TokensOut: 1200}
		run := busy
		run.Action = act.Run{Cmd: "go test ./internal/term ./internal/look -run TestTheFrame -count=1"}
		return []string{
			WorkingLine(Working{Spin: "⠋", Round: 1}, cols, st),
			WorkingLine(busy, cols, st),
			WorkingLine(run, cols, st),
		}
	})
}

// A long action head wraps beside the gutter, not past it.
func TestALongHeadKeepsTheGutter(t *testing.T) {
	r := act.Round{Results: []act.Result{{Action: act.Run{Cmd: "git commit -q -a -m 'Fix the default greeting' && git log --oneline"}}}}
	for _, line := range Round(r, 40, Plain)[1:] {
		if !strings.HasPrefix(line, "▎ ") || ansi.StringWidth(line) > 40 {
			t.Errorf("line %q", line)
		}
	}
}

// No line of the frame is wider than the terminal, at any width.
func TestTheFrameFitsEveryWidth(t *testing.T) {
	for cols := 1; cols <= 110; cols++ {
		lines := Banner(Start{Version: "dev", Commit: "9fd4457", Dir: "~/github/漢字漢字漢字漢字漢字漢字", Brains: []string{"claude", "a-brain-with-a-very-long-name"}}, cols, Colour)
		if cols >= NarrowCols {
			lines = append(lines, Box([]string{strings.Repeat("x", 200)}, cols, Colour)...)
		}
		lines = append(lines,
			StatusLine(Status{Enter: "? brain", Brain: "auto", Effort: "default", Hint: "ctrl+r history"}, cols, Colour),
			WorkingLine(Working{Spin: "⠋", Brain: "claude", Model: "sonnet", Why: "sampled", Round: 2, Action: act.Read{Path: "internal/term/model.go"}}, cols, Colour))
		for _, line := range lines {
			if w := ansi.StringWidth(line); w > cols {
				t.Fatalf("at %d columns a line is %d wide: %q", cols, w, line)
			}
		}
	}
}

// What a brain, a command or git wrote must not colour or hide a line: only
// this package's own SGR is left.
func TestTextFromOutsideIsMadePlain(t *testing.T) {
	const bad = "a\x1b[8mb\x1b[2Jc"
	var lines []string
	lines = append(lines, Round(act.Round{Answer: act.Answer{Say: bad}, Results: []act.Result{
		{Action: act.Run{Cmd: bad}, Output: "exit 0\n" + bad},
		{Action: act.Read{Path: bad}, Err: bad},
		{Action: act.Search{Pattern: bad, Path: bad}, Output: act.NoMatches},
		{Action: act.Edit{Path: bad}, Edited: act.Edited{At: 1, Before: bad + "\n", After: "rm x\rls\b\n"}},
	}}, 80, Plain)...)
	// What an edit wrote is all shown: a redraw or an escape hides nothing.
	for _, want := range []string{"a�[8mb�[2Jc", "rm x�ls�"} {
		if !strings.Contains(strings.Join(lines, "\n"), want) {
			t.Errorf("the diff does not show %q:\n%s", want, strings.Join(lines, "\n"))
		}
	}
	lines = append(lines, Notice(Warn, bad, 80, Plain)...)
	lines = append(lines, End([]act.Use{{Brain: bad, Model: bad, Rounds: 1, Failed: bad}}, &gitfact.Facts{NewCommits: 1, Subjects: []string{bad}}, 80, Plain)...)
	lines = append(lines, Echo(bad, "$", bad, 80, Plain)...)
	lines = append(lines, Side(Text(bad, 78, false, Plain), Plain)...)
	for _, line := range lines {
		if strings.Contains(line, "\x1b") {
			t.Errorf("an escape sequence is left: %q", line)
		}
	}
}

func TestColourNeedsATerminalAndNoNOCOLOR(t *testing.T) {
	for _, tc := range []struct {
		terminal bool
		noColor  string
		want     Style
	}{{true, "", Colour}, {true, "1", Plain}, {false, "", Plain}} {
		if got := For(tc.terminal, tc.noColor); got != tc.want {
			t.Errorf("For(%v, %q) = %+v", tc.terminal, tc.noColor, got)
		}
	}
}

// Command output breaks at spaces, never in a word that fits, and hangs; a word
// wider than the screen stays whole, and a table is cut.
func TestTextBreaksAtSpacesAndHangs(t *testing.T) {
	const text = "role build: brain gx10-f5f4-qwen3.8-27b-tensorfold, effort high, effort by brain: claude low\n" +
		"  /cost     this session's spending, and what it cost so far in dollars and cents"
	for _, cols := range []int{40, 100} {
		words := map[string]bool{}
		for _, w := range strings.Fields(text) {
			words[w] = true
		}
		for _, line := range Text(text, cols, false, Plain) {
			if ansi.StringWidth(line) > cols && len(strings.Fields(line)) > 1 {
				t.Errorf("%d columns: %q is wider", cols, line)
			}
			for _, w := range strings.Fields(line) {
				if !words[w] {
					t.Errorf("%d columns: %q was broken in %q", cols, w, line)
				}
			}
		}
	}
	lines := Text(text, 40, false, Plain)
	if len(lines) < 3 || !strings.HasPrefix(lines[1], "  gx10") || !strings.HasPrefix(lines[2], "  effort") {
		t.Errorf("a continuation hangs 2 in: %q", lines)
	}
	if got := Text("  /cost     this session's spending, and what it cost", 40, false, Plain); got[1] != "            what it cost" {
		t.Errorf("a continuation hangs under the text after the gap: %q", got)
	}
	long := Text("role build: effort by brain: gx10-f5f4-qwen3.8-27b-abliterated-tensorfold low, fallback: copilot", 44, false, Plain)
	want := []string{"role build: effort by brain:", "  gx10-f5f4-qwen3.8-27b-abliterated-tensorfo", "  ld low, fallback: copilot"}
	if !slices.Equal(long, want) {
		t.Errorf("a word wider than the room is cut, each piece hanging: %q", long)
	}
	if got := Table("ABCDEFGHIJ\nABC", 6); got[0] != "ABCDE…" || got[1] != "ABC" {
		t.Errorf("a table is cut with an ellipsis: %q", got)
	}
}

// The table of /cost: one row for each brain and model, the name of a brain in
// its colour; stacked under the names where it does not fit.
func TestCosts(t *testing.T) {
	rows := []CostRow{
		{Brain: "claude", Model: "claude-haiku-4-5", Turns: 4, Rounds: 11, TokensIn: 182_400, TokensOut: 6_100, CostUSD: 0.1432, Chosen: "pinned 1, sampled 3"},
		{Brain: "grok", Model: "grok-4", Turns: 2, Rounds: 3, TokensIn: 12_000, TokensOut: 900, CostUSD: 0.0210, Chosen: "sampled 1, fallback 1"},
		{Brain: "gx10-qwen3.8-27b", Model: "gx10-qwen3.8-27b", Turns: 1, Rounds: 1, TokensIn: 640, TokensOut: 52, Chosen: "fallback 1"},
	}
	golden(t, "cost", []int{30, 60, 100}, func(cols int, st Style) []string { return Costs(rows, cols, st) })
	// A long name is cut, in the table and in the stack.
	long := append([]CostRow{{Brain: "gx10-f5f4-qwen3.8-27b-abliterated-tensorfold", Model: "gx10-f5f4-qwen3.8-27b-abliterated-tensorfold", Turns: 1, Rounds: 2, TokensIn: 900, TokensOut: 80, Chosen: "sticky 1"}}, rows[:2]...)
	golden(t, "cost-long", []int{60, 100}, func(cols int, st Style) []string { return Costs(long, cols, st) })
	if Costs(nil, 100, Plain) != nil {
		t.Error("an empty session has no table")
	}
	for cols := 1; cols <= 110; cols++ {
		for _, line := range append(Costs(rows, cols, Colour), Costs(long, cols, Colour)...) {
			if ansi.StringWidth(line) > cols {
				t.Fatalf("%d columns: %q is %d wide", cols, line, ansi.StringWidth(line))
			}
		}
	}
}

func TestANativeCallIsDrawnWhenItEndsAndTheRoundLeavesItOut(t *testing.T) {
	run := brain.ToolCall{ID: "1", Kind: "execute", Input: "go test ./...", Output: "FAIL a\nFAIL b", Exit: 1, Status: "completed", Took: 1500 * time.Millisecond}
	edit := brain.ToolCall{ID: "2", Kind: "edit", Paths: []string{"/work/repo/a.go"}, Status: "failed", Denied: "outside the working folder: /work/repo/a.go"}
	runRes, editRes := act.ResultOf(run, "/work/repo"), act.ResultOf(edit, "/work/repo")
	text := func(lines []string) string { return ansi.Strip(strings.Join(lines, "\n")) }

	if got := text(Tool(runRes, 60, Plain)); !strings.Contains(got, "● Run go test ./...") || !strings.Contains(got, "⎿ exit 1 · 1.5s") || !strings.Contains(got, "    FAIL b") {
		t.Errorf("a command:\n%s", got)
	}
	if got := text(Tool(editRes, 60, Plain)); !strings.Contains(got, "● Edit a.go") || !strings.Contains(got, "⎿ failed: refused: outside the working folder") {
		t.Errorf("a refused edit:\n%s", got)
	}
	round := act.Round{Answer: act.Answer{Say: "All done."}, Results: []act.Result{runRes, editRes}, Format: brain.FormatNative}
	if got := text(Round(round, 60, Plain)); !strings.Contains(got, "All done.") || strings.Contains(got, "go test") || strings.Contains(got, "Edit") {
		t.Errorf("the round shows its words, and not the calls it drew as they ran:\n%s", got)
	}
	if got := text(Whole(round, 60, Plain)); !strings.Contains(got, "Run go test ./...") || !strings.Contains(got, "Edit a.go") {
		t.Errorf("the pager shows them again:\n%s", got)
	}
	if got := text(RoundShown(round, 60, Plain)); !strings.Contains(got, "All done.") || !strings.Contains(got, "Run go test ./...") || !strings.Contains(got, "Edit a.go") {
		t.Errorf("a redrawn round keeps the calls:\n%s", got)
	}
}

func TestAPendingActionReadsAsRunning(t *testing.T) {
	text := func(lines []string) string { return ansi.Strip(strings.Join(lines, "\n")) }
	run := text(Pending(act.Run{Cmd: "go test ./..."}, 60, Plain))
	if !strings.Contains(run, "● Run go test ./...") || !strings.Contains(run, "running") || strings.Contains(run, "exit 0") {
		t.Errorf("a running command:\n%s", run)
	}
	write := text(Pending(act.Write{Path: "a.go", Text: "package a\n"}, 60, Plain))
	if !strings.Contains(write, "● Write a.go") || !strings.Contains(write, "running") || strings.Contains(write, "1 line") {
		t.Errorf("a running write:\n%s", write)
	}
}

func TestSubagentShowsItsSummaryAndEvidence(t *testing.T) {
	child := &brain.SubagentResult{
		Brain: "claude", Model: "sonnet",
		Summary:      "Reviewed the flow.\nFound missing output.\nThird line.\nFourth line.\nFifth line.",
		ChangedPaths: []string{"internal/term/view.go", "internal/look/look.go"},
		Commands: []brain.SubagentCommand{
			{Line: "go test ./internal/look", Exit: 0},
		},
		BackgroundRequested: true,
	}
	round := act.Round{Results: []act.Result{{
		Action:   act.Subagent{Description: "review TUI output"},
		Subagent: child,
	}}}
	text := func(lines []string) string { return ansi.Strip(strings.Join(lines, "\n")) }

	preview := text(Round(round, 80, Plain))
	for _, want := range []string{
		"routed to claude/sonnet", "background requested; ran inline",
		"Summary:", "Reviewed the flow.", "… +1 lines (ctrl+o)",
		"Changed files:", "internal/term/view.go", "Commands:",
		"go test ./internal/look · exit 0",
	} {
		if !strings.Contains(preview, want) {
			t.Errorf("subagent preview lacks %q:\n%s", want, preview)
		}
	}
	if strings.Contains(preview, "Fifth line.") {
		t.Errorf("preview should fold the long summary:\n%s", preview)
	}
	full := text(Whole(round, 80, Plain))
	if !strings.Contains(full, "Fifth line.") || strings.Contains(full, "… +1 lines (ctrl+o)") {
		t.Errorf("expanded child detail is incomplete:\n%s", full)
	}
}

func TestWholeAttributesEachRoundToItsModel(t *testing.T) {
	round := act.Round{
		Brain: "copilot-native", Model: "gpt-6-luna",
		Answer: act.Answer{Say: "The result is ready."},
	}
	inline := ansi.Strip(strings.Join(Round(round, 80, Plain), "\n"))
	if strings.Contains(inline, "model:") {
		t.Errorf("inline output should not gain transcript metadata:\n%s", inline)
	}
	full := ansi.Strip(strings.Join(Whole(round, 80, Plain), "\n"))
	if !strings.Contains(full, "model: copilot-native/gpt-6-luna") {
		t.Errorf("expanded transcript lacks its model:\n%s", full)
	}
}

// The banner stays in the scrollback, so a wide window must not make it wide:
// a narrower window would rewrap it (#98).
func TestTheBannerIsCappedWhateverTheWindow(t *testing.T) {
	start := Start{Version: "dev", Commit: "9fd4457", Dir: "~/github/omabrain",
		Brains: []string{"claude", "grok", "copilot", "a-brain-with-a-long-name", "another-long-name"}}
	for _, cols := range []int{60, 100, 240} {
		for _, row := range Banner(start, cols, Plain) {
			if w := ansi.StringWidth(row); w > BannerMaxCols {
				t.Errorf("at %d columns a banner row is %d wide: %q", cols, w, row)
			}
		}
	}
}
