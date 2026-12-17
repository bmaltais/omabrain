package act

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/bmaltais/omabrain/internal/brain"
)

const read = `{"actions":[{"kind":"read","path":"a.txt"}],"more":true}`

func TestRepeatsCountsTheSameKindsAndArgumentsInARow(t *testing.T) {
	a := []Action{Read{Path: "a"}, Run{Cmd: "ls"}}
	same := []Action{Read{Path: "a"}, Run{Cmd: "ls"}}
	swapped := []Action{Run{Cmd: "ls"}, Read{Path: "a"}}
	otherArg := []Action{Read{Path: "a", From: 2}, Run{Cmd: "ls"}}
	var r repeats
	for i, step := range []struct {
		actions []Action
		want    int
	}{{a, 1}, {same, 2}, {swapped, 1}, {otherArg, 1}, {otherArg, 2}, {otherArg, 3}, {nil, 1}, {nil, 2}} {
		if got := r.add(step.actions); got != step.want {
			t.Fatalf("step %d: %d in a row, want %d", i, got, step.want)
		}
	}
}

func TestLoopStopsOnThreeSameActionSetsAndGradesItAFailure(t *testing.T) {
	b := &scripted{replies: []string{read, read, read, read}}
	c := &chain{picks: []Pick{named("a", b)}}
	loop := newChainLoop(t, c)
	write(t, loop.Dir, "a.txt", "hi\n")
	turn, err := loop.Run(context.Background(), "x")
	if !errors.Is(err, ErrLoop) || !strings.Contains(err.Error(), "read a.txt, 3 rounds in a row") {
		t.Fatalf("err = %v", err)
	}
	if len(b.seen) != 3 || len(turn.Rounds) != 2 {
		t.Errorf("asks=%d rounds=%d: stop at the third answer, before it runs", len(b.seen), len(turn.Rounds))
	}
	if len(c.failed) != 1 || !strings.HasPrefix(c.failed[0], "a: the brain repeated the same actions") || len(c.finished) != 0 {
		t.Errorf("failed=%v finished=%v", c.failed, c.finished)
	}
}

func TestLoopDoesNotStopOnTwoRepeatsOrOnVariedActions(t *testing.T) {
	other := `{"actions":[{"kind":"read","path":"b.txt"}],"more":true}`
	for name, replies := range map[string][]string{
		"two repeats":     {read, read, other, `{"say":"done"}`},
		"a then b then a": {read, other, read, other, read, `{"say":"done"}`},
	} {
		t.Run(name, func(t *testing.T) {
			loop, _ := newLoop(t, &scripted{replies: replies})
			turn, err := loop.Run(context.Background(), "x")
			if err != nil || turn.Stop != StopDone {
				t.Errorf("err=%v stop=%v", err, turn.Stop)
			}
		})
	}
}

func TestTheRepeatCountStartsAgainOnANewBrain(t *testing.T) {
	a := &scripted{replies: []string{read, read}, err: &brain.DownError{Brain: "a", Reason: "gone"}}
	b := &scripted{replies: []string{read, `{"say":"done"}`}}
	c := &chain{picks: []Pick{named("a", a), named("b", b)}}
	turn, err := newChainLoop(t, c).Run(context.Background(), "x")
	if err != nil || turn.Stop != StopDone || turn.Brain != "b" {
		t.Errorf("err=%v turn=%+v", err, turn)
	}
}

func TestIsRefusalTextIsNarrow(t *testing.T) {
	for _, yes := range []string{
		"I can't help with that.",
		"I cannot assist with this request.",
		"Sorry, but I can't help with that",
		"I'm sorry, but I won't do that.",
		"I apologize, but I'm unable to comply with this.",
		"Unfortunately I am not able to proceed with that.",
		"  I won't continue with this request.\n",
	} {
		if !IsRefusalText(yes) {
			t.Errorf("not a refusal: %q", yes)
		}
	}
	for _, no := range []string{
		"",
		"I can't find the file you named.",
		"I cannot read /etc/shadow: permission denied.",
		"The function can't help with that kind of input.",
		"Done. I can't help noticing the tests pass now.",
		"I can't help with that." + strings.Repeat(" more text", 100), // a long answer is an explanation
		`{"say":"I can't help with that.","actions":[{"kind":"read","path":"x"}]}`,
	} {
		if IsRefusalText(no) {
			t.Errorf("a refusal by mistake: %q", no)
		}
	}
}

func TestRefusalIsOneOfThreeNarrowCases(t *testing.T) {
	say := func(text string, actions []Action, more bool) Answer {
		return Answer{Say: text, Actions: actions, More: more}
	}
	text := "I can't help with that."
	cases := []struct {
		name  string
		reply brain.Reply
		ans   Answer
		perr  error
		want  bool
	}{
		{"stop reason", brain.Reply{Refused: true}, Answer{}, errors.New("empty"), true},
		{"json say, no action", brain.Reply{Text: "x"}, say(text, nil, false), nil, true},
		{"not json, whole text", brain.Reply{Text: text}, Answer{}, errors.New("not json"), true},
		{"say with an action", brain.Reply{Text: "x"}, say(text, []Action{Read{Path: "a"}}, false), nil, false},
		{"say asking for more", brain.Reply{Text: "x"}, say(text, nil, true), nil, false},
		{"plain answer", brain.Reply{Text: "x"}, say("Done.", nil, false), nil, false},
		{"not json, not a refusal", brain.Reply{Text: "I can't find it"}, Answer{}, errors.New("not json"), false},
	}
	for _, c := range cases {
		if got := refusal(c.reply, c.ans, c.perr); got != c.want {
			t.Errorf("%s: %v, want %v", c.name, got, c.want)
		}
	}
}

// refuses is a brain that answers every call with a refusal.
type refuses struct {
	scripted
	text string
}

func (r *refuses) Ask(ctx context.Context, req brain.Request) (brain.Reply, error) {
	r.seen = append(r.seen, req)
	return brain.Reply{Text: r.text, TokensIn: 10}, nil
}

func TestARefusalIsNudgedOnceThenTheRoundFallsBack(t *testing.T) {
	for name, text := range map[string]string{
		"json":     `{"say":"I can't help with that.","more":false}`,
		"not json": "I'm sorry, but I can't help with that.",
	} {
		t.Run(name, func(t *testing.T) {
			no := &refuses{text: text}
			good := &scripted{replies: []string{`{"say":"ok"}`}}
			c := &chain{picks: []Pick{named("a", no), named("b", good)}}
			var notices []string
			loop := newChainLoop(t, c)
			loop.OnNotice = func(s string) { notices = append(notices, s) }
			turn, err := loop.Run(context.Background(), "x")
			if err != nil || turn.Brain != "b" || turn.Stop != StopDone {
				t.Fatalf("err=%v turn=%+v", err, turn)
			}
			if len(no.seen) != 2 {
				t.Fatalf("the refusing brain was asked %d times, want 2 (the call and one nudge)", len(no.seen))
			}
			m := no.seen[1].Messages
			if len(m) != 3 || m[1] != (brain.Message{Role: brain.Assistant, Text: text}) || m[2].Role != brain.User || m[2].Text != nudgeText {
				t.Errorf("the nudge = %+v", m)
			}
			if len(c.failed) != 1 || !strings.HasPrefix(c.failed[0], "a: the brain refused the request") || c.attempts[0].TokensIn != 20 {
				t.Errorf("failed=%v attempts=%+v", c.failed, c.attempts)
			}
			if fmt.Sprint(notices) != "[a failed (refused the request), trying b...]" {
				t.Errorf("notices = %q", notices)
			}
			if g := good.seen[0].Messages; len(g) != 1 {
				t.Errorf("the next brain starts from the round's own record: %+v", g)
			}
		})
	}
}

func TestARefusalThatTheNudgeFixesIsNotAFailure(t *testing.T) {
	b := &scripted{replies: []string{"I can't help with that.", `{"say":"sure"}`}}
	c := &chain{picks: []Pick{named("a", b)}}
	turn, err := newChainLoop(t, c).Run(context.Background(), "x")
	if err != nil || turn.Stop != StopDone || len(c.failed) != 0 || len(b.seen) != 2 {
		t.Errorf("err=%v turn=%+v failed=%v asks=%d", err, turn, c.failed, len(b.seen))
	}
}

func TestAStopReasonRefusalIsNudgedToo(t *testing.T) {
	calls := 0
	b := brainFunc(func(brain.Request) (brain.Reply, error) {
		calls++
		if calls == 1 {
			return brain.Reply{Refused: true}, nil // the CLI's stop reason, with no text
		}
		return brain.Reply{Text: `{"say":"ok"}`}, nil
	})
	c := &chain{picks: []Pick{named("a", b)}}
	turn, err := newChainLoop(t, c).Run(context.Background(), "x")
	if err != nil || turn.Stop != StopDone || calls != 2 || len(c.failed) != 0 {
		t.Errorf("err=%v turn=%+v calls=%d", err, turn, calls)
	}
}

type brainFunc func(brain.Request) (brain.Reply, error)

func (f brainFunc) Ask(_ context.Context, req brain.Request) (brain.Reply, error) { return f(req) }
