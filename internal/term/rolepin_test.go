package term

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/bmaltais/omabrain/internal/blend"
	"github.com/bmaltais/omabrain/internal/outcome"
)

// rolesRig is a terminal with the brains copilot and grok, and a role build
// that pins no brain.
func rolesRig(t *testing.T) (*rig, map[string]*fakeBrain) {
	reply := `{"say":"ok"}`
	brains := map[string]*fakeBrain{"copilot": {replies: []string{reply, reply, reply}}, "grok": {replies: []string{reply, reply}}}
	r := newRigWith(t, brains)
	if err := os.WriteFile(filepath.Join(r.config, "roles.toml"), []byte("[build]\neffort = \"low\"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	r.set.Refresh()
	return r, brains
}

// A request that names a role keeps the session's brain pin: the turn runs on
// that brain, with the role, and the outcome says it was pinned.
func TestARoleRequestKeepsTheSessionsBrainPin(t *testing.T) {
	r, brains := rolesRig(t)
	r.run(r.enter("/model copilot"))
	r.run(r.enter("/build explain it"))
	if len(brains["copilot"].seen) != 1 || len(brains["grok"].seen) != 0 {
		t.Fatalf("copilot saw %d, grok %d", len(brains["copilot"].seen), len(brains["grok"].seen))
	}
	if r.m.pin != "build copilot" {
		t.Errorf("the turn's pin = %q, want %q", r.m.pin, "build copilot")
	}
	ls, _ := outcome.Recent(filepath.Join(r.state, blend.LogName), 10)
	if len(ls) != 1 || ls[0].Role != "build" || ls[0].Brain != "copilot" || ls[0].Why != "pinned" {
		t.Errorf("log = %+v", ls)
	}
	if r.m.choice.Pin != "copilot" {
		t.Errorf("session pin = %+v, want copilot kept", r.m.choice)
	}
}

// A request that names a brain replaces the session's pin for that request
// only: the next request goes back to the session's brain.
func TestAGrokRequestReplacesThePinForItselfOnly(t *testing.T) {
	r, brains := rolesRig(t)
	r.run(r.enter("/model copilot"))
	r.run(r.enter("/grok explain it"))
	if len(brains["grok"].seen) != 1 || len(brains["copilot"].seen) != 0 {
		t.Fatalf("grok saw %d, copilot %d", len(brains["grok"].seen), len(brains["copilot"].seen))
	}
	if r.m.choice.Pin != "copilot" {
		t.Errorf("session pin = %+v after /grok, want copilot kept", r.m.choice)
	}
	r.run(r.enter("explain it again"))
	if len(brains["copilot"].seen) != 1 || len(brains["grok"].seen) != 1 {
		t.Errorf("copilot saw %d, grok %d after the next request", len(brains["copilot"].seen), len(brains["grok"].seen))
	}
}
