package act

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/bmaltais/omabrain/internal/brain"
	"github.com/bmaltais/omabrain/internal/modelfact"
)

// thinker is a fake claude live process. Its context holds what it was sent,
// its own answers, and its thinking, which the record never shows: each call
// thinks for `think` tokens that stay in its context. A call whose messages do
// not extend what it has seen starts a new process, which has no thinking.
type thinker struct {
	replies  []string
	think    int // tokens of thinking in each call
	window   int // contextWindow of each reply; 0 says none
	seen     []brain.Message
	thinking int
	ins      []int // TokensIn of each call
	estimate []int // the estimate of the record each call was sent
	restarts int
}

func (b *thinker) Ask(_ context.Context, req brain.Request) (brain.Reply, error) {
	n := len(b.ins)
	if n >= len(b.replies) {
		return brain.Reply{}, fmt.Errorf("the script ran out")
	}
	extends := len(b.seen) > 0 && len(req.Messages) > len(b.seen)
	for i := 0; extends && i < len(b.seen); i++ {
		extends = b.seen[i].Role == req.Messages[i].Role && b.seen[i].Text == req.Messages[i].Text
	}
	if !extends {
		if n > 0 {
			b.restarts++
		}
		b.thinking = 0
	}
	est := modelfact.EstimateTokens(req.System + req.Text())
	in := est + b.thinking
	b.ins, b.estimate = append(b.ins, in), append(b.estimate, est)
	text := b.replies[n]
	out := modelfact.EstimateTokens(text) + b.think
	b.thinking += b.think
	b.seen = append(append([]brain.Message{}, req.Messages...), brain.Message{Role: brain.Assistant, Text: text})
	return brain.Reply{Text: text, Model: "fake-1", TokensIn: in, TokensOut: out, Window: b.window}, nil
}

// Release ends the process, as AgentCLI.Release does: the next call replays.
func (b *thinker) Release(string) { b.seen = nil }

func readRounds(n int) []string {
	var replies []string
	for i := 0; i < n; i++ {
		// Three files in turn, so the loop guard stays quiet.
		replies = append(replies, fmt.Sprintf(`{"actions":[{"kind":"read","path":"big%d.txt"}],"more":true}`, i%3))
	}
	return append(replies, `{"say":"done"}`)
}

func runThinker(t *testing.T, b *thinker, window int) (Turn, []string) {
	t.Helper()
	loop, root := newLoop(t, b)
	loop.System = "s"
	for i := 0; i < 3; i++ {
		write(t, root, fmt.Sprintf("big%d.txt", i), strings.Repeat("0123456789\n", 218)) // 2,398 bytes, about 600 tokens
	}
	loop.Chooser = windowed{loop.Chooser, window}
	var notices []string
	loop.OnNotice = func(s string) { notices = append(notices, s) }
	turn, err := loop.Run(context.Background(), "read them")
	if err != nil || turn.Stop != StopDone {
		t.Fatalf("err=%v stop=%v rounds=%d", err, turn.Stop, len(turn.Rounds))
	}
	return turn, notices
}

func TestLoopPrunesOnTheMeasuredSizeWhenTheEstimateCannotSeeThinking(t *testing.T) {
	// 14 rounds of 600 tokens each stay under 60 % of the 20,000-token window
	// by the estimate (about 9,000), but the process also holds 1,500 tokens of
	// thinking from each call: its context would pass the window.
	b := &thinker{replies: readRounds(14), think: 1500}
	turn, notices := runThinker(t, b, 20_000)
	peak := 0
	for i, in := range b.ins {
		peak = max(peak, in)
		if b.estimate[i]*100 > 20_000*PrunePercent {
			t.Fatalf("call %d: the estimate alone is %d tokens, so this test no longer shows a prune that only the measure causes", i, b.estimate[i])
		}
	}
	if peak >= 20_000 {
		t.Errorf("a call read %d tokens of a 20,000-token window", peak)
	}
	if len(notices) == 0 || !strings.Contains(notices[0], "older results cut") || b.restarts == 0 {
		t.Errorf("the measure did not cause a prune and a restart: notices=%q restarts=%d", notices, b.restarts)
	}
	if res := turn.Rounds[0].Results[0]; len(res.Output) < 2000 {
		t.Error("the turn's own rounds must keep the full output")
	}
}

func TestInteractiveSessionRestartsWhenTheRecordIsPruned(t *testing.T) {
	b := &heldScripted{scripted: scripted{replies: readRounds(8)}}
	loop, root := newLoop(t, b)
	loop.System = "s"
	loop.SessionID = "terminal"
	loop.KeepSession = true
	for i := 0; i < 3; i++ {
		write(t, root, fmt.Sprintf("big%d.txt", i), strings.Repeat("0123456789\n", 218))
	}
	loop.Chooser = windowed{loop.Chooser, 1500}

	turn, err := loop.Run(context.Background(), "read them")
	if err != nil || turn.Stop != StopDone {
		t.Fatalf("err=%v stop=%v rounds=%d", err, turn.Stop, len(turn.Rounds))
	}
	if len(b.released) == 0 {
		t.Fatal("pruning did not release the held terminal session for replay")
	}
}

func TestInteractiveDeltaKeepsOnlyNewShellAndSkillContext(t *testing.T) {
	tests := []struct {
		name, shell, skill, want, omit string
	}{
		{name: "prompt only", want: "request", omit: "earlier"},
		{name: "new shell output", shell: "# Shell lines since the previous request\n$ false\nexit 1\n",
			skill: "", want: "# Shell lines since the previous request\n$ false\nexit 1\n\n# Request\nrequest\n", omit: "earlier"},
		{name: "new skill", skill: "Skill instructions", want: "Skill instructions\n\n# Request\nrequest\n", omit: "earlier"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			r := newRecord("/work", "environment", "earlier requests", tt.shell, tt.skill, "request")
			if r.continuation != tt.want || strings.Contains(r.continuation, tt.omit) ||
				strings.Contains(r.continuation, "/work") || strings.Contains(r.continuation, "environment") {
				t.Errorf("continuation = %q, want %q without replay context", r.continuation, tt.want)
			}
		})
	}
}

func TestPruneWithNothingToCutStillReportsTheMeasureAsTheCause(t *testing.T) {
	es := bigRecord(4, 100)
	out, c := Prune(es, 0, 100_000, 65_000)
	if c.Results != 0 || !c.Measured || c.Before != 65_000 || len(out) != len(es) {
		t.Errorf("cuts = %+v", c)
	}
	if _, c := Prune(es, 0, 100_000, 30_000); c != (Cuts{}) {
		t.Errorf("a measure under the trigger cut: %+v", c)
	}
}

func TestLoopRestartsTheProcessToDropThinkingWhenThereIsNothingToCut(t *testing.T) {
	// Each result is a few bytes, so nothing is cuttable and the estimate stays
	// near 5 % of the window; the thinking alone grows the process past it.
	b := &thinker{replies: readRounds(10), think: 3000}
	loop, root := newLoop(t, b)
	loop.System = "s"
	for i := 0; i < 3; i++ {
		write(t, root, fmt.Sprintf("big%d.txt", i), "tiny\n")
	}
	loop.Chooser = windowed{loop.Chooser, 20_000}
	var notices []string
	loop.OnNotice = func(s string) { notices = append(notices, s) }
	if _, err := loop.Run(context.Background(), "read them"); err != nil {
		t.Fatal(err)
	}
	peak := 0
	for i, in := range b.ins {
		peak = max(peak, in)
		if b.estimate[i]*100 > 20_000*LowPercent {
			t.Fatalf("call %d: the estimate is %d tokens, over the cut target", i, b.estimate[i])
		}
	}
	if peak >= 20_000 || b.restarts == 0 {
		t.Errorf("peak = %d tokens of 20,000, restarts = %d", peak, b.restarts)
	}
	if len(notices) == 0 || !strings.Contains(notices[0], "restarted to drop its thinking") {
		t.Errorf("notices = %q", notices)
	}
	if b.restarts != len(notices) {
		t.Errorf("restarts = %d, notices = %d", b.restarts, len(notices))
	}
}

func TestLoopAfterAPruneDecidesOnTheEstimateAgain(t *testing.T) {
	// The process the measure came from is gone after a cut, and the new one has
	// no thinking: the next rounds do not cut again until the measure grows past
	// the trigger once more, about 6 rounds later, not on the next round.
	b := &thinker{replies: readRounds(14), think: 1500}
	_, notices := runThinker(t, b, 20_000)
	if len(notices) < 2 || len(notices) > 3 {
		t.Fatalf("%d cuts in 14 rounds, want 2 or 3 (about one for every 6): %q", len(notices), notices)
	}
	if b.restarts != len(notices) {
		t.Errorf("restarts = %d, cuts = %d: each cut restarts the process, and nothing else does", b.restarts, len(notices))
	}
}

func TestLoopOnlyTheEstimateWhenTheBrainReportsNoTokens(t *testing.T) {
	// A brain that reports no tokens (a command brain) is judged on the estimate alone.
	b := &thinker{replies: readRounds(14), think: 0}
	loop, root := newLoop(t, zeroIn{b})
	loop.System = "s"
	for i := 0; i < 3; i++ {
		write(t, root, fmt.Sprintf("big%d.txt", i), strings.Repeat("0123456789\n", 218))
	}
	loop.Chooser = windowed{loop.Chooser, 20_000}
	var notices []string
	loop.OnNotice = func(s string) { notices = append(notices, s) }
	if _, err := loop.Run(context.Background(), "read them"); err != nil || len(notices) != 0 {
		t.Errorf("err=%v notices=%q", err, notices)
	}
}

type zeroIn struct{ b *thinker }

func (z zeroIn) Ask(ctx context.Context, req brain.Request) (brain.Reply, error) {
	r, err := z.b.Ask(ctx, req)
	r.TokensIn, r.TokensOut = 0, 0
	return r, err
}

func TestCurrentMeasureIsOnlyForTheProcessThatMadeIt(t *testing.T) {
	rec := newRecord("", "", "", "", "", "go")
	c := &current{}
	if got := c.floor(rec); got != 0 {
		t.Fatalf("floor before any call = %d", got)
	}
	// The call carried 1 message and read 150,000 tokens; the brain wrote 5,000
	// (thinking included). Two messages came since: its answer, whose size is
	// in the 5,000, and a results message, which counts by the estimate.
	c.measure(150_000, 5_000, len(rec.entries))
	rec.add(Round{Raw: strings.Repeat("a", 400), Results: []Result{{Action: Read{Path: "a"}, Output: strings.Repeat("x", 4000)}}})
	want := 150_000 + 5_000 + modelfact.EstimateTokens(rec.entries[2].Text)
	if got := c.floor(rec); got != want {
		t.Errorf("floor = %d, want %d", got, want)
	}
	c.unmeasure() // a cut: the process is replaced
	if got := c.floor(rec); got != 0 {
		t.Errorf("floor after a cut = %d, want 0", got)
	}
}

func TestCurrentWindowIsTheSmallerOfThePickAndWhatTheBrainReports(t *testing.T) {
	for _, tc := range []struct{ pick, reported, want int }{
		{200_000, 0, 200_000},         // none reported: the pick's
		{200_000, 1_000_000, 200_000}, // the profile's cap stands (decisions.md, 2026-12-17)
		{200_000, 128_000, 128_000},   // a smaller real window wins
		{0, 100_000, 32_000},          // no pick window: the default, which is already small
	} {
		c := &current{pick: Pick{Window: tc.pick}}
		c.learn(brain.Reply{Window: tc.reported})
		if got := c.window(); got != tc.want {
			t.Errorf("%+v: window = %d, want %d", tc, got, tc.want)
		}
	}
}

func TestLoopStatusAndPruneShareTheWindow(t *testing.T) {
	// The brain says its window is 10,000; the pick says 200,000. The round
	// reports the 10,000 for the status line, and the prune used it.
	b := &thinker{replies: readRounds(12), think: 0, window: 10_000}
	turn, notices := runThinker(t, b, 200_000)
	if len(notices) == 0 {
		t.Error("no prune at 60 % of the reported 10,000-token window")
	}
	last := turn.Rounds[len(turn.Rounds)-1]
	if last.Window != 10_000 {
		t.Errorf("Round.Window = %d, want 10000", last.Window)
	}
}
