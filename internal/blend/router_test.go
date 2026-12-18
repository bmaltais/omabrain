package blend

import (
	"testing"

	"github.com/bmaltais/omabrain/internal/brain"
	"github.com/bmaltais/omabrain/internal/discover"
	"github.com/bmaltais/omabrain/internal/outcome"
)

// tightLog is a brain's record of 200 turns with pass percent of them
// passing: enough for a draw to stay within a few hundredths of its mean, and
// under the 500 lines the router reads (RecentLines) for two brains.
func tightLog(brain string, pass int) []outcome.Line {
	return append(pass2(brain, pass*2, outcome.OK), pass2(brain, (100-pass)*2, outcome.Fail)...)
}

func pass2(brain string, n int, res outcome.Result) []outcome.Line {
	if res == outcome.OK {
		return pass(brain, "chat", n)
	}
	return fails(brain, "chat", n)
}

func TestEveryLineOfATurnSaysWhyItsBrainWasPicked(t *testing.T) {
	r := newRig(t, spec("a"), spec("b"))
	r.log(pass("a", "chat", strong)...)
	r.log(fails("b", "chat", strong)...)
	n := len(r.lines())

	// A sampled pick.
	if _, _, err := r.run("explain it", TurnOpts{}); err != nil {
		t.Fatal(err)
	}
	if got := r.lines()[n:]; len(got) != 1 || got[0].Brain != "a" || got[0].Why != "sampled" {
		t.Errorf("sampled turn: %+v", got)
	}
	// A pinned pick, then the brain that took over when it failed.
	r.brains["b"].err = &brain.DownError{Brain: "b", Reason: "refused"}
	n = len(r.lines())
	if _, _, err := r.run("explain it", TurnOpts{Pin: "b"}); err != nil {
		t.Fatal(err)
	}
	got := r.lines()[n:]
	if len(got) != 2 || got[0].Brain != "b" || got[0].Result != outcome.Down || got[0].Why != "pinned" || got[1].Brain != "a" || got[1].Why != "sampled" {
		t.Errorf("pinned then fallen back: %+v", got)
	}
	// A fallback list says "fallback".
	r.write("roles.toml", "[chat]\nbrain = \"b\"\nfallback = [\"a\"]\n")
	r.set.Refresh()
	n = len(r.lines())
	if _, _, err := r.run("explain it", TurnOpts{}); err != nil {
		t.Fatal(err)
	}
	if got := r.lines()[n:]; len(got) != 2 || got[0].Why != "pinned" || got[1].Why != "fallback" {
		t.Errorf("fallback list: %+v", got)
	}
}

func TestTheRandomIntIsDrawnOncePerTurn(t *testing.T) {
	r := newRig(t, spec("a"), spec("b"), spec("c"))
	calls := 0
	r.set.opt.Rand = func() int { calls++; return calls }
	r.brains["a"].err = &brain.DownError{Brain: "a", Reason: "x"}
	r.brains["b"].err = &brain.DownError{Brain: "b", Reason: "x"}
	if _, _, err := r.run("explain it", TurnOpts{}); err != nil {
		t.Fatal(err)
	}
	if calls != 1 {
		t.Errorf("Rand called %d times for one turn that tried 3 brains, want 1", calls)
	}
}

func TestANearlyFullSubscriptionIsPricedNotOnlyBlocked(t *testing.T) {
	r := newRig(t, spec("claude"), spec("other"))
	r.log(tightLog("claude", 90)...)
	r.log(tightLog("other", 90)...)
	// At 80 % of a 90 % threshold the account is not blocked, but its last
	// drops are dear.
	r.found.Headroom["claude"] = discover.Headroom{Provider: "claude", Label: "Weekly", Percent: 85, Threshold: 90}
	r.set.Refresh()
	for range 5 {
		if turn, _, err := r.run("explain it", TurnOpts{}); err != nil || turn.Brain != "other" {
			t.Fatalf("brain=%q err=%v: a brain near its limit should lose to an even one", turn.Brain, err)
		}
	}
	// With no headroom known the two are even: claude wins some turns.
	delete(r.found.Headroom, "claude")
	r.set.Refresh()
	won := map[string]int{}
	for i := range 40 {
		r.set.opt.Rand = func() int { return i }
		turn, _, err := r.run("explain it", TurnOpts{})
		if err != nil {
			t.Fatal(err)
		}
		won[turn.Brain]++
	}
	if won["claude"] == 0 {
		t.Errorf("with no headroom known claude never won: %v", won)
	}
}

func TestATaskStaysOnTheBrainThatAnsweredItUnlessAnotherLeadsByTheMargin(t *testing.T) {
	r := newRig(t, spec("a"), spec("b"))
	r.log(tightLog("a", 85)...)
	r.log(tightLog("b", 92)...) // better, by less than the margin
	w := r.set.NewWatch()
	r.set.opt.Rand = func() int { return 4 }
	// The first request of the task is pinned to a: it answers.
	if turn, _, err := r.run("explain it", TurnOpts{Pin: "a", Watch: w}); err != nil || turn.Brain != "a" {
		t.Fatalf("brain=%q err=%v", turn.Brain, err)
	}
	n := len(r.lines())
	if turn, _, err := r.run("explain more", TurnOpts{Watch: w}); err != nil || turn.Brain != "a" {
		t.Fatalf("the next request of the task: brain=%q err=%v, want a to keep it", turn.Brain, err)
	}
	if got := r.lines()[n:]; len(got) != 1 || got[0].Why != "sticky" {
		t.Errorf("why = %+v", got)
	}
	// A new task (/clear) has no sticky brain, and neither has a turn that is
	// not followed (-p has no Watch): both sample.
	w.Reset()
	for _, o := range []TurnOpts{{Watch: w}, {}} {
		n := len(r.lines())
		if _, _, err := r.run("explain once more", o); err != nil {
			t.Fatal(err)
		}
		if got := r.lines()[n:]; len(got) != 1 || got[0].Why != "sampled" {
			t.Errorf("a turn with no sticky brain: %+v", got)
		}
	}
}

func TestAFailedAnswerEndsTheStickiness(t *testing.T) {
	r := newRig(t, spec("a"), spec("b"))
	r.log(tightLog("a", 85)...)
	r.log(tightLog("b", 92)...)
	w := r.set.NewWatch()
	r.set.opt.Rand = func() int { return 4 }
	if turn, _, _ := r.run("explain it", TurnOpts{Pin: "a", Watch: w}); turn.Brain != "a" {
		t.Fatalf("brain=%q", turn.Brain)
	}
	// a goes down on the second request: b takes it, and a does not hold the task.
	r.brains["a"].err = &brain.DownError{Brain: "a", Reason: "x"}
	if turn, _, _ := r.run("explain more", TurnOpts{Watch: w}); turn.Brain != "b" {
		t.Fatalf("brain=%q, want b after a failed", turn.Brain)
	}
	r.brains["a"].err = nil
	if turn, _, _ := r.run("explain again", TurnOpts{Watch: w}); turn.Brain != "b" {
		t.Errorf("brain=%q: b answered the last request and is the task's brain", turn.Brain)
	}
}
