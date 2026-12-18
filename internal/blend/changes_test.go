package blend

import (
	"context"
	"testing"

	"github.com/bmaltais/omabrain/internal/act"
)

// Attach tells the loop whether its turn is meant to change files: a build or
// edit request is, a chat one is not (the idle nudge, docs/tool-loop.md).
func TestAttachTellsTheLoopWhetherTheTurnChangesFiles(t *testing.T) {
	for request, want := range map[string]bool{"add a file f.txt": true, "run the tests": true, "explain it": false} {
		r := newRig(t, spec("a"))
		ch, err := r.set.NewTurn(context.Background(), request, TurnOpts{})
		if err != nil {
			t.Fatal(err)
		}
		loop := &act.Loop{}
		ch.Attach(nil, loop)
		if loop.Changes != want {
			t.Errorf("%q: Changes = %v, want %v", request, loop.Changes, want)
		}
	}
}
