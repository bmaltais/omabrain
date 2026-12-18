package route

import (
	"hash/fnv"
	"math"
	"math/rand/v2"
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

// record is what the log says of one brain for the turn: its cell (the turn's
// role and task type) and the rest of its outcomes, which say how the brain
// does elsewhere. The rest leaves the cell out so that a thin cell's few
// tries are not counted twice, once as the prior and once as the data.
type record struct{ cell, rest faded }

// records tallies every brain of the log.
func records(in Input) map[string]record {
	out := map[string]record{}
	later := LaterByTurn(in.Outcomes)
	for _, l := range in.Outcomes {
		if l.Result == outcome.Down || l.Brain == "" {
			continue
		}
		w := math.Exp2(-max(in.Now.Sub(l.Time), 0).Seconds() / HalfLife.Seconds())
		r := out[l.Brain]
		if l.Role == in.Role && l.Task == in.Task {
			r.cell.add(l, w, later)
		} else {
			r.rest.add(l, w, later)
		}
		out[l.Brain] = r
	}
	return out
}

// beta is the posterior of the cell. The rest of the brain's record, under the
// global prior Beta(1,1), gives a mean m; the cell starts from PriorWeight
// pseudo-turns at that mean and adds its own passes and failures. A brain with
// no other record starts from Beta(1,1).
func (r record) beta() Beta {
	m := (r.rest.s + 1) / (r.rest.n + 2)
	return Beta{Alpha: PriorWeight*m + r.cell.s, Beta: PriorWeight*(1-m) + r.cell.n - r.cell.s}
}

// means are the brain's average dollars and seconds a turn: the cell's sums
// shrunk to the average of the rest of the brain's record, like the posterior;
// the cell's own average when the brain has no other record, 0 with no outcomes.
func (r record) means() (cost, secs float64) {
	shrink := func(cell, rest float64) float64 {
		if r.rest.n == 0 {
			return div(cell, r.cell.n)
		}
		return (cell + PriorWeight*rest/r.rest.n) / (r.cell.n + PriorWeight)
	}
	return shrink(r.cell.cost, r.rest.cost), min(shrink(r.cell.secs, r.rest.secs), MaxSecs)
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

// drawer is the random source of one brain's draw in one pick: seeded by the
// pick's random int and the brain's name, so a brain's draw does not depend on
// the other brains of the turn and a pick can be replayed.
func drawer(seed int, brain string) *rand.Rand {
	h := fnv.New64a()
	h.Write([]byte(brain))
	return rand.New(rand.NewPCG(uint64(seed), h.Sum64()))
}

// sample is the rule of v2: one draw from each brain's posterior, less its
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
	recs := records(in)
	best, bestU := -1, math.Inf(-1)
	sticky, stickyU := -1, 0.0
	for i, c := range left {
		r := recs[c.Name]
		dollars, secs := r.means()
		u := draw(r.beta(), drawer(in.Rand, c.Name)) - costTerm(dollars, secs, c.Use)
		if u > bestU || u == bestU && c.Cost < left[best].Cost {
			best, bestU = i, u
		}
		if c.Name == in.Sticky {
			sticky, stickyU = i, u
		}
	}
	if sticky >= 0 && stickyU+StickyMargin >= bestU {
		return Choice{Brain: in.Sticky, Effort: pin.EffortFor(in.Sticky), Why: "sticky"}
	}
	return Choice{Brain: left[best].Name, Effort: pin.EffortFor(left[best].Name), Why: "sampled"}
}
