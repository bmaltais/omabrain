package act

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/bmaltais/omabrain/internal/brain"
)

const (
	planOnly = `{"say":"I'm ready to implement the persistence flow...","more":false}`
	writeA   = `{"say":"writing","actions":[{"kind":"write","path":"a.txt","text":"x\n"}],"more":true}`
	badEdit  = `{"say":"editing","actions":[{"kind":"edit","path":"missing.txt","old":"a","new":"b"}],"more":true}`
	doneSay  = `{"say":"done"}`
)

// callKinds is why each call of a turn was made.
func callKinds(calls []Call) []CallKind {
	var ks []CallKind
	for _, c := range calls {
		ks = append(ks, c.Kind)
	}
	return ks
}

// A build or edit turn that ends with no file changed is nudged once, and the
// brain then makes the change. The nudge is not in the record: the next round
// does not see it.
func TestABuildTurnThatStopsWithNoFileChangedIsNudgedOnce(t *testing.T) {
	b := &scripted{replies: []string{planOnly, writeA, doneSay}}
	loop, root := newLoop(t, b)
	loop.Changes = true
	var calls []Call
	loop.OnCall = func(c Call) { calls = append(calls, c) }
	turn, err := loop.Run(context.Background(), "add a.txt")
	if err != nil || turn.Stop != StopDone || len(b.seen) != 3 || len(turn.Rounds) != 2 {
		t.Fatalf("err=%v stop=%v asks=%d rounds=%d", err, turn.Stop, len(b.seen), len(turn.Rounds))
	}
	if data, _ := os.ReadFile(filepath.Join(root, "a.txt")); string(data) != "x\n" {
		t.Errorf("the file = %q", data)
	}
	m := b.seen[1].Messages
	if len(m) != 3 || m[1].Role != brain.Assistant || m[1].Text != planOnly || m[2].Role != brain.User || m[2].Text != idleNudge || !m[1].Repair || !m[2].Repair {
		t.Errorf("the nudge = %+v", m)
	}
	if m := b.seen[2].Messages; len(m) != 3 || slices.ContainsFunc(m, func(x brain.Message) bool { return x.Repair }) {
		t.Errorf("the round after the nudge sees only the record: %+v", m)
	}
	if got, want := callKinds(calls), []CallKind{CallRound, CallNudge, CallRound}; !slices.Equal(got, want) {
		t.Errorf("call kinds = %v, want %v", got, want)
	}
}

// A second stop with no file changed ends the turn, as before the nudge.
func TestASecondStopWithNoFileChangedEndsTheTurn(t *testing.T) {
	const again = `{"say":"I am blocked: no write access","more":false}`
	b := &scripted{replies: []string{planOnly, again}}
	loop, _ := newLoop(t, b)
	loop.Changes = true
	turn, err := loop.Run(context.Background(), "add a.txt")
	if err != nil || turn.Stop != StopDone || len(b.seen) != 2 || len(turn.Rounds) != 1 || turn.Rounds[0].Answer.Say != "I am blocked: no write access" {
		t.Fatalf("err=%v stop=%v asks=%d rounds=%+v", err, turn.Stop, len(b.seen), turn.Rounds)
	}
}

// A chat turn is never nudged.
func TestAChatTurnIsNotNudged(t *testing.T) {
	b := &scripted{replies: []string{planOnly}}
	loop, _ := newLoop(t, b)
	turn, err := loop.Run(context.Background(), "explain it")
	if err != nil || turn.Stop != StopDone || len(b.seen) != 1 {
		t.Fatalf("err=%v stop=%v asks=%d", err, turn.Stop, len(b.seen))
	}
}

// A turn that changed a file is not nudged when it ends. A failed edit changed
// nothing, so a turn with only that is.
func TestATurnThatChangedAFileIsNotNudged(t *testing.T) {
	for name, tc := range map[string]struct {
		replies []string
		asks    int
	}{
		"a write ran":        {[]string{writeA, doneSay}, 2},
		"only a failed edit": {[]string{badEdit, doneSay, doneSay}, 3},
	} {
		t.Run(name, func(t *testing.T) {
			b := &scripted{replies: tc.replies}
			loop, _ := newLoop(t, b)
			loop.Changes = true
			turn, err := loop.Run(context.Background(), "add a.txt")
			if err != nil || turn.Stop != StopDone || len(b.seen) != tc.asks {
				t.Errorf("err=%v stop=%v asks=%d, want %d", err, turn.Stop, len(b.seen), tc.asks)
			}
		})
	}
}
