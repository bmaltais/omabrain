package blend

import (
	"cmp"
	"fmt"
	"maps"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/bmaltais/omabrain/internal/brain"
	"github.com/bmaltais/omabrain/internal/discover"
	"github.com/bmaltais/omabrain/internal/outcome"
	"github.com/bmaltais/omabrain/internal/route"
)

// maxHints is how many models the report names that no pairing connects.
const maxHints = 3

// Report is the text of `/brains`: each brain with its kind, source, where it
// runs, whether it is down or blocked now, its passes and tries from the log,
// and its account's headroom when Omarchy reports one.
func (s *Set) Report() string { return s.Parts().String() }

// ReportParts is Report in the parts that a terminal draws each its own way.
type ReportParts struct {
	Table string   // one line for each brain, in columns; empty when there are none
	Arms  string   // one line for each arm (a brain on one model): its class, its catalog price and its record; empty when there are no brains
	Hints []string // the models a pairing leaves out, and how to connect each
	Notes []string // everything else, one line each
}

// String is the report as plain text: the table, the hints, then the notes.
func (r ReportParts) String() string {
	lines := slices.Concat(r.Hints, r.Notes)
	if r.Arms != "" {
		lines = slices.Insert(lines, 0, r.Arms)
	}
	if r.Table != "" {
		lines = slices.Insert(lines, 0, r.Table)
	}
	return strings.Join(lines, "\n")
}

// Parts is Report in its parts.
func (s *Set) Parts() ReportParts {
	snap := s.current()
	now := s.opt.Now()
	lines := s.recent()
	down := route.DownBrains(lines, now)
	rounds := route.LogRounds(lines, now)

	var b strings.Builder
	w := tabwriter.NewWriter(&b, 0, 4, 2, ' ', 0)
	fmt.Fprintln(w, "BRAIN\tKIND\tSOURCE\tWHERE\tSTATE\tPASSED\tHEADROOM")
	for _, spec := range snap.specs {
		where := "remote"
		if spec.Local {
			where = "local"
		}
		state, headroom := brainState(snap, spec, down, now)
		record := "-"
		if passes, tries := route.Record(lines, spec.Name); tries > 0 {
			record = fmt.Sprintf("%d/%d", passes, tries)
		}
		fmt.Fprintf(w, "%s\t%s\t%s\t%s\t%s\t%s\t%s\n", spec.Name, spec.Kind, spec.Source, where, state, record, headroom)
	}
	w.Flush()
	parts := ReportParts{Table: strings.TrimRight(b.String(), "\n"), Arms: armTable(snap, lines, rounds), Hints: hints(snap.unpaired)}
	if len(snap.specs) == 0 {
		parts.Table, parts.Arms = "", ""
		parts.Notes = append(parts.Notes, "no brains: none found and none declared (declare one in brains.toml, or sign in to an agent CLI)")
	}
	if parts.Arms != "" {
		parts.Notes = append(parts.Notes, fmt.Sprintf("PRICE/TURN is the catalog's price of a call times %.0f rounds, the expected rounds of a turn (the log's mean, 15 with no data); MEAN COST/TURN is what the log measured.", rounds))
	}
	if !s.Ready() {
		parts.Notes = append(parts.Notes, "(discovery is still running; found brains appear when it ends)")
	}
	if r := roleLines(snap.roles); r != "" {
		parts.Notes = append(parts.Notes, r)
	}
	for _, e := range snap.config {
		parts.Notes = append(parts.Notes, "config: "+e)
	}
	for _, p := range snap.problems {
		parts.Notes = append(parts.Notes, "not found: "+p)
	}
	for _, w := range snap.warnings {
		parts.Notes = append(parts.Notes, "warning: "+w)
	}
	return parts
}

// armTable is one line for each arm of each brain: its class (catalog.toml), its catalog price of a turn
// (the price of a call times rounds, the log's mean rounds of a turn), the
// turns the log holds of it and their mean cost. Both prices are per turn: the
// log's cost is. A line of the log belongs to the arm the router would book it
// to (route.Candidate.ArmOf).
func armTable(snap *snapshot, lines []outcome.Line, rounds float64) string {
	if len(snap.specs) == 0 {
		return ""
	}
	var b strings.Builder
	w := tabwriter.NewWriter(&b, 0, 4, 2, ' ', 0)
	fmt.Fprintln(w, "ARM\tCLASS\tPRICE/TURN\tTURNS\tMEAN COST/TURN")
	for _, spec := range snap.specs {
		c := snap.candidate(spec)
		arms := c.Arms()
		calls, cost := make([]int, len(arms)), make([]float64, len(arms))
		for _, l := range lines {
			if l.Brain != spec.Name || l.Result != outcome.OK && l.Result != outcome.Fail {
				continue
			}
			if k := c.ArmOf(l.Model); k >= 0 {
				calls[k]++
				cost[k] += l.Cost
			}
		}
		for k, a := range arms {
			model := cmp.Or(a.Model, c.Model)
			name, mean := spec.Name, "-"
			if len(arms) > 1 || a.Model != "" {
				name += "/" + model
			}
			if calls[k] > 0 {
				mean = brain.Dollars(cost[k] / float64(calls[k]))
			}
			price, known := snap.catalog.Price(spec, model)
			class, _ := snap.catalog.Class(spec, model)
			fmt.Fprintf(w, "%s\t%s\t%s\t%d\t%s\n", name, cmp.Or(class, "-"), priceText(price, known, rounds), calls[k], mean)
		}
	}
	w.Flush()
	return strings.TrimRight(b.String(), "\n")
}

// recent is the outcome log's last lines; none when there is no log or it cannot be read.
func (s *Set) recent() []outcome.Line {
	if s.opt.StateDir == "" {
		return nil
	}
	lines, _ := outcome.Recent(filepath.Join(s.opt.StateDir, LogName), RecentLines)
	return lines
}

// brainState is the state and the headroom text of one brain, as /brains and
// /model tell them: ready, blocked (its account is over the limit), down (the
// log says it failed lately), or tools on (out of routing).
func brainState(snap *snapshot, spec brain.Spec, down map[string]bool, now time.Time) (state, headroom string) {
	state, headroom = "ready", "-"
	if h, ok := snap.headroom[spec.Name]; ok {
		headroom = strings.TrimSpace(fmt.Sprintf("%s %.0f%% (limit %.0f%%)", h.Label, h.Percent, h.Threshold))
		if h.Over(now) {
			state = "blocked"
			if !h.ResetsAt.IsZero() {
				headroom += ", resets " + h.ResetsAt.Local().Format("Mon 15:04")
			}
		}
	}
	if down[spec.Name] {
		state = "down"
	}
	if why := snap.tools.off(spec.Name); why != "" {
		state = "tools on: " + why // out of routing until the CLI's version changes
	}
	return state, headroom
}

// hints names each model that a paired machine shares and no pairing connects,
// with the command that connects it, and "and N more" past maxHints.
func hints(unpaired []discover.Unpaired) []string {
	var out []string
	for i, u := range unpaired {
		if i == maxHints {
			out = append(out, fmt.Sprintf("and %d more", len(unpaired)-maxHints))
			break
		}
		out = append(out, fmt.Sprintf("%s also shares %s; to use it: omarchy models pair %s %s", u.Host, u.Recipe, u.Host, u.Recipe))
	}
	return out
}

// RoleEfforts lists the roles that pin an effort, one line for each: the role's
// effort, then its effort_by_brain entries ("role build: effort high; gx10 low").
func (s *Set) RoleEfforts() []string {
	var out []string
	for name, pin := range s.current().roles {
		if pin.Effort == "" && len(pin.EffortBy) == 0 {
			continue
		}
		line := "role " + name + ":"
		sep := " "
		if pin.Effort != "" {
			line += " effort " + pin.Effort
			sep = "; "
		}
		for _, bn := range slices.Sorted(maps.Keys(pin.EffortBy)) {
			e := pin.EffortBy[bn]
			if e == "" {
				e = "-"
			}
			line += sep + bn + " " + e
			sep = "; "
		}
		out = append(out, line)
	}
	sort.Strings(out)
	return out
}

// roleLines shows the roles that pin something, one per line.
func roleLines(roles map[string]route.Pin) string {
	var names []string
	for n := range roles {
		names = append(names, n)
	}
	sort.Strings(names)
	var out []string
	for _, n := range names {
		p := roles[n]
		var parts []string
		for _, kv := range [][2]string{{"brain", p.Brain}, {"model", p.Model}, {"effort", p.Effort}} {
			if kv[1] != "" {
				parts = append(parts, kv[0]+" "+kv[1])
			}
		}
		by := make([]string, 0, len(p.EffortBy))
		for brain, e := range p.EffortBy {
			by = append(by, brain+" "+cmp.Or(e, "-"))
		}
		sort.Strings(by)
		if len(by) > 0 {
			parts = append(parts, "effort by brain: "+strings.Join(by, ", "))
		}
		if p.Fallback != nil {
			parts = append(parts, "fallback: "+cmp.Or(strings.Join(p.Fallback, ", "), "none"))
		}
		out = append(out, fmt.Sprintf("role %s: %s", n, strings.Join(parts, ", ")))
	}
	return strings.Join(out, "\n")
}
