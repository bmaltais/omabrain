package look

import (
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/bmaltais/omabrain/internal/act"
	"github.com/bmaltais/omabrain/internal/gitfact"
)

var update = flag.Bool("update", false, "rewrite the goldens")

func acted(results ...act.Result) func(int, Style) []string {
	return func(cols int, st Style) []string { return Round(act.Round{Results: results}, cols, st) }
}

// elements is one of each thing package look draws, by golden file.
func elements() map[string]func(int, Style) []string {
	long := "ok  1\tgreet Ada\nok  2\tgreet Alan\nok  3\tgreet Barbara\nok  4\tgreet Dennis\nok  5\tgreet Edsger\n" +
		"ok  6\tgreet Grace\nok  7\tgreet Ken\nok  8\tgreet Linus\nok  9\tgreet Margaret\nFAIL\t10\tgreet : got \"Hello, word\", want \"Hello, world\"\ntest failed\n"
	return map[string]func(int, Style) []string{
		"answer": func(cols int, st Style) []string {
			say := "The test expected no newline after the message, and `/effort` alone did not print the current level. Two changes:\n" +
				"  1. The assertion trims the trailing newline.\n\n```sh\nfor name in Ada Grace; do greet \"$name\"; done # this line is wider than forty cells\n\tgreet\n```"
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
		"edit": acted(act.Result{Action: act.Edit{Path: "internal/term/print.go", Old: "a", New: "b"}, Output: "edited"}),
		"write": acted(
			act.Result{Action: act.Write{Path: "docs/terminal-look.md", Text: strings.Repeat("x\n", 212)}, Output: "wrote 424 bytes to docs/terminal-look.md"},
			act.Result{Action: act.Write{Path: "main_test.go", Text: "x\n"}, Output: "replaced main_test.go: 18,240 bytes -> 2 bytes, 99% removed; use edit to change part of a file"},
		),
		"run": acted(
			act.Result{Action: act.Run{Cmd: "go test ./internal/term"}, Output: "exit 0\nok  \tgithub.com/bmaltais/omabrain/internal/term\t1.028s\n", Elapsed: 1028 * time.Millisecond},
			act.Result{Action: act.Run{Cmd: "./test.sh"}, Output: "exit 1\n" + long, Elapsed: 4200 * time.Millisecond},
			act.Result{Action: act.Run{Cmd: "true"}, Output: "exit 0\n", Elapsed: 75 * time.Second},
		),
		"failed": acted(
			act.Result{Action: act.Edit{Path: "a.go"}, Err: "old text matches 2 times in a.go; give more text so it matches once"},
			act.Result{Action: act.Run{Cmd: "sleep 90"}, Err: "timed out after 1m0s; output so far:\n"},
		),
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
			out := Footer([]act.Use{sonnet}, cols, st)
			out = append(out, Footer([]act.Use{failed, grok}, cols, st)...)
			out = append(out, Footer([]act.Use{left, grok}, cols, st)...)
			return append(out, Footer([]act.Use{grok, failed}, cols, st)...)
		},
		"git": func(cols int, st Style) []string {
			var out []string
			for _, f := range []gitfact.Facts{
				{NewCommits: 1, Subjects: []string{"Fix the slash test"}, Uncommitted: 2},
				{NewCommits: 5, Subjects: []string{"five", "four", "three"}},
				{Uncommitted: 1},
				{MovedFrom: "abc1234", MovedTo: "def5678"},
			} {
				out = append(out, Git(f, cols, st)...)
			}
			return out
		},
	}
}

func TestElements(t *testing.T) {
	for name, draw := range elements() {
		var b strings.Builder
		for _, cols := range []int{40, 100} {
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
			continue
		}
		want, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		if got := b.String(); got != string(want) {
			t.Errorf("%s differs (-update rewrites it):\n%s", path, got)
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
	}}, 80, Plain)...)
	lines = append(lines, Notice(Warn, bad, 80, Plain)...)
	lines = append(lines, Footer([]act.Use{{Brain: bad, Model: bad, Rounds: 1, Failed: bad}}, 80, Plain)...)
	lines = append(lines, Git(gitfact.Facts{NewCommits: 1, Subjects: []string{bad}}, 80, Plain)...)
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
