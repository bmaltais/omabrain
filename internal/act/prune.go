package act

import (
	"fmt"
	"strings"

	"github.com/bmaltais/omabrain/internal/brain"
)

// What a long turn keeps of its record (docs/tool-loop.md, "Long turns"). The
// shares are crush's (`prune_tool_results` at 60 %, `tail_tokens` at 15 %).
const (
	PrunePercent = 60 // cut old results once the messages pass this share of the window
	TailPercent  = 15 // the newest results kept whole: this share of the window
)

// cutNote opens the first message that was cut, so that the brain knows why a
// result is one line, and what to do about it.
const cutNote = "[Older results were cut to one line each to save room. Read the file or run the command again if you need its output.]\n"

// entry is one message of a turn's record. A results message also holds the
// one-line form of itself, which replaces it once it is old.
type entry struct {
	brain.Message
	Short string // the text of a cut message; "" for one that is never cut (the request, the brain's answers)
	Cut   bool   // the text is already the short form
}

// Cuts is what one Prune did.
type Cuts struct {
	Results       int // messages shrunk now
	Before, After int // estimated tokens of the system text and the messages, before and after
}

// Prune shrinks the record when it has grown past PrunePercent of the window:
// each old results message becomes its one-line form, and the newest ones
// stay whole while they fit in TailPercent of the window. The request and the
// brain's answers are never changed, and the newest results message is kept
// whole whatever its size. The first message that is cut starts with cutNote.
// It makes no model call, returns a new slice, and is idempotent: a record
// that was just pruned is returned as it is, and pruned again only after it
// has grown past the threshold again, so a live process that must replay the
// changed record restarts once for many rounds.
func Prune(es []entry, systemTokens, window int) ([]entry, Cuts) {
	total := systemTokens
	for _, e := range es {
		total += brain.EstimateTokens(e.Text)
	}
	if window <= 0 || total*100 <= window*PrunePercent {
		return es, Cuts{}
	}
	// The tail is the newest entries that fit the budget, and always holds
	// the newest cuttable one.
	budget := window * TailPercent / 100
	start, used, newest := len(es), 0, -1
	for i := len(es) - 1; i >= 0; i-- {
		if newest < 0 && es[i].Short != "" {
			newest = i
		}
		used += brain.EstimateTokens(es[i].Text)
		if used > budget {
			break
		}
		start = i
	}
	if newest >= 0 && start > newest {
		start = newest
	}
	first := true
	for _, e := range es {
		first = first && !e.Cut
	}
	out := make([]entry, len(es))
	copy(out, es)
	cuts := Cuts{Before: total}
	for i := 0; i < start; i++ {
		e := out[i]
		if e.Short == "" || e.Cut || len(e.Short) >= len(e.Text) {
			continue
		}
		e.Text, e.Cut = e.Short, true
		if first {
			e.Text, first = cutNote+e.Text, false
		}
		out[i] = e
		cuts.Results++
	}
	if cuts.Results == 0 {
		return es, Cuts{}
	}
	cuts.After = systemTokens
	for _, e := range out {
		cuts.After += brain.EstimateTokens(e.Text)
	}
	return out, cuts
}

// resultsShort is the one-line form of a results message: each action and its
// status, as Result.Line shows them to the person.
func resultsShort(results []Result) string {
	var b strings.Builder
	b.WriteString("Results (cut to one line each):\n")
	for i, res := range results {
		fmt.Fprintf(&b, "%d. %s\n", i+1, res.Line())
	}
	return b.String()
}
