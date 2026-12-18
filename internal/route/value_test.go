package route

import (
	"testing"

	"github.com/bmaltais/omabrain/internal/outcome"
)

// graded is a graded line of turn id; later is a later line about turn.
func graded(brain, id string, res outcome.Result) outcome.Line {
	l := o(brain, res, 1, 0)
	l.Turn = id
	return l
}

func later(id string, e outcome.Evidence) outcome.Line {
	return outcome.Line{Time: now, Result: outcome.Later, Turn: id, Evidence: e}
}

func TestValue(t *testing.T) {
	tests := []struct {
		name  string
		line  outcome.Line
		later []outcome.Line
		want  float64
	}{
		{"ok with no evidence is a pass", graded("a", "t", outcome.OK), nil, 1},
		{"fail with no evidence is 0", graded("a", "t", outcome.Fail), nil, 0},
		{"down is 0", graded("a", "t", outcome.Down), nil, 0},
		{"a build that passes confirms it", graded("a", "t", outcome.OK), []outcome.Line{later("t", outcome.BuildOK)}, 1},
		{"a build that fails halves it", graded("a", "t", outcome.OK), []outcome.Line{later("t", outcome.BuildFail)}, 0.5},
		{"a revert makes it 0", graded("a", "t", outcome.OK), []outcome.Line{later("t", outcome.Reverted)}, 0},
		{"a correction makes it 0", graded("a", "t", outcome.OK), []outcome.Line{later("t", outcome.CorrectedLater)}, 0},
		{"a corrected line with the turn counts the same", graded("a", "t", outcome.OK),
			[]outcome.Line{{Result: outcome.Corrected, Turn: "t"}}, 0},
		{"a fail stays 0 under a passing build", graded("a", "t", outcome.Fail), []outcome.Line{later("t", outcome.BuildOK)}, 0},
		{"a failed build then a revert is 0", graded("a", "t", outcome.OK),
			[]outcome.Line{later("t", outcome.BuildFail), later("t", outcome.Reverted)}, 0},
		{"a revert then a passing build is still 0, whatever the order", graded("a", "t", outcome.OK),
			[]outcome.Line{later("t", outcome.Reverted), later("t", outcome.BuildOK)}, 0},
		{"a passing build and a failed one: the failure counts once", graded("a", "t", outcome.OK),
			[]outcome.Line{later("t", outcome.BuildOK), later("t", outcome.BuildFail), later("t", outcome.BuildFail)}, 0.5},
		{"evidence about another turn is ignored", graded("a", "t", outcome.OK), []outcome.Line{later("u", outcome.Reverted)}, 1},
		{"a line with no turn takes no evidence", graded("a", "", outcome.OK), []outcome.Line{later("", outcome.Reverted)}, 1},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := Value(tt.line, tt.later); got != tt.want {
				t.Errorf("Value = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestPickRanksALaterRevertedBrainBelowAConfirmedOne(t *testing.T) {
	lines := []outcome.Line{
		graded("a", "a1", outcome.OK), graded("a", "a2", outcome.OK), graded("a", "a3", outcome.OK),
		later("a1", outcome.Reverted), later("a2", outcome.Reverted), later("a3", outcome.BuildFail),
		graded("b", "b1", outcome.OK), graded("b", "b2", outcome.OK), graded("b", "b3", outcome.OK),
		later("b1", outcome.BuildOK),
	}
	got, err := PickV1(in(cands("a", "b"), lines...))
	if err != nil || got.Brain != "b" {
		t.Errorf("picked %+v, %v; want b", got, err)
	}
	// Without the later lines the two tie on passes, and the first wins: the
	// later evidence is what moved the pick.
	got, _ = PickV1(in(cands("a", "b"), lines[:3]...))
	if got.Brain != "a" {
		t.Errorf("picked %s with no evidence; want a (the tie goes to the first)", got.Brain)
	}
}

func TestLaterLinesAreNeitherTriesNorDownNorABrainsOwn(t *testing.T) {
	lines := []outcome.Line{graded("a", "a1", outcome.OK), later("a1", outcome.BuildOK)}
	if p, tries := Record(lines, "a"); p != 1 || tries != 1 {
		t.Errorf("record %d/%d, want 1/1", p, tries)
	}
	lines = append(lines, outcome.Line{Time: now, Result: outcome.Later, Turn: "a1", Evidence: outcome.Reverted, Brain: "a"})
	if p, tries := Record(lines, "a"); p != 0 || tries != 1 {
		t.Errorf("record %d/%d after a revert, want 0/1", p, tries)
	}
	if down := DownBrains(lines, now); len(down) != 0 {
		t.Errorf("down = %v", down)
	}
}

func TestOldLinesWithNoTurnCountAsBefore(t *testing.T) {
	lines := []outcome.Line{o("a", outcome.OK, 1, 0), o("a", outcome.OK, 1, 0), o("a", outcome.Corrected, 0, 0)}
	if p, tries := Record(lines, "a"); p != 1 || tries != 2 {
		t.Errorf("record %d/%d, want 1/2", p, tries)
	}
}

func TestAHalfPassScoresBetweenAPassAndAFail(t *testing.T) {
	half := []outcome.Line{graded("a", "a1", outcome.OK), later("a1", outcome.BuildFail)}
	full := []outcome.Line{graded("a", "a1", outcome.OK)}
	none := []outcome.Line{graded("a", "a1", outcome.Fail)}
	sa, sb, sc := tally(in(cands("a"), half...), "a").score(), tally(in(cands("a"), full...), "a").score(), tally(in(cands("a"), none...), "a").score()
	if !(sb > sa && sa > sc) {
		t.Errorf("scores full %v, half %v, fail %v", sb, sa, sc)
	}
}
