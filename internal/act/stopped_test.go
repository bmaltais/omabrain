package act

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/bmaltais/omabrain/internal/brain"
)

// stopBrain is a brain the person stops on its call n: that call is cancelled,
// as Ctrl+C cancels it. Every other call answers reply(call).
type stopBrain struct {
	n      int
	cancel context.CancelFunc
	reply  func(call int) string
	calls  int
}

func (s *stopBrain) Ask(ctx context.Context, _ brain.Request) (brain.Reply, error) {
	s.calls++
	if s.calls == s.n {
		s.cancel()
		return brain.Reply{}, ctx.Err()
	}
	return brain.Reply{Text: s.reply(s.calls), Model: "fake-1", TokensIn: 10, TokensOut: 5, CostUSD: 0.25}, nil
}

// stopTools are the tools of a turn the person stops during its n-th command:
// the command returns, and the cancel comes with it, as Ctrl+C does mid-action.
type stopTools struct {
	FS
	n      int
	cancel context.CancelFunc
	runs   int
}

func (s *stopTools) Run(_ context.Context, _, _ string, _ time.Duration) (string, error) {
	s.runs++
	if s.runs == s.n {
		s.cancel()
	}
	return "exit 0\n", nil
}

// Each reply names a file or a command of its own, so that three rounds with
// the same actions (MaxRepeats) do not end the turn before the stop.
func stopRead(i int) string {
	return fmt.Sprintf(`{"actions":[{"kind":"read","path":"f%d.txt"}],"more":true}`, i)
}

func stopWrite(i int) string {
	return fmt.Sprintf(`{"actions":[{"kind":"write","path":"f%d.txt","text":"1"}],"more":true}`, i)
}

func stopRun(i int) string {
	return fmt.Sprintf(`{"actions":[{"kind":"run","cmd":"echo %d"}],"more":true}`, i)
}

// runStoppedByCall runs a turn that the person stops on call n of its brain.
func runStoppedByCall(t *testing.T, changes bool, n int, reply func(int) string) (*chain, Turn) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	c := &chain{picks: []Pick{named("a", &stopBrain{n: n, cancel: cancel, reply: reply})}}
	loop := newChainLoop(t, c)
	loop.Changes = changes
	turn, err := loop.Run(ctx, "x")
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v, want the person's stop", err)
	}
	return c, turn
}

// runStoppedInCommand runs a build turn that the person stops during the first
// command of its n-th round.
func runStoppedInCommand(t *testing.T, n int) *chain {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	c := &chain{picks: []Pick{named("a", &stopBrain{reply: stopRun})}}
	loop := newChainLoop(t, c)
	loop.Changes = true
	loop.Tools = &stopTools{FS: loop.Tools.(FS), n: n, cancel: cancel}
	_, err := loop.Run(ctx, "x")
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v, want the person's stop", err)
	}
	return c
}

func TestAStoppedRunawayBuildTurnIsOneFailOfItsLastBrain(t *testing.T) {
	c, turn := runStoppedByCall(t, true, 6, stopRead)
	if len(turn.Rounds) != 5 {
		t.Fatalf("rounds = %d, want the five that finished", len(turn.Rounds))
	}
	if len(c.failed) != 1 || c.failed[0] != "a: the person stopped the turn" {
		t.Fatalf("failed = %q, want one fail for the brain", c.failed)
	}
	if len(c.finished) != 0 {
		t.Errorf("a stopped turn is not graded: finished = %v", c.finished)
	}
	if got := c.attempts[0]; got.Model != "fake-1" || got.Rounds != 5 {
		t.Errorf("attempt = %+v, want the model that answered and its five rounds", got)
	}
}

func TestAStopDuringTheActionsOfARunawayRoundIsLoggedToo(t *testing.T) {
	c := runStoppedInCommand(t, 6)
	if len(c.failed) != 1 || c.attempts[0].Rounds != 5 {
		t.Fatalf("failed = %q attempts = %+v, want one fail after five finished rounds", c.failed, c.attempts)
	}
}

func TestAStopBeforeTheFifthRoundLogsNothing(t *testing.T) {
	c, _ := runStoppedByCall(t, true, 5, stopRead)
	if len(c.failed) != 0 {
		t.Errorf("four rounds, then a stop: failed = %q, want none", c.failed)
	}
	c2 := runStoppedInCommand(t, 4)
	if len(c2.failed) != 0 {
		t.Errorf("four rounds, then a stop in a command: failed = %q, want none", c2.failed)
	}
}

func TestAStopOfAChatTurnLogsNothing(t *testing.T) {
	c, _ := runStoppedByCall(t, false, 6, stopRead)
	if len(c.failed) != 0 {
		t.Errorf("a chat turn stopped after six rounds: failed = %q, want none", c.failed)
	}
}

func TestAStopAfterAFileChangedLogsNothing(t *testing.T) {
	c, _ := runStoppedByCall(t, true, 6, func(i int) string {
		if i == 1 {
			return stopWrite(i)
		}
		return stopRead(i)
	})
	if len(c.failed) != 0 {
		t.Errorf("a turn that wrote a file, then stopped: failed = %q, want none", c.failed)
	}
}
