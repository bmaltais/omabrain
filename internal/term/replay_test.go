package term

import (
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
)

// newReplayRig is a terminal that replays lines at speed, with the waits it
// asks for kept in place of a clock.
func newReplayRig(t *testing.T, speed float64, lines ...string) (*rig, *[]time.Duration) {
	r := newRigCfg(t, map[string]*fakeBrain{"claude": {}}, func(c *Config) { c.Replay, c.ReplaySpeed = lines, speed })
	var waits []time.Duration
	r.m.after = func(d time.Duration, msg tea.Msg) tea.Cmd {
		waits = append(waits, d)
		return nil
	}
	return r, &waits
}

func TestReplayTypesALineAtAPersonsSpeed(t *testing.T) {
	r, waits := newReplayRig(t, 0.5, "ls")
	for _, want := range []string{"l", "ls"} {
		r.update(replayMsg{})
		if got := r.m.ta.Value(); got != want {
			t.Fatalf("prompt %q, want %q", got, want)
		}
	}
	if got := *waits; len(got) != 2 || got[0] != 2*typeStep || got[1] != 2*linePause {
		t.Errorf("waits %v", got)
	}
}

func TestReplayWaitsForTheLineBeforeIt(t *testing.T) {
	r, _ := newReplayRig(t, 0, "ls", "echo two")
	r.update(replayMsg{}) // types "ls" whole at speed 0
	if got := r.m.ta.Value(); got != "ls" {
		t.Fatalf("prompt %q", got)
	}
	if r.update(replayMsg{}) == nil || !r.m.submitting { // Enter
		t.Fatal("the line was not sent")
	}
	r.update(replayMsg{})
	if got := r.m.ta.Value(); got != "ls" {
		t.Errorf("typed over a line that is being sent: %q", got)
	}
	r.update(submitMsg{raw: "ls"}) // the line runs
	r.update(replayMsg{})
	if got := r.m.ta.Value(); got != "" || !r.m.shelling {
		t.Errorf("typed while a shell line runs: %q", got)
	}
	r.update(shellDoneMsg{line: "ls"})
	r.update(replayMsg{})
	if got := r.m.ta.Value(); got != "echo two" {
		t.Errorf("the next line: %q", got)
	}
}

func TestAKeyEndsTheReplay(t *testing.T) {
	r, _ := newReplayRig(t, 1, "echo demo")
	r.update(replayMsg{})
	r.typ("x")
	r.update(replayMsg{})
	if got := r.m.ta.Value(); got != "x" {
		t.Errorf("prompt %q, want only what the person typed", got)
	}
}
