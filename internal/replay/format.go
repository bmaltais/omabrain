package replay

import (
	"fmt"
	"math"
	"strings"
	"text/tabwriter"
)

// Format is the report as text, for a terminal.
func Format(r Report) string {
	var b strings.Builder
	policy := r.Policy
	if policy == "" {
		policy = "custom"
	}
	fmt.Fprintf(&b, "omabrain replay: policy %s, %d lines, %d turns", policy, r.Lines, r.Overall.Turns)
	if r.Ungraded > 0 {
		fmt.Fprintf(&b, " (%d never finished, left out)", r.Ungraded)
	}
	b.WriteString("\n")
	for _, v := range r.Verdict {
		fmt.Fprintf(&b, "\nNOTE %s\n", v)
	}

	b.WriteString("\nTURNS\n")
	tw := tabwriter.NewWriter(&b, 0, 4, 2, ' ', 0)
	fmt.Fprintln(tw, "  GROUP\tturns\tmean value\tcost/value\tswitches/turn\texplored (failed)\tmatched")
	row := func(g Group) {
		fmt.Fprintf(tw, "  %s\t%d\t%.2f\t%s\t%.2f\t%d (%d)\t%d\n", g.Key, g.Turns, g.MeanValue(), dollars(g.CostPerValue()),
			g.SwitchesPerTurn(), g.Explored, g.ExploredFailed, g.Matched)
	}
	row(withKey("all", r.Overall))
	for _, g := range r.Roles {
		row(withKey("role "+g.Key, g))
	}
	for _, g := range r.Tasks {
		row(withKey("task "+g.Key, g))
	}
	tw.Flush()
	b.WriteString("  cost/value is dollars per whole pass (value-weighted). explored: a sampled turn whose brain the posterior means would not have picked; a turn with no why is a guess by v1's greedy pick.\n")
	b.WriteString("  " + whyLine(r) + "\n")
	if e := r.Overall; e.ExploredFailed > 0 {
		fmt.Fprintf(&b, "  wasted exploration: %d failed tries, %s\n", e.ExploredFailed, dollars(e.ExploredFailedCost))
	}

	b.WriteString("\nBRAIN\n")
	tw = tabwriter.NewWriter(&b, 0, 4, 2, ' ', 0)
	fmt.Fprintln(tw, "  BRAIN\ttries\tdown\tmean value\tmean cost\tmean secs")
	for _, s := range r.Brains {
		fmt.Fprintf(tw, "  %s\t%d\t%d\t%.2f\t%s\t%.1f\n", s.Brain, s.Tries, s.Downs, s.MeanValue(), dollars(s.MeanCost()), s.MeanSecs())
	}
	tw.Flush()

	b.WriteString("\nARM (a brain on one model)\n")
	tw = tabwriter.NewWriter(&b, 0, 4, 2, ' ', 0)
	fmt.Fprintln(tw, "  ARM\ttries\tdown\tmean value\tmean cost/turn\tprice/turn")
	for _, a := range r.Arms {
		name := a.Brain
		if a.Model != "" {
			name += "/" + a.Model
		}
		price := "-"
		if a.HasPrice {
			price = price4(a.PricePerTurn(r.Rounds))
		}
		fmt.Fprintf(tw, "  %s\t%d\t%d\t%.2f\t%s\t%s\n", name, a.Tries, a.Downs, a.MeanValue(), price4(a.MeanCost()), price)
	}
	tw.Flush()
	fmt.Fprintf(&b, "  price/turn is the catalog's price of a call (45,000 tokens in, 1,500 out) times %.1f rounds, a turn's mean in this log (15 when it says none): what a turn on the arm is expected to cost before it has turns. mean cost/turn is what this log measured, over every kind of turn.\n", r.Rounds)

	o := r.Overall
	fmt.Fprintf(&b, "\nPOLICY %s\n", policy)
	fmt.Fprintf(&b, "  matched %d of %d turns (%.0f%% agree with the logged brain), %d with no brain\n",
		o.Matched, o.Turns, 100*o.Agreement(), o.Errors)
	if r.Enough {
		fmt.Fprintf(&b, "  estimated value %.2f on the matched turns, against %.2f on all turns; cost/value %s\n",
			o.MatchedMean(), o.MeanValue(), dollars(div2(o.MatchedCost, o.MatchedValue)))
	} else {
		fmt.Fprintf(&b, "  too few matched turns to judge (need %d): the estimate is left out\n", r.MinMatched)
	}
	b.WriteString("  A turn matches when the policy would have asked the brain the log asked first; only those turns say what the policy would have got.\n")

	b.WriteString("\nREGRET (against the best brain of each role, in hindsight, in value per turn)\n")
	tw = tabwriter.NewWriter(&b, 0, 4, 2, ' ', 0)
	fmt.Fprintln(tw, "  ROLE\tbest\tlogged\tpolicy\tverdict")
	for _, rr := range r.Regret {
		logged, pol := "n/a", "n/a"
		if len(rr.Arms) >= 2 {
			logged = fmt.Sprintf("%.2f (%d turns)", rr.Logged.PerTurn(), rr.Logged.Rated)
			pol = fmt.Sprintf("%.2f (%d turns)", rr.Policy.PerTurn(), rr.Policy.Rated)
			if !rr.Separated {
				logged, pol = logged+" noise", pol+" noise"
			}
		}
		best := rr.Best
		if best == "" {
			best = "-"
		}
		fmt.Fprintf(tw, "  %s\t%s\t%s\t%s\t%s\n", rr.Role, best, logged, pol, rr.Verdict)
	}
	tw.Flush()
	b.WriteString("  Regret counts a turn only when its brain has enough turns in the role to be ranked. Where brains are not separated it is marked noise.\n")
	return b.String()
}

// whyLine counts the turns by why their first brain was picked.
func whyLine(r Report) string {
	var parts []string
	for _, k := range []string{"pinned", "fallback", "sticky", "sampled"} {
		if n := r.Why[k]; n > 0 {
			parts = append(parts, fmt.Sprintf("%s %d", k, n))
		}
	}
	line := "picked by: " + strings.Join(parts, ", ")
	if len(parts) == 0 {
		line = "picked by: no line says why"
	}
	if r.NoWhy > 0 && len(parts) > 0 {
		line += fmt.Sprintf("; %d older turns do not say", r.NoWhy)
	}
	return line + "."
}

func withKey(k string, g Group) Group { g.Key = k; return g }

func dollars(v float64) string {
	if math.IsNaN(v) {
		return "n/a"
	}
	return fmt.Sprintf("$%.3f", v)
}

func div2(cost, value float64) float64 {
	if value == 0 {
		return math.NaN()
	}
	return cost / value
}

// price4 is dollars to four decimals: a catalog price of a
// small model is under a cent, which three decimals would show as zero.
func price4(v float64) string {
	if v == 0 {
		return "$0"
	}
	return fmt.Sprintf("$%.4f", v)
}
