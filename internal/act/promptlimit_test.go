package act

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/bmaltais/omabrain/internal/modelfact"
)

// A brain whose CLI takes a prompt of PromptLimit tokens at most is never sent
// a longer record, even when its window would hold many times more: the grok
// CLI shows the model an excerpt of a longer prompt, and the model then hunts
// for the rest in a file that is gone (docs/brains.md, "Grok").
func TestLoopKeepsTheRecordUnderTheBrainsPromptLimit(t *testing.T) {
	var replies []string
	for i := 0; i < 12; i++ {
		replies = append(replies, fmt.Sprintf(`{"actions":[{"kind":"read","path":"big%d.txt"}],"more":true}`, i%3))
	}
	replies = append(replies, `{"say":"done"}`)
	b := &scripted{replies: replies}
	loop, root := newLoop(t, b)
	for i := 0; i < 3; i++ {
		write(t, root, fmt.Sprintf("big%d.txt", i), strings.Repeat("0123456789\n", 700)) // about 1,900 tokens
	}
	const limit = 6000
	loop.Chooser = limited{&Fixed{Name: "fake", Brain: b}, limit}
	var notices []string
	loop.OnNotice = func(s string) { notices = append(notices, s) }
	turn, err := loop.Run(context.Background(), "read them")
	if err != nil || turn.Stop != StopDone || len(turn.Rounds) != 13 {
		t.Fatalf("err=%v stop=%v rounds=%d", err, turn.Stop, len(turn.Rounds))
	}
	for i, req := range b.seen {
		if got := modelfact.EstimateTokens(req.Text()); got > limit {
			t.Errorf("request %d is about %d tokens, past the prompt limit of %d", i+1, got, limit)
		}
	}
	if len(notices) == 0 || !strings.Contains(notices[0], "one prompt") {
		t.Errorf("notices = %q, want one that names the prompt limit", notices)
	}
}

// A brain that holds the turn's session is sent only the new messages, so the
// limit does not cut a record that has grown past it: only the first call of a
// session sends the whole record.
func TestLoopLetsTheRecordPassThePromptLimitOfABrainThatHoldsTheSession(t *testing.T) {
	var replies []string
	for i := 0; i < 8; i++ {
		replies = append(replies, fmt.Sprintf(`{"actions":[{"kind":"read","path":"big%d.txt"}],"more":true}`, i%3))
	}
	replies = append(replies, `{"say":"done"}`)
	b := &holding{scripted: scripted{replies: replies}}
	loop, root := newLoop(t, b)
	for i := 0; i < 3; i++ {
		write(t, root, fmt.Sprintf("big%d.txt", i), strings.Repeat("0123456789\n", 700))
	}
	const limit = 6000
	loop.Chooser = limited{&Fixed{Name: "fake", Brain: b}, limit}
	var notices []string
	loop.OnNotice = func(s string) { notices = append(notices, s) }
	if turn, err := loop.Run(context.Background(), "read them"); err != nil || turn.Stop != StopDone {
		t.Fatalf("err=%v stop=%v", err, turn.Stop)
	}
	last := b.seen[len(b.seen)-1]
	if got := modelfact.EstimateTokens(last.Text()); got <= limit {
		t.Errorf("the last request is about %d tokens, want a record past the limit of %d: the brain holds the session", got, limit)
	}
	for _, n := range notices {
		if strings.Contains(n, "one prompt") {
			t.Errorf("notice %q: nothing was cut", n)
		}
	}
}

// holding is a scripted brain that keeps the session after its first call.
type holding struct {
	scripted
}

func (h *holding) Holds(string) bool { return len(h.seen) > 0 }

// limited gives every pick a large window and a small prompt limit.
type limited struct {
	Chooser
	limit int
}

func (l limited) Choose() (Pick, error) {
	p, err := l.Chooser.Choose()
	p.Window, p.PromptLimit = 256_000, l.limit
	return p, err
}
