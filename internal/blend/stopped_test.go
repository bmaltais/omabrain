package blend

import (
	"context"
	"testing"

	"github.com/bmaltais/omabrain/internal/act"
	"github.com/bmaltais/omabrain/internal/outcome"
)

// A stopped runaway is one fail line for the brain and the model that answered,
// with why "stopped" in place of the router's reason (docs/tool-loop.md, "Cancel").
func TestAStoppedTurnIsAFailLineWithItsModelAndWhyStopped(t *testing.T) {
	r := newRig(t, spec("a"))
	ch, err := r.set.NewTurn(context.Background(), "add a file f.txt", TurnOpts{})
	if err != nil {
		t.Fatal(err)
	}
	if err := ch.Failed(act.Pick{Name: "a", Why: "sampled"}, act.Attempt{Model: "m-1", Rounds: 5}, act.ErrStopped); err != nil {
		t.Fatal(err)
	}
	ls := r.lines()
	if len(ls) != 1 || ls[0].Result != outcome.Fail || ls[0].Brain != "a" || ls[0].Model != "m-1" || ls[0].Why != outcome.WhyStopped || ls[0].Rounds != 5 {
		t.Errorf("lines = %+v, want one fail of a with model m-1, why stopped, 5 rounds", ls)
	}
}
