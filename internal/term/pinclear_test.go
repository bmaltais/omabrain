package term

import (
	"strings"
	"testing"

	"github.com/bmaltais/omabrain/internal/blend"
)

// A /model pin stays for the session across /clear: the status line shows it
// and the next request goes to it.
func TestAPinSurvivesClear(t *testing.T) {
	r, brains := pickerRig(t)
	pin := blend.Selection{Pin: "alpha", Model: "haiku"}
	r.m.choice = pin
	r.run(r.enter("/clear"))
	if r.m.choice != pin || !strings.Contains(r.status(), "alpha haiku") {
		t.Fatalf("after /clear: choice = %+v\nstatus: %s", r.m.choice, r.status())
	}
	r.run(r.enter("explain it"))
	if len(brains["alpha"].seen) != 1 || brains["alpha"].seen[0].Model != "haiku" {
		t.Errorf("after /clear alpha saw %d requests", len(brains["alpha"].seen))
	}
}
