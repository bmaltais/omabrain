package term

import (
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"

	"github.com/bmaltais/omabrain/internal/act"
)

// finished is a finished round of the brain and model, picked for why.
func finished(brain, model, why string, in, out int, cost float64) act.Round {
	return act.Round{Brain: brain, Model: model, Why: why, TokensIn: in, TokensOut: out, CostUSD: cost}
}

// endTurn takes a turn of these rounds into the session, as the program does.
func endTurn(r *rig, rounds ...act.Round) {
	r.m.cancel = func() {}
	t := act.Turn{Rounds: rounds}
	for _, rd := range rounds {
		t.TokensIn += rd.TokensIn
		t.TokensOut += rd.TokensOut
		t.CostUSD += rd.CostUSD
	}
	r.m.finishTurn(turnDoneMsg{turn: t})
}

// threeBrains is a session of three turns on three brains: a pinned claude
// turn of two rounds, a grok turn that fell back to a local model for its
// second round, and a sampled claude turn.
func threeBrains(r *rig) {
	endTurn(r, finished("claude", "haiku-4-5", "pinned", 8000, 500, 0.03), finished("claude", "haiku-4-5", "pinned", 4000, 300, 0.01))
	endTurn(r, finished("grok", "grok-4", "sampled", 3000, 100, 0.02), finished("gx10-qwen", "qwen3-27b", "fallback", 500, 50, 0))
	endTurn(r, finished("claude", "haiku-4-5", "sampled", 6000, 300, 0.02))
}

func TestCostByBrainAndModel(t *testing.T) {
	r := newRig(t, &fakeBrain{})
	r.m.cols = 100
	threeBrains(r)
	r.run(r.enter("/cost"))
	out := ansi.Strip(r.text())
	for _, want := range []string{
		"this session: 3 requests, 21500 tokens in, 1250 tokens out, $0.0800",
		"claude", "haiku-4-5", "pinned 1, sampled 1",
		"grok", "sampled 1",
		"gx10-qwen", "fallback 1",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("/cost lacks %q:\n%s", want, out)
		}
	}
	// Sorted by cost, then turns: claude spent most, the free local model is last.
	if i, j, k := strings.Index(out, "claude "), strings.Index(out, "grok "), strings.Index(out, "gx10-qwen "); !(0 < i && i < j && j < k) {
		t.Errorf("rows are not sorted by cost (claude %d, grok %d, gx10-qwen %d):\n%s", i, j, k, out)
	}
}

// claude answered three rounds in two turns, and a fallback inside a turn is
// the answering brain's: grok and the local model have one turn each.
func TestCostRowCounts(t *testing.T) {
	r := newRig(t, &fakeBrain{})
	threeBrains(r)
	rows := r.m.spend.rows()
	if len(rows) != 3 {
		t.Fatalf("rows = %+v", rows)
	}
	c := rows[0]
	if c.Brain != "claude" || c.Model != "haiku-4-5" || c.Turns != 2 || c.Rounds != 3 || c.TokensIn != 18000 || c.TokensOut != 1100 || c.Chosen != "pinned 1, sampled 1" {
		t.Errorf("claude row = %+v", c)
	}
	if g := rows[1]; g.Brain != "grok" || g.Turns != 1 || g.Rounds != 1 {
		t.Errorf("grok row = %+v", g)
	}
	if q := rows[2]; q.Brain != "gx10-qwen" || q.Turns != 1 || q.Chosen != "fallback 1" {
		t.Errorf("local row = %+v", q)
	}
}

// A session with no finished round has the line and nothing else.
func TestCostWithNoRoundsIsTheLine(t *testing.T) {
	r := newRig(t, &fakeBrain{})
	if got, want := r.m.command("cost"), "this session: 0 requests, 0 tokens in, 0 tokens out, $0.0000"; got != want {
		t.Errorf("/cost = %q, want %q", got, want)
	}
	r.m.cancel = func() {}
	r.m.finishTurn(turnDoneMsg{})
	if got := r.m.command("cost"); strings.Contains(got, "\n") {
		t.Errorf("a turn with no round has a table:\n%s", got)
	}
}

// -p prints the table plain, from the same code.
func TestCostIsPlainForTheTable(t *testing.T) {
	r := newRig(t, &fakeBrain{})
	threeBrains(r)
	got := r.m.command("cost")
	if strings.Contains(got, "\x1b") || !strings.Contains(got, "gx10-qwen") || !strings.Contains(got, "pinned 1, sampled 1") {
		t.Errorf("plain /cost:\n%s", got)
	}
}
