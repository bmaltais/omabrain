package blend

import (
	"context"
	"errors"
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
	ch, err := r.set.NewTurn(context.Background(), "explain it", TurnOpts{Pin: "claude-native"})
	if err != nil {
		t.Fatal(err)
	}
	p, err := ch.Choose()
	if err != nil || p.Name != "other" || p.Why != "fallback" {
		t.Fatalf("pick = %+v, err = %v: a pin the check left out is a fallback, not a draw", p, err)
	}
	r.idle()
	if _, warns := r.told(); !slices.ContainsFunc(warns, func(s string) bool { return strings.Contains(s, "claude-native left out") }) {
		t.Errorf("no notice says the pin was left out: %q", warns)
	}
}

// A name of a removed protocol arm (issue #106) is not mapped to the native brain, whose tools are on: the error says what to write.
func TestARemovedProtocolArmIsRefusedWithTheNativeNameToUse(t *testing.T) {
	r := newRig(t, spec("claude-native"), spec("other"))
	for name, opts := range map[string]TurnOpts{"a --brain pin": {Pin: "claude"}, "a role": {Role: "claude"}} {
		_, err := r.set.NewTurn(context.Background(), "explain it", opts)
		if !errors.Is(err, ErrUnknownPin) || !strings.Contains(err.Error(), `write "claude-native"`) {
			t.Errorf("%s: err = %v, want ErrUnknownPin that names claude-native", name, err)
		}
	}
	if _, err := r.set.Select("grok"); !errors.Is(err, ErrUnknownPin) || !strings.Contains(err.Error(), `write "grok-native"`) {
		t.Errorf("/model grok: err = %v", err)
	}
	if _, err := r.set.NewTurn(context.Background(), "explain it", TurnOpts{Pin: "other"}); err != nil {
		t.Errorf("a plain unknown name's hint must not break a good pin: %v", err)
	}
}
