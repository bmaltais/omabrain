package route

import (
	"hash/fnv"
	"math"
	"math/rand/v2"
	"sort"
	"time"

	"github.com/bmaltais/omabrain/internal/outcome"
)

// Tuning of router v2 (docs/routing.md, "The starting rule"). Value, cost and
// time share one unit: a whole pass is 1.
const (
	// PriorWeight is how many pseudo-turns the brain's whole record lends to a
	// cell (a role and task type) of its own. A cell with a few tries follows
	// the brain's level; a cell with twenty hardly feels it.
	PriorWeight = 2.0
	// SiblingWeight is how much a line of another model of the same brain
	// counts in an arm's prior, against 1 for a line of the arm itself. A brain
	// says something of its models (one account, one harness) but little: a
	// failing default model must not bury the others.
	SiblingWeight = 0.5
	// HalfLife is the age at which an outcome counts half. Time, not the number
	// of newer turns: a brain's model or account changes with the calendar, and
	// a brain that is rarely asked must not lose its record because others are busy.
	HalfLife = 30 * 24 * time.Hour
	// StickyMargin is how far another brain's draw must beat the brain that
	// answered the task's last request, which holds a warm prompt cache.
	StickyMargin = 0.15
	// HeadroomPrice is what a subscription's last drop costs, in passes: the
	// price at the account's threshold. It grows with the square of the use,
	// so the first half of the limit is nearly free.
	HeadroomPrice = 0.25
	// LocalMargin is how near the best utility a local arm may be and still win.
	// It shifts near ties to local models while clear quality wins still stand.
	LocalMargin = 0.05

	costPerDollar = PointsPerDollar / 100000.0 // v1's score is in points, 100000 to a pass
	costPerSecond = 1000.0 / 36 / 100000       // v1's 1000/36 points a second: 1/3600 of a pass
)

// Beta is a Beta(alpha, beta) belief about a brain's value in one cell.
type Beta struct{ Alpha, Beta float64 }

// Mean is the expected value.
func (b Beta) Mean() float64 { return b.Alpha / (b.Alpha + b.Beta) }

// Sample draws from the distribution, from the ratio of two gamma draws.
func (b Beta) Sample(rng *rand.Rand) float64 {
	x, y := gamma(rng, b.Alpha), gamma(rng, b.Beta)
	if x+y == 0 { // both underflowed: a spiky Beta of tiny shapes
		return b.Mean()
	}
	return x / (x + y)
}

// gamma draws from Gamma(shape, 1) by Marsaglia and Tsang; a shape under 1
// is boosted from shape+1.
func gamma(rng *rand.Rand, shape float64) float64 {
	if shape < 1 {
		return gamma(rng, shape+1) * math.Pow(1-rng.Float64(), 1/shape)
	}
	d := shape - 1.0/3
	c := 1 / math.Sqrt(9*d)
	for {
		x := rng.NormFloat64()
		v := 1 + c*x
		if v <= 0 {
			continue
		}
		v = v * v * v
		u := 1 - rng.Float64()
		if u < 1-0.0331*x*x*x*x || math.Log(u) < 0.5*x*x+d*(1-v+math.Log(v)) {
			return d * v
		}
	}
}

// faded sums outcomes, each weighed by its age (HalfLife).
type faded struct {
	n, s       float64 // tries; and passes, the sum of the values
	secs, cost float64 // sums over the tries
}

// add counts one line at weight w, as stat.add does at weight 1.
func (f *faded) add(l outcome.Line, w float64, later map[string][]outcome.Line) {
	switch l.Result {
	case outcome.Corrected:
		if l.Turn == "" {
			f.s = max(f.s-w, 0)
		}
	case outcome.OK, outcome.Fail:
		f.n += w
		f.s += w * Value(l, later[l.Turn])
		f.secs += w * l.Secs
		f.cost += w * l.Cost
	}
}

// record is what the log says of one arm at one effort for the turn, in
// three levels of evidence, from the nearest: its cell (the arm's own outcomes
// for the turn's role and task type, at the turn's effort); other, the same arm
// and cell at other efforts; and rest, which says how the brain does
// elsewhere: its other cells and, at SiblingWeight, its other arms. Each level
// leaves out the ones nearer it, so that a thin cell's few tries are not
// counted twice, once as the prior and once as the data.
type record struct {
	cell, other, rest faded
	// elsewhere is the arm's own outcomes in other cells: the part of rest that
	// says what this model costs, which a sibling's lines do not.
	elsewhere faded
}

// effortOf is the effort a line or a turn ran at: "" is the brain's default.
func (c Candidate) effortOf(effort string) string {
	if effort == "" {
		return c.Effort
	}
	return effort
}

// armRecords tallies the log for each arm of c at effort, in the order of
// c.Arms(). effort is the turn's, "" for the brain's default.
func armRecords(in Input, c Candidate, effort string, later map[string][]outcome.Line) []record {
	out := make([]record, len(c.Arms()))
	effort = c.effortOf(effort)
	for _, l := range in.Outcomes {
		if l.Result == outcome.Down || l.Brain != c.Name {
			continue
		}
		w := math.Exp2(-max(in.Now.Sub(l.Time), 0).Seconds() / HalfLife.Seconds())
		own, inCell := c.ArmOf(l.Model), l.Role == in.Role && l.Task == in.Task
		atEffort := c.effortOf(l.Effort) == effort
		for k := range out {
			switch {
			case k == own && inCell && atEffort:
				out[k].cell.add(l, w, later)
			case k == own && inCell:
				out[k].other.add(l, w, later)
			case k == own:
				out[k].rest.add(l, w, later)
				out[k].elsewhere.add(l, w, later)
			default: // another model of the brain: weaker evidence
				out[k].rest.add(l, w*SiblingWeight, later)
			}
		}
	}
	return out
}

// beta is the posterior of the arm's cell at the effort. The rest of the
// brain's record, under the global prior Beta(1,1), gives a mean; the arm's
// outcomes at other efforts start from PriorWeight pseudo-turns at it and move
// it; the cell starts from PriorWeight pseudo-turns at that mean and adds its
// own passes and failures. A brain with no other record starts from Beta(1,1).
func (r record) beta() Beta {
	m := (r.rest.s + 1) / (r.rest.n + 2)
	m = (PriorWeight*m + r.other.s) / (PriorWeight + r.other.n)
	return Beta{Alpha: PriorWeight*m + r.cell.s, Beta: PriorWeight*(1-m) + r.cell.n - r.cell.s}
}

// means are the arm's average dollars and seconds a turn: the cell's sums
// shrunk to the average of the arm at other efforts, which is shrunk to the
// average of the rest of the brain's record, like the posterior; a level's own
// average when nothing is above it, 0 with no outcomes.
func (r record) means() (cost, secs float64) {
	return r.dollars(0, false), r.seconds()
}

// seconds is the arm's average seconds a turn, shrunk as means says.
func (r record) seconds() float64 {
	return min(shrunk(func(f faded) float64 { return f.secs }, 0, false, r.rest, r.other, r.cell), MaxSecs)
}

// dollars is the arm's average cost of a turn. With a catalog price (known;
// per turn: the call price times the turn's expected rounds, see armDollars)
// the price is the prior, worth PriorWeight pseudo-calls, and only the arm's
// own outcomes move it: the arm elsewhere, at other efforts, then in its cell.
// A sibling model's calls say nothing of this model's price, which is the
// point of knowing it. With no price the record alone gives it, as means says.
func (r record) dollars(price float64, known bool) float64 {
	cost := func(f faded) float64 { return f.cost }
	if known {
		return shrunk(cost, price, true, r.elsewhere, r.other, r.cell)
	}
	return shrunk(cost, 0, false, r.rest, r.other, r.cell)
}

// shrunk is the average of get over the levels, the widest first: a level's
// own average when nothing is above it (start, when have), else its sum pulled
// to the average above by PriorWeight pseudo-tries.
func shrunk(get func(faded) float64, start float64, have bool, levels ...faded) float64 {
	avg := start
	for _, f := range levels {
		switch {
		case have:
			avg = (get(f) + PriorWeight*avg) / (f.n + PriorWeight)
		case f.n > 0:
			avg, have = get(f)/f.n, true
		}
	}
	return avg
}

func div(a, b float64) float64 {
	if b == 0 {
		return 0
	}
	return a / b
}

// costTerm is what a turn costs in passes: dollars, seconds (up to MaxSecs),
// and the price of the account's headroom at use of its threshold (0 to 1;
// 0 when unknown).
func costTerm(dollars, secs, use float64) float64 {
	use = min(max(use, 0), 1)
	return costPerDollar*dollars + costPerSecond*min(secs, MaxSecs) + HeadroomPrice*use*use
}

// drawer is the random source of one arm's draw in one pick: seeded by the
// pick's random int and the arm's brain and model, so an arm's draw does not
// depend on the other arms of the turn and a pick can be replayed. An arm with
// no model is seeded by its brain's name alone.
func drawer(seed int, a Arm) *rand.Rand {
	h := fnv.New64a()
	h.Write([]byte(a.Brain))
	if a.Model != "" {
		h.Write([]byte("/" + a.Model))
	}
	return rand.New(rand.NewPCG(uint64(seed), h.Sum64()))
}

// sample is the rule of v2: one draw from each arm's posterior, less its
// cost, and the highest utility takes the turn, unless the brain that answered
// the task before it is within StickyMargin of the best.
func sample(in Input, pin Pin, left []Candidate) Choice {
	return utilityRule(Beta.Sample, in, pin, left)
}

// expected is sample with every draw replaced by the posterior's mean: what v2
// would pick if it never explored. The replay tells an exploring try by it.
func expected(in Input, pin Pin, left []Candidate) Choice {
	return utilityRule(func(b Beta, _ *rand.Rand) float64 { return b.Mean() }, in, pin, left)
}

// PickMean is Pick with the draws replaced by the posteriors' means (see expected).
func PickMean(in Input) (Choice, error) { return pick(in, expected) }

func utilityRule(draw func(Beta, *rand.Rand) float64, in Input, pin Pin, left []Candidate) Choice {
	later := LaterByTurn(in.Outcomes)
	rounds := ExpectedRounds(in.Outcomes, in.Role, in.Task, in.Now)
	var best, sticky, local Arm
	var bestCost, localCost float64
	bestU, stickyU, localU, haveSticky, haveLocal := math.Inf(-1), 0.0, 0.0, false, false
	for _, c := range left {
		recs := armRecords(in, c, pin.EffortFor(c.Name), later)
		stickyArm := -1
		if c.Name == in.Sticky {
			stickyArm = c.ArmOf(in.StickyModel)
		}
		for k, a := range c.Arms() {
			r := recs[k]
			dollars, _ := armDollars(r, c, a, rounds)
			u := draw(r.beta(), drawer(in.Rand, a)) - costTerm(dollars, r.seconds(), c.Use)
			if u > bestU || u == bestU && c.Cost < bestCost {
				best, bestU, bestCost = a, u, c.Cost
			}
			if c.Local && (!haveLocal || u > localU || u == localU && c.Cost < localCost) {
				local, localU, localCost, haveLocal = a, u, c.Cost, true
			}
			if k == stickyArm {
				sticky, stickyU, haveSticky = a, u, true
			}
		}
	}
	if haveSticky && stickyU+StickyMargin >= bestU {
		return Choice{Brain: sticky.Brain, Model: sticky.Model, Effort: pin.EffortFor(sticky.Brain), Why: "sticky"}
	}
	if haveLocal && localU+LocalMargin >= bestU {
		return Choice{Brain: local.Brain, Model: local.Model, Effort: pin.EffortFor(local.Brain), Why: "sampled"}
	}
	return Choice{Brain: best.Brain, Model: best.Model, Effort: pin.EffortFor(best.Brain), Why: "sampled"}
}

// armDollars is arm a's expected cost of a turn of the expected rounds: its
// record's average, with the catalog price of a call times rounds as the prior.
// A price is the cost of one call and the log's cost is of a whole turn, so
// the prior must be in the log's unit or an untried arm looks rounds times
// cheaper than a tried one. known says the catalog has a price for the arm.
func armDollars(r record, c Candidate, a Arm, rounds float64) (dollars float64, known bool) {
	price, known := c.price(a)
	return r.dollars(price*rounds, known), known
}

// Priced is an arm with what it is expected to cost a turn.
type Priced struct {
	Arm
	Dollars float64 // the catalog price of the turn's expected calls blended with the arm's own turns
	Known   bool    // the price is in the catalog, or the arm has calls of its own
}

// ByPrice lists every arm of the candidates, the cheapest expected cost first:
// the order a cascade tries them in (the smallest model that can do the work).
// An arm whose price is not known and that has no calls comes last, never
// first as if it were free. A tie keeps the candidates' order. Cost is read at
// the pin's effort for each brain, over the log of the input.
func ByPrice(in Input, pin Pin) []Priced {
	later := LaterByTurn(in.Outcomes)
	rounds := ExpectedRounds(in.Outcomes, in.Role, in.Task, in.Now)
	var out []Priced
	for _, c := range in.Candidates {
		recs := armRecords(in, c, pin.EffortFor(c.Name), later)
		for k, a := range c.Arms() {
			r := recs[k]
			dollars, known := armDollars(r, c, a, rounds)
			own := r.cell.n + r.other.n + r.elsewhere.n
			out = append(out, Priced{Arm: a, Dollars: dollars, Known: known || own > 0})
		}
	}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].Known != out[j].Known {
			return out[i].Known
		}
		return out[i].Dollars < out[j].Dollars
	})
	return out
}
