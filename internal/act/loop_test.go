package act

import (
	"context"
	"errors"
	"fmt"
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
	if len(first.Messages) != 1 || first.Messages[0].Role != brain.User ||
		!strings.Contains(first.Last(), "Working folder: "+root) || !strings.Contains(first.Last(), "# Request\ncreate hello.txt") {
		t.Errorf("first messages = %+v", first.Messages)
	}
	if first.Session == "" || second.Session != first.Session {
		t.Errorf("one turn is one session: %q, %q", first.Session, second.Session)
	}
	// The second request is the first, then the brain's answer and the results.
	if len(second.Messages) != 3 || second.Messages[0].Text != first.Messages[0].Text {
		t.Fatalf("second messages = %+v", second.Messages)
	}
	if m := second.Messages[1]; m.Role != brain.Assistant || m.Text != b.replies[0] {
		t.Errorf("the brain's answer is its own message: %+v", m)
	}
	for _, want := range []string{"write hello.txt:\nwrote 3 bytes", "run cat hello.txt:\nexit 0\nhi", "Continue: answer with one JSON object"} {
		if m := second.Messages[2]; m.Role != brain.User || !strings.Contains(m.Text, want) {
			t.Errorf("results message lacks %q:\n%+v", want, m)
		}
	}
	if turn.TokensIn != 20 || turn.TokensOut != 10 || turn.CostUSD != 0.5 || turn.Model != "fake-1" {
		t.Errorf("usage = %+v", turn)
	}
}

func TestOnActionHearsEachActionBeforeItRuns(t *testing.T) {
	b := &scripted{replies: []string{
		`{"actions":[{"kind":"write","path":"a.txt","text":"a"},{"kind":"write","path":"b.txt","text":"b"}]}`,
		`{"say":"done"}`,
	}}
	loop, root := newLoop(t, b)
	var heard []string
	loop.OnAction = func(a Action) {
		if _, err := os.Stat(filepath.Join(root, Target(a))); err == nil {
			t.Errorf("%s had run already", Target(a))
		}
		heard = append(heard, Target(a))
	}
	if _, err := loop.Run(context.Background(), "x"); err != nil {
		t.Fatal(err)
	}
	if strings.Join(heard, " ") != "a.txt b.txt" {
		t.Errorf("heard %q", heard)
	}
}

// A final answer that holds actions wrote its say before they ran. The turn
// goes on, so the brain sees what they did before it finishes.
func TestAFinalAnswerWithActionsSeesTheirResults(t *testing.T) {
	b := &scripted{replies: []string{
		`{"say":"read it, all fine","actions":[{"kind":"read","path":"missing.txt"}]}`,
		`{"say":"missing.txt does not exist"}`,
	}}
	loop, _ := newLoop(t, b)
	turn, err := loop.Run(context.Background(), "x")
	if err != nil || turn.Stop != StopDone || len(b.seen) != 2 || len(turn.Rounds) != 2 {
		t.Fatalf("err=%v stop=%v asks=%d rounds=%d", err, turn.Stop, len(b.seen), len(turn.Rounds))
	}
	if r := turn.Rounds[0].Results[0]; r.OK() || !strings.Contains(r.Err, "no such file") {
		t.Errorf("result = %+v", r)
	}
	last := b.seen[1].Last()
	for _, want := range []string{"no such file", "Your answer set more to false, but its actions ran only now"} {
		if !strings.Contains(last, want) {
			t.Errorf("the results message lacks %q:\n%s", want, last)
		}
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
		// The repair is the refused answer as the brain's message, then the refusal.
		m := b.seen[1].Messages
		if len(m) != 3 || m[1].Role != brain.Assistant || m[1].Text != bad || m[2].Role != brain.User || !strings.Contains(m[2].Text, "unknown kind \"delete\"") ||
			!strings.Contains(m[2].Text, "none of its actions ran") {
			t.Errorf("repair messages = %+v", m)
		}
		if m := b.seen[2].Messages; len(m) != 5 || m[3].Text != "not json" {
			t.Errorf("a second repair adds to the first: %+v", m)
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
		if m := b.seen[2].Messages; len(m) != 3 || strings.Contains(brain.Transcript(m), "junk") || strings.Contains(brain.Transcript(m), "refused") {
			t.Errorf("round 2 holds the repair: %+v", m)
		}
	})
}

// varied is an answer that wants another round and never repeats an earlier one.
func varied(i int) string {
	return fmt.Sprintf(`{"actions":[{"kind":"run","cmd":"true %d"}],"more":true}`, i)
}

func TestTheRoundLimitIs500(t *testing.T) {
	if MaxRounds != 500 {
		t.Errorf("MaxRounds = %d", MaxRounds)
	}
}

func TestLoopStopsAtTheRoundLimit(t *testing.T) {
	replies := make([]string, MaxRounds+10)
	for i := range replies {
		replies[i] = varied(i) // varied: the loop guard stays quiet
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

func TestSystemTextTeachesEveryAction(t *testing.T) {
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
		`{"say":"Wrote it."}`,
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
	if strings.Contains(b.seen[0].Text(), "Earlier in this task") {
		t.Errorf("the first prompt has an earlier section:\n%s", b.seen[0].Text())
	}
	for _, want := range []string{"# Earlier in this task\nomabrain's short record", "1. Request: create hello.txt\n   Answered by fake-1.\n   Said: Writing it.", "- write hello.txt: ok", "# Request\nshow that file"} {
		if !strings.Contains(b.seen[2].Text(), want) {
			t.Errorf("second prompt lacks %q:\n%s", want, b.seen[2].Text())
		}
	}
	if strings.Contains(b.seen[3].Text(), "create hello.txt") || loop.Task.Len() != 1 {
		t.Errorf("after Reset the record must start again (len %d):\n%s", loop.Task.Len(), b.seen[3].Text())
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
			rs = append(rs, Result{Action: Read{Path: fmt.Sprintf("f%02d.txt", i*10+j)}, Output: "x"})
		}
		many.Rounds = append(many.Rounds, Round{Answer: Answer{Say: strings.Repeat("é", 500)}, Results: rs})
	}
	for i := 0; i < maxTaskEntries+3; i++ {
		task.add("again", many, nil)
	}
	got := task.text()
	if task.Len() != maxTaskEntries || !strings.Contains(got, "[4 earlier requests left out]") || !strings.Contains(got, "[20 earlier actions left out]") {
		t.Errorf("len=%d text:\n%.400s", task.Len(), got)
	}
	// The newest actions are kept: a turn ends with its commits and checks.
	if !strings.Contains(got, "- read f49.txt") || strings.Contains(got, "- read f19.txt") {
		t.Errorf("the oldest actions were kept, not the newest:\n%.1200s", got)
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

func TestLoopSystemTextAndSessionRelease(t *testing.T) {
	b := &releasing{scripted: scripted{replies: []string{
		`{"actions":[{"kind":"run","cmd":"true"}],"more":true}`, `{"say":"end"}`}}}
	loop, _ := newLoop(t, b)
	loop.System = System + "\nExtra instructions."
	if _, err := loop.Run(context.Background(), "x"); err != nil {
		t.Fatal(err)
	}
	for i, r := range b.seen {
		if r.System != loop.System {
			t.Errorf("request %d system = %q", i, r.System)
		}
	}
	if len(b.released) != 1 || b.released[0] != b.seen[0].Session {
		t.Errorf("the turn's session must be released once, at its end: %v (session %q)", b.released, b.seen[0].Session)
	}
	// Another turn is another session; an empty System is act.System.
	loop.System = ""
	loop.Chooser = &Fixed{Name: "fake", Brain: b}
	b.replies = append(b.replies, `{"say":"again"}`)
	if _, err := loop.Run(context.Background(), "y"); err != nil {
		t.Fatal(err)
	}
	if last := b.seen[len(b.seen)-1]; last.System != System || last.Session == b.seen[0].Session || len(b.released) != 2 {
		t.Errorf("second turn: system ok %v, session %q, released %v", last.System == System, last.Session, b.released)
	}
}

func TestInteractiveLoopKeepsOneSessionAndAppendsOnlyTheNewPrompt(t *testing.T) {
	b := &heldScripted{scripted: scripted{replies: []string{`{"say":"first"}`, `{"say":"second"}`}}}
	loop, _ := newLoop(t, b)
	loop.Task = &Task{}
	loop.SessionID = "terminal"
	loop.KeepSession = true
	if _, err := loop.Run(context.Background(), "first request"); err != nil {
		t.Fatal(err)
	}
	if len(b.released) != 0 || !b.Holds("terminal") {
		t.Fatalf("session was not kept: released=%v held=%v", b.released, b.Holds("terminal"))
	}

	loop.SessionBrain = "fake"
	loop.Chooser = &Fixed{Name: "fake", Brain: b, Model: "haiku", Effort: "low"}
	if _, err := loop.Run(context.Background(), "second request"); err != nil {
		t.Fatal(err)
	}
	first, second := b.seen[0], b.seen[1]
	if first.Session != "terminal" || second.Session != first.Session {
		t.Fatalf("sessions = %q, %q", first.Session, second.Session)
	}
	if !second.Continuation || len(second.Delta) != 1 ||
		second.Delta[0].Text != "second request" ||
		strings.Contains(second.Delta[0].Text, "first request") ||
		!strings.Contains(second.Messages[0].Text, "Earlier in this task") {
		t.Errorf("second request does not preserve replay context while appending only its prompt: %+v", second)
	}
	if len(b.released) != 0 {
		t.Errorf("released sessions = %v, want the terminal session to remain open", b.released)
	}
}

// releasing is a scripted brain that, like a live claude, keeps a process for a session.
type releasing struct {
	scripted
	released []string
}

func (r *releasing) Release(session string) { r.released = append(r.released, session) }

type heldScripted struct {
	scripted
	held     bool
	released []string
}

func (s *heldScripted) Ask(ctx context.Context, req brain.Request) (brain.Reply, error) {
	r, err := s.scripted.Ask(ctx, req)
	if err == nil {
		s.held = true
	}
	return r, err
}

func (s *heldScripted) Holds(string) bool { return s.held }

func (s *heldScripted) Release(session string) {
	s.released = append(s.released, session)
	s.held = false
}

func TestLoopReleasesEveryBrainItUsedAfterAFallback(t *testing.T) {
	down := &releasing{scripted: scripted{err: &brain.DownError{Brain: "a", Reason: "gone"}}}
	good := &releasing{scripted: scripted{replies: []string{`{"say":"fine"}`}}}
	c := &chain{picks: []Pick{named("a", down), named("b", good)}}
	if _, err := newChainLoop(t, c).Run(context.Background(), "x"); err != nil {
		t.Fatal(err)
	}
	if len(down.released) != 1 || len(good.released) != 1 || down.released[0] != good.released[0] {
		t.Errorf("released: a %v, b %v", down.released, good.released)
	}
}

func TestTurnSaysWhatEachBrainDid(t *testing.T) {
	down := &scripted{err: &brain.DownError{Brain: "a", Reason: "rate limited"}}
	good := &scripted{replies: []string{`{"actions":[{"kind":"run","cmd":"true"}],"more":true}`, `{"say":"done"}`}}
	c := &chain{picks: []Pick{named("a", down), named("b", good)}}
	turn, err := newChainLoop(t, c).Run(context.Background(), "x")
	if err != nil {
		t.Fatal(err)
	}
	if len(turn.Uses) != 2 {
		t.Fatalf("uses %+v", turn.Uses)
	}
	if u := turn.Uses[0]; u.Brain != "a" || u.Failed != "rate limited" || u.Rounds != 0 {
		t.Errorf("the failed brain: %+v", u)
	}
	if u := turn.Uses[1]; u.Brain != "b" || u.Failed != "" || u.Rounds != 2 || u.Time <= 0 || u.CostUSD != turn.CostUSD || u.TokensIn != turn.TokensIn {
		t.Errorf("the brain that answered: %+v, turn %+v", u, turn)
	}
}

func TestLoopSkillTextIsInTheFirstMessageBeforeTheRequestAndOnlyThere(t *testing.T) {
	b := &scripted{replies: []string{`{"actions":[{"kind":"run","cmd":"true"}],"more":true}`, `{"say":"end"}`}}
	loop, _ := newLoop(t, b)
	loop.Task = &Task{}
	loop.Skill = Skill{Name: "wrap", Text: "# Skill: wrap\nSKILL BODY"}
	if _, err := loop.Run(context.Background(), loop.Skill.Request("")); err != nil {
		t.Fatal(err)
	}
	first := b.seen[0].Messages[0].Text
	if i, j := strings.Index(first, "SKILL BODY"), strings.Index(first, "# Request\nFollow the skill wrap."); i < 0 || j < i {
		t.Errorf("first message:\n%s", first)
	}
	if later := b.seen[1].Messages[0].Text; later != first {
		t.Errorf("the first message changed between rounds")
	}
	loop.Skill = Skill{}
	b.replies = append(b.replies, `{"say":"next"}`)
	loop.Chooser = &Fixed{Name: "fake", Brain: b}
	if _, err := loop.Run(context.Background(), "next"); err != nil {
		t.Fatal(err)
	}
	next := b.seen[len(b.seen)-1].Messages[0].Text
	if strings.Contains(next, "SKILL BODY") || !strings.Contains(next, "1. Request: /wrap Follow the skill wrap.") {
		t.Errorf("next turn:\n%s", next)
	}
	if got := (Skill{Name: "x"}).Request("do it"); got != "do it" {
		t.Errorf("Request = %q", got)
	}
}

// cutOff answers its first call with text that the output cap cut off, and
// every later call with final.
type cutOff struct {
	partial, final string
	seen           []brain.Request
}

func (c *cutOff) Ask(_ context.Context, req brain.Request) (brain.Reply, error) {
	c.seen = append(c.seen, req)
	if len(c.seen) == 1 {
		return brain.Reply{Text: c.partial, Model: "fake-1", TokensOut: 16384, Truncated: true}, nil
	}
	return brain.Reply{Text: c.final, Model: "fake-1"}, nil
}

func TestAnAnswerCutByTheOutputCapSaysSoInTheRepairAndTheCall(t *testing.T) {
	b := &cutOff{partial: `{"say":"a long file","actions":[{"kind":"write","path":"a","text":"abc`, final: `{"say":"short"}`}
	loop, _ := newLoop(t, b)
	var calls []Call
	loop.OnCall = func(c Call) { calls = append(calls, c) }
	turn, err := loop.Run(context.Background(), "x")
	if err != nil || len(turn.Rounds) != 1 || turn.Rounds[0].Repairs != 1 {
		t.Fatalf("err=%v turn=%+v", err, turn)
	}
	m := b.seen[1].Messages
	last := m[len(m)-1].Text
	for _, want := range []string{"cut off by the output limit (16384 tokens)", "keep it shorter", "none of its actions ran"} {
		if !strings.Contains(last, want) {
			t.Errorf("the repair lacks %q:\n%s", want, last)
		}
	}
	if len(calls) != 2 || !calls[0].Truncated || calls[1].Truncated {
		t.Errorf("Truncated on the calls: %+v", calls)
	}
}

func TestAToolsAnswerCutByTheOutputCapGetsAToolsRepair(t *testing.T) {
	b := &cutOff{partial: "I will read the file and then wri", final: `{"say":"short"}`}
	loop, _ := newLoop(t, b)
	// The brain sent functions, and its answer was cut: the repair must not ask for a JSON object.
	loop.Chooser = &Fixed{Name: "fake", Brain: formatted{b, brain.FormatTools}}
	if _, err := loop.Run(context.Background(), "x"); err != nil {
		t.Fatal(err)
	}
	m := b.seen[1].Messages
	last := m[len(m)-1].Text
	if !strings.Contains(last, "cut off by the output limit") || strings.Contains(last, "JSON object") || !strings.Contains(last, "functions") {
		t.Errorf("the repair = %q", last)
	}
}

// formatted marks the replies of a brain with the format it was asked in.
type formatted struct {
	Brain
	format string
}

func (f formatted) Ask(ctx context.Context, req brain.Request) (brain.Reply, error) {
	r, err := f.Brain.Ask(ctx, req)
	r.Format = f.format
	return r, err
}

// metered answers with the replies given, reporting the input tokens given for
// each call.
type metered struct {
	replies []string
	tokens  []int
	n       int
}

func (m *metered) Ask(context.Context, brain.Request) (brain.Reply, error) {
	i := m.n
	m.n++
	return brain.Reply{Text: m.replies[i], Model: "fake-1", TokensIn: m.tokens[i], TokensOut: 1}, nil
}

func TestARoundsContextIsTheCallThatAnsweredNotTheSumOfRepairsAndFallbacks(t *testing.T) {
	bad := `{"actions":[{"kind":"delete","path":"a"}]}`
	a := &metered{replies: []string{bad, bad, bad}, tokens: []int{100, 200, 300}}
	b := &metered{replies: []string{bad, `{"say":"ok"}`}, tokens: []int{400, 50}}
	c := &chain{picks: []Pick{named("a", a), named("b", b)}}
	turn, err := newChainLoop(t, c).Run(context.Background(), "x")
	if err != nil || len(turn.Rounds) != 1 {
		t.Fatalf("err=%v turn=%+v", err, turn)
	}
	r := turn.Rounds[0]
	if r.TokensIn != 1050 || r.ContextIn != 50 {
		t.Errorf("TokensIn = %d (want the sum 1050), ContextIn = %d (want 50)", r.TokensIn, r.ContextIn)
	}
}

// An answer in words and then the object is the answer: no repair is asked.
func TestAnswerInWordsThenTheObjectNeedsNoRepair(t *testing.T) {
	b := &scripted{replies: []string{"I'll look first.\n\n" + `{"say":"looking","actions":[{"kind":"run","cmd":"true"}],"more":true}` + "\n```", `{"say":"done"}`}}
	loop, _ := newLoop(t, b)
	turn, err := loop.Run(context.Background(), "x")
	if err != nil || len(b.seen) != 2 || turn.Rounds[0].Repairs != 0 || turn.Rounds[0].Answer.Say != "looking" {
		t.Fatalf("err=%v asks=%d turn=%+v", err, len(b.seen), turn)
	}
}

func TestALineTypedDuringARoundReachesTheBrainAtTheNextOne(t *testing.T) {
	b := &scripted{replies: []string{
		`{"say":"working","actions":[{"kind":"run","cmd":"true"}],"more":true}`,
		`{"say":"ok, will do"}`,
	}}
	loop, _ := newLoop(t, b)
	pending := []string{"also fix the readme"}
	loop.Steer = func() []string { out := pending; pending = nil; return out }
	turn, err := loop.Run(context.Background(), "start")
	if err != nil || turn.Stop != StopDone {
		t.Fatalf("stop=%v err=%v", turn.Stop, err)
	}
	if len(b.seen) != 2 {
		t.Fatalf("brain asked %d times", len(b.seen))
	}
	msgs := b.seen[1].Messages
	if last := msgs[len(msgs)-1].Text; !strings.Contains(last, "The person added while you worked:\nalso fix the readme") {
		t.Errorf("last message lacks the line:\n%s", last)
	}
}

func TestALineTypedDuringTheLastRoundKeepsTheTurnGoing(t *testing.T) {
	b := &scripted{replies: []string{`{"say":"all done"}`, `{"say":"and the readme too"}`}}
	loop, _ := newLoop(t, b)
	pending := []string{"also fix the readme"}
	loop.Steer = func() []string { out := pending; pending = nil; return out }
	turn, err := loop.Run(context.Background(), "start")
	if err != nil || len(turn.Rounds) != 2 {
		t.Fatalf("rounds=%d err=%v: the final answer must not end a turn that has a new line", len(turn.Rounds), err)
	}
}

func TestASubagentRunsInTheBackgroundAndTheTurnWaitsForIt(t *testing.T) {
	b := &scripted{replies: []string{
		`{"say":"starting","actions":[{"kind":"subagent","description":"slow job","prompt":"do it"}],"more":true}`,
		`{"say":"waiting for it"}`,
		`{"say":"it said done"}`,
	}}
	loop, _ := newLoop(t, b)
	release := make(chan struct{})
	loop.OnSubagent = func(ctx context.Context, _ brain.SubagentRequest) brain.SubagentResult {
		select {
		case <-release:
		case <-ctx.Done():
		}
		return brain.SubagentResult{Brain: "local", Summary: "the job is done"}
	}
	var asks int
	loop.OnRound = func(Round) {
		asks++
		if asks == 2 { // the parent answered while the child still runs
			close(release)
		}
	}
	turn, err := loop.Run(context.Background(), "go")
	if err != nil || turn.Stop != StopDone || len(turn.Rounds) != 3 {
		t.Fatalf("stop=%v rounds=%d err=%v", turn.Stop, len(turn.Rounds), err)
	}
	if !strings.Contains(turn.Rounds[0].Results[0].Output, "started in the background") {
		t.Errorf("the action must return at once: %+v", turn.Rounds[0].Results[0])
	}
	last := b.seen[2].Messages
	if text := last[len(last)-1].Text; !strings.Contains(text, "Subagent 1 (slow job) routed to local") || !strings.Contains(text, "the job is done") {
		t.Errorf("the third call did not get the child's summary:\n%s", text)
	}
	counted := false
	for _, r := range turn.Rounds {
		for _, res := range r.Results {
			counted = counted || res.Subagent != nil
		}
	}
	if !counted {
		t.Error("the child's result must count in the turn's evidence")
	}
}

func TestACancelledTurnEndsItsBackgroundChildren(t *testing.T) {
	b := &scripted{replies: []string{`{"say":"starting","actions":[{"kind":"subagent","prompt":"do it"}],"more":true}`, `{"say":"waiting"}`}}
	loop, _ := newLoop(t, b)
	ended := make(chan struct{})
	loop.OnSubagent = func(ctx context.Context, _ brain.SubagentRequest) brain.SubagentResult {
		<-ctx.Done()
		close(ended)
		return brain.SubagentResult{}
	}
	ctx, cancel := context.WithCancel(context.Background())
	loop.OnRound = func(r Round) {
		if r.Answer.Say == "waiting" {
			cancel()
		}
	}
	if _, err := loop.Run(ctx, "go"); err == nil {
		t.Fatal("a cancelled turn must return its error")
	}
	select {
	case <-ended:
	case <-time.After(2 * time.Second):
		t.Fatal("the child kept running after the turn ended")
	}
}
