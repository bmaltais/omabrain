package act

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/bmaltais/omabrain/internal/brain"
)

// liveFake answers like a live process: the first call is sent every message,
// a later one only the newest, and a call after `restartAt` replayed them all.
type liveFake struct {
	scripted
	restartAt map[int]bool // call numbers (from 0) that start a new process
}

func (l *liveFake) Ask(ctx context.Context, req brain.Request) (brain.Reply, error) {
	r, err := l.scripted.Ask(ctx, req)
	n := len(l.seen) - 1
	if err == nil {
		r.Fresh = 1
		if n == 0 || l.restartAt[n] {
			r.Fresh, r.Replayed = 0, n > 0
		}
	}
	return r, err
}

func calls(loop *Loop) *[]Call {
	var got []Call
	loop.OnCall = func(c Call) { got = append(got, c) }
	return &got
}

func TestOnCallSeesEveryAskWithItsKindAndWhatWasSent(t *testing.T) {
	b := &liveFake{scripted: scripted{replies: []string{
		"not json", // repair
		`{"say":"a","actions":[{"kind":"read","path":"x.txt"}],"more":true}`,
		`{"say":"done"}`,
	}}, restartAt: map[int]bool{1: true}}
	loop, _ := newLoop(t, b)
	got := calls(loop)
	c := &chain{picks: []Pick{named("a", b)}}
	loop.Chooser = c
	turn, err := loop.Run(context.Background(), "do it")
	if err != nil || len(turn.Rounds) != 2 || len(*got) != 3 {
		t.Fatalf("err=%v rounds=%d calls=%d", err, len(turn.Rounds), len(*got))
	}
	want := []struct {
		kind     CallKind
		round    int
		replayed bool
		sent     int
	}{{CallRound, 1, false, 1}, {CallRepair, 1, true, 3}, {CallRound, 2, false, 1}}
	for i, w := range want {
		g := (*got)[i]
		if g.Kind != w.kind || g.Round != w.round || g.Replayed != w.replayed || len(g.Sent) != w.sent || g.Brain != "a" || g.Raw != b.replies[i] {
			t.Errorf("call %d = %+v, want kind %s round %d replayed %v sent %d", i, g, w.kind, w.round, w.replayed, w.sent)
		}
		if g.Model != "fake-1" || g.TokensIn != 10 || g.TokensOut != 5 || g.CostUSD != 0.25 {
			t.Errorf("call %d usage = %+v", i, g)
		}
	}
	if !strings.Contains((*got)[0].Sent[0].Text, "# Request\ndo it") || !strings.Contains((*got)[2].Sent[0].Text, "Results:") {
		t.Errorf("sent = %+v / %+v", (*got)[0].Sent, (*got)[2].Sent)
	}
	// The outcome line counts what the transcript shows.
	if a := c.attempts[0]; a.Rounds != 2 || a.Repairs != 1 || a.Restarts != 1 {
		t.Errorf("attempt = %+v, want 2 rounds, 1 repair, 1 restart", a)
	}
}

func TestOnCallSeesANudgeAFailedCallAndTheFallback(t *testing.T) {
	refuser := &scripted{replies: []string{"I can't help with that.", "I can't help with that.", `{"say":"never reached"}`}}
	down := &scripted{err: &brain.DownError{Brain: "b", Reason: "gone"}}
	good := &scripted{replies: []string{`{"say":"fine"}`}}
	c := &chain{picks: []Pick{named("a", refuser), named("b", down), named("c", good)}}
	loop := newChainLoop(t, c)
	got := calls(loop)
	if _, err := loop.Run(context.Background(), "x"); err != nil {
		t.Fatal(err)
	}
	var kinds []string
	for _, call := range *got {
		kinds = append(kinds, call.Brain+":"+string(call.Kind))
	}
	want := "a:round a:nudge b:fallback c:fallback"
	if strings.Join(kinds, " ") != want {
		t.Errorf("calls = %v, want %s", kinds, want)
	}
	if failed := (*got)[2]; failed.Err == "" || failed.Raw != "" {
		t.Errorf("a failed call carries its error and no reply: %+v", failed)
	}
}

func TestOnCallSeesACancelledCall(t *testing.T) {
	b := &scripted{err: context.Canceled}
	loop, _ := newLoop(t, b)
	got := calls(loop)
	if _, err := loop.Run(context.Background(), "x"); !errors.Is(err, context.Canceled) && err == nil {
		t.Fatalf("err = %v", err)
	}
	if len(*got) != 1 || !strings.Contains((*got)[0].Err, "canceled") {
		t.Errorf("calls = %+v", *got)
	}
}
