package blend

import (
	"errors"
	"strings"
	"testing"

	"github.com/bmaltais/omabrain/internal/brain"
	"github.com/bmaltais/omabrain/internal/discover"
)

// A build role that pins claude, with a fallback list and a free local brain
// that has the best record, which the list must never reach.
func fallbackRig(t *testing.T, roles string) *rig {
	t.Helper()
	r := newRig(t, spec("claude"), spec("copilot", func(s *brain.Spec) { s.Model = "copilot-default" }), spec("grok"), spec("gx10"))
	r.log(pass("gx10", "chat", strong)...)
	r.write("roles.toml", roles)
	r.set.Refresh()
	r.brains["claude"].err = &brain.DownError{Brain: "claude", Reason: "timed out after 10m0s"}
	return r
}

const chatRole = `[chat]
brain = "claude"
model = "sonnet"
effort = "high"
fallback = ["copilot", "grok"]

[chat.effort_by_brain]
grok = "medium"
`

func TestAFailedPinnedBrainFallsToTheFirstOfTheList(t *testing.T) {
	r := fallbackRig(t, chatRole)
	turn, notices, err := r.run("explain it", TurnOpts{})
	if err != nil || turn.Brain != "copilot" || len(notices) != 1 {
		t.Fatalf("brain=%q notices=%q err=%v", turn.Brain, notices, err)
	}
	got := r.brains["copilot"].seen[0]
	if got.Effort != "high" || got.Model != "" {
		t.Errorf("the first fallback is asked at the role's effort and its own model: %+v", got)
	}
	if len(r.brains["gx10"].seen) != 0 {
		t.Error("a brain outside the list was asked")
	}
}

func TestAFallbackThatIsDownLetsTheNextOfTheListTakeOver(t *testing.T) {
	r := fallbackRig(t, chatRole)
	r.brains["copilot"].err = &brain.DownError{Brain: "copilot", Reason: "refused"}
	turn, _, err := r.run("explain it", TurnOpts{})
	if err != nil || turn.Brain != "grok" {
		t.Fatalf("brain=%q err=%v", turn.Brain, err)
	}
	if got := r.brains["grok"].seen[0].Effort; got != "medium" {
		t.Errorf("the second fallback is asked at its own effort_by_brain entry, got %q", got)
	}
	if len(r.brains["gx10"].seen) != 0 {
		t.Error("a brain outside the list was asked")
	}
}

func TestASpentFallbackListFailsTheTurnAndNamesWhatWasTried(t *testing.T) {
	r := fallbackRig(t, chatRole)
	for _, n := range []string{"copilot", "grok"} {
		r.brains[n].err = &brain.DownError{Brain: n, Reason: "refused"}
	}
	_, _, err := r.run("explain it", TurnOpts{})
	if err == nil {
		t.Fatal("the turn must fail")
	}
	for _, want := range []string{"fallback list of role", "claude tried", "copilot tried", "grok tried"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("err %q lacks %q", err, want)
		}
	}
	if len(r.brains["gx10"].seen) != 0 {
		t.Error("gx10 took a turn the list had spent")
	}
}

func TestWithoutAFallbackKeyTheRouterStillScoresTheRest(t *testing.T) {
	r := fallbackRig(t, "[chat]\nbrain = \"claude\"\n")
	turn, _, err := r.run("explain it", TurnOpts{})
	if err != nil || turn.Brain != "gx10" {
		t.Fatalf("brain=%q err=%v", turn.Brain, err)
	}
}

func TestNoFallbackBeatsTheList(t *testing.T) {
	r := fallbackRig(t, chatRole)
	_, _, err := r.run("explain it", TurnOpts{NoFallback: true})
	if !errors.Is(err, ErrNoFallback) {
		t.Fatalf("err = %v", err)
	}
	if len(r.brains["copilot"].seen) != 0 {
		t.Error("copilot was asked though fallback is off")
	}
	// Also when the pinned brain is blocked, not failed.
	r.brains["claude"].err = nil
	r.found.Headroom = map[string]discover.Headroom{"claude": {Percent: 99, Threshold: 90, ResetsAt: t0.Add(3600e9)}}
	r.set.Refresh()
	if _, _, err := r.run("explain it", TurnOpts{NoFallback: true}); !errors.Is(err, ErrNoFallback) {
		t.Errorf("blocked pin: err = %v", err)
	}
}

func TestABrainPinUsesTheRolesFallbackList(t *testing.T) {
	r := fallbackRig(t, chatRole)
	r.brains["claude"].err = nil
	r.brains["grok"].err = &brain.DownError{Brain: "grok", Reason: "refused"}
	// --brain grok: the list is the role's; grok is tried, so copilot is next; the role's own pin is not in the walk.
	turn, _, err := r.run("explain it", TurnOpts{Pin: "grok"})
	if err != nil || turn.Brain != "copilot" {
		t.Fatalf("brain=%q err=%v", turn.Brain, err)
	}
	if got := r.brains["copilot"].seen[0].Effort; got != "high" {
		t.Errorf("copilot asked at %q", got)
	}
}

func TestAFallbackNameThatIsNotABrainIsAWarningNotAnError(t *testing.T) {
	r := fallbackRig(t, "[chat]\nbrain = \"claude\"\nfallback = [\"ghost\", \"grok\"]\n")
	if errs := r.set.ConfigErrors(); len(errs) != 0 {
		t.Errorf("config errors = %q", errs)
	}
	w := r.set.Warnings()
	if len(w) != 1 || !strings.Contains(w[0], `"ghost"`) {
		t.Errorf("warnings = %q", w)
	}
	if turn, _, err := r.run("explain it", TurnOpts{}); err != nil || turn.Brain != "grok" {
		t.Errorf("the unknown name is skipped: brain=%q err=%v", turn.Brain, err)
	}
	if rep := r.set.Report(); !strings.Contains(rep, "warning: roles.toml") || !strings.Contains(rep, "fallback: ghost, grok") {
		t.Errorf("report:\n%s", rep)
	}
}

// nativeFake is a fake brain that runs its own tools.
type nativeFake struct{ fake }

func (*nativeFake) Native() bool { return true }

func TestAConfinedTurnNeverPicksANativeBrain(t *testing.T) {
	r := newRig(t, spec("native"), spec("plain"))
	r.custom = map[string]brain.Brain{"native": &nativeFake{fake{replies: []string{"x"}}}}
	r.start()
	r.log(pass("native", "chat", strong)...) // the router likes it best
	if got, err := choose(t, r, TurnOpts{}); err != nil || got != "native" {
		t.Fatalf("pick = %q, err = %v: without --root the best brain is the native one", got, err)
	}
	if got, err := choose(t, r, TurnOpts{Confined: true}); err != nil || got != "plain" {
		t.Errorf("pick = %q, err = %v: under --root a native brain is not picked", got, err)
	}
	if got, err := choose(t, r, TurnOpts{Confined: true, Pin: "native", NoFallback: true}); err == nil {
		t.Errorf("a pinned native brain under --root gave %q, want an error", got)
	}
}
