package act

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/bmaltais/omabrain/internal/brain"
)

// chain is a chooser that hands out its brains in order and keeps what it hears.
type chain struct {
	picks    []Pick
	next     int
	failed   []string // "name: error"
	attempts []Attempt
	finished []string // names
	turn     Turn
	logErr   error
}

func (c *chain) Choose() (Pick, error) {
	if c.next >= len(c.picks) {
		return Pick{}, errors.New("no brain left to take the turn: none given")
	}
	c.next++
	return c.picks[c.next-1], nil
}

func (c *chain) Failed(p Pick, a Attempt, err error) error {
	c.failed = append(c.failed, p.Name+": "+err.Error())
	c.attempts = append(c.attempts, a)
	return c.logErr
}

func (c *chain) Finished(p Pick, a Attempt, t Turn) error {
	c.finished = append(c.finished, p.Name)
	c.attempts = append(c.attempts, a)
	c.turn = t
	return c.logErr
}

func named(name string, b Brain) Pick { return Pick{Name: name, Brain: b, Why: "sampled"} }

func newChainLoop(t *testing.T, c Chooser) *Loop {
	t.Helper()
	root := t.TempDir()
	return &Loop{Chooser: c, Tools: FS{Root: root}, Dir: root}
}

func TestFallbackWhenABrainIsDown(t *testing.T) {
	down := &scripted{err: &brain.DownError{Brain: "a", Reason: "timeout"}}
	good := &scripted{replies: []string{`{"say":"ok","actions":[{"kind":"write","path":"x.txt","text":"1"}]}`, `{"say":"done"}`}}
	c := &chain{picks: []Pick{named("a", down), named("b", good)}}
	loop := newChainLoop(t, c)
	var notices []string
	var picked []string
	loop.OnNotice = func(s string) { notices = append(notices, s) }
	loop.OnPick = func(p Pick) { picked = append(picked, p.Name) }
	turn, err := loop.Run(context.Background(), "write x")
	if err != nil || turn.Stop != StopDone || turn.Brain != "b" {
		t.Fatalf("turn=%+v err=%v", turn, err)
	}
	if len(c.failed) != 1 || !strings.HasPrefix(c.failed[0], "a: brain a is down") || len(c.finished) != 1 || c.finished[0] != "b" {
		t.Errorf("failed=%v finished=%v", c.failed, c.finished)
	}
	if want := []string{"a failed (timeout), trying b..."}; fmt.Sprint(notices) != fmt.Sprint(want) {
		t.Errorf("notices = %q", notices)
	}
	if fmt.Sprint(picked) != "[a b]" {
		t.Errorf("picked = %v", picked)
	}
	if got := good.seen[0].Text(); got != down.seen[0].Text() {
		t.Errorf("the same round must go to the next brain; prompts differ:\n%s\n---\n%s", down.seen[0].Text(), got)
	}
}

func TestFallbackOnABadAnswerAndOnRepairsExhausted(t *testing.T) {
	bad := &scripted{err: &brain.AnswerError{Brain: "a", Reason: "tool event", Cause: brain.ErrToolUse}}
	junk := &scripted{replies: []string{"x", "x", "x"}}
	good := &scripted{replies: []string{`{"say":"fine"}`}}
	for name, first := range map[string]Brain{"bad answer": bad, "repairs exhausted": junk} {
		t.Run(name, func(t *testing.T) {
			c := &chain{picks: []Pick{named("a", first), named("b", good)}}
			good.seen = nil
			turn, err := newChainLoop(t, c).Run(context.Background(), "say hi")
			if err != nil || turn.Brain != "b" || len(c.failed) != 1 {
				t.Fatalf("turn=%+v err=%v failed=%v", turn, err, c.failed)
			}
			if name == "repairs exhausted" && (!strings.Contains(c.failed[0], "stayed invalid") || c.attempts[0].TokensIn != 30) {
				t.Errorf("failed=%v attempt=%+v (the three calls count)", c.failed, c.attempts[0])
			}
			if strings.Contains(good.seen[0].Text(), "refused") {
				t.Errorf("the next brain must start from the round's own prompt:\n%s", good.seen[0].Text())
			}
		})
	}
}

func TestNothingLeftFailsTheTurnWithBothReasons(t *testing.T) {
	down := &scripted{err: &brain.DownError{Brain: "a", Reason: "refused"}}
	c := &chain{picks: []Pick{named("a", down)}}
	_, err := newChainLoop(t, c).Run(context.Background(), "x")
	if err == nil || !brain.IsDown(err) || !strings.Contains(err.Error(), "no other brain: no brain left to take the turn") {
		t.Errorf("err = %v", err)
	}
	if len(c.finished) != 0 {
		t.Error("a turn that failed is not graded")
	}
	// No brain at all: the chooser's own error comes back.
	_, err = newChainLoop(t, &chain{}).Run(context.Background(), "x")
	if err == nil || !strings.Contains(err.Error(), "no brain left") {
		t.Errorf("err = %v", err)
	}
}

func TestLaterRoundFallsBackWithTheEarlierRounds(t *testing.T) {
	a := &scripted{replies: []string{`{"say":"one","actions":[{"kind":"write","path":"x.txt","text":"1"}],"more":true}`}, err: &brain.DownError{Brain: "a", Reason: "gone"}}
	b := &scripted{replies: []string{`{"say":"two"}`}}
	c := &chain{picks: []Pick{named("a", a), named("b", b)}}
	turn, err := newChainLoop(t, c).Run(context.Background(), "go")
	if err != nil || len(turn.Rounds) != 2 || turn.Brain != "b" {
		t.Fatalf("turn=%+v err=%v", turn, err)
	}
	// A brain that takes over gets the whole record as messages, from the start.
	if m := b.seen[0].Messages; len(m) != 3 || m[0].Role != brain.User || m[1].Role != brain.Assistant || m[2].Role != brain.User ||
		!strings.Contains(m[1].Text, `"say":"one"`) || !strings.Contains(m[2].Text, "write x.txt") {
		t.Errorf("the next brain must see round 1: %+v", m)
	}
	if c.turn.Evidence().FilesChanged != 1 {
		t.Errorf("the grade sees the whole turn: %+v", c.turn.Evidence())
	}
	// Each round names the brain that answered it and why that brain was picked (/cost).
	if r := turn.Rounds; r[0].Brain != "a" || r[0].Why != "sampled" || r[1].Brain != "b" || r[1].Why != "sampled" {
		t.Errorf("rounds name %s (%s) and %s (%s)", r[0].Brain, r[0].Why, r[1].Brain, r[1].Why)
	}
}

func TestCancelIsNotAFailure(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	b := &scripted{err: context.Canceled}
	c := &chain{picks: []Pick{named("a", b), named("b", b)}}
	_, err := newChainLoop(t, c).Run(ctx, "x")
	if !errors.Is(err, context.Canceled) || len(c.failed) != 0 || len(c.finished) != 0 {
		t.Errorf("err=%v failed=%v finished=%v", err, c.failed, c.finished)
	}
}

func TestALogErrorIsANoticeAndTheTurnGoesOn(t *testing.T) {
	c := &chain{logErr: errors.New("disk full"), picks: []Pick{
		named("a", &scripted{err: &brain.DownError{Brain: "a", Reason: "r"}}),
		named("b", &scripted{replies: []string{`{"say":"x"}`}})}}
	loop := newChainLoop(t, c)
	var got []string
	loop.OnNotice = func(s string) { got = append(got, s) }
	if _, err := loop.Run(context.Background(), "x"); err != nil {
		t.Fatal(err)
	}
	want := "[outcome log: disk full a failed (r), trying b... outcome log: disk full]"
	if fmt.Sprint(got) != want {
		t.Errorf("notices = %q", got)
	}
}

func TestEvidence(t *testing.T) {
	turn := Turn{Rounds: []Round{
		{Answer: Answer{Say: "x", Actions: []Action{Write{}}}, Results: []Result{
			{Action: Write{Path: "a.go"}, Output: "wrote"},
			{Action: Write{Path: "a.go"}, Output: "wrote"}, // the same file twice is one file
			{Action: Edit{Path: "b.go"}, Output: "edited"},
			{Action: Edit{Path: "c.go"}, Err: "no match"}, // a failed edit changes nothing
			{Action: Run{Cmd: "go test ./..."}, Output: "exit 1\nFAIL"},
			{Action: Run{Cmd: "sleep 99"}, Err: "timed out"},
			{Action: Read{Path: "a.go"}, Output: "x"},
		}},
	}}
	ev := turn.Evidence()
	if ev.FilesChanged != 2 || !ev.Answered || len(ev.Commands) != 2 || ev.Commands[0].Exit != 1 || ev.Commands[1].Exit != -1 {
		t.Errorf("evidence = %+v", ev)
	}
	if (Turn{Rounds: []Round{{}}}).Evidence().Answered {
		t.Error("an empty answer is not an answer")
	}
}

func TestEvidenceKeepsANativeRunsOwnExitCode(t *testing.T) {
	failed := brain.ToolCall{Kind: "execute", Input: "ls /nonexistent", Status: "failed", Exit: 2, Output: "ls: cannot access"}
	noCode := brain.ToolCall{Kind: "execute", Input: "sleep 99", Status: "failed"}
	ran := brain.ToolCall{Kind: "execute", Input: "true", Status: "completed"}
	turn := Turn{Rounds: []Round{{Answer: Answer{Say: "x"}, Results: []Result{
		{Action: Native{Call: failed}, Err: "failed"},
		{Action: Native{Call: noCode}, Err: "failed"},
		{Action: Native{Call: ran}, Output: "exit 0\n"},
	}}}}
	var got []int
	for _, c := range turn.Evidence().Commands {
		got = append(got, c.Exit)
	}
	if fmt.Sprint(got) != "[2 -1 0]" {
		t.Errorf("exits = %v, want [2 -1 0]", got)
	}
}

func TestReasonKeepsTheLastCauseOfATransportError(t *testing.T) {
	err := &brain.DownError{Brain: "a", Reason: `Post "http://127.0.0.1:9/v1/chat/completions": dial tcp 127.0.0.1:9: connect: connection refused`}
	if got := reason(err); got != "connection refused" {
		t.Errorf("reason = %q", got)
	}
	if got := reason(&brain.DownError{Brain: "a", Reason: "timed out after 180s"}); got != "timed out after 180s" {
		t.Errorf("reason = %q", got)
	}
}
