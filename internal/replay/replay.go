// Package replay judges a router by the outcome log (roadmap 2.2): what the
// log says of each brain, and what a policy would have done, turn by turn, on
// the log as it stood before that turn. Every function is pure: lines in, a
// Report out, no I/O and no clock. The caller reads the log and prints the
// Report (Format).
//
// Three limits shape what it claims. The log records the brain that ran, not
// why it was picked (before router v2; from then on a line says why), so
// exploring tries are inferred. The log holds the
// outcome of the brain that ran only, so a policy's value is estimated on the
// turns where it would have chosen that same brain (rejection sampling), and
// says how many matched. And a log that is nearly all one brain cannot rank
// brains, so Run says that instead of printing a confident ranking.
package replay

import (
	"math"
	"math/rand/v2"
	"slices"
	"sort"
	"time"

	"github.com/bmaltais/omabrain/internal/outcome"
	"github.com/bmaltais/omabrain/internal/route"
)

// Defaults of Config.
const (
	// MinTries is how many turns a brain needs in a role before the replay
	// ranks it.
	MinTries = 5
	// MinMatched is how many matched turns a policy needs before its estimate
	// is worth reading.
	MinMatched = 10
)

// Config sets one replay.
type Config struct {
	Policy     Policy               // the router to judge; nil is route.Pick
	PolicyName string               // for the report
	Roles      map[string]route.Pin // the pins in force (roles.toml); nil is none
	Seed       uint64               // seeds the random int of each pick, so a run repeats
	Window     int                  // lines of the log the policy sees; 0 is all of them
	MinTries   int                  // 0 is the package's MinTries
	MinMatched int                  // 0 is the package's MinMatched
	// Prices gives the catalog price of a brain on a model as the log names it,
	// in dollars a typical call; false when the catalog has none. nil knows none.
	Prices func(brain, model string) (float64, bool)
}

// Turn is one turn of the log: the lines that share its id, graded by the line
// that finished it.
type Turn struct {
	ID, Role, Task string
	Index          int // the line where the turn first shows
	At             time.Time
	First, Last    string  // the brain asked first, and the brain that finished the turn
	Why            string  // why the router picked First, as the line says; "" on a line from before v2
	Value          float64 // the finishing line's grade once the later evidence is known
	Cost, Secs     float64 // of every brain's calls in the turn
	Switches       int     // brains tried after the first

	Pick     string // what the policy chose, when it chose
	PickErr  bool   // the policy found no brain
	Explored bool   // the router would not have picked First if it never explored
}

// Group is the turns of one role or task type, or all of them.
type Group struct {
	Key                string
	Turns              int
	Value, Cost, Secs  float64
	Switches           float64
	Explored           int // inferred: the log does not record why a brain was picked
	ExploredFailed     int // of those, the turns whose value was 0
	ExploredFailedCost float64
	Matched, Errors    int // turns where the policy chose the logged brain; turns where it chose none
	MatchedValue       float64
	MatchedCost        float64
}

func (g Group) MeanValue() float64 { return div(g.Value, float64(g.Turns)) }

// CostPerValue is the dollars spent for each whole pass: cost over the sum of
// the values. NaN when nothing passed.
func (g Group) CostPerValue() float64 {
	if g.Value == 0 {
		return math.NaN()
	}
	return g.Cost / g.Value
}
func (g Group) SwitchesPerTurn() float64 { return div(g.Switches, float64(g.Turns)) }
func (g Group) MatchedMean() float64     { return div(g.MatchedValue, float64(g.Matched)) }
func (g Group) Agreement() float64       { return div(float64(g.Matched), float64(g.Turns)) }

func div(a, b float64) float64 {
	if b == 0 {
		return 0
	}
	return a / b
}

// BrainStat is what the log says of one brain, line by line as the router
// counts them: every ok or fail line is a try, a fallback's failed try too.
type BrainStat struct {
	Brain             string
	Tries, Downs      int
	Value, Cost, Secs float64
}

func (b BrainStat) MeanValue() float64 { return div(b.Value, float64(b.Tries)) }
func (b BrainStat) MeanCost() float64  { return div(b.Cost, float64(b.Tries)) }
func (b BrainStat) MeanSecs() float64  { return div(b.Secs, float64(b.Tries)) }

// ArmStat is what the log says of one arm, a brain on one model, line by line
// as BrainStat counts them, with the catalog's price of the arm.
type ArmStat struct {
	Brain, Model      string // Model is "" for a line that names none
	Tries, Downs      int
	Value, Cost, Secs float64
	Price             float64 // the catalog's price of a call, not of a turn
	HasPrice          bool
}

// PricePerTurn is the catalog's price of a turn on the arm: a call's price
// times rounds, the rounds a turn is expected to take. The log's costs are of
// a turn, so this is the price to set against MeanCost.
func (a ArmStat) PricePerTurn(rounds float64) float64 { return a.Price * rounds }

func (a ArmStat) MeanValue() float64 { return div(a.Value, float64(a.Tries)) }
func (a ArmStat) MeanCost() float64  { return div(a.Cost, float64(a.Tries)) }

// Arm is a brain's record in one role, over the turns that asked it first.
type Arm struct {
	Brain string
	N     int
	Mean  float64
	vari  float64 // sample variance
}

// Regret is the shortfall against the role's best brain in hindsight, summed
// over the turns whose brain was ranked: the best mean value minus the mean
// value of the brain that took the turn.
type Regret struct {
	Total   float64
	Rated   int // turns counted
	Unrated int // turns whose brain had too few turns in the role to be ranked
}

func (r Regret) PerTurn() float64 { return div(r.Total, float64(r.Rated)) }

// RoleRegret is the hindsight view of one role.
type RoleRegret struct {
	Role      string
	Arms      []Arm  // the brains that have MinTries turns, best first
	Thin      []Arm  // the brains that have fewer: not ranked
	Best      string // "" when no brain is ranked
	Separated bool   // the best brain's lead over the runner-up is more than two standard errors
	Verdict   string // in words: what the data can say
	Logged    Regret // of the brains the log chose
	Policy    Regret // of the brains the policy chose
}

// Arm is the record of brain in the role, ranked or not; zero when it has none.
func (r RoleRegret) Arm(brain string) Arm {
	for _, a := range slices.Concat(r.Arms, r.Thin) {
		if a.Brain == brain {
			return a
		}
	}
	return Arm{}
}

// Report is everything one replay found.
type Report struct {
	Policy               string
	Lines                int
	Ungraded             int // turns no brain finished: only down lines
	Overall              Group
	Roles, Tasks         []Group
	Brains               []BrainStat
	Arms                 []ArmStat // the log by brain and model, the most tried first
	Rounds               float64   // the mean rounds of a turn in the log (route.LogRounds): the factor from a call's price to a turn's
	Regret               []RoleRegret
	Why                  map[string]int // the turns by why their first brain was picked, for the lines that say it
	NoWhy                int            // the turns whose first line says nothing of why (from before v2)
	Enough               bool           // the policy matched MinMatched turns or more
	Verdict              []string       // what the data cannot say, in words
	MinTries, MinMatched int
	Turns                []Turn
}

// Brain is the stat of one brain, or nil.
func (r Report) Brain(name string) *BrainStat {
	for i := range r.Brains {
		if r.Brains[i].Brain == name {
			return &r.Brains[i]
		}
	}
	return nil
}

// Run replays the log: it groups the lines into turns, asks the policy for
// each turn's first brain on the log as it stood before the turn, and reports.
// lines are in the order of the file.
func Run(lines []outcome.Line, cfg Config) Report {
	if cfg.Policy == nil {
		cfg.Policy = route.Pick
	}
	cfg.MinTries = cmpOr(cfg.MinTries, MinTries)
	cfg.MinMatched = cmpOr(cfg.MinMatched, MinMatched)
	later := route.LaterByTurn(lines)
	turns, ungraded := buildTurns(lines, later)
	choose(lines, turns, cfg)

	r := Report{Policy: cfg.PolicyName, Lines: len(lines), Ungraded: ungraded, Turns: turns,
		MinTries: cfg.MinTries, MinMatched: cfg.MinMatched}
	r.Overall = group("all", turns)
	r.Why = map[string]int{}
	for _, t := range turns {
		if t.Why == "" {
			r.NoWhy++
		} else {
			r.Why[t.Why]++
		}
	}
	r.Roles = groups(turns, func(t Turn) string { return t.Role })
	r.Tasks = groups(turns, func(t Turn) string { return t.Task })
	r.Brains = brainStats(lines, later)
	r.Arms = armStats(lines, later, cfg.Prices)
	r.Rounds = route.LogRounds(lines, lastTime(lines))
	r.Regret = regrets(turns, cfg.MinTries)
	r.Enough = r.Overall.Matched >= cfg.MinMatched
	r.Verdict = verdict(r, cfg)
	return r
}

func cmpOr(v, def int) int {
	if v == 0 {
		return def
	}
	return v
}

// buildTurns groups the graded lines by turn id, in the order the turns first
// show. A turn is graded by its last ok or fail line: a brain that failed
// before it wrote a fail or down line of its own under the same id. A line
// from before turn ids is a turn of its own. A turn that only has down lines
// was not finished, and is counted apart.
func buildTurns(lines []outcome.Line, later map[string][]outcome.Line) ([]Turn, int) {
	type acc struct {
		Turn
		fin      *outcome.Line
		attempts int
	}
	var order []*acc
	byID := map[string]*acc{}
	for i := range lines {
		l := &lines[i]
		if l.Result != outcome.OK && l.Result != outcome.Fail && l.Result != outcome.Down {
			continue
		}
		var a *acc
		if l.Turn != "" {
			a = byID[l.Turn]
		}
		if a == nil {
			if l.Turn == "" && l.Result == outcome.Down {
				continue // a down line of its own says nothing of a turn
			}
			a = &acc{Turn: Turn{ID: l.Turn, Role: l.Role, Task: l.Task, Index: i, At: l.Time, First: l.Brain, Why: l.Why}}
			order = append(order, a)
			if l.Turn != "" {
				byID[l.Turn] = a
			}
		}
		a.attempts++
		a.Cost += l.Cost
		a.Secs += l.Secs
		if l.Result != outcome.Down {
			a.fin = l
		}
	}
	var turns []Turn
	ungraded := 0
	for _, a := range order {
		if a.fin == nil {
			ungraded++
			continue
		}
		a.Last = a.fin.Brain
		a.Value = route.Value(*a.fin, later[a.fin.Turn])
		a.Switches = a.attempts - 1
		turns = append(turns, a.Turn)
	}
	return turns, ungraded
}

// choose asks the policy, and the greedy rule, for the first brain of each
// turn, on the lines before the turn's first line (at most cfg.Window of them).
// The candidates are the brains the log has shown by then. The seed draws one
// random int for each turn, whatever the policy does with it.
func choose(lines []outcome.Line, turns []Turn, cfg Config) {
	rng := rand.New(rand.NewPCG(cfg.Seed, cfg.Seed))
	var cands []route.Candidate
	idx := map[string]int{}
	var n []int
	var cost []float64
	seen := 0 // lines [0,seen) are in cands
	for i := range turns {
		t := &turns[i]
		for ; seen < t.Index; seen++ { // the cost of a brain is its mean over the log so far
			l := lines[seen]
			if l.Brain == "" {
				continue
			}
			j, ok := idx[l.Brain]
			if !ok {
				j = len(cands)
				idx[l.Brain] = j
				cands = append(cands, route.Candidate{Name: l.Brain})
				n, cost = append(n, 0), append(cost, 0)
			}
			if c := &cands[j]; !slices.Contains(c.Models, l.Model) { // the models the log has shown a brain on are its arms
				c.Models = append(c.Models, l.Model)
			}
			if l.Result == outcome.OK || l.Result == outcome.Fail {
				n[j]++
				cost[j] += l.Cost
				cands[j].Cost = cost[j] / float64(n[j])
			}
		}
		visible := slices.Clone(cands)
		for i := range visible {
			if len(visible[i].Models) < 2 {
				visible[i].Models = nil // one model is the brain alone
			}
		}
		if _, ok := idx[t.First]; !ok { // the brain of this turn is a candidate from its first turn
			visible = append(visible, route.Candidate{Name: t.First})
		}
		from := 0
		if cfg.Window > 0 {
			from = max(0, t.Index-cfg.Window)
		}
		in := route.Input{Role: t.Role, Task: t.Task, Need: route.NeedText, Candidates: visible,
			Outcomes: lines[from:t.Index], Now: t.At, Rand: rng.IntN(1 << 30), Roles: cfg.Roles}
		if c, err := cfg.Policy(in); err != nil {
			t.PickErr = true
		} else {
			t.Pick = c.Brain
		}
		t.Explored = explored(in, *t)
	}
}

// explored tells whether the turn's first brain was an exploring try. A line
// that says why is exact about everything but a draw: a pin, a fallback and a
// sticky task are not exploring, and a sampled turn explored when the
// posterior means (route.PickMean) would have asked another brain. A line from
// before v2 says nothing, so v1's greedy pick is the guess.
func explored(in route.Input, t Turn) bool {
	pick := Greedy
	switch t.Why {
	case "":
	case "sampled":
		pick = route.PickMean
	default:
		return false
	}
	c, err := pick(in)
	return err == nil && c.Brain != t.First
}

func group(key string, turns []Turn) Group {
	g := Group{Key: key}
	for _, t := range turns {
		g.Turns++
		g.Value += t.Value
		g.Cost += t.Cost
		g.Secs += t.Secs
		g.Switches += float64(t.Switches)
		if t.Explored {
			g.Explored++
			if t.Value == 0 {
				g.ExploredFailed++
				g.ExploredFailedCost += t.Cost
			}
		}
		switch {
		case t.PickErr:
			g.Errors++
		case t.Pick == t.First:
			g.Matched++
			g.MatchedValue += t.Value
			g.MatchedCost += t.Cost
		}
	}
	return g
}

func groups(turns []Turn, key func(Turn) string) []Group {
	by := map[string][]Turn{}
	for _, t := range turns {
		by[key(t)] = append(by[key(t)], t)
	}
	var out []Group
	for k, ts := range by {
		out = append(out, group(k, ts))
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Key < out[j].Key })
	return out
}

// brainStats counts each brain's lines the way the router does: an ok or a
// fail line is a try, worth its Value once the later evidence is known, and a
// down line is only counted.
func brainStats(lines []outcome.Line, later map[string][]outcome.Line) []BrainStat {
	var out []BrainStat
	idx := map[string]int{}
	for _, l := range lines {
		if l.Result != outcome.OK && l.Result != outcome.Fail && l.Result != outcome.Down {
			continue
		}
		j, ok := idx[l.Brain]
		if !ok {
			j = len(out)
			idx[l.Brain] = j
			out = append(out, BrainStat{Brain: l.Brain})
		}
		b := &out[j]
		if l.Result == outcome.Down {
			b.Downs++
			continue
		}
		b.Tries++
		b.Value += route.Value(l, later[l.Turn])
		b.Cost += l.Cost
		b.Secs += l.Secs
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].Tries > out[j].Tries })
	return out
}

// lastTime is the time of the newest line, the "now" of a log read after the
// fact, so that a replay of one log gives one answer.
func lastTime(lines []outcome.Line) time.Time {
	var t time.Time
	for _, l := range lines {
		if l.Time.After(t) {
			t = l.Time
		}
	}
	return t
}

// armStats counts each arm's lines as brainStats counts a brain's, by the
// model the line names, and looks up the catalog's price of each.
func armStats(lines []outcome.Line, later map[string][]outcome.Line, prices func(brain, model string) (float64, bool)) []ArmStat {
	var out []ArmStat
	idx := map[[2]string]int{}
	for _, l := range lines {
		if l.Result != outcome.OK && l.Result != outcome.Fail && l.Result != outcome.Down {
			continue
		}
		key := [2]string{l.Brain, l.Model}
		j, ok := idx[key]
		if !ok {
			j = len(out)
			idx[key] = j
			a := ArmStat{Brain: l.Brain, Model: l.Model}
			if prices != nil {
				a.Price, a.HasPrice = prices(l.Brain, l.Model)
			}
			out = append(out, a)
		}
		a := &out[j]
		if l.Result == outcome.Down {
			a.Downs++
			continue
		}
		a.Tries++
		a.Value += route.Value(l, later[l.Turn])
		a.Cost += l.Cost
		a.Secs += l.Secs
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].Tries > out[j].Tries })
	return out
}
