package term

import (
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"

	"github.com/bmaltais/omabrain/internal/act"
	"github.com/bmaltais/omabrain/internal/look"
)

// Bubble Tea counts a printed line's rows from ansi.StringWidth, so a link
// must take no cell there (docs/terminal-look.md, "The row-count rule").
func TestALinkTakesNoCell(t *testing.T) {
	for _, end := range []string{"\x1b\\", "\x07"} {
		s := "\x1b]8;;https://example.com/a b" + end + "link\x1b]8;;" + end
		if ansi.StringWidth(s) != 4 || ansi.WcWidth.StringWidth(s) != 4 {
			t.Errorf("%q is %d cells wide, want 4", s, ansi.StringWidth(s))
		}
	}
}

func TestFitKeepsALinkAndCountsRowsWithoutIt(t *testing.T) {
	text := "see " + strings.Repeat("word ", 12)
	out := fit(act.LinkStart("https://example.com/a")+text+act.LinkEnd, 20)
	if !strings.Contains(out, act.LinkStart("https://example.com/a")+"see") || !strings.Contains(out, act.LinkEnd+reset) {
		t.Errorf("the link is not kept whole: %q", out)
	}
	if got, want := ansi.Strip(out), strings.TrimRight(text, " "); got != want {
		t.Errorf("the text shows %q, want %q", got, want)
	}
	if rows := teaRows(out, 20); rows != 4 || wrapRows(out, 20) != 4 {
		t.Errorf("%d rows by Bubble Tea, %d by the cell model, want 4", rows, wrapRows(out, 20))
	}
}

func TestFitDropsEveryLinkOfAnotherShape(t *testing.T) {
	for _, bad := range []string{
		"\x1b]8;;javascript:alert(1)\x1b\\", "\x1b]8;;http://a\x07", "\x1b]8;id=1;http://a\x1b\\",
		"\x1b]8;;http://a b\x1b\\", "\x1b]8;;file:///a\u00e9\x1b\\", "\x1b]8;;http://a\x1bb\x1b\\",
		"\x1b]8;;http://" + strings.Repeat("a", act.MaxLinkURI) + "\x1b\\",
	} {
		if got, want := fit("a"+bad+"b", 80), "ab"+reset; got != want {
			t.Errorf("fit(%q) = %q, want %q", bad, got, want)
		}
	}
}

func TestFitClosesALinkAtTheEndOfItsLine(t *testing.T) {
	open := act.LinkStart("https://example.com/a")
	got := fit(open+"a  \nb\n"+open+"c  ", 80)
	want := open + "a" + act.LinkEnd + reset + "\nb" + reset + "\n" + open + "c" + act.LinkEnd + reset
	if got != want {
		t.Errorf("fit = %q, want %q", got, want)
	}
}

// A line that fit breaks itself (a symbol of disputed width) closes the link
// before the break and opens it again after.
func TestFitReopensALinkAfterItsOwnBreak(t *testing.T) {
	open := act.LinkStart("https://example.com/a")
	got := fit(open+"☝☝☝☝☝"+act.LinkEnd, 4)
	line := func(s string) string { return open + s + act.LinkEnd + reset }
	if want := line("☝☝") + "\n" + line("☝☝") + "\n" + line("☝"); got != want {
		t.Errorf("fit = %q, want %q", got, want)
	}
}

// What a person sees of /transcript: a link to the file in colour, and the path
// alone in plain text. It goes through the print seam (fit).
func TestTranscriptIsALinkInColourOnly(t *testing.T) {
	const path = "/tmp/omabrain-t/a b/transcript.jsonl"
	for name, c := range map[string]struct {
		style look.Style
		link  bool
	}{"colour": {look.Colour, true}, "plain": {look.Plain, false}} {
		r := newRig(t, &fakeBrain{})
		r.m.style = c.style
		r.m.lastTranscript = path
		r.printed = nil
		r.run(r.enter("/transcript"))
		out := r.text()
		if !strings.Contains(ansi.Strip(out), path) {
			t.Errorf("%s: the path is not shown:\n%q", name, out)
		}
		want := act.LinkStart("file:///tmp/omabrain-t/a%20b/transcript.jsonl") + path + act.LinkEnd
		if got := strings.Contains(out, want); got != c.link {
			t.Errorf("%s: link is %v, want %v:\n%q", name, got, c.link, out)
		}
		if !c.link && strings.Contains(out, "\x1b]") {
			t.Errorf("%s: an OSC sequence in plain text: %q", name, out)
		}
	}
}
