package route

import "github.com/bmaltais/omabrain/internal/outcome"

// Value is the grade of one outcome line as a number from 0 to 1, once the
// later evidence about its turn is known (docs/routing.md, "Later evidence").
//
// A graded line starts at 1 for ok and 0 for anything else. Then the evidence
// that refers to the line's turn moves it: a passing build confirms it (it
// stays), a failing build halves it, and a revert or a correction makes it 0.
// The worst evidence counts, so the order of the lines does not matter.
// Evidence that names another turn is ignored, and so is any evidence for a
// line with no turn id (a line from before turn ids counts as it did: 1 or 0).
func Value(l outcome.Line, later []outcome.Line) float64 {
	if l.Result != outcome.OK {
		return 0
	}
	v := 1.0
	for _, e := range later {
		if l.Turn == "" || e.Turn != l.Turn {
			continue
		}
		switch evidenceOf(e) {
		case outcome.Reverted, outcome.CorrectedLater:
			return 0
		case outcome.BuildFail:
			v = 0.5
		}
	}
	return v
}

// evidenceOf is what a line says of an earlier turn: its Evidence when it is a
// "later" line, "corrected" for a corrected line that names its turn, and ""
// for every other line.
func evidenceOf(l outcome.Line) outcome.Evidence {
	switch {
	case l.Result == outcome.Later:
		return l.Evidence
	case l.Result == outcome.Corrected && l.Turn != "":
		return outcome.CorrectedLater
	}
	return ""
}

// LaterByTurn groups the lines that say something of an earlier turn, by the
// turn they name: the "later" lines, and the "corrected" lines that name a turn.
// Value takes the lines of one turn from it.
func LaterByTurn(lines []outcome.Line) map[string][]outcome.Line {
	var by map[string][]outcome.Line
	for _, l := range lines {
		if l.Turn == "" || evidenceOf(l) == "" {
			continue
		}
		if by == nil {
			by = map[string][]outcome.Line{}
		}
		by[l.Turn] = append(by[l.Turn], l)
	}
	return by
}
