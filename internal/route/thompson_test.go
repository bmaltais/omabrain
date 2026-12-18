package route

import (
	"errors"
	"math"
	"math/rand/v2"
	"testing"
	"time"

	"github.com/bmaltais/omabrain/internal/outcome"
)

// many is n lines of one brain in the test's role and task (chat, edit), at now.
func many(brain string, res outcome.Result, n int) []outcome.Line {
	var ls []outcome.Line
	for range n {
		l := o(brain, res, 0, 0)
		l.Time = now
		ls = append(ls, l)
	}
	return ls
}

func near(t *testing.T, what string, got, want float64) {
	t.Helper()
	if math.Abs(got-want) > 1e-9 {
		t.Errorf("%s = %v, want %v", what, got, want)
	}
}

// recordOf is the record of a brain's only arm.
func recordOf(in Input, brain string) record {
	for _, c := range in.Candidates {
		if c.Name == brain {
			return armRecords(in, c, "", LaterByTurn(in.Outcomes))[0]
		}
	}
	return record{}
}

func TestPosteriorArithmetic(t *testing.T) {
	// 3 passes and 1 fail in the cell, and nothing else of the brain.
	lines := append(many("a", outcome.OK, 3), many("a", outcome.Fail, 1)...)
	r := recordOf(in(cands("a"), lines...), "a")
	// Nothing else is known of the brain: the prior is Beta(1,1), 2 pseudo-turns at 1/2.
	b := r.beta()
	near(t, "alpha", b.Alpha, 1+3)
	near(t, "beta", b.Beta, 1+1)
	near(t, "mean", b.Mean(), 4.0/6)

	// The brain does well elsewhere: 8 passes of 8 give a mean of 9/10, lent as 2 pseudo-turns.
	other := many("a", outcome.OK, 8)
	for i := range other {
		other[i].Task = "build"
	}
	b = recordOf(in(cands("a"), append(other, lines...)...), "a").beta()
	near(t, "alpha with a record elsewhere", b.Alpha, 2*0.9+3)
	near(t, "beta with a record elsewhere", b.Beta, 2*0.1+1)

	// No outcomes: the global prior, Beta(1,1).
	b = recordOf(in(cands("a")), "a").beta()
	near(t, "empty alpha", b.Alpha, 1)
	near(t, "empty beta", b.Beta, 1)

	// A half pass (a failed build after it) is half a success and half a failure.
	l := many("a", outcome.OK, 1)[0]
	l.Turn = "t1"
	ev := outcome.Line{Time: now, Result: outcome.Later, Turn: "t1", Evidence: outcome.BuildFail}
	r = recordOf(in(cands("a"), l, ev), "a")
	near(t, "half pass", r.cell.s, 0.5)
	near(t, "its try", r.cell.n, 1)

	// A down line is no try; a legacy correction takes a pass back, never below 0.
	r = recordOf(in(cands("a"), o("a", outcome.Down, 0, 0), o("a", outcome.Corrected, 0, 0)), "a")
	near(t, "tries of down and corrected", r.cell.n, 0)
	near(t, "successes never below 0", r.cell.s, 0)
}

func TestShrinkageOfAThinCell(t *testing.T) {
	// a is strong on edit (30 passes) and has one failed build, its only try there.
	lines := many("a", outcome.OK, 30)
	f := o("a", outcome.Fail, 0, 0)
	f.Task = "build"
	lines = append(lines, f)
	i := in(cands("a"), lines...)
	i.Task = "build"
	thin := recordOf(i, "a").beta().Mean()
	// Alone, one fail against Beta(1,1) is a mean of 1/3. Shrunk to the brain's
	// record elsewhere (30 passes of 30) it stays nearer the brain's level.
	if thin <= 0.55 || thin >= 0.9 {
		t.Errorf("thin cell mean %.3f, want it pulled toward the brain's 0.94 but still below it", thin)
	}
	// A cell with 30 tries of its own is hardly moved by the prior.
	big := append(many("a", outcome.Fail, 30), many("a", outcome.OK, 30)...)
	for k := range big[:30] {
		big[k].Task = "build"
	}
	i = in(cands("a"), big...)
	i.Task = "build"
	if m := recordOf(i, "a").beta().Mean(); math.Abs(m-1.0/32) > 0.05 {
		t.Errorf("big cell mean %.3f, want about 0.03 (its own record)", m)
	}
}

func TestOldOutcomesFade(t *testing.T) {
	old := o("a", outcome.OK, 10, 1)
	old.Time = now.Add(-HalfLife)
	r := recordOf(in(cands("a"), old), "a")
	near(t, "weight of a line one half-life old", r.cell.n, 0.5)
	near(t, "its successes", r.cell.s, 0.5)
	near(t, "its cost fades with it", r.cell.cost, 0.5)
	two := o("a", outcome.OK, 0, 0)
	two.Time = now.Add(-2 * HalfLife)
	near(t, "two half-lives", recordOf(in(cands("a"), two), "a").cell.n, 0.25)
	fresh := o("a", outcome.OK, 0, 0)
	fresh.Time = now.Add(time.Hour) // a clock a little behind the line does not weigh more than 1
	near(t, "a future line", recordOf(in(cands("a"), fresh), "a").cell.n, 1)
}

func TestFadedFailureLetsABrainBeTriedAgain(t *testing.T) {
	// b failed 6 times long ago; the same failures, fresh, bury it.
	fade := func(age time.Duration) float64 {
		var ls []outcome.Line
		for _, l := range many("b", outcome.Fail, 6) {
			l.Time = now.Add(-age)
			ls = append(ls, l)
		}
		return recordOf(in(cands("b"), ls...), "b").beta().Mean()
	}
	if fresh, old := fade(time.Hour), fade(10*HalfLife); old <= fresh+0.2 {
		t.Errorf("mean after fresh failures %.3f, after old ones %.3f: age should lift it toward the prior", fresh, old)
	}
}

func TestSampleIsABetaDraw(t *testing.T) {
	rng := rand.New(rand.NewPCG(1, 2))
	for _, b := range []Beta{{1, 1}, {0.05, 1.95}, {30, 2}, {2, 30}, {0.5, 0.5}} {
		var sum float64
		const n = 20000
		for range n {
			x := b.Sample(rng)
			if x < 0 || x > 1 || math.IsNaN(x) {
				t.Fatalf("%+v drew %v", b, x)
			}
			sum += x
		}
		if got := sum / n; math.Abs(got-b.Mean()) > 0.02 {
			t.Errorf("%+v: mean of draws %.3f, want %.3f", b, got, b.Mean())
		}
	}
}

func TestUtilityPrices(t *testing.T) {
	near(t, "a dollar", costTerm(1, 0, 0), PointsPerDollar/100000.0)
	near(t, "a minute", costTerm(0, 60, 0), 60.0/3600)
	near(t, "time is capped at MaxSecs", costTerm(0, 10*MaxSecs, 0), MaxSecs/3600.0)
	near(t, "no headroom known", costTerm(0, 0, 0), 0)
	// The headroom price rises as the use nears the threshold, and is capped there.
	prev := -1.0
	for _, use := range []float64{0, 0.25, 0.5, 0.75, 1} {
		p := costTerm(0, 0, use)
		if p <= prev && use > 0 {
			t.Errorf("price at use %.2f is %.4f, not above %.4f", use, p, prev)
		}
		prev = p
	}
	near(t, "price at the threshold", costTerm(0, 0, 1), HeadroomPrice)
	near(t, "price past the threshold", costTerm(0, 0, 3), HeadroomPrice)
	near(t, "price below zero", costTerm(0, 0, -1), 0)
}

// tight is a brain with a long record, so that a draw lands within a few
// hundredths of its mean: pass of every 100 tries.
func tight(brain string, pass int) []outcome.Line {
	return append(many(brain, outcome.OK, pass*10), many(brain, outcome.Fail, (100-pass)*10)...)
}

func TestHeadroomPriceMovesTheChoice(t *testing.T) {
	lines := append(tight("sub", 90), tight("other", 90)...)
	cs := cands("sub", "other")
	for rnd := range 20 {
		i := in(cs, lines...)
		i.Rand = rnd
		cs[0].Use = 0.95 // its account is near the threshold
		got, err := Pick(i)
		if err != nil || got.Brain != "other" {
			t.Fatalf("rand %d, sub near its limit: got %+v, %v; want other", rnd, got, err)
		}
	}
	// An unknown headroom is 0: no price, so the brains are even and both win somewhere.
	cs[0].Use = 0
	seen := map[string]bool{}
	for rnd := range 40 {
		i := in(cs, lines...)
		i.Rand = rnd
		got, _ := Pick(i)
		seen[got.Brain] = true
	}
	if !seen["sub"] || !seen["other"] {
		t.Errorf("with no price the even brains should both be drawn, got %v", seen)
	}
}

func TestLocalMarginPrefersLocalWhenClose(t *testing.T) {
	near := append(tight("local", 88), tight("cloud", 90)...)
	local := []Candidate{{Name: "local", Local: true}, {Name: "cloud"}}
	plain := []Candidate{{Name: "local"}, {Name: "cloud"}}

	if got, err := PickMean(in(local, near...)); err != nil || got.Brain != "local" {
		t.Fatalf("close means with local: got %+v, %v; want local", got, err)
	}
	if got, err := PickMean(in(plain, near...)); err != nil || got.Brain != "cloud" {
		t.Fatalf("close means without local flag: got %+v, %v; want cloud", got, err)
	}

	far := append(tight("local", 60), tight("cloud", 90)...)
	if got, err := PickMean(in(local, far...)); err != nil || got.Brain != "cloud" {
		t.Fatalf("wide quality gap: got %+v, %v; want cloud", got, err)
	}
}

func TestStickiness(t *testing.T) {
	// a is at 0.80, b at 0.92: b is better by less than the margin of 0.15.
	lines := append(tight("a", 80), tight("b", 92)...)
	cs := cands("a", "b")
	for rnd := range 20 {
		i := in(cs, lines...)
		i.Rand, i.Sticky = rnd, "a"
		got, err := Pick(i)
		if err != nil || got.Brain != "a" || got.Why != "sticky" {
			t.Fatalf("rand %d: got %+v, %v; want a, sticky (b leads by less than the margin)", rnd, got, err)
		}
	}
	// Without a sticky brain b wins most draws and says "sampled".
	i := in(cs, lines...)
	i.Rand = 3
	if got, _ := Pick(i); got.Brain != "b" || got.Why != "sampled" {
		t.Errorf("no sticky brain: got %+v, want b, sampled", got)
	}
	// a at 0.50 is more than the margin below b: the task moves.
	lines = append(tight("a", 50), tight("b", 92)...)
	for rnd := range 20 {
		i := in(cs, lines...)
		i.Rand, i.Sticky = rnd, "a"
		got, _ := Pick(i)
		if got.Brain != "b" || got.Why != "sampled" {
			t.Fatalf("rand %d: got %+v; want b, sampled (the lead is past the margin)", rnd, got)
		}
	}
	// A sticky brain that cannot serve now (tried, blocked, down) is ignored.
	i = in(cs, tight("a", 90)...)
	i.Sticky, i.Tried = "a", []string{"a"}
	if got, err := Pick(i); err != nil || got.Brain != "b" || got.Why != "sampled" {
		t.Errorf("tried sticky brain: got %+v, %v", got, err)
	}
	i = in([]Candidate{{Name: "a", Blocked: true}, {Name: "b"}})
	i.Sticky = "a"
	if got, _ := Pick(i); got.Brain != "b" {
		t.Errorf("blocked sticky brain: got %+v", got)
	}
	// A sticky name that is not a candidate is ignored.
	i = in(cands("b"))
	i.Sticky = "gone"
	if got, err := Pick(i); err != nil || got.Brain != "b" {
		t.Errorf("unknown sticky brain: got %+v, %v", got, err)
	}
}

func TestV2PinsAreAbsolute(t *testing.T) {
	roles := map[string]Pin{"chat": {Brain: "pinned", Model: "m1", Effort: "high",
		EffortBy: map[string]string{"best": "low"}, Fallback: []string{"best"}}}
	lines := append(many("pinned", outcome.Fail, 50), tight("best", 99)...)
	i := in(cands("pinned", "best"), lines...)
	i.Roles, i.Sticky = roles, "best"
	for rnd := range 20 {
		i.Rand = rnd
		got, err := Pick(i)
		if want := (Choice{Brain: "pinned", Model: "m1", Effort: "high", Why: "pinned"}); err != nil || got != want {
			t.Fatalf("rand %d: got %+v, %v; want %+v", rnd, got, err, want)
		}
	}
	// When the pin has failed the fallback list takes over, never sampling.
	i.Tried = []string{"pinned"}
	if got, err := Pick(i); err != nil || got.Brain != "best" || got.Why != "fallback" || got.Effort != "low" {
		t.Errorf("fallback: got %+v, %v", got, err)
	}
	// A pin with no list falls to the sampling, at the pin's effort.
	i.Roles = map[string]Pin{"chat": {Brain: "pinned", Effort: "high"}}
	if got, err := Pick(i); err != nil || got.Brain != "best" || got.Why != "sticky" || got.Effort != "high" {
		t.Errorf("failed pin, no list: got %+v, %v", got, err)
	}
	// A pin that is not a brain is still an error.
	i.Roles = map[string]Pin{"chat": {Brain: "typo"}}
	if _, err := Pick(i); err == nil || errors.Is(err, ErrNoBrain) {
		t.Errorf("typo pin: err = %v", err)
	}
}

func TestV2FiltersAndErrors(t *testing.T) {
	vision := Candidate{Name: "eye", Does: []string{"vision"}}
	i := in([]Candidate{{Name: "blind"}, vision}, tight("blind", 99)...)
	i.Need = NeedVision
	if got, err := Pick(i); err != nil || got.Brain != "eye" {
		t.Errorf("need: got %+v, %v", got, err)
	}
	down := o("a", outcome.Down, 0, 0)
	down.Time = now.Add(-10 * time.Second)
	if got, _ := Pick(in(cands("a", "b"), down)); got.Brain != "b" {
		t.Errorf("down brain: got %+v", got)
	}
	if _, err := Pick(in(nil)); !errors.Is(err, ErrNoBrain) {
		t.Errorf("no candidates: %v", err)
	}
}

func TestV2IsDeterministicAndHasNoExploreRule(t *testing.T) {
	lines := append(tight("a", 90), many("b", outcome.OK, 2)...)
	cs := cands("a", "b", "c")
	for rnd := range 30 {
		i := in(cs, lines...)
		i.Rand = rnd
		first, err := Pick(i)
		if err != nil {
			t.Fatal(err)
		}
		for range 5 {
			if got, _ := Pick(i); got != first {
				t.Fatalf("rand %d: %+v, then %+v", rnd, first, got)
			}
		}
		if first.Why != "sampled" {
			t.Fatalf("rand %d: why %q, want sampled (no exploring rule)", rnd, first.Why)
		}
	}
	// A draw does not depend on which other brains are in the turn: only the
	// seed and the brain's own record fix it.
	i := in(cs, lines...)
	i.Rand = 7
	r := map[string]record{"b": recordOf(i, "b")}
	a1 := r["b"].beta().Sample(drawer(i.Rand, Arm{Brain: "b"}))
	a2 := r["b"].beta().Sample(drawer(i.Rand, Arm{Brain: "b"}))
	if a1 != a2 {
		t.Errorf("draws differ: %v, %v", a1, a2)
	}
	if drawer(7, Arm{Brain: "b"}).Float64() == drawer(7, Arm{Brain: "c"}).Float64() {
		t.Error("two brains drew the same number")
	}
}

func TestV2TriesAnUnmeasuredBrainSometimes(t *testing.T) {
	// claude has answered 42 of 42; copilot has never been asked. Over many
	// seeds copilot must be drawn now and then, and claude most of the time.
	lines := many("claude", outcome.OK, 42)
	n := map[string]int{}
	for rnd := range 400 {
		i := in(cands("claude", "copilot"), lines...)
		i.Rand = rnd
		got, _ := Pick(i)
		n[got.Brain]++
	}
	if n["copilot"] == 0 || n["claude"] < 3*n["copilot"] {
		t.Errorf("claude %d, copilot %d: want copilot tried now and then, claude most", n["claude"], n["copilot"])
	}
}

func TestMeansShrinkToTheBrainsAverage(t *testing.T) {
	var lines []outcome.Line
	for _, l := range many("a", outcome.OK, 10) {
		l.Task, l.Cost, l.Secs = "build", 0.1, 10 // the brain's other work: 0.1 $ and 10 s a turn
		lines = append(lines, l)
	}
	for _, l := range many("a", outcome.OK, 2) {
		l.Cost, l.Secs = 1, 40 // this cell: 1 $ and 40 s a turn
		lines = append(lines, l)
	}
	cost, secs := recordOf(in(cands("a"), lines...), "a").means()
	// elsewhere: 1 $ over 10 tries = 0.1 and 10 s; cell: 2 $ and 80 s over 2 tries; (2 + 2*0.1) / (2+2)
	near(t, "cost", cost, 0.55)
	near(t, "secs", secs, (80+2*10.0)/4)
	if c, s := recordOf(in(cands("a")), "a").means(); c != 0 || s != 0 {
		t.Errorf("no outcomes: %v $, %v s; want 0", c, s)
	}
	// With nothing elsewhere the cell's own average stands.
	cost, secs = recordOf(in(cands("a"), lines[10:]...), "a").means()
	near(t, "own cost", cost, 1)
	near(t, "own secs", secs, 40)
}
