package replay

import (
	"fmt"
	"math"
	"sort"
	"strings"
)

// regrets reads each role's record from the turns: a brain's arm is the turns
// that asked it first, and its mean is the mean value of those turns. The best
// ranked arm in hindsight sets the bar, and the regret of the log, and of the
// policy, is the gap to it, turn by turn.
func regrets(turns []Turn, minTries int) []RoleRegret {
	by := map[string][]Turn{}
	for _, t := range turns {
		by[t.Role] = append(by[t.Role], t)
	}
	roles := make([]string, 0, len(by))
	for r := range by {
		roles = append(roles, r)
	}
	sort.Strings(roles)
	var out []RoleRegret
	for _, role := range roles {
		out = append(out, roleRegret(role, by[role], minTries))
	}
	return out
}

func roleRegret(role string, turns []Turn, minTries int) RoleRegret {
	type sums struct {
		n       int
		sum, sq float64
	}
	by := map[string]*sums{}
	var names []string
	for _, t := range turns {
		s := by[t.First]
		if s == nil {
			s = &sums{}
			by[t.First] = s
			names = append(names, t.First)
		}
		s.n++
		s.sum += t.Value
		s.sq += t.Value * t.Value
	}
	rr := RoleRegret{Role: role}
	for _, name := range names {
		s := by[name]
		a := Arm{Brain: name, N: s.n, Mean: s.sum / float64(s.n)}
		if s.n > 1 {
			a.vari = max(0, (s.sq-float64(s.n)*a.Mean*a.Mean)/float64(s.n-1))
		}
		if s.n >= minTries {
			rr.Arms = append(rr.Arms, a)
		} else {
			rr.Thin = append(rr.Thin, a)
		}
	}
	sort.SliceStable(rr.Arms, func(i, j int) bool {
		a, b := rr.Arms[i], rr.Arms[j]
		if a.Mean != b.Mean {
			return a.Mean > b.Mean
		}
		return a.N > b.N
	})
	if len(rr.Arms) > 0 {
		rr.Best = rr.Arms[0].Brain
	}
	rr.Verdict, rr.Separated = separate(rr.Arms, minTries)
	for _, t := range turns {
		rr.Logged.add(rr, t.First)
		if !t.PickErr {
			rr.Policy.add(rr, t.Pick)
		}
	}
	return rr
}

// add counts one turn that the brain took: the gap between the best arm and
// the brain's own arm, or an unrated turn when the brain has no ranked arm.
func (g *Regret) add(rr RoleRegret, brain string) {
	for _, a := range rr.Arms {
		if a.Brain == brain {
			g.Total += rr.Arms[0].Mean - a.Mean
			g.Rated++
			return
		}
	}
	g.Unrated++
}

// separate says whether the best ranked brain leads the runner-up by more than
// two standard errors of the difference of their means, and says it in words.
func separate(arms []Arm, minTries int) (string, bool) {
	if len(arms) < 2 {
		who := "none has"
		if len(arms) == 1 {
			who = arms[0].Brain + " alone has"
		}
		return fmt.Sprintf("cannot separate brains: %s %d turns or more in this role", who, minTries), false
	}
	a, b := arms[0], arms[1]
	gap := a.Mean - b.Mean
	se2 := 2 * math.Sqrt(a.vari/float64(a.N)+b.vari/float64(b.N))
	if gap > se2 {
		return fmt.Sprintf("%s beats %s: %.2f against %.2f (%d and %d turns)", a.Brain, b.Brain, a.Mean, b.Mean, a.N, b.N), true
	}
	return fmt.Sprintf("%s (%.2f, %d turns) is not separated from %s (%.2f, %d turns): the gap %.2f is within two standard errors, %.2f",
		a.Brain, a.Mean, a.N, b.Brain, b.Mean, b.N, gap, se2), false
}

// verdict is what the data cannot say, overall: the first lines of the report.
func verdict(r Report, cfg Config) []string {
	var v []string
	ranked := map[string]bool{}
	for _, rr := range r.Regret {
		for _, a := range rr.Arms {
			ranked[a.Brain] = true
		}
	}
	separated := 0
	for _, rr := range r.Regret {
		if rr.Separated {
			separated++
		}
	}
	if separated == 0 {
		var names []string
		for n := range ranked {
			names = append(names, n)
		}
		sort.Strings(names)
		who := "no brain"
		if len(names) > 0 {
			who = strings.Join(names, ", ")
		}
		v = append(v, fmt.Sprintf("The log cannot separate brains: no role has two brains with %d turns or more that differ by more than two standard errors (ranked: %s). Read the numbers as a description of what ran, not as a comparison.", cfg.MinTries, who))
	}
	if !r.Enough {
		v = append(v, fmt.Sprintf("Too few turns matched to judge the policy: %d of %d (at least %d needed). Its value estimate is not worth reading.",
			r.Overall.Matched, r.Overall.Turns, cfg.MinMatched))
	}
	return v
}
