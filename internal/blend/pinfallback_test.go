package blend

import (
	"context"
	"slices"
	"strings"
	"testing"

	"github.com/bmaltais/omabrain/internal/brain"
)

// A pin whose brain fails its tool check is not a draw: the router takes the
// turn, and the pick says so as "fallback", with one notice that names the brain.
func TestAPinThatFailsItsToolCheckIsAFallbackNotADraw(t *testing.T) {
	c := &checked{version: "1.0", verdict: brain.Verdict{Reason: "asked to list its tools, it did not answer NONE: Bash"}}
	r := withChecked(t, c)
	ch, err := r.set.NewTurn(context.Background(), "explain it", TurnOpts{Pin: "claude"})
	if err != nil {
		t.Fatal(err)
	}
	p, err := ch.Choose()
	if err != nil || p.Name != "other" || p.Why != "fallback" {
		t.Fatalf("pick = %+v, err = %v: a pin the check left out is a fallback, not a draw", p, err)
	}
	r.idle()
	if _, warns := r.told(); !slices.ContainsFunc(warns, func(s string) bool { return strings.Contains(s, "claude left out") }) {
		t.Errorf("no notice says the pin was left out: %q", warns)
	}
}
