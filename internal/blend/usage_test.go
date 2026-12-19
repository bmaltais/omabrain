package blend

import (
	"strings"
	"testing"
	"time"

	"github.com/bmaltais/omabrain/internal/discover"
	"github.com/bmaltais/omabrain/internal/outcome"
)

func TestUsageIsEmptyWhenTheLogIs(t *testing.T) {
	r := newRig(t, spec("claude"))
	got := r.set.Usage()
	if !strings.Contains(got, "no calls logged yet") || strings.Contains(got, "BRAIN") {
		t.Errorf("empty report = %q", got)
	}
}

func TestUsageCountsCallsTurnsTokensAndCosts(t *testing.T) {
	r := newRig(t, spec("claude"), spec("other"))
	base := t0.Add(-time.Hour)
	line := func(brain, turn, why string, in, out int, cost, secs float64, res outcome.Result) outcome.Line {
		return outcome.Line{Time: base, Brain: brain, Model: "m", Result: res, Turn: turn, Why: why,
			TokensIn: in, TokensOut: out, Cost: cost, Secs: secs}
	}
	r.log(
		line("claude", "t1", "sampled", 1000, 100, 0.02, 5, outcome.OK),
		line("claude", "t1", "sampled", 2000, 200, 0.03, 7, outcome.OK), // a second call of the same turn
		line("claude", "t2", "pinned", 500, 50, 0.01, 3, outcome.OK),
		line("claude", "t3", "sampled", 100, 10, 0.001, 1, outcome.Fail),
		line("other", "t1", "fallback", 300, 30, 0, 2, outcome.Down),
	)
	r.set.Refresh()
	r.found.Headroom["claude"] = discover.Headroom{Provider: "claude", Label: "Weekly limit", Percent: 42, Threshold: 90, ResetsAt: t0.Add(48 * time.Hour)}
	r.set.Refresh()

	got := r.set.Usage()
	for _, want := range []string{
		"usage: 5 calls",
		"the log's whole life",
		"BRAIN", "CALLS", "TURNS", "COST", "FAILED",
		"claude  4      3      3.6k  360  $0.0610  1",
		"other   1      1      300   30   $0.0000  1",
		"claude: weekly 42% used (threshold 90%), resets",
		"the last 500 lines are the router's window",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("/usage lacks %q:\n%s", want, got)
		}
	}
	// The dearest row comes first.
	if i, j := strings.Index(got, "claude"), strings.Index(got, "other"); !(0 < i && i < j) {
		t.Errorf("rows are not sorted by cost:\n%s", got)
	}
}

func TestUsageCountsALineWithNoTurnIdAsItsOwnTurn(t *testing.T) {
	r := newRig(t, spec("claude"))
	r.log(outcome.Line{Time: t0.Add(-time.Hour), Brain: "claude", Result: outcome.OK, Cost: 0.01},
		outcome.Line{Time: t0.Add(-30 * time.Minute), Brain: "claude", Result: outcome.OK, Cost: 0.01})
	got := r.set.Usage()
	if !strings.Contains(got, "claude  2      2") {
		t.Errorf("two lines with no turn id count as two turns:\n%s", got)
	}
}

func TestUsageSkipsTheLaterEvidenceLines(t *testing.T) {
	r := newRig(t, spec("claude"))
	r.log(outcome.Line{Time: t0.Add(-time.Hour), Brain: "claude", Result: outcome.OK, Turn: "t1", Cost: 0.02},
		outcome.Line{Time: t0.Add(-30 * time.Minute), Brain: "", Turn: "t1", Result: outcome.Later, Evidence: outcome.BuildOK})
	got := r.set.Usage()
	if !strings.Contains(got, "usage: 1 calls") || strings.Contains(got, "later") {
		t.Errorf("a later line is not a brain's call:\n%s", got)
	}
}

func TestUsageReadsTheLogThatIsThere(t *testing.T) {
	r := newRig(t, spec("claude"))
	r.log(outcome.Line{Time: t0.Add(-time.Hour), Brain: "claude", Result: outcome.OK, Cost: 0.5, Secs: 2})
	got := r.set.UsageParts().String()
	if !strings.Contains(got, "claude  1      1") || !strings.Contains(got, "$0.5000") {
		t.Errorf("report = %q", got)
	}
}
