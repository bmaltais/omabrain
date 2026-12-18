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
	for _, n := range []string{"v1", "v2", "greedy", "mean"} {
		if Policies[n] == nil {
			t.Errorf("no policy %q", n)
		}
	}
	if got := PolicyNames(); !slices.Equal(got, []string{"greedy", "mean", "v1", "v2"}) {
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

// turnWhy is turn with the reason the router gave for its first brain.
func (s *synth) turnWhy(role, brain string, res outcome.Result, why string) {
	s.turn(role, brain, res)
	s.lines[len(s.lines)-1].Why = why
}

func TestAWhyOnTheLineSaysExactlyWhatWasExploration(t *testing.T) {
	// Six turns make A the best brain; then four turns on B, each with its why.
	s := newSynth()
	for range 6 {
		s.turnWhy("chat", "A", outcome.OK, "sampled")
	}
	s.turnWhy("chat", "B", outcome.Fail, "pinned")  // a pin: never exploring
	s.turnWhy("chat", "B", outcome.Fail, "sticky")  // the task stayed: never exploring
	s.turnWhy("chat", "B", outcome.Fail, "sampled") // a draw that the means would not make: exploring
	s.turnWhy("chat", "A", outcome.OK, "sampled")   // the means agree: not exploring
	r := Run(s.lines, Config{Policy: route.Pick})
	if r.Overall.Explored != 1 || r.Overall.ExploredFailed != 1 {
		t.Errorf("explored=%d failed=%d, want 1 and 1: only a sampled turn off the means explores", r.Overall.Explored, r.Overall.ExploredFailed)
	}
	if r.Why["sampled"] != 8 || r.Why["pinned"] != 1 || r.Why["sticky"] != 1 {
		t.Errorf("why counts = %v", r.Why)
	}
	if out := Format(r); !strings.Contains(out, "picked by") || !strings.Contains(out, "pinned 1") {
		t.Errorf("the report does not say why:\n%s", out)
	}
}

// chatWorld: claude is the router's habit and copilot is better at chat.
var chatWorld = World{Brains: []WorldBrain{
	{Name: "claude", Pass: map[string]float64{"chat": 0.75}, Cost: 0.05, Secs: 8},
	{Name: "copilot", Pass: map[string]float64{"chat": 0.92}, Cost: 0.05, Secs: 8},
}}

// claudeOnly is the real log in miniature: claude has answered every chat
// turn so far (42 turns, 32 of them passing, as its true rate gives), and
// nothing is known of copilot.
func claudeOnly() []outcome.Line {
	s := newSynth()
	for i := range 42 {
		res := outcome.OK
		if i%4 == 3 {
			res = outcome.Fail
		}
		s.turn("chat", "claude", res)
	}
	return s.lines
}

func copilotShare(picks []string) float64 {
	n := 0
	for _, p := range picks {
		if p == "copilot" {
			n++
		}
	}
	return float64(n) / float64(len(picks))
}

// learnedAt is the first turn that starts a run of 10 picks with at least 8 of
// copilot; -1 when there is none.
func learnedAt(picks []string) int {
	for i := 0; i+10 <= len(picks); i++ {
		if copilotShare(picks[i:i+10]) >= 0.8 {
			return i
		}
	}
	return -1
}

func TestV2LearnsThatCopilotIsBetterAtChat(t *testing.T) {
	const turns, seeds = 150, 40
	var v1, v2 []int
	var shareV1, shareV2 float64
	for seed := uint64(1); seed <= seeds; seed++ {
		a := Simulate(route.Pick, chatWorld, claudeOnly(), "chat", turns, seed)
		b := Simulate(route.PickV1, chatWorld, claudeOnly(), "chat", turns, seed)
		v2, v1 = append(v2, learnedAt(a.Picks)), append(v1, learnedAt(b.Picks))
		shareV2 += copilotShare(a.Picks[turns/2:])
		shareV1 += copilotShare(b.Picks[turns/2:])
	}
	// A seed that never finds copilot is -1: it counts as the slowest.
	for _, at := range [][]int{v1, v2} {
		for i, n := range at {
			if n < 0 {
				at[i] = turns
			}
		}
		slices.Sort(at)
	}
	median, p90 := v2[seeds/2], v2[seeds*9/10-1]
	t.Logf("copilot runs 8 of 10 turns from turn: v2 median %d, 90%% of seeds by %d, worst %d; v1 median %d, 90%% by %d (%d seeds). Copilot's share of the last %d turns: v2 %.0f%%, v1 %.0f%%",
		median, p90, v2[seeds-1], v1[seeds/2], v1[seeds*9/10-1], seeds, turns/2, 100*shareV2/seeds, 100*shareV1/seeds)
	if median > BoundedMedianTurns || p90 > BoundedP90Turns {
		t.Errorf("v2 took %d turns (median) and %d (90%% of seeds) to find the better brain, want at most %d and %d", median, p90, BoundedMedianTurns, BoundedP90Turns)
	}
	if median >= v1[seeds/2] || shareV2 <= shareV1 {
		t.Errorf("v2 must find it sooner and use it more than v1: median %d against %d, share %.2f against %.2f", median, v1[seeds/2], shareV2/seeds, shareV1/seeds)
	}
}

// The turns within which v2 must have run the better of two brains on 8 of 10
// turns in chatWorld (copilot 0.92 against claude 0.75, after claude's 42
// turns): for half of the seeds, and for nine of ten. Measured over 200 seeds
// they were 8 and 34; the bounds leave room for the draws of 40. A seed whose
// first copilot tries fail finds it late: the tail is the cost of drawing.
const (
	BoundedMedianTurns = 15
	BoundedP90Turns    = 50
)

func TestSimulateIsDeterministicAndKeepsTheLogItBuilds(t *testing.T) {
	a := Simulate(route.Pick, chatWorld, claudeOnly(), "chat", 30, 5)
	b := Simulate(route.Pick, chatWorld, claudeOnly(), "chat", 30, 5)
	if !slices.Equal(a.Picks, b.Picks) || a.Value != b.Value {
		t.Error("same seed, different run")
	}
	if len(a.Lines) != 42+30 || a.Lines[len(a.Lines)-1].Why == "" {
		t.Errorf("the simulated log has %d lines, the last with why %q", len(a.Lines), a.Lines[len(a.Lines)-1].Why)
	}
	// It is a log the replay can read.
	if r := Run(a.Lines, Config{Policy: route.Pick}); r.Overall.Turns != 72 {
		t.Errorf("replay saw %d turns", r.Overall.Turns)
	}
}

// buildWorld is the owner's case: copilot's default model (luna) fails builds,
// another of its models (codex) is the best brain there is, and claude is
// good enough to be the habit.
var buildWorld = World{Brains: []WorldBrain{
	{Name: "claude", Pass: map[string]float64{"build": 0.75}, Cost: 0.05, Secs: 8},
	{Name: "copilot", Cost: 0.05, Secs: 8, Arms: []WorldArm{
		{Model: "luna", Pass: map[string]float64{"build": 0.03}, Cost: 0.05, Secs: 8},
		{Model: "codex", Pass: map[string]float64{"build": 0.95}, Cost: 0.05, Secs: 8},
	}},
}}

// lunaFailed is the log so far: claude has built 42 times, 32 of them well, and
// copilot's first build turns, on luna, failed.
func lunaFailed() []outcome.Line {
	s := newSynth()
	for i := range 42 {
		res := outcome.OK
		if i%4 == 3 {
			res = outcome.Fail
		}
		s.turn("build", "claude", res)
	}
	for range 5 {
		s.turn("build", "copilot", outcome.Fail)
		s.lines[len(s.lines)-1].Model = "luna"
	}
	return s.lines
}

func TestV2LearnsAnotherModelOfABrainWhoseDefaultFailed(t *testing.T) {
	const turns, seeds = 120, 30
	var codex, luna, claude float64
	for seed := uint64(1); seed <= seeds; seed++ {
		sim := Simulate(route.Pick, buildWorld, lunaFailed(), "build", turns, seed)
		for i := turns / 2; i < turns; i++ {
			switch {
			case sim.Picks[i] == "claude":
				claude++
			case sim.Models[i] == "codex":
				codex++
			default:
				luna++
			}
		}
	}
	all := float64(seeds * turns / 2)
	t.Logf("last %d turns of %d seeds: copilot/codex %.0f%%, claude %.0f%%, copilot/luna %.0f%%", turns/2, seeds, 100*codex/all, 100*claude/all, 100*luna/all)
	if codex/all < 0.7 {
		t.Errorf("copilot on codex took %.0f%% of the late turns, want at least 70%%: the router gave up on copilot", 100*codex/all)
	}
	if luna/all > 0.1 {
		t.Errorf("copilot on its failing default took %.0f%% of the late turns, want at most 10%%", 100*luna/all)
	}
}

// modelTurn logs one graded line of brain on model, for a turn of its own.
func (s *synth) modelTurn(brain, model string, res outcome.Result, cost float64) {
	s.n++
	s.add(outcome.Line{Role: "edit", Task: "edit", Brain: brain, Model: model, Result: res,
		Turn: fmt.Sprintf("turn-%02d", s.n), Secs: 10, Cost: cost, Rounds: 20})
}

func TestReplayHasARowForEachArmWithItsCatalogPrice(t *testing.T) {
	s := newSynth()
	for range 4 { // copilot on luna: 3 passes of 4, 0.01 a call
		s.modelTurn("copilot", "gpt-6-luna", outcome.OK, 0.01)
	}
	s.modelTurn("copilot", "gpt-6-luna", outcome.Fail, 0.01)
	for range 2 { // on codex: 2 passes, 0.10 a call
		s.modelTurn("copilot", "gpt-5.3-codex", outcome.OK, 0.10)
	}
	s.modelTurn("claude", "claude-sonnet-5-5", outcome.OK, 0.05) // a long id the catalog names "sonnet"
	s.modelTurn("gx10", "", outcome.OK, 0)                       // no model, no price
	prices := func(brain, model string) (float64, bool) {
		switch {
		case brain == "copilot" && model == "gpt-6-luna":
			return 0.002, true
		case brain == "copilot" && model == "gpt-5.3-codex":
			return 0.043, true
		case brain == "claude" && model == "claude-sonnet-5-5":
			return 0.0366, true
		}
		return 0, false
	}
	r := Run(s.lines, Config{Prices: prices})
	if len(r.Arms) != 4 {
		t.Fatalf("arms = %+v, want 4 rows", r.Arms)
	}
	first := r.Arms[0] // the most tried first
	if first.Brain != "copilot" || first.Model != "gpt-6-luna" || first.Tries != 5 {
		t.Fatalf("first arm = %+v", first)
	}
	near(t, "luna mean value", first.MeanValue(), 0.8)
	near(t, "luna mean cost", first.MeanCost(), 0.01)
	if !first.HasPrice || first.Price != 0.002 {
		t.Errorf("luna price = %v, %v", first.Price, first.HasPrice)
	}
	var codex, gx *ArmStat
	for i := range r.Arms {
		switch r.Arms[i].Model {
		case "gpt-5.3-codex":
			codex = &r.Arms[i]
		case "":
			gx = &r.Arms[i]
		}
	}
	if codex == nil || codex.Tries != 2 || codex.MeanValue() != 1 {
		t.Errorf("codex = %+v", codex)
	}
	if gx == nil || gx.HasPrice {
		t.Errorf("an arm with no catalog entry has a price: %+v", gx)
	}
	out := Format(r)
	for _, want := range []string{"ARM", "copilot/gpt-6-luna", "copilot/gpt-5.3-codex", "claude/claude-sonnet-5-5", "gx10", "mean cost/turn", "price/turn", "20.0 rounds", "$0.0400", "$0.8600", "$0.7320"} {
		if !strings.Contains(out, want) {
			t.Errorf("the report lacks %q:\n%s", want, out)
		}
	}
	// Without a price function the column says it does not know, and nothing breaks.
	if out := Format(Run(s.lines, Config{})); !strings.Contains(out, "ARM") {
		t.Error("no ARM section without prices")
	}
}
