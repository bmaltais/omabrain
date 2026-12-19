package blend

import (
	"cmp"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"
	"text/tabwriter"

	"github.com/bmaltais/omabrain/internal/discover"
	"github.com/bmaltais/omabrain/internal/outcome"
)

// UsageLine is one row of the report: what one brain did across the last
// RecentLines lines of the outcome log.
type UsageLine struct {
	Brain     string
	Calls     int // the log's lines: one per brain call, repairs and restarts included
	Turns     int // the turns it took part in, counted once by the Turn id
	TokensIn  int
	TokensOut int
	CostUSD   float64
	Secs      float64
	Failed    int // the lines whose result was fail or down
}

// UsageParts is the report of `/usage` in the parts a terminal draws each its
// own way.
type UsageParts struct {
	Header string   // what the report covers: the log's span and its window
	Table  string   // one line for each brain, in columns; empty when there are none
	Notes  []string // the account headrooms, then the note about the window
}

// String is the report as plain text: the header, the table, then the notes.
func (r UsageParts) String() string {
	lines := []string{r.Header}
	if r.Table != "" {
		lines = append(lines, r.Table)
	}
	lines = append(lines, r.Notes...)
	return strings.Join(lines, "\n")
}

// Usage is the text of `/usage`.
func (s *Set) Usage() string { return s.UsageParts().String() }

// UsageParts builds the report from the outcome log's last RecentLines lines,
// the router's own window: what each brain did, and each account's headroom.
// A missing or unreadable log is an empty one, and the report says so.
func (s *Set) UsageParts() UsageParts {
	lines := s.recent()
	brainLines := 0
	for _, l := range lines {
		if l.Brain != "" {
			brainLines++
		}
	}
	if brainLines == 0 {
		return UsageParts{Header: "usage: no calls logged yet",
			Notes: []string{"(every finished brain call is written to outcomes.jsonl; the report has lines after the first request)"}}
	}
	first, last := lines[0].Time.Local(), lines[len(lines)-1].Time.Local()
	header := fmt.Sprintf("usage: %d calls, %s to %s, the last %d lines of the outcome log",
		brainLines, first.Format("Jan 2 15:04"), last.Format("Jan 2 15:04"), RecentLines)
	if len(lines) < RecentLines {
		header += " (the log's whole life)"
	}

	type acc struct {
		row   UsageLine
		turns map[string]bool
	}
	by := map[string]*acc{}
	for _, l := range lines {
		if l.Brain == "" { // a "later" evidence line: it is about a turn, not a brain
			continue
		}
		a := by[l.Brain]
		if a == nil {
			a = &acc{turns: map[string]bool{}}
			by[l.Brain] = a
		}
		a.row.Brain = l.Brain
		a.row.Calls++
		if l.Turn == "" || !a.turns[l.Turn] { // an older line with no turn id counts as a turn of its own
			a.row.Turns++
			if l.Turn != "" {
				a.turns[l.Turn] = true
			}
		}
		a.row.TokensIn += l.TokensIn
		a.row.TokensOut += l.TokensOut
		a.row.CostUSD += l.Cost
		a.row.Secs += l.Secs
		if l.Result == outcome.Fail || l.Result == outcome.Down {
			a.row.Failed++
		}
	}
	rows := make([]UsageLine, 0, len(by))
	for _, a := range by {
		rows = append(rows, a.row)
	}
	// The dearest row first, then the busiest, then the name.
	slices.SortFunc(rows, func(a, b UsageLine) int {
		return cmp.Or(cmp.Compare(b.CostUSD, a.CostUSD), cmp.Compare(b.Calls, a.Calls), cmp.Compare(a.Brain, b.Brain))
	})
	var b strings.Builder
	w := tabwriter.NewWriter(&b, 0, 4, 2, ' ', 0)
	fmt.Fprintln(w, "BRAIN\tCALLS\tTURNS\tIN\tOUT\tCOST\tFAILED\tTIME")
	for _, r := range rows {
		fmt.Fprintf(w, "%s\t%d\t%d\t%s\t%s\t%s\t%d\t%s\n", r.Brain, r.Calls, r.Turns,
			tokenCount(r.TokensIn), tokenCount(r.TokensOut), fmt.Sprintf("$%.4f", r.CostUSD), r.Failed, hours(r.Secs))
	}
	w.Flush()

	parts := UsageParts{Header: header, Table: strings.TrimRight(b.String(), "\n")}
	snap := s.current()
	for _, name := range slices.Sorted(maps.Keys(snap.headroom)) {
		if h := snap.headroom[name]; h.Provider != "" || h.Label != "" || h.Percent > 0 {
			parts.Notes = append(parts.Notes, accountLine(name, h))
		}
	}
	parts.Notes = append(parts.Notes, fmt.Sprintf("(the last %d lines are the router's window; older lines are not counted)", RecentLines))
	return parts
}

// accountLine is one account's headroom as a line: the label's first word, the
// use, the threshold and the reset, as `/usage` shows them.
func accountLine(name string, h discover.Headroom) string {
	word, _, _ := strings.Cut(strings.TrimSpace(h.Label), " ")
	var b strings.Builder
	b.WriteString(name + ": ")
	if word != "" {
		b.WriteString(strings.ToLower(word) + " ")
	}
	fmt.Fprintf(&b, "%.0f%% used", h.Percent)
	if h.Threshold > 0 {
		fmt.Fprintf(&b, " (threshold %.0f%%)", h.Threshold)
	}
	if !h.ResetsAt.IsZero() {
		b.WriteString(", resets " + h.ResetsAt.Local().Format("Mon 15:04"))
	}
	return b.String()
}

// hours is a time in whole seconds, "52s", "12m05s" or "1h05m".
func hours(secs float64) string {
	s := int(secs)
	switch {
	case s < 60:
		return fmt.Sprintf("%ds", s)
	case s < 3600:
		return fmt.Sprintf("%dm%02ds", s/60, s%60)
	}
	return fmt.Sprintf("%dh%02dm", s/3600, (s%3600)/60)
}

// tokenCount is a token count, "18.2k" from a thousand up, as /cost shows it.
func tokenCount(n int) string {
	if n < 1000 {
		return strconv.Itoa(n)
	}
	return fmt.Sprintf("%.1fk", float64(n)/1000)
}
