package route

import (
	"math"
	"time"

	"github.com/bmaltais/omabrain/internal/outcome"
)

// DefaultRounds is what a turn is expected to take when the log has no line
// that says: the rounds of a build turn in omabrain's own sessions run from
// 10 to 40.
const DefaultRounds = 15

// ExpectedRounds is how many rounds (calls) a turn of the role and task is
// expected to take: the mean of the rounds of the log's lines in that cell,
// every brain and model pooled (it says how long the work is, not who does
// it), each faded by its age (HalfLife). A cell with no line says it from the
// whole log (LogRounds). The catalog prices one call; the log's costs are of a
// turn; this is the factor between them.
func ExpectedRounds(lines []outcome.Line, role, task string, now time.Time) float64 {
	if m, ok := meanRounds(lines, now, func(l outcome.Line) bool { return l.Role == role && l.Task == task }); ok {
		return m
	}
	return LogRounds(lines, now)
}

// LogRounds is ExpectedRounds over the whole log, DefaultRounds when no line
// says its rounds.
func LogRounds(lines []outcome.Line, now time.Time) float64 {
	if m, ok := meanRounds(lines, now, func(outcome.Line) bool { return true }); ok {
		return m
	}
	return DefaultRounds
}

// meanRounds is the faded mean of the rounds of the ok and fail lines that keep
// accepts; a line that does not say its rounds is left out.
func meanRounds(lines []outcome.Line, now time.Time, keep func(outcome.Line) bool) (float64, bool) {
	var sum, weight float64
	for _, l := range lines {
		if l.Rounds <= 0 || l.Result != outcome.OK && l.Result != outcome.Fail || !keep(l) {
			continue
		}
		w := math.Exp2(-max(now.Sub(l.Time), 0).Seconds() / HalfLife.Seconds())
		sum += w * float64(l.Rounds)
		weight += w
	}
	if weight == 0 {
		return 0, false
	}
	return sum / weight, true
}
