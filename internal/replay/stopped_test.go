package replay

import (
	"testing"

	"github.com/bmaltais/omabrain/internal/outcome"
	"github.com/bmaltais/omabrain/internal/route"
)

// A stopped runaway is a fail line with why stopped: the replay counts its
// brain's try and grades it a fail, and does not count it as exploration.
func TestAStoppedRunawayIsAFailOfItsBrainAndNotExploration(t *testing.T) {
	s := newSynth()
	s.turnWhy("build", "a", outcome.OK, "sampled")
	s.turnWhy("build", "b", outcome.Fail, outcome.WhyStopped)
	r := Run(s.lines, Config{Policy: route.Pick})
	if r.Why[outcome.WhyStopped] != 1 || r.NoWhy != 0 {
		t.Errorf("why counts = %v, no-why %d: the stop must read as its own why", r.Why, r.NoWhy)
	}
	if r.Overall.Explored != 0 {
		t.Errorf("explored = %d, want 0: a stop is not a choice of the router", r.Overall.Explored)
	}
	if b := r.Brain("b"); b == nil || b.Tries != 1 || b.MeanValue() != 0 {
		t.Errorf("brain b = %+v, want one try, graded a fail", b)
	}
}
