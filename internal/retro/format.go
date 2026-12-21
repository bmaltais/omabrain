package retro

import (
	"fmt"
	"strings"
)

// Summary is what the report says of the run, above the proposals.
type Summary struct {
	Turns, Days, Bytes, LeftOut int
	Skipped                     int    // turns run in temporary folders
	Brain                       string // who answered
	Secs, Cost                  float64
}

// Format is the report of a run.
func Format(s Summary, c Checked) string {
	var out strings.Builder
	fmt.Fprintf(&out, "Retro of %d turns of the last %d days (digest %d KB", s.Turns, s.Days, (s.Bytes+1023)/1024)
	if s.LeftOut > 0 {
		fmt.Fprintf(&out, "; %d older turns left out by the size cap", s.LeftOut)
	}
	if s.Skipped > 0 {
		fmt.Fprintf(&out, "; %d turns in temporary folders skipped", s.Skipped)
	}
	fmt.Fprintf(&out, "). Asked %s: %.0f s, $%.3f.\n", oneLine(s.Brain), s.Secs, s.Cost) // a server names its model
	if len(c.Proposals) == 0 {
		if c.Dropped == (Dropped{}) {
			out.WriteString("\nChange nothing: the brain proposed no change.\n")
		} else {
			out.WriteString("\nNo proposal passed the check.\n")
		}
	}
	for i, p := range c.Proposals {
		fmt.Fprintf(&out, "\n%d. [%s] %s\n", i+1, p.Kind, p.Title)
		fmt.Fprintf(&out, "   cue: %s\n   lesson: %s\n", p.Cue, p.Lesson)
		if p.Cut != "" {
			fmt.Fprintf(&out, "   cut: %s\n", p.Cut)
		}
		fmt.Fprintf(&out, "   evidence: %s", strings.Join(p.Turns, ", "))
		if p.Sequence != "" {
			fmt.Fprintf(&out, "; sequence: %s", p.Sequence)
		}
		if p.RoundsSaved != "" {
			fmt.Fprintf(&out, "; rounds saved (the brain's estimate): %s", p.RoundsSaved)
		}
		out.WriteString("\n")
	}
	if c.Note != "" {
		fmt.Fprintf(&out, "\nNote: %s\n", c.Note)
	}
	if len(c.Named) > 0 {
		fmt.Fprintf(&out, "\nIn the brain's words above: %s.\n", strings.Join(c.Named, ", "))
	}
	var why []string
	n := 0
	for _, d := range []struct {
		n    int
		text string
	}{{c.Dropped.UnknownTurn, "cited a turn that is not in the digest"}, {c.Dropped.NoEvidence, "with no evidence"}, {c.Dropped.Incomplete, "with no known kind, cue or lesson, or not in the shape asked"},
		{c.Dropped.NoCut, "proposed a rule and cut nothing"}, {c.Dropped.Extra, "over the 5 asked for"}} {
		if d.n > 0 {
			n += d.n
			why = append(why, fmt.Sprintf("%d %s", d.n, d.text))
		}
	}
	if n > 0 {
		fmt.Fprintf(&out, "\n%d proposals dropped: %s.\n", n, strings.Join(why, ", "))
	}
	out.WriteString("\nNothing was applied. A turn's name is its transcript's. What a proposal says of files or facts is the brain's claim and was not checked.\n")
	return out.String()
}
