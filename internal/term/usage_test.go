package term

import (
	"strings"
	"testing"
	"time"

	"github.com/charmbracelet/x/ansi"

	"github.com/bmaltais/omabrain/internal/outcome"
)

// The report comes from the outcome log, not from the session: it shows lines
// the session never saw.
func TestUsageReportsTheLog(t *testing.T) {
	r := newRig(t, &fakeBrain{})
	r.logLines(outcome.Line{Time: r.now.Add(-time.Hour), Brain: "claude", Model: "haiku", Result: outcome.OK,
		Turn: "t1", Why: "sampled", TokensIn: 9000, TokensOut: 400, Cost: 0.03, Secs: 12},
		outcome.Line{Time: r.now.Add(-time.Minute), Brain: "claude", Model: "haiku", Result: outcome.Fail,
			Turn: "t1", Why: "sampled", TokensIn: 1000, TokensOut: 100, Cost: 0.01, Secs: 3})
	r.run(r.enter("/usage"))
	out := ansi.Strip(r.text())
	for _, want := range []string{"usage: 2 calls", "claude", "10.0k", "500", "$0.0400", "the last 500 lines"} {
		if !strings.Contains(out, want) {
			t.Errorf("/usage lacks %q:\n%s", want, out)
		}
	}
	if !strings.Contains(ansi.Strip(r.text()), "the last 500 lines are the router's window") {
		t.Errorf("/usage lacks the window note:\n%s", out)
	}
}

// -p prints the same report plain.
func TestUsageIsPlainForTheTable(t *testing.T) {
	r := newRig(t, &fakeBrain{})
	r.logLines(outcome.Line{Time: r.now.Add(-time.Hour), Brain: "claude", Result: outcome.OK, Cost: 0.02, Secs: 4})
	got := r.m.command("usage")
	if strings.Contains(got, "\x1b") || !strings.Contains(got, "claude") || !strings.Contains(got, "usage: 1 calls") {
		t.Errorf("plain /usage:\n%s", got)
	}
}

// A log that is not there yet is said, not an error.
func TestUsageWithoutALog(t *testing.T) {
	r := newRig(t, &fakeBrain{})
	if got := r.m.command("usage"); !strings.Contains(got, "no calls logged yet") {
		t.Errorf("/usage = %q", got)
	}
}

// The / menu lists /usage.
func TestUsageIsInTheMenu(t *testing.T) {
	r := menuRig(t, 30)
	r.typ("/us")
	for _, n := range menuNames(r) {
		if n == "usage" {
			return
		}
	}
	t.Errorf("the menu lacks /usage: %v", menuNames(r))
}

// logLines seeds the outcome log of the rig's state folder.
func (r *rig) logLines(lines ...outcome.Line) {
	r.t.Helper()
	for _, l := range lines {
		if err := outcome.Append(r.state+"/outcomes.jsonl", l); err != nil {
			r.t.Fatal(err)
		}
	}
}
