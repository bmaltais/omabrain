package look

import (
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"
)

func TestStreamShowsThinkingDimThenTheSayInTheAnswersStyle(t *testing.T) {
	st := Colour
	rows := Stream("pondering", "hello", 40, 8, st)
	if len(rows) != 2 {
		t.Fatalf("rows = %q", rows)
	}
	if !strings.Contains(rows[0], st.dim) || ansi.Strip(rows[0]) != "▎ pondering" {
		t.Errorf("thinking row = %q", rows[0])
	}
	if ansi.Strip(rows[1]) != "▎ ● hello" {
		t.Errorf("say row = %q", rows[1])
	}
}

func TestStreamKeepsTheLastRowsThatFit(t *testing.T) {
	var say []string
	for i := 1; i <= 20; i++ {
		say = append(say, strings.Repeat("w", i))
	}
	rows := Stream("", strings.Join(say, "\n\n"), 30, 3, Colour)
	if len(rows) != 3 || !strings.HasSuffix(ansi.Strip(rows[2]), strings.Repeat("w", 20)) {
		t.Errorf("rows = %q", rows)
	}
	for _, r := range rows {
		if ansi.StringWidth(r) > 30 {
			t.Errorf("row too wide: %q", r)
		}
	}
}

func TestStreamIsNothingWithNoTextOrNoRoom(t *testing.T) {
	if rows := Stream("", "  \n", 40, 8, Colour); rows != nil {
		t.Errorf("no text: %q", rows)
	}
	if rows := Stream("a", "b", 40, 0, Colour); rows != nil {
		t.Errorf("no room: %q", rows)
	}
}

func TestRunStreamShowsTheSanitizedTailThatFits(t *testing.T) {
	rows := RunStream("\x1b[31mfirst\x1b[0m\nsecond\nlast\tline\n", 24, 3, Colour)
	got := ansi.Strip(strings.Join(rows, "\n"))
	if len(rows) != 3 || !strings.Contains(got, "⎿ running") ||
		strings.Contains(got, "first") || !strings.Contains(got, "second") ||
		!strings.Contains(got, "last    line") {
		t.Errorf("live run output = %q", got)
	}
	for _, row := range rows {
		if ansi.StringWidth(row) > 24 {
			t.Errorf("row is too wide: %q", row)
		}
	}
}

func TestRunStreamUsesOneRowWhenThatIsAllThatFits(t *testing.T) {
	rows := RunStream("first\nlast", 30, 1, Plain)
	if len(rows) != 1 || ansi.Strip(rows[0]) != "▎     last" {
		t.Errorf("one-row run output = %q", rows)
	}
	if rows := RunStream("last", 30, 0, Plain); rows != nil {
		t.Errorf("no room: %q", rows)
	}
}
