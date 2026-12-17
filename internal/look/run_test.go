package look

import (
	"strings"
	"testing"
	"time"

	"github.com/charmbracelet/x/ansi"

	"github.com/bmaltais/omabrain/internal/act"
)

// runs are run results with a long head, long tabbed output and wide characters.
func runs() []act.Result {
	out := "exit 1\n"
	for i := 0; i < 12; i++ {
		out += "pkg\t\t\tFAIL\tgithub.com/bmaltais/omabrain/internal/a/b/c/d/e/f\t0.01s\n"
	}
	out += "日本語の長い行日本語の長い行日本語の長い行日本語の長い行\n"
	return []act.Result{
		{Action: act.Run{Cmd: "go test ./internal/look/testdata/a/very/deeply/nested/package/directory"}, Output: out, Elapsed: time.Second},
		{Action: act.Run{Cmd: strings.Repeat("word ", 8)}, Output: "exit 0\n", Elapsed: time.Second},
	}
}

// Nothing a run block prints is wider than the screen or starts at the first
// column without the gutter, so that the terminal never wraps a line back to
// column 0: not the head, not the folded output.
func TestARunBlockNeverWrapsBackToColumnZero(t *testing.T) {
	for cols := 24; cols <= 120; cols++ {
		for _, st := range []Style{Plain, Colour} {
			for _, line := range Round(act.Round{Results: runs()}, cols, st) {
				if w := ansi.StringWidth(line); w > cols {
					t.Fatalf("%d columns: a line of %d cells: %q", cols, w, line)
				}
				if !strings.HasPrefix(ansi.Strip(line), "▎") {
					t.Fatalf("%d columns: a line without the gutter: %q", cols, line)
				}
			}
		}
	}
}

// The head hangs under its text, and a word wider than the line is cut by
// cells into pieces that hang; the preview is cut with an ellipsis after its
// tabs are expanded.
func TestARunHeadHangsAndThePreviewIsCutByCells(t *testing.T) {
	res := act.Result{Action: act.Run{Cmd: "cat " + strings.Repeat("x", 50)}, Output: "exit 0\na\t" + strings.Repeat("b", 60) + "\n", Elapsed: time.Second}
	got := Round(act.Round{Results: []act.Result{res}}, 24, Plain)
	if len(got) < 4 || got[1] != "▎ ● Run cat" {
		t.Fatalf("head: %q", got)
	}
	for _, line := range got[2:4] {
		if !strings.HasPrefix(line, "▎   x") {
			t.Errorf("a piece of the head does not hang: %q", line)
		}
	}
	got = Round(act.Round{Results: []act.Result{{Action: act.Run{Cmd: "true"}, Output: res.Output, Elapsed: time.Second}}}, 44, Plain)
	if last, want := got[len(got)-1], "▎     a       "+strings.Repeat("b", 29)+"…"; last != want {
		t.Errorf("preview at 44 columns:\n got %q\nwant %q", last, want)
	}
}

// A head of more lines than headLines ends in one "…" that is never split from
// its word, and no ASCII "..." is left over from a cut.
func TestALongHeadEndsInOneEllipsis(t *testing.T) {
	res := act.Result{Action: act.Run{Cmd: strings.Repeat("argument-to-test ", 30)}, Output: "exit 0\n", Elapsed: time.Second}
	for cols := 24; cols <= 60; cols++ {
		var head []string
		for _, line := range Round(act.Round{Results: []act.Result{res}}, cols, Plain) {
			if strings.Contains(line, "⎿") {
				break
			}
			if strings.Contains(line, "...") {
				t.Fatalf("%d columns: an ASCII ellipsis: %q", cols, line)
			}
			if strings.Contains(line, "●") || len(head) > 0 {
				head = append(head, line)
			}
		}
		if len(head) != headLines {
			t.Fatalf("%d columns: %d head lines, want %d: %q", cols, len(head), headLines, head)
		}
		if last := head[len(head)-1]; !strings.HasSuffix(last, "…") || strings.HasSuffix(last, " …") || strings.HasSuffix(last, "……") {
			t.Fatalf("%d columns: the head does not end in one whole ellipsis: %q", cols, last)
		}
		for _, line := range head[:len(head)-1] {
			if strings.Contains(line, "…") {
				t.Fatalf("%d columns: an ellipsis before the last head line: %q", cols, line)
			}
		}
	}
}

// A screen too narrow to hold a block still draws, without a hang.
func TestARunBlockOnATinyScreenTerminates(t *testing.T) {
	for cols := 0; cols < 24; cols++ {
		_ = Round(act.Round{Results: runs()}, cols, Plain)
	}
}
