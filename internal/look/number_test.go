package look

import (
	"strings"
	"testing"

	"github.com/bmaltais/omabrain/internal/act"
)

// The wrapped lines of an answer hang 2 cells under its "●", under the text.
// An answer that begins with a long number and a full stop ("14833. Placing")
// is a sentence, not a list: it must not hang under the words after the number.
func TestAnAnswerThatStartsWithABigNumberHangsUnderItsText(t *testing.T) {
	say := "14833. Placing 8 non-attacking rooks on an 8x8 board with every rook off the main diagonal can be counted " +
		"by inclusion and exclusion over the rooks that sit on the diagonal, which gives the sum that the code below computes."
	rows := Round(act.Round{Answer: act.Answer{Say: say}}, 100, Plain)
	var body []string
	for _, row := range rows {
		if strings.TrimSpace(row) != "▎" && row != "" {
			body = append(body, row)
		}
	}
	if len(body) < 3 {
		t.Fatalf("want an answer of 3 lines or more at 100 columns, got %d:\n%s", len(body), strings.Join(rows, "\n"))
	}
	if !strings.HasPrefix(body[0], "▎ ● 14833. Placing") {
		t.Errorf("first row: %q", body[0])
	}
	for _, row := range body[1:] {
		if !strings.HasPrefix(row, "▎   ") || strings.HasPrefix(row, "▎    ") {
			t.Errorf("a wrapped row hangs under the text (3 cells after the gutter): %q", row)
		}
	}
	// The same text while it arrives is drawn the same way.
	for _, row := range Stream("", say, 100, 20, Plain)[1:] {
		if !strings.HasPrefix(row, "▎   ") || strings.HasPrefix(row, "▎    ") {
			t.Errorf("a streamed row hangs under the text: %q", row)
		}
	}
}

// A short number is still a list: its wrapped line hangs under its text.
func TestAShortNumberStillMakesAListItem(t *testing.T) {
	rows := answer("12. a step that is long enough to wrap at thirty columns, here", 30, Plain)
	if len(rows) < 2 || !strings.HasPrefix(rows[1], "      ") {
		t.Errorf("a list item hangs under its text: %q", rows)
	}
}
