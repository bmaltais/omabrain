package term

import (
	"cmp"
	"fmt"
	"slices"
	"strings"

	"github.com/bmaltais/omabrain/internal/act"
	"github.com/bmaltais/omabrain/internal/look"
)

// whyOrder is the order /cost names how a brain was chosen; any other reason
// (v1's "best score", "exploring") follows, by name.
var whyOrder = []string{"pinned", "sticky", "sampled", "fallback"}

// spend is what the session's brains did, by brain and model: the rounds they
// answered, for /cost. A turn counts for each brain and model that answered a
// round of it, once, and a round counts for the brain that answered it, so a
// fallback inside a turn moves the later rounds to the next brain.
type spend struct {
	by    map[[2]string]*look.CostRow
	chose map[[2]string]map[string]int // how each row's turns were picked
}

// add takes a finished turn's rounds in. A brain is picked once in a turn, so
// the reason on its first round there is how that turn chose it.
func (s *spend) add(rounds []act.Round) {
	seen := map[[2]string]bool{}
	for _, r := range rounds {
		key := [2]string{r.Brain, cmp.Or(r.Model, r.Brain)}
		if s.by == nil {
			s.by, s.chose = map[[2]string]*look.CostRow{}, map[[2]string]map[string]int{}
		}
		row := s.by[key]
		if row == nil {
			row = &look.CostRow{Brain: key[0], Model: key[1]}
			s.by[key], s.chose[key] = row, map[string]int{}
		}
		if !seen[key] {
			seen[key] = true
			row.Turns++
			s.chose[key][r.Why]++
		}
		row.Rounds++
		row.TokensIn += r.TokensIn
		row.TokensOut += r.TokensOut
		row.CostUSD += r.CostUSD
	}
}

// rows is the table, the dearest first, then the busiest, then by name.
func (s *spend) rows() []look.CostRow {
	var out []look.CostRow
	for key, row := range s.by {
		r := *row
		r.Chosen = chosen(s.chose[key])
		out = append(out, r)
	}
	slices.SortFunc(out, func(a, b look.CostRow) int {
		return cmp.Or(cmp.Compare(b.CostUSD, a.CostUSD), cmp.Compare(b.Turns, a.Turns), cmp.Compare(a.Brain, b.Brain), cmp.Compare(a.Model, b.Model))
	})
	return out
}

// chosen is how a row's turns were picked: "pinned 1, sampled 2". A turn with
// no reason is left out.
func chosen(why map[string]int) string {
	rank := func(w string) int {
		if i := slices.Index(whyOrder, w); i >= 0 {
			return i
		}
		return len(whyOrder)
	}
	var names []string
	for w := range why {
		if w != "" {
			names = append(names, w)
		}
	}
	slices.SortFunc(names, func(a, b string) int { return cmp.Or(cmp.Compare(rank(a), rank(b)), cmp.Compare(a, b)) })
	parts := make([]string, len(names))
	for i, w := range names {
		parts[i] = fmt.Sprintf("%s %d", w, why[w])
	}
	return strings.Join(parts, ", ")
}
