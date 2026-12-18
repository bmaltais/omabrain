package act

import (
	"context"
	"slices"
	"strings"
	"testing"

	"github.com/bmaltais/omabrain/internal/brain"
)

// blockThenSay is an empty tool-call block before a plain say, as claude writes it.
const blockThenSay = "<invoke name=\"x\">\n</invoke>\n" + doneSay

// A chat turn takes a say that follows an empty tool-call block: no repair.
func TestAnEmptyToolBlockBeforeASayIsNotRepairedInAChatTurn(t *testing.T) {
	b := &scripted{replies: []string{blockThenSay}}
	loop, _ := newLoop(t, b)
	turn, err := loop.Run(context.Background(), "explain x")
	if err != nil || turn.Stop != StopDone || len(b.seen) != 1 || len(turn.Rounds) != 1 || turn.Rounds[0].Repairs != 0 {
		t.Fatalf("err=%v stop=%v asks=%d", err, turn.Stop, len(b.seen))
	}
}

// A build or edit turn whose say follows an empty tool-call block is asked once
// for the actions or a stop; its next say ends the turn.
func TestAnEmptyToolBlockBeforeASayIsNudgedOnceInABuildTurn(t *testing.T) {
	b := &scripted{replies: []string{writeA, blockThenSay, doneSay}}
	loop, _ := newLoop(t, b)
	loop.Changes = true
	var calls []Call
	loop.OnCall = func(c Call) { calls = append(calls, c) }
	turn, err := loop.Run(context.Background(), "add a.txt")
	if err != nil || turn.Stop != StopDone || len(b.seen) != 3 {
		t.Fatalf("err=%v stop=%v asks=%d", err, turn.Stop, len(b.seen))
	}
	m := b.seen[2].Messages
	if last := m[len(m)-1]; last.Role != brain.User || last.Text != blockText || !last.Repair {
		t.Errorf("the nudge = %+v", last)
	}
	if got, want := callKinds(calls), []CallKind{CallRound, CallRound, CallRepair}; !slices.Equal(got, want) {
		t.Errorf("call kinds = %v, want %v", got, want)
	}
}

// A build or edit turn whose answer announces its work in words, with no JSON
// object, is asked for the actions it described.
func TestAnAnnouncedActionWithNoJSONGetsTheShortNudge(t *testing.T) {
	const announce = "I'll write the file.\n<invoke name=\"x\">\n</invoke>"
	b := &scripted{replies: []string{announce, writeA, doneSay}}
	loop, _ := newLoop(t, b)
	loop.Changes = true
	var calls []Call
	loop.OnCall = func(c Call) { calls = append(calls, c) }
	turn, err := loop.Run(context.Background(), "add a.txt")
	if err != nil || turn.Stop != StopDone || len(b.seen) != 3 {
		t.Fatalf("err=%v stop=%v asks=%d", err, turn.Stop, len(b.seen))
	}
	m := b.seen[1].Messages
	if last := m[len(m)-1]; last.Text != announceText || !last.Repair {
		t.Errorf("the repair = %+v", last)
	}
	if got, want := callKinds(calls), []CallKind{CallRound, CallRepair, CallRound}; !slices.Equal(got, want) {
		t.Errorf("call kinds = %v, want %v", got, want)
	}
}

// A chat turn with the same sentence keeps the full repair.
func TestAnAnnouncementInAChatTurnKeepsTheFullRepair(t *testing.T) {
	b := &scripted{replies: []string{"I'll explain it.", doneSay}}
	loop, _ := newLoop(t, b)
	turn, err := loop.Run(context.Background(), "explain x")
	if err != nil || turn.Stop != StopDone || len(b.seen) != 2 {
		t.Fatalf("err=%v stop=%v asks=%d", err, turn.Stop, len(b.seen))
	}
	m := b.seen[1].Messages
	if last := m[len(m)-1]; !strings.Contains(last.Text, "JSON object") {
		t.Errorf("the repair = %q", last.Text)
	}
}
