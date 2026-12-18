package route

import (
	"testing"
	"time"

	"github.com/bmaltais/omabrain/internal/outcome"
)

// rounded is n lines of brain in a role and task, each of rounds rounds.
func rounded(brain, role, task string, n, rounds int, at time.Time) []outcome.Line {
	var ls []outcome.Line
	for range n {
		l := o(brain, outcome.OK, 0, 0)
		l.Role, l.Task, l.Rounds, l.Time = role, task, rounds, at
		ls = append(ls, l)
	}
	return ls
}

func TestExpectedRounds(t *testing.T) {
	// No data: the default.
	near(t, "empty log", ExpectedRounds(nil, "chat", "edit", now), DefaultRounds)

	// Lines of the role and task, of every brain, pooled. A line with no rounds says nothing.
	log := append(rounded("a", "chat", "edit", 3, 10, now), rounded("b", "chat", "edit", 1, 30, now)...)
	log = append(log, rounded("a", "chat", "edit", 5, 0, now)...)
	log = append(log, rounded("a", "build", "edit", 4, 100, now)...)
	near(t, "the cell, pooled over brains", ExpectedRounds(log, "chat", "edit", now), (3*10+30)/4.0)

	// A cell with no line falls back to the whole log.
	near(t, "the whole log", ExpectedRounds(log, "plan", "think", now), (3*10+30+4*100)/8.0)
	near(t, "LogRounds is the whole log", LogRounds(log, now), (3*10+30+4*100)/8.0)

	// A line counts half every HalfLife.
	old := rounded("a", "chat", "edit", 1, 40, now.Add(-HalfLife))
	new := rounded("a", "chat", "edit", 1, 10, now)
	near(t, "faded", ExpectedRounds(append(old, new...), "chat", "edit", now), (0.5*40+10)/1.5)

	// Down and later lines are not turns of work.
	down := rounded("a", "chat", "edit", 1, 99, now)
	down[0].Result = outcome.Down
	near(t, "down is left out", ExpectedRounds(down, "chat", "edit", now), DefaultRounds)
}

// A call price is not a turn's cost: with equal rounds the tried and untried arms differ by their
// call prices (20), not by the rounds on top (which made it 300).
func TestAnUntriedArmIsPricedPerTurnNotPerCall(t *testing.T) {
	// a (tried, 0.04 a call) and b (untried, 0.002 a call, 1/20): equally good, both with the same rounds.
	// The tried arm measured exactly its price per turn. Untried b must cost its price times rounds,
	// so the cost terms differ by the price ratio (20) only when both are per turn.
	c := Candidate{Name: "x", Model: "a", Models: []string{"a", "b"}, Prices: map[string]float64{"a": 0.04, "b": 0.002}}
	var log []outcome.Line
	for range 40 {
		l := o("x", outcome.OK, 0, 0.04*15)
		l.Model, l.Rounds, l.Time = "a", 15, now
		log = append(log, l)
	}
	i := in([]Candidate{c}, log...)
	prices := ByPrice(i, Pin{})
	var a, b float64
	for _, p := range prices {
		if p.Model == "a" {
			a = p.Dollars
		} else {
			b = p.Dollars
		}
	}
	near(t, "b is its call price x 15 rounds", b, 0.002*15)
	if r := a / b; r < 19 || r > 21 {
		t.Errorf("tried/untried turn cost = %.0f, want 20 (the price ratio), not 300", r)
	}
}
