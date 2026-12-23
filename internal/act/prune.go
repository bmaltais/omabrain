package act

import (
	"fmt"
	"slices"
	"strings"

	"github.com/bmaltais/omabrain/internal/brain"
	"github.com/bmaltais/omabrain/internal/modelfact"
	"github.com/bmaltais/omabrain/internal/route"
)

// What a long turn keeps of its record (docs/tool-loop.md, "Long turns"). The
// trigger and the tail are crush's (`prune_tool_results` at 60 %, `tail_tokens`
// at 15 %). A cut goes down to LowPercent, so that the next one is many rounds
// away: each cut changes what a live process saw, and so costs one restart and
// one uncached call.
const (
	PrunePercent = route.PrunePercent // cut old results once the messages pass this share of the window
	LowPercent   = 40                 // a cut goes down to this share, shrinking the tail if it must
	TailPercent  = 15                 // the newest results kept whole, at most: this share of the window
)

// cutNote opens the first message that was cut, so that the brain knows why a
// result is one line, and what to do about it.
const cutNote = "[Older results were cut to one line each to save room. Read the file or run the command again if you need its output.]\n"

// entry is one message of a turn's record. A results message also holds the
// one-line form of itself, which replaces it once it is old.
type entry struct {
	brain.Message
	Short string // the text of a cut message; "" for one that is never cut (the request, the brain's answers)
	// ShortParts is Short for a tools brain: one line for each result of
	// Parts. It has no words after it, so a cut message sends none.
	ShortParts []string
	Cut        bool // the text is already the short form
}

// Cuts is what one Prune did. Results is 0 and Measured is true when only the
// measure passed the trigger and nothing could be cut: the loop then restarts
// the brain's process without a cut.
type Cuts struct {
	Results       int  // messages shrunk now
	Before, After int  // tokens of the system text and the messages: Before is the measured size when Measured, else the estimate; After is the estimate
	Measured      bool // the measured size, not the estimate, passed the trigger
}

// Prune shrinks the record when it has grown past PrunePercent of the window:
// each old results message becomes its one-line form. The newest results stay
// whole while they fit in TailPercent of the window and the record stays under
// LowPercent; the newest results message is kept whole whatever its size. The
// request and the brain's answers are never changed. The first message that
// is cut starts with cutNote. It makes no model call, returns a new slice, and
// is idempotent: a record that was just pruned is returned as it is, and
// pruned again only after it has grown past the trigger again.
//
// floor is what the brain's live process is known to hold now, in tokens, or 0
// when that is not known (act.current.floor). The trigger is the larger of it
// and the estimate: the estimate sees the record, and not the thinking that a
// live process keeps beside it. The cut itself works on the estimate, because
// a process that is started again is sent the record and nothing else.
func Prune(es []entry, systemTokens, window, floor int) ([]entry, Cuts) {
	est := recordTokens(es, systemTokens)
	before := max(est, floor)
	if window <= 0 || before*100 <= window*PrunePercent {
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
		used += modelfact.EstimateTokens(es[i].Text)
		if used > budget {
			break
		}
		start = i
	}
	if newest >= 0 && start > newest {
		start = newest
	}
	out, n := cutBefore(es, start)
	for newest >= 0 && start < newest && recordTokens(out, systemTokens)*100 > window*LowPercent {
		start++
		out, n = cutBefore(es, start)
	}
	if n == 0 {
		if floor > est {
			// Nothing to cut, yet the process holds more than the record: its
			// thinking. The caller ends the process, and the replay drops it.
			return es, Cuts{Before: before, After: est, Measured: true}
		}
		return es, Cuts{}
	}
	return out, Cuts{Results: n, Before: before, After: recordTokens(out, systemTokens), Measured: floor > est}
}

// Fit cuts old results, as Prune does, once the record passes limit tokens:
// the most one prompt of the brain holds in full (Pick.PromptLimit). The system
// text does not count: the grok CLI takes it apart from the prompt. 0 is no
// limit.
func Fit(es []entry, limit int) ([]entry, Cuts) {
	if limit <= 0 {
		return es, Cuts{}
	}
	return Prune(es, 0, limit*100/PrunePercent, 0)
}

// cutBefore returns a copy of es with every cuttable entry before start in its
// one-line form, and how many it cut now.
func cutBefore(es []entry, start int) ([]entry, int) {
	first := true
	for _, e := range es {
		first = first && !e.Cut
	}
	out := make([]entry, len(es))
	copy(out, es)
	n := 0
	for i := 0; i < start; i++ {
		e := out[i]
		if e.Short == "" || e.Cut || len(e.Short) >= len(e.Text) {
			continue
		}
		e.Text, e.Cut = e.Short, true
		e.Parts, e.Next = slices.Clone(e.ShortParts), ""
		if first {
			e.Text, first = cutNote+e.Text, false
			if len(e.Parts) > 0 {
				e.Parts[0] = cutNote + e.Parts[0]
			}
		}
		out[i] = e
		n++
	}
	return out, n
}

func recordTokens(es []entry, systemTokens int) int {
	total := systemTokens
	for _, e := range es {
		total += modelfact.EstimateTokens(e.Text)
	}
	return total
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
