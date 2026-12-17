package look

import (
	"strings"
	"testing"
	"time"
)

// A brain's words are not to be trusted: no text of 200 KB may hold up the
// terminal.
func TestPathologicalMarkdownIsDrawnQuickly(t *testing.T) {
	const size = 200_000
	fill := func(s string) string { return strings.Repeat(s, size/len(s)) }
	for name, say := range map[string]string{
		"bold never closed":       fill("**a "),
		"open brackets":           "a " + fill("["),
		"open parentheses":        fill("[a]("),
		"links in links":          strings.Repeat("[", size/5) + "a" + strings.Repeat("](u)", size/5),
		"urls with a space":       strings.Repeat("[a](", size/5) + " " + strings.Repeat(")", size/5),
		"quotes in quotes":        fill(">"),
		"quotes with spaces":      fill("> "),
		"a backtick never closed": "a `" + fill("a"),
		"a run never closed":      "a " + fill("`"),
		"code in bold never shut": fill("**a `"),
	} {
		t.Run(name, func(t *testing.T) {
			start := time.Now()
			answer(say, 80, Colour)
			took := time.Since(start)
			t.Log(took)
			// The quadratic cases took 14-26 s at this size; linear ones take
			// about 0.1 s. The limit is wide because the machine is shared and
			// often busy: it catches the blowup, not a slow moment.
			if took > 2*time.Second {
				t.Errorf("drawing %d bytes took %v", len(say), took)
			}
		})
	}
}

func TestWhereMarkdownStops(t *testing.T) {
	for say, want := range map[string]string{
		strings.Repeat(">", 10) + " deep": strings.Repeat("> ", 8) + ">> deep",
		"[a [b](u) c](v)":                 "a [b](u) c v",
	} {
		if got := strings.Join(markdown([]string{say}, 80, "", 0, Plain), "\n"); got != want {
			t.Errorf("markdown of %q is %q, want %q", say, got, want)
		}
	}
}
