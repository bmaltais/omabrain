package act

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/bmaltais/omabrain/internal/brain"
)

// scripted is a fake brain: it returns its replies in order and keeps the
// requests it was sent.
type scripted struct {
	replies []string
	err     error // returned once the replies run out, when set
	seen    []brain.Request
}

func (s *scripted) Ask(_ context.Context, req brain.Request) (brain.Reply, error) {
	s.seen = append(s.seen, req)
	n := len(s.seen) - 1
	if n >= len(s.replies) {
		if s.err != nil {
			return brain.Reply{}, s.err
		}
		return brain.Reply{}, errors.New("the script ran out")
	}
	return brain.Reply{Text: s.replies[n], Model: "fake-1", TokensIn: 10, TokensOut: 5, CostUSD: 0.25}, nil
}

func newLoop(t *testing.T, b Brain) (*Loop, string) {
	t.Helper()
	root := t.TempDir()
	return &Loop{Chooser: &Fixed{Name: "fake", Brain: b, Model: "haiku", Effort: "low"}, Tools: FS{Root: root}, Dir: root}, root
}

func TestLoopRunsActionsAndFeedsResultsBack(t *testing.T) {
	b := &scripted{replies: []string{
		`{"say":"making it","actions":[{"kind":"write","path":"hello.txt","text":"hi\n"},{"kind":"run","cmd":"cat hello.txt"}],"more":true}`,
		`{"say":"done: hello.txt holds hi"}`,
	}}
	loop, root := newLoop(t, b)
	var shown []Round
	loop.OnRound = func(r Round) { shown = append(shown, r) }
	turn, err := loop.Run(context.Background(), "create hello.txt")
	if err != nil {
		t.Fatal(err)
	}
	if turn.Stop != StopDone || len(turn.Rounds) != 2 || len(shown) != 2 {
		t.Fatalf("stop=%v rounds=%d shown=%d", turn.Stop, len(turn.Rounds), len(shown))
	}
	if data, _ := os.ReadFile(filepath.Join(root, "hello.txt")); string(data) != "hi\n" {
		t.Errorf("file = %q", data)
	}
	if got := turn.Rounds[0].Results[1]; !got.OK() || !strings.Contains(got.Output, "hi") {
		t.Errorf("run result = %+v", got)
	}
	first, second := b.seen[0], b.seen[1]
	if first.System != System || first.Model != "haiku" || first.Effort != "low" {
		t.Errorf("first request = %+v", first)
	}
	if !strings.Contains(first.Prompt, "Working folder: "+root) || !strings.Contains(first.Prompt, "# Request\ncreate hello.txt") || strings.Contains(first.Prompt, "Round 1") {
		t.Errorf("first prompt = %q", first.Prompt)
	}
	for _, want := range []string{"# Request\ncreate hello.txt", "## Round 1", `"kind":"write"`, "write hello.txt:\nwrote 3 bytes", "run cat hello.txt:\nexit 0\nhi"} {
		if !strings.Contains(second.Prompt, want) {
			t.Errorf("second prompt lacks %q:\n%s", want, second.Prompt)
		}
	}
	if turn.TokensIn != 20 || turn.TokensOut != 10 || turn.CostUSD != 0.5 || turn.Model != "fake-1" {
		t.Errorf("usage = %+v", turn)
	}
}

func TestLoopStopsWhenMoreIsFalseEvenWithFailedActions(t *testing.T) {
	b := &scripted{replies: []string{`{"actions":[{"kind":"read","path":"missing.txt"}]}`}}
	loop, _ := newLoop(t, b)
	turn, err := loop.Run(context.Background(), "x")
	if err != nil || turn.Stop != StopDone || len(b.seen) != 1 {
		t.Fatalf("err=%v stop=%v asks=%d", err, turn.Stop, len(b.seen))
	}
	if r := turn.Rounds[0].Results[0]; r.OK() || !strings.Contains(r.Err, "no such file") {
		t.Errorf("result = %+v", r)
	}
}

func TestLoopRepairsAnInvalidAnswerTwiceAtMost(t *testing.T) {
	bad := `{"actions":[{"kind":"delete","path":"a"}]}`
	t.Run("fixed on the second repair", func(t *testing.T) {
		b := &scripted{replies: []string{bad, "not json", `{"say":"ok"}`}}
		loop, _ := newLoop(t, b)
		turn, err := loop.Run(context.Background(), "x")
		if err != nil || len(turn.Rounds) != 1 || turn.Rounds[0].Repairs != 2 {
			t.Fatalf("err=%v turn=%+v", err, turn)
		}
		if p := b.seen[1].Prompt; !strings.Contains(p, "unknown kind \"delete\"") || !strings.Contains(p, bad) {
			t.Errorf("repair prompt does not send back the error and the answer:\n%s", p)
		}
		if turn.TokensIn != 30 {
			t.Errorf("repairs must count in the usage: %d", turn.TokensIn)
		}
	})
	t.Run("a third bad answer stops the turn", func(t *testing.T) {
		b := &scripted{replies: []string{bad, bad, bad, `{"say":"never asked"}`}}
		loop, _ := newLoop(t, b)
		_, err := loop.Run(context.Background(), "x")
		if !errors.Is(err, ErrRepairs) || len(b.seen) != 3 {
			t.Errorf("err=%v asks=%d", err, len(b.seen))
		}
	})
	t.Run("the repair is not kept in later rounds", func(t *testing.T) {
		b := &scripted{replies: []string{"junk", `{"actions":[{"kind":"run","cmd":"true"}],"more":true}`, `{"say":"end"}`}}
		loop, _ := newLoop(t, b)
		if _, err := loop.Run(context.Background(), "x"); err != nil {
			t.Fatal(err)
		}
		if strings.Contains(b.seen[2].Prompt, "junk") || strings.Contains(b.seen[2].Prompt, "# Repair") {
			t.Errorf("round 2 prompt holds the repair:\n%s", b.seen[2].Prompt)
		}
	})
}

func TestLoopStopsAtTheRoundLimit(t *testing.T) {
	again := `{"actions":[{"kind":"run","cmd":"true"}],"more":true}`
	replies := make([]string, 30)
	for i := range replies {
		replies[i] = again
	}
	b := &scripted{replies: replies}
	loop, _ := newLoop(t, b)
	turn, err := loop.Run(context.Background(), "x")
	if err != nil || turn.Stop != StopRounds || len(turn.Rounds) != MaxRounds || len(b.seen) != MaxRounds {
		t.Errorf("err=%v stop=%v rounds=%d asks=%d", err, turn.Stop, len(turn.Rounds), len(b.seen))
	}
}

func TestLoopReturnsTheBrainErrorAndTheTurnSoFar(t *testing.T) {
	down := &brain.DownError{Brain: "claude", Reason: "gone"}
	b := &scripted{replies: []string{`{"actions":[{"kind":"run","cmd":"true"}],"more":true}`}, err: down}
	loop, _ := newLoop(t, b)
	turn, err := loop.Run(context.Background(), "x")
	if !brain.IsDown(err) || len(turn.Rounds) != 1 {
		t.Errorf("err=%v rounds=%d", err, len(turn.Rounds))
	}
}

func TestLoopCancelStopsBetweenActions(t *testing.T) {
	b := &scripted{replies: []string{`{"actions":[{"kind":"run","cmd":"true"},{"kind":"run","cmd":"true"}],"more":true}`}}
	loop, _ := newLoop(t, b)
	ctx, cancel := context.WithCancel(context.Background())
	loop.Tools = cancelAfterFirst{FS: loop.Tools.(FS), cancel: cancel}
	turn, err := loop.Run(ctx, "x")
	if !errors.Is(err, context.Canceled) || len(turn.Rounds) != 0 {
		t.Errorf("err=%v rounds=%d: a cancelled round must leave no entry", err, len(turn.Rounds))
	}
}

type cancelAfterFirst struct {
	FS
	cancel context.CancelFunc
}

func (c cancelAfterFirst) Run(ctx context.Context, cmd, cwd string, _ time.Duration) (string, error) {
	c.cancel()
	return "exit 0\n", nil
}

func TestSystemTextTeachesTheFiveActions(t *testing.T) {
	for kind := range kinds {
		if !strings.Contains(System, `"kind": "`+kind+`"`) {
			t.Errorf("the system text does not teach %q", kind)
		}
	}
	for kind, spec := range kinds {
		for _, f := range spec.required {
			if !strings.Contains(System, `"`+f+`"`) {
				t.Errorf("the system text never names field %q of %s", f, kind)
			}
		}
	}
}

func TestTaskCarriesEarlierRequestsToTheNextTurn(t *testing.T) {
	b := &scripted{replies: []string{
		`{"say":"Writing it.","actions":[{"kind":"write","path":"hello.txt","text":"hi\n"}]}`,
		`{"say":"Read it back."}`,
		`{"say":"Fresh start."}`,
	}}
	loop, _ := newLoop(t, b)
	loop.Task = &Task{}
	for _, req := range []string{"create hello.txt", "show that file", "something new"} {
		loop.Chooser = &Fixed{Name: "fake", Brain: b} // a chooser serves one turn
		if req == "something new" {
			loop.Task.Reset()
		}
		if _, err := loop.Run(context.Background(), req); err != nil {
			t.Fatal(err)
		}
	}
	if strings.Contains(b.seen[0].Prompt, "Earlier in this task") {
		t.Errorf("the first prompt has an earlier section:\n%s", b.seen[0].Prompt)
	}
	for _, want := range []string{"# Earlier in this task\n1. Request: create hello.txt", "You said: Writing it.", "- write hello.txt: ok", "# Request\nshow that file"} {
		if !strings.Contains(b.seen[1].Prompt, want) {
			t.Errorf("second prompt lacks %q:\n%s", want, b.seen[1].Prompt)
		}
	}
	if strings.Contains(b.seen[2].Prompt, "create hello.txt") || loop.Task.Len() != 1 {
		t.Errorf("after Reset the record must start again (len %d):\n%s", loop.Task.Len(), b.seen[2].Prompt)
	}
}

func TestTaskKeepsAFailedTurnAndStaysCompact(t *testing.T) {
	var task Task
	task.add("first", Turn{}, errors.New("the brain is down"))
	if got := task.text(); !strings.Contains(got, "1. Request: first") || !strings.Contains(got, "the turn ended early: the brain is down") {
		t.Errorf("text = %q", got)
	}
	var many Turn
	for i := 0; i < 5; i++ {
		var rs []Result
		for j := 0; j < 10; j++ {
			rs = append(rs, Result{Action: Read{Path: "f.txt"}, Output: "x"})
		}
		many.Rounds = append(many.Rounds, Round{Answer: Answer{Say: strings.Repeat("é", 500)}, Results: rs})
	}
	for i := 0; i < maxTaskEntries+3; i++ {
		task.add("again", many, nil)
	}
	got := task.text()
	if task.Len() != maxTaskEntries || !strings.Contains(got, "[4 earlier requests left out]") || !strings.Contains(got, "[20 more actions]") {
		t.Errorf("len=%d text:\n%.400s", task.Len(), got)
	}
	if !utf8.ValidString(got) {
		t.Error("a say was cut inside a character")
	}
}

func TestRoundsCarryTheirUsage(t *testing.T) {
	b := &scripted{replies: []string{`{"say":"x"}`}}
	loop, _ := newLoop(t, b)
	turn, err := loop.Run(context.Background(), "x")
	if err != nil {
		t.Fatal(err)
	}
	if r := turn.Rounds[0]; r.TokensIn != 10 || r.TokensOut != 5 || r.CostUSD != 0.25 {
		t.Errorf("round usage = %+v", r)
	}
}

func TestRoundText(t *testing.T) {
	r := Round{Answer: Answer{Say: " Done. "}, Results: []Result{
		{Action: Write{Path: "a.txt"}, Output: "wrote 2 bytes"},
		{Action: Run{Cmd: "cat a.txt"}, Output: "exit 0\nhi\nthere"},
	}}
	want := "Done.\n  write a.txt: ok\n  run cat a.txt: exit 0\n    hi\n    there"
	if got := r.Text(); got != want {
		t.Errorf("Text = %q, want %q", got, want)
	}
	if (Round{}).Text() != "" {
		t.Error("an empty round has text")
	}
}
