package blend

import (
	"strings"
	"testing"
	"time"

	"github.com/bmaltais/omabrain/internal/brain"
	"github.com/bmaltais/omabrain/internal/outcome"
)

// The only checked brain fails, or was just down, while an agent CLI has no
// verdict yet: no checked arm is left, so the turn waits for that check.
func TestAHeldBrainTakesOverWhenNoCheckedBrainIsLeft(t *testing.T) {
	roles := "[chat]\nbrain = \"other\"\nfallback = [\"claude-native\"]\n"
	for name, tc := range map[string]struct {
		oneshot bool
		roles   string
		down    bool // "other" is down before the turn starts
	}{
		"after a failure, the check running": {},
		"after a failure in a -p run":        {oneshot: true},
		"after a failure, fallback list":     {oneshot: true, roles: roles},
		"down in the last minute already":    {oneshot: true, down: true},
	} {
		t.Run(name, func(t *testing.T) {
			c := &checked{version: "1.0", verdict: brain.Verdict{OK: true}}
			r := withChecked(t, c)
			r.oneshot = tc.oneshot
			if tc.roles != "" {
				r.write("roles.toml", tc.roles)
			}
			r.start()
			if !tc.oneshot { // the first pick starts the check in the background; it ends after the failure
				c.gate = make(chan struct{})
				open := time.AfterFunc(100*time.Millisecond, func() { close(c.gate) })
				defer open.Stop()
			}
			r.brains["other"].err = &brain.DownError{Brain: "other", Reason: "gone"}
			if tc.down {
				r.log(outcome.Line{Time: t0, Brain: "other", Result: outcome.Down})
			}
			turn, _, err := r.run("explain it", TurnOpts{})
			if err != nil || turn.Brain != "claude-native" || c.count() != 1 {
				t.Errorf("brain=%q err=%v checks=%d", turn.Brain, err, c.count())
			}
		})
	}
}

func TestAHeldBrainThatFailsItsCheckDoesNotTakeOver(t *testing.T) {
	c := &checked{version: "1.0", verdict: brain.Verdict{Reason: "lists 3 tools"}}
	r := withChecked(t, c)
	r.oneshot = true
	r.start()
	r.brains["other"].err = &brain.DownError{Brain: "other", Reason: "gone"}
	_, _, err := r.run("explain it", TurnOpts{})
	if err == nil || !strings.Contains(err.Error(), "tools are not off: claude-native (lists 3 tools)") || c.count() != 1 || len(c.seen) != 0 {
		t.Errorf("err=%v checks=%d calls=%d", err, c.count(), len(c.seen))
	}
}
