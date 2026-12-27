// Package route chooses the brain, model, and effort of one turn, tells a
// turn's task type from its text, and grades a finished turn. It is the Go
// port of tmk's `pick` (docs/routing.md). Every function is pure: data in,
// data out, no I/O and no clock. The caller reads the outcome log, the roles
// file, and the time.
package route

import (
	"errors"
	"fmt"
	"math"
	"slices"
	"strings"
	"time"

	"github.com/bmaltais/omabrain/internal/modelfact"
	"github.com/bmaltais/omabrain/internal/outcome"
)

// Needs of a turn's input.
const (
	NeedText   = "text"   // every brain can take text
	NeedVision = "vision" // an image: only a brain that lists "vision" in Does
)

// PrunePercent is the share of its window at which the loop starts to cut a
// brain's record (internal/act): a brain whose window the prompt would pass
// it by is not given the turn.
const PrunePercent = 60

// Tuning of the rule, from tmk's pick.c except PointsPerDollar.
const (
	// DownWindow is how long a brain stays out after a call that did not reach it.
	DownWindow = 60 * time.Second
	// MaxSecs caps the average seconds in a score.
	MaxSecs = 300
	// ExploreEvery: one turn in this many takes the least-tried brain.
	ExploreEvery = 10
	// PointsPerDollar turns a call's cost in dollars into score points. tmk logs
	// cost in thousandths of a relative unit, where 1000 costs one point in
	// 100000. A dollar is about ten of those units, so it costs 10000 points,
	// the way a call's time costs 1000/36 points a second.
	PointsPerDollar = 10000
)

// Candidate is one brain the router may pick. Pick never uses internal/brain (only ParseRoles reads its effort scale);
// the caller builds Candidates from its brains.
type Candidate struct {
	Name    string
	Does    []string // what the brain can take beyond text, such as "vision"
	Cost    float64  // the brain's own price, relative; breaks a tie between equal scores
	Local   bool     // true for a local or paired model; v2 may prefer it when utility is near the best
	Blocked bool     // the caller sets it, for example an account over its threshold
	// Use is how much of its account's threshold the brain's subscription has
	// used, from 0 (or unknown) to 1 (at the threshold). Router v2 prices it.
	Use float64
	// Model is the brain's default model, "" when unknown. Models are the
	// models the router may choose among, each an arm with its own record
	// (docs/routing.md, "Arms"); empty means the default model alone, which
	// takes every line of the brain whatever its model.
	Model  string
	Models []string
	// Only says Models (the default model alone, when it is empty) is a filter,
	// not a list of what the router prefers: the turn named a class or "local"
	// (docs/routing.md, "Classes"), so no pin of a role and no fallback may run
	// the brain on a model outside it.
	Only bool
	// Prices are what a typical call of an arm is expected to cost, in dollars,
	// from the catalog (internal/brain/catalog.toml), by the arm's model: ""
	// for the default model. An arm with no entry has no known price. The
	// router starts from the price until the arm has calls of its own
	// (docs/routing.md, "Prices").
	Prices map[string]float64
	// Effort is the brain's default effort, "" when unknown: an outcome line
	// with no effort ran at it.
	Effort string
	// Window is the brain's context window in tokens, 0 when unknown (never a
	// reason to leave the brain out).
	Window int
}

// Arm is what the router learns about and chooses: one brain on one model.
// A brain's account (headroom, down, blocked) is shared by its arms.
type Arm struct{ Brain, Model string }

// Arms lists the candidate's arms. A candidate with no Models has one arm, the
// default model, named "" in the Choice so the brain runs on its own default.
func (c Candidate) Arms() []Arm {
	if len(c.Models) == 0 {
		return []Arm{{c.Name, ""}}
	}
	out := make([]Arm, len(c.Models))
	for i, m := range c.Models {
		out[i] = Arm{c.Name, m}
	}
	return out
}

// allows says whether a pin may name model on c: any model, unless the arms are
// a filter (Only), and then one of them. "" names none and is always allowed.
func (c Candidate) allows(model string) bool {
	if !c.Only || model == "" {
		return true
	}
	if len(c.Models) == 0 {
		return model == c.Model
	}
	return slices.Contains(c.Models, model)
}

// price is the catalog price of arm a of the candidate, false when unknown.
func (c Candidate) price(a Arm) (float64, bool) {
	p, ok := c.Prices[a.Model]
	return p, ok
}

// ArmOf is the index in arms of the arm a line's model (or a sticky model)
// belongs to, -1 when none. With one arm that arm takes every model. "" is the
// default model. A CLI may name a model by its long id ("claude-sonnet-5-5"
// for the arm "sonnet"), so after an exact match the arm whose name is a
// dash-bounded part of the model, the longest, takes it.
func (c Candidate) ArmOf(model string) int {
	if len(c.Models) <= 1 {
		return 0
	}
	if model == "" {
		model = c.Model
	}
	return MatchModel(c.Models, model)
}

// MatchModel is the index of the name in names that model belongs to, -1 when
// none: an exact name, else the longest name that is a dash-bounded part of
// the model ("claude-sonnet-5-5" is "sonnet"). The router uses it for the arms
// of a brain, and the replay for the catalog's entries.
func MatchModel(names []string, model string) int {
	best := -1
	for i, a := range names {
		switch {
		case a == model:
			return i
		case model != "" && a != "" && (strings.HasPrefix(model, a+"-") || strings.HasSuffix(model, "-"+a) || strings.Contains(model, "-"+a+"-")):
			if best < 0 || len(a) > len(names[best]) {
				best = i
			}
		}
	}
	return best
}

// Pin is what a role fixes. An empty field, or "-" in roles.toml, is left to the router.
type Pin struct {
	Brain, Model, Effort string
	// EffortBy pins an effort for one brain, by its name; Effort is the
	// default for every other brain. An effort that suits claude makes a
	// local model think for minutes.
	EffortBy map[string]string
	// Fallback is the ordered list of brains that take the turn when Brain
	// fails or cannot serve, and no others. nil means the key is absent (the
	// router scores the rest); an empty non-nil list means no brain may take
	// over. Each takes its own EffortFor and its own default model.
	Fallback []string
}

// EffortFor is the effort the pin sets for brain: its own entry in EffortBy,
// else Effort. "" leaves the effort to the brain.
func (p Pin) EffortFor(brain string) string {
	if e, ok := p.EffortBy[brain]; ok {
		return e
	}
	return p.Effort
}

// Input is everything one pick depends on.
type Input struct {
	Role       string
	Task       string // a Task from Classify
	Need       string // NeedText (or empty) or NeedVision
	Candidates []Candidate
	Outcomes   []outcome.Line // recent lines of the log, any order
	Now        time.Time
	Rand       int      // a random int; the caller supplies it so a pick can be replayed
	Tried      []string // brains already tried this turn
	Roles      map[string]Pin
	// Sticky is the brain that answered the task's previous request and did
	// not fail it, "" when there is none (a new task, or a failed answer).
	// Router v2 keeps it unless another brain's draw beats it by StickyMargin.
	Sticky string
	// StickyModel is the model that answered it ("" is the brain's default);
	// with Sticky it names the arm that keeps the turn.
	StickyModel string
	// Prompt is the estimated size in tokens of what the turn sends: the
	// system text and the record (modelfact.EstimateTokens), 0 when unknown. A
	// brain whose window would put it past PrunePercent of it is left out
	// while another can take the turn.
	Prompt int
}

// Choice is the router's answer. Model and Effort are empty when nothing pins
// them: the brain's own default.
type Choice struct {
	Brain, Model, Effort string
	Why                  string // v2: "pinned", "fallback", "sticky" or "sampled" (v1: "best score" or "exploring"): for the status line and the log; the turn checks "pinned" and "fallback"
}

// ErrNoBrain is wrapped by the error Pick returns when no brain is left.
var ErrNoBrain = errors.New("no brain left to take the turn")

// Pick chooses the brain for one turn by router v2 (docs/routing.md, "The
// starting rule"): the pins and filters of pick, then Thompson sampling
// (thompson.go). It returns an error that says why when nothing is left.
func Pick(in Input) (Choice, error) { return pick(in, sample) }

// PickV1 is the router before v2: the fixed score with one turn in ten
// exploring (tmk's pick). The live router does not use it. It stays as the
// baseline `omabrain replay --policy v1` judges v2 against.
func PickV1(in Input) (Choice, error) { return pick(in, scored) }

// rule chooses among the brains that are left once the pins and filters have
// run, with the turn's pin (for its effort).
type rule func(in Input, pin Pin, left []Candidate) Choice

// pick is the part of the routing that both versions share, before the rule
// chooses.
//
// A role's pin wins over the scoring and a brain being down. It yields to a
// brain already tried this turn (so a failed pin falls back to the next brain,
// asked at the effort the pin sets for that brain, not the failed one's), to a
// blocked brain, and to one that cannot take the turn's input. A pin that names a brain that is not a
// candidate is an error, so a typo in roles.toml is not silently routed
// around, unless the role lists fallbacks: then the list takes the turn.
func pick(in Input, choose rule) (Choice, error) {
	tried := set(in.Tried)
	pin := in.Roles[in.Role]
	byName := map[string]Candidate{}
	for _, c := range in.Candidates {
		byName[c.Name] = c
	}

	if pin.Brain != "" {
		c, ok := byName[pin.Brain]
		if !ok {
			if pin.Fallback != nil { // the pin cannot serve here: the list decides
				return pickFallback(in, pin, byName, tried, choose)
			}
			note := ""
			if hint := modelfact.RetiredHint(pin.Brain); hint != "" {
				note = ": " + hint
			}
			return Choice{}, fmt.Errorf("role %q pins brain %q, which is not available%s", in.Role, pin.Brain, note)
		}
		if !tried[c.Name] && !c.Blocked && canTake(c, in.Need) {
			model := pin.Model
			if !c.allows(model) { // the turn's class holds the pin to its arms
				model = ""
			}
			if model == "" && len(c.Models) > 1 { // a brain alone: the router picks among its arms
				ch := choose(in, pin, []Candidate{c})
				ch.Why = "pinned"
				return ch, nil
			}
			return Choice{Brain: c.Name, Model: model, Effort: pin.EffortFor(c.Name), Why: "pinned"}, nil
		}
		if pin.Fallback != nil {
			return pickFallback(in, pin, byName, tried, choose)
		}
	}

	down := DownBrains(in.Outcomes, in.Now)
	var left []Candidate
	var lacksNeed, blocked, wasTried, wasDown int
	for _, c := range in.Candidates {
		switch {
		case !canTake(c, in.Need):
			lacksNeed++
		case c.Blocked:
			blocked++
		case tried[c.Name]:
			wasTried++
		case down[c.Name]:
			wasDown++
		default:
			left = append(left, c)
		}
	}
	if len(left) == 0 {
		return Choice{}, fmt.Errorf("%w: %d candidates (%s)", ErrNoBrain, len(in.Candidates),
			dropped(lacksNeed, in.Need, blocked, wasTried, wasDown))
	}

	ch := choose(in, pin, fitting(left, in.Prompt))
	if c, ok := byName[pin.Brain]; ok && (c.Blocked || !canTake(c, in.Need)) { // a pin that cannot take the turn: the router took it, and says so
		ch.Why = "fallback"
	}
	return ch, nil
}

// fitting keeps the brains whose context window holds the prompt below
// PrunePercent of it (an unknown window holds anything). When none does, it
// keeps the brains of the largest window, which will prune the most gently.
func fitting(left []Candidate, prompt int) []Candidate {
	if prompt <= 0 {
		return left
	}
	var fits []Candidate
	widest := 0
	for _, c := range left {
		if c.Window <= 0 || prompt*100 <= c.Window*PrunePercent {
			fits = append(fits, c)
		}
		widest = max(widest, c.Window)
	}
	if len(fits) > 0 {
		return fits
	}
	for _, c := range left {
		if c.Window == widest {
			fits = append(fits, c)
		}
	}
	return fits
}

// scored is the rule of v1: the best score, or the least tried one turn in ten.
func scored(in Input, pin Pin, left []Candidate) Choice {
	explore := in.Rand%ExploreEvery == 0
	best, bestStat := left[0], tally(in, left[0].Name)
	for _, c := range left[1:] {
		st := tally(in, c.Name)
		if better(st, c, bestStat, best, explore) {
			best, bestStat = c, st
		}
	}
	why := "best score"
	if explore {
		why = "exploring"
	}
	return Choice{Brain: best.Name, Effort: pin.EffortFor(best.Name), Why: why}
}

// pickFallback takes the first brain of the role's fallback list that can take
// the turn, in order and no other, once the pinned brain has failed or is
// blocked. The brain gets its own effort and its default model: a model name of
// the pin means nothing to another brain. A brain whose arms are a filter
// (Candidate.Only) and leave out its default model draws among its arms. A list that is spent is an error that
// wraps ErrNoBrain and names what each brain did.
func pickFallback(in Input, pin Pin, byName map[string]Candidate, tried map[string]bool, choose rule) (Choice, error) {
	state := func(name string) string {
		c, ok := byName[name]
		switch {
		case !ok:
			return "not a brain here"
		case tried[name]:
			return "tried"
		case c.Blocked:
			return "blocked"
		case !canTake(c, in.Need):
			return "cannot do " + in.Need
		}
		return ""
	}
	names := append([]string{pin.Brain}, pin.Fallback...)
	seen := map[string]bool{}
	var states []string
	for i, name := range names {
		if seen[name] {
			continue
		}
		seen[name] = true
		if st := state(name); st != "" {
			states = append(states, name+" "+st)
		} else if i > 0 {
			ch := Choice{Brain: name, Effort: pin.EffortFor(name), Why: "fallback"}
			if c := byName[name]; c.Only && len(c.Models) > 1 && !slices.Contains(c.Models, c.Model) {
				ch.Model = choose(in, pin, []Candidate{c}).Model // the default model is outside the class: the router draws among the arms
			}
			return ch, nil
		}
	}
	return Choice{}, fmt.Errorf("%w: the fallback list of role %q is spent (%s)", ErrNoBrain, in.Role, strings.Join(states, ", "))
}

// better reports whether candidate a beats candidate b. In an exploring turn
// the fewer tries win. Otherwise the higher score wins. On a tie the one with
// fewer tries wins (an unmeasured brain beats one that has only failed for
// nothing), then the cheaper, and then the earlier in the candidates' order,
// which the caller sets.
func better(a stat, ac Candidate, b stat, bc Candidate, explore bool) bool {
	if !explore && a.score() != b.score() {
		return a.score() > b.score()
	}
	if a.tries != b.tries {
		return a.tries < b.tries
	}
	return ac.Cost < bc.Cost
}

func canTake(c Candidate, need string) bool {
	if need == "" || need == NeedText {
		return true
	}
	for _, d := range c.Does {
		if d == need {
			return true
		}
	}
	return false
}

func dropped(lacksNeed int, need string, blocked, tried, down int) string {
	var parts []string
	for _, p := range []struct {
		n    int
		what string
	}{{lacksNeed, "cannot do " + need}, {blocked, "blocked"}, {tried, "already tried"}, {down, "down in the last 60 s"}} {
		if p.n > 0 {
			parts = append(parts, fmt.Sprintf("%d %s", p.n, p.what))
		}
	}
	if len(parts) == 0 {
		return "none given"
	}
	return strings.Join(parts, ", ")
}

func set(names []string) map[string]bool {
	m := make(map[string]bool, len(names))
	for _, n := range names {
		m[n] = true
	}
	return m
}

// DownBrains is the set of brains whose latest outcome is a "down" within
// DownWindow of now. tmk drops a brain for any down line in the window; a later
// answer from the same brain shows it is back, so it ends the window early.
func DownBrains(lines []outcome.Line, now time.Time) map[string]bool {
	latest := map[string]outcome.Line{}
	for _, l := range lines {
		if l.Result == outcome.Corrected || l.Result == outcome.Later {
			continue // says nothing of whether the brain was reachable
		}
		if cur, ok := latest[l.Brain]; !ok || l.Time.After(cur.Time) {
			latest[l.Brain] = l
		}
	}
	down := map[string]bool{}
	for name, l := range latest {
		if l.Result == outcome.Down && now.Sub(l.Time) <= DownWindow {
			down[name] = true
		}
	}
	return down
}

// stat is what the log says of one brain.
type stat struct {
	tries      int
	passes     float64 // the sum of the lines' values (Value); a legacy correction takes 1 off
	secs, cost float64 // sums over the tries
}

func (s stat) score() float64 {
	if s.tries == 0 {
		return 0
	}
	passes := max(s.passes, 0)
	t := float64(s.tries)
	secs := min(s.secs/t, MaxSecs)
	return 100000*passes/(t+2) - PointsPerDollar*s.cost/t - secs*1000/36
}

// tally counts a brain's outcomes for the turn's role and task, or all of its
// outcomes when it has none for them. A "down" line is neither a try nor a
// pass: the call never reached the brain. A pass is worth its Value, so later
// evidence about its turn moves it. A line that says something of an earlier
// turn is not a try, and a "corrected" line with no turn (from before turn
// ids) takes a whole pass back.
func tally(in Input, brain string) stat {
	var specific, all stat
	later := LaterByTurn(in.Outcomes)
	for _, l := range in.Outcomes {
		if l.Brain != brain || l.Result == outcome.Down {
			continue
		}
		all.add(l, later)
		if l.Role == in.Role && l.Task == in.Task {
			specific.add(l, later)
		}
	}
	if specific.tries > 0 {
		return specific
	}
	return all
}

// add counts one line: an ok is a try and a pass of its Value, a fail is a try,
// a corrected line with no turn takes a pass back, and a down, a later line
// and a corrected line with a turn are nothing of their own.
func (s *stat) add(l outcome.Line, later map[string][]outcome.Line) {
	switch l.Result {
	case outcome.Corrected:
		if l.Turn == "" {
			s.passes--
		}
	case outcome.OK, outcome.Fail:
		s.passes += Value(l, later[l.Turn])
		s.tries++
		s.secs += l.Secs
		s.cost += l.Cost
	}
}

// Record is a brain's passes and tries over all the lines it has, counted as
// the router counts them (a pass that later evidence halved counts a half,
// rounded to the nearest whole pass). The list of brains shows it.
func Record(lines []outcome.Line, brain string) (passes, tries int) {
	var s stat
	later := LaterByTurn(lines)
	for _, l := range lines {
		if l.Brain == brain {
			s.add(l, later)
		}
	}
	return int(math.Round(max(s.passes, 0))), s.tries
}
