package replay

import (
	"fmt"
	"math"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/bmaltais/omabrain/internal/outcome"
	"github.com/bmaltais/omabrain/internal/route"
)

// A synthetic log: turns are appended in time order, one minute apart.
type synth struct {
	lines []outcome.Line
	n     int
	at    time.Time
}

func newSynth() *synth { return &synth{at: time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)} }

func (s *synth) add(l outcome.Line) {
	s.at = s.at.Add(time.Minute)
	l.Time = s.at
	s.lines = append(s.lines, l)
}

// turn logs one graded line, for a turn of its own; it returns the turn's id.
func (s *synth) turn(role, brain string, res outcome.Result) string {
	s.n++
	id := fmt.Sprintf("turn-%02d", s.n)
	s.add(outcome.Line{Role: role, Task: role, Brain: brain, Result: res, Turn: id, Secs: 10, Cost: 0.10})
	return id
}

// attempt logs one more line of the turn id, by another brain.
func (s *synth) attempt(id, role, brain string, res outcome.Result) {
	s.add(outcome.Line{Role: role, Task: role, Brain: brain, Result: res, Turn: id, Secs: 10, Cost: 0.10})
}

func (s *synth) later(id string, e outcome.Evidence) {
	s.add(outcome.Line{Result: outcome.Later, Turn: id, Evidence: e})
}

// abLog is the log where brain B beats brain A on role edit: A passes 2 of 10
// turns, B passes 9 of 10, interleaved.
func abLog() []outcome.Line {
	s := newSynth()
	for i := range 10 {
		a, b := outcome.Fail, outcome.OK
		if i < 2 {
			a = outcome.OK
		}
		if i == 9 {
			b = outcome.Fail
		}
		s.turn("edit", "A", a)
		s.turn("edit", "B", b)
	}
	return s.lines
}

func always(brain string) Policy {
	return func(route.Input) (route.Choice, error) { return route.Choice{Brain: brain, Why: "best score"}, nil }
}

func near(t *testing.T, what string, got, want float64) {
	t.Helper()
	if math.Abs(got-want) > 1e-9 {
		t.Errorf("%s = %v, want %v", what, got, want)
	}
}

func role(t *testing.T, r Report, name string) RoleRegret {
	t.Helper()
	for _, rr := range r.Regret {
		if rr.Role == name {
			return rr
		}
	}
	t.Fatalf("no regret for role %q in %+v", name, r.Regret)
	return RoleRegret{}
}

func TestRegretOfAPolicyThatPicksTheWorseBrain(t *testing.T) {
	r := Run(abLog(), Config{Policy: always("A")})
	rr := role(t, r, "edit")
	if rr.Best != "B" || !rr.Separated {
		t.Fatalf("best=%q separated=%v (%s), want B separated", rr.Best, rr.Separated, rr.Verdict)
	}
	near(t, "A mean", rr.Arm("A").Mean, 0.2)
	near(t, "B mean", rr.Arm("B").Mean, 0.9)
	// The log picked A on half its turns: 10 turns, each 0.7 below B.
	near(t, "logged regret", rr.Logged.Total, 7.0)
	if rr.Logged.Rated != 20 {
		t.Errorf("logged rated = %d, want 20", rr.Logged.Rated)
	}
	// A policy that always picks A has 20 turns at 0.7.
	near(t, "policy regret", rr.Policy.Total, 14.0)
	near(t, "policy regret per turn", rr.Policy.PerTurn(), 0.7)
	if got := role(t, Run(abLog(), Config{Policy: always("B")}), "edit").Policy.Total; got != 0 {
		t.Errorf("a policy that always picks B has regret %v, want 0", got)
	}
}

func TestMatchedEstimatorCountsOnlyTurnsThePolicyWouldHaveChosen(t *testing.T) {
	r := Run(abLog(), Config{Policy: always("B")})
	cf := r.Overall
	if cf.Turns != 20 || cf.Matched != 10 {
		t.Fatalf("turns=%d matched=%d, want 20 and 10", cf.Turns, cf.Matched)
	}
	near(t, "matched mean value", cf.MatchedMean(), 0.9)
	near(t, "all turns mean value", cf.MeanValue(), 0.55)
	near(t, "agreement", cf.Agreement(), 0.5)
	if !r.Enough {
		t.Errorf("10 matched turns should be enough: %v", r.Verdict)
	}
}

func TestTooFewMatchedTurnsSaysSo(t *testing.T) {
	s := newSynth()
	for range 3 {
		s.turn("edit", "A", outcome.Fail)
	}
	for range 3 {
		s.turn("edit", "B", outcome.OK)
	}
	r := Run(s.lines, Config{Policy: always("B")})
	if r.Enough {
		t.Error("3 matched turns reported as enough")
	}
	out := Format(r)
	for _, want := range []string{"too few", "3 of 6", "cannot separate"} {
		if !strings.Contains(out, want) {
			t.Errorf("output lacks %q:\n%s", want, out)
		}
	}
	if rr := role(t, r, "edit"); rr.Separated {
		t.Errorf("3 turns per brain separated brains: %s", rr.Verdict)
	}
}

func TestOneBrainCannotBeSeparated(t *testing.T) {
	s := newSynth()
	for range 30 {
		s.turn("build", "claude", outcome.OK)
	}
	r := Run(s.lines, Config{Policy: route.Pick})
	out := Format(r)
	if !strings.Contains(out, "cannot separate") || !strings.Contains(out, "claude") {
		t.Errorf("one brain: %s", out)
	}
	if r.Overall.Agreement() != 1 {
		t.Errorf("Pick on a one-brain log disagreed: %+v", r.Overall)
	}
}

func TestLaterEvidenceChangesTheValueOfAPass(t *testing.T) {
	s := newSynth()
	a := s.turn("edit", "A", outcome.OK)
	b := s.turn("edit", "A", outcome.OK)
	c := s.turn("edit", "A", outcome.OK)
	s.turn("edit", "A", outcome.OK)
	s.later(a, outcome.BuildFail) // halves
	s.later(b, outcome.Reverted)  // zeroes
	s.later(c, outcome.BuildOK)   // confirms
	r := Run(s.lines, Config{Policy: always("A")})
	near(t, "total value", r.Overall.Value, 0.5+0+1+1)
	near(t, "mean value", r.Overall.MeanValue(), 2.5/4)
	near(t, "cost per value", r.Overall.CostPerValue(), 0.4/2.5)
	if bs := r.Brain("A"); bs == nil || bs.Tries != 4 {
		t.Fatalf("brain A: %+v", bs)
	} else {
		near(t, "brain mean value", bs.MeanValue(), 2.5/4)
	}
}

func TestThePolicySeesOnlyTheLogBeforeTheTurn(t *testing.T) {
	s := newSynth()
	first := s.turn("edit", "A", outcome.OK)
	s.turn("edit", "A", outcome.OK)
	s.later(first, outcome.BuildFail)
	s.turn("edit", "A", outcome.OK)
	var seen []int
	var cands [][]string
	spy := func(in route.Input) (route.Choice, error) {
		seen = append(seen, len(in.Outcomes))
		cands = append(cands, names(in.Candidates))
		return route.Choice{Brain: "A"}, nil
	}
	Run(s.lines, Config{Policy: spy})
	if want := []int{0, 1, 3}; !slices.Equal(seen, want) {
		t.Errorf("outcomes seen = %v, want %v (the later line shows from the turn after it)", seen, want)
	}
	if want := []string{"A"}; !slices.Equal(cands[0], want) {
		t.Errorf("first turn candidates = %v, want %v", cands[0], want)
	}
}

func TestACandidateIsABrainTheLogHasMetByThatTurn(t *testing.T) {
	s := newSynth()
	s.turn("edit", "A", outcome.OK)
	s.turn("edit", "B", outcome.OK)
	s.turn("edit", "C", outcome.OK)
	var cands [][]string
	Run(s.lines, Config{Policy: func(in route.Input) (route.Choice, error) {
		cands = append(cands, names(in.Candidates))
		return route.Choice{Brain: "A"}, nil
	}})
	want := [][]string{{"A"}, {"A", "B"}, {"A", "B", "C"}}
	for i := range want {
		if !slices.Equal(cands[i], want[i]) {
			t.Errorf("turn %d candidates = %v, want %v", i, cands[i], want[i])
		}
	}
}

func TestAWindowLimitsWhatThePolicySees(t *testing.T) {
	s := newSynth()
	for range 8 {
		s.turn("edit", "A", outcome.OK)
	}
	var seen []int
	Run(s.lines, Config{Window: 3, Policy: func(in route.Input) (route.Choice, error) {
		seen = append(seen, len(in.Outcomes))
		return route.Choice{Brain: "A"}, nil
	}})
	if want := []int{0, 1, 2, 3, 3, 3, 3, 3}; !slices.Equal(seen, want) {
		t.Errorf("seen = %v, want %v", seen, want)
	}
}

func TestAFallbackIsOneTurnWithTwoBrains(t *testing.T) {
	s := newSynth()
	id := s.turn("build", "A", outcome.Fail) // A failed
	s.attempt(id, "build", "B", outcome.OK)  // B finished the turn
	s.turn("build", "B", outcome.OK)
	r := Run(s.lines, Config{Policy: always("A")})
	if r.Overall.Turns != 2 {
		t.Fatalf("turns = %d, want 2", r.Overall.Turns)
	}
	near(t, "switches", r.Overall.Switches, 1)
	near(t, "switches per turn", r.Overall.SwitchesPerTurn(), 0.5)
	near(t, "value", r.Overall.Value, 2) // the finisher's grade counts
	near(t, "cost", r.Overall.Cost, 0.3) // the failed try's cost counts too
	if r.Overall.Matched != 1 {
		t.Errorf("matched = %d, want 1: the turn's first brain is the one asked", r.Overall.Matched)
	}
	// Per brain, the router's view: every line is a try.
	if bs := r.Brain("A"); bs.Tries != 1 || bs.Value != 0 {
		t.Errorf("A: %+v", bs)
	}
	if bs := r.Brain("B"); bs.Tries != 2 || bs.Value != 2 {
		t.Errorf("B: %+v", bs)
	}
}

func TestADownLineIsASwitchAndNotATry(t *testing.T) {
	s := newSynth()
	id := s.turn("chat", "A", outcome.Down)
	s.attempt(id, "chat", "B", outcome.OK)
	r := Run(s.lines, Config{Policy: always("A")})
	near(t, "switches", r.Overall.Switches, 1)
	if a := r.Brain("A"); a.Tries != 0 || a.Downs != 1 {
		t.Errorf("A: %+v", a)
	}
}

func TestATurnThatNeverFinishedIsNotCounted(t *testing.T) {
	s := newSynth()
	s.turn("chat", "A", outcome.Down)
	s.turn("chat", "A", outcome.OK)
	r := Run(s.lines, Config{Policy: always("A")})
	if r.Overall.Turns != 1 || r.Ungraded != 1 {
		t.Errorf("turns=%d ungraded=%d, want 1 and 1", r.Overall.Turns, r.Ungraded)
	}
}

func TestLinesBeforeTurnIdsAreOneTurnEach(t *testing.T) {
	s := newSynth()
	s.add(outcome.Line{Role: "edit", Task: "edit", Brain: "A", Result: outcome.OK, Cost: 1})
	s.add(outcome.Line{Role: "edit", Task: "edit", Brain: "A", Result: outcome.Fail, Cost: 1})
	s.add(outcome.Line{Result: outcome.Corrected, Brain: "A"}) // from before turn ids: not a turn
	r := Run(s.lines, Config{Policy: always("A")})
	if r.Overall.Turns != 2 {
		t.Errorf("turns = %d, want 2", r.Overall.Turns)
	}
}

func TestExplorationIsInferredFromAPickThatGreedyWouldNotMake(t *testing.T) {
	s := newSynth()
	for range 6 {
		s.turn("chat", "A", outcome.OK)
	}
	s.turn("chat", "B", outcome.Fail) // greedy keeps A: B was an exploring try
	s.turn("chat", "A", outcome.OK)
	r := Run(s.lines, Config{Policy: route.Pick})
	if r.Overall.Explored != 1 || r.Overall.ExploredFailed != 1 {
		t.Errorf("explored=%d failed=%d, want 1 and 1", r.Overall.Explored, r.Overall.ExploredFailed)
	}
	near(t, "wasted cost", r.Overall.ExploredFailedCost, 0.10)
}

func TestAPinIsNotExploration(t *testing.T) {
	s := newSynth()
	for range 6 {
		s.turn("build", "A", outcome.OK)
	}
	s.turn("build", "B", outcome.Fail)
	pins := map[string]route.Pin{"build": {Brain: "B"}}
	r := Run(s.lines, Config{Policy: route.Pick, Roles: pins})
	if r.Overall.Explored != 0 {
		t.Errorf("a turn on the pinned brain counted as exploring: %+v", r.Overall)
	}
}

func TestSameSeedSameReport(t *testing.T) {
	s := newSynth()
	for i := range 40 {
		s.turn("edit", []string{"A", "B", "C"}[i%3], []outcome.Result{outcome.OK, outcome.Fail}[i%2])
	}
	a := Format(Run(s.lines, Config{Policy: route.Pick, Seed: 7}))
	b := Format(Run(s.lines, Config{Policy: route.Pick, Seed: 7}))
	if a != b {
		t.Errorf("same seed, different report:\n%s\n---\n%s", a, b)
	}
}

func TestAPolicyErrorIsNotAnAgreement(t *testing.T) {
	r := Run(abLog(), Config{Policy: func(route.Input) (route.Choice, error) { return route.Choice{}, route.ErrNoBrain }})
	if r.Overall.Matched != 0 || r.Overall.Errors != 20 {
		t.Errorf("matched=%d errors=%d", r.Overall.Matched, r.Overall.Errors)
	}
}

func TestPoliciesByName(t *testing.T) {
	for _, n := range []string{"pick", "greedy"} {
		if Policies[n] == nil {
			t.Errorf("no policy %q", n)
		}
	}
	if got := PolicyNames(); !slices.Equal(got, []string{"greedy", "pick"}) {
		t.Errorf("names = %v", got)
	}
}

func TestFormatNamesTheNumbers(t *testing.T) {
	out := Format(Run(abLog(), Config{Policy: always("A"), PolicyName: "always-A"}))
	for _, want := range []string{"turns", "cost/value", "switches", "explored", "BRAIN", "always-A", "matched 10 of 20", "REGRET", "B beats A"} {
		if !strings.Contains(out, want) {
			t.Errorf("output lacks %q:\n%s", want, out)
		}
	}
}

func names(cs []route.Candidate) []string {
	var out []string
	for _, c := range cs {
		out = append(out, c.Name)
	}
	return out
}
