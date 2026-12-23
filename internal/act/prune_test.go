package act

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/bmaltais/omabrain/internal/brain"
	"github.com/bmaltais/omabrain/internal/modelfact"
)

// bigRecord is a request and n rounds of read actions: the answers are short
// JSON and each results message holds `bytes` bytes of file text.
func bigRecord(n, bytes int) []entry {
	rec := newRecord("/w", "", "", "", "", "do it")
	for i := 0; i < n; i++ {
		path := fmt.Sprintf("f%d.go", i)
		rec.add(Round{
			Raw:     fmt.Sprintf(`{"actions":[{"kind":"read","path":%q}],"more":true}`, path),
			Results: []Result{{Action: Read{Path: path}, Output: strings.Repeat("x\n", bytes/2)}},
		})
	}
	return rec.entries
}

func tokens(es []entry) int {
	n := 0
	for _, e := range es {
		n += modelfact.EstimateTokens(e.Text)
	}
	return n
}

// cutCount is how many results messages are in their short form.
func cutCount(es []entry) int {
	n := 0
	for _, e := range es {
		if e.Cut {
			n++
		}
	}
	return n
}

// atThreshold is the smallest window whose PrunePercent holds the record.
func atThreshold(total int) int {
	w := total * 100 / PrunePercent
	for total*100 > w*PrunePercent {
		w++
	}
	return w
}

func TestPruneDoesNothingAtOrBelowTheThreshold(t *testing.T) {
	es := bigRecord(6, 4000) // about 6,000 tokens
	total := tokens(es)
	w := atThreshold(total)
	if _, c := Prune(es, 0, w, 0); c.Results != 0 {
		t.Errorf("window %d holds the record at %d%%: cut %+v", w, PrunePercent, c)
	}
	if _, c := Prune(es, 0, total*2, 0); c.Results != 0 {
		t.Errorf("far below the threshold cut %+v", c)
	}
	if _, c := Prune(es, 0, 0, 0); c.Results != 0 {
		t.Errorf("an unknown window must cut nothing: %+v", c)
	}
}

func TestPruneTriggersJustPastTheThreshold(t *testing.T) {
	es := bigRecord(6, 4000)
	total := tokens(es)
	w := atThreshold(total) - 1 // one token short: the record is past 60 %
	out, c := Prune(es, 0, w, 0)
	if c.Results == 0 || cutCount(out) != c.Results {
		t.Fatalf("window %d, record %d tokens: %+v", w, total, c)
	}
	if c.After >= c.Before || c.Before != total {
		t.Errorf("cuts = %+v, record was %d", c, total)
	}
}

func TestPruneCutsOldResultsToOneLineAndKeepsTheRest(t *testing.T) {
	es := bigRecord(8, 4000)
	window := tokens(es) // the record is far past 60 %
	out, c := Prune(es, 0, window, 0)
	if c.Results == 0 || c.Results >= 8 {
		t.Fatalf("cuts = %+v: some old results are cut, the newest stay", c)
	}
	if len(out) != len(es) {
		t.Fatalf("the messages stay in place: %d, was %d", len(out), len(es))
	}
	for i, e := range out {
		switch {
		case i == 0 || e.Role == brain.Assistant:
			if e.Text != es[i].Text {
				t.Errorf("message %d (the request or an answer) changed: %q", i, e.Text)
			}
		case e.Cut:
			if !strings.Contains(e.Text, fmt.Sprintf("1. read f%d.go: 2000 lines", (i-1)/2)) || strings.Contains(e.Text, "x\nx\n") {
				t.Errorf("message %d is not a one-line summary: %q", i, e.Text)
			}
		}
	}
	// The newest results are whole, the oldest are cut.
	last := out[len(out)-1]
	if last.Cut || last.Text != es[len(es)-1].Text {
		t.Errorf("the newest results must stay verbatim: %q", last.Text[:40])
	}
	if !out[2].Cut || !strings.HasPrefix(out[2].Text, cutNote) {
		t.Errorf("the first cut message carries the note: %q", out[2].Text)
	}
	if n := strings.Count(strings.Join(texts(out), "\n"), cutNote); n != 1 {
		t.Errorf("the note appears %d times, want once", n)
	}
	// The tail is about TailPercent of the window.
	tail := 0
	for i := len(out) - 1; i > 0 && !out[i-1].Cut && !out[i].Cut; i-- {
		tail += modelfact.EstimateTokens(out[i].Text)
	}
	if tail > window*TailPercent/100+tokens(es)/8 { // one results message of slack
		t.Errorf("the verbatim tail is %d tokens, the budget %d", tail, window*TailPercent/100)
	}
	// The input is not changed.
	if cutCount(es) != 0 {
		t.Error("Prune changed its input")
	}
}

func texts(es []entry) []string {
	out := make([]string, len(es))
	for i, e := range es {
		out[i] = e.Text
	}
	return out
}

func TestPruneIsIdempotent(t *testing.T) {
	es := bigRecord(8, 4000)
	window := tokens(es)
	once, c1 := Prune(es, 0, window, 0)
	twice, c2 := Prune(once, 0, window, 0)
	if c1.Results == 0 || c2.Results != 0 {
		t.Fatalf("first %+v, second %+v", c1, c2)
	}
	if fmt.Sprint(texts(once)) != fmt.Sprint(texts(twice)) {
		t.Error("a second prune changed the record")
	}
}

func TestPruneCutsInStepsNotEveryRound(t *testing.T) {
	// Rounds are added one at a time, as a turn does; the record is pruned
	// before each, in place. The count of rounds that cut anything is small:
	// a prune goes down to at most LowPercent, and the record must grow at least
	// 20 % of the window before the next one.
	window := 20_000
	rec := newRecord("/w", "", "", "", "", "do it")
	prunes, rounds := 0, 60
	for i := 0; i < rounds; i++ {
		if rec.prune(500, window, 0).Results > 0 {
			prunes++
		}
		path := fmt.Sprintf("f%d.go", i)
		rec.add(Round{
			Raw:     fmt.Sprintf(`{"actions":[{"kind":"read","path":%q}],"more":true}`, path),
			Results: []Result{{Action: Read{Path: path}, Output: strings.Repeat("y\n", 1500)}}, // 750 tokens
		})
		if got := 500 + tokens(rec.entries); got > window {
			t.Fatalf("round %d: %d tokens passed the window %d", i, got, window)
		}
	}
	if prunes < 2 || prunes > rounds/5 {
		t.Errorf("%d prunes in %d rounds", prunes, rounds)
	}
}

func TestPruneGoesDownToTheLowShareOrCutsAllButTheNewest(t *testing.T) {
	// A cut that lands just under the trigger would cut again next round, and
	// each cut costs a live process a restart and an uncached call.
	for _, c := range []struct{ system, window, bytes int }{
		{500, 20_000, 3_000},      // small system text: the tail fits under the low share
		{5_000, 20_000, 5_600},    // big system text: the tail must shrink
		{9_000, 16_000, 2_400},    // the system text alone is past the low share
		{10_000, 200_000, 24_000}, // claude's window
	} {
		es := bigRecord(40, c.bytes)
		out, cuts := Prune(es, c.system, c.window, 0)
		if cuts.Results == 0 {
			t.Fatalf("%+v: no cut", c)
		}
		if cuts.After*100 <= c.window*LowPercent {
			continue
		}
		cuttable := 0
		for _, e := range out {
			if e.Short != "" && !e.Cut {
				cuttable++
			}
		}
		if cuttable != 1 {
			t.Errorf("%+v: %d tokens after the cut, over %d %% of the window, with %d results still whole", c, cuts.After, LowPercent, cuttable)
		}
	}
}

func TestPruneKeepsTheNewestResultsWhateverTheirSize(t *testing.T) {
	es := bigRecord(3, 400)
	es = append(es, bigRecord(1, 40_000)[2]) // one huge newest results message
	out, _ := Prune(es, 0, 10_000, 0)
	if last := out[len(out)-1]; last.Cut || last.Text != es[len(es)-1].Text {
		t.Error("the newest results were cut")
	}
}

func TestPruneCutsOnlyWhatShrinks(t *testing.T) {
	// A round with no action has no short form, and a results message that is
	// already as short as its line is left alone.
	rec := newRecord("/w", "", "", "", "", "x")
	rec.add(Round{Raw: `{"more":true}`})
	rec.add(Round{Raw: `{"more":true}`, Results: []Result{{Action: Write{Path: "a"}, Output: "ok"}}})
	for i := 0; i < 4; i++ {
		rec.add(Round{Raw: "{}", Results: []Result{{Action: Read{Path: "z"}, Output: strings.Repeat("q", 6000)}}})
	}
	out, _ := Prune(rec.entries, 0, 5000, 0)
	if out[2].Cut {
		t.Error("a round with no action has nothing to cut")
	}
	if cutCount(out) == 0 {
		t.Error("the long old results were not cut")
	}
}

func TestPruneCountsTheSystemText(t *testing.T) {
	es := bigRecord(4, 2000)
	window := 8000
	if _, c := Prune(es, 0, window, 0); c.Results != 0 {
		t.Fatalf("small record cut: %+v", c)
	}
	if _, c := Prune(es, 5000, window, 0); c.Results == 0 {
		t.Error("a system text of 5,000 tokens must count toward the 60 %")
	}
}

func TestResultsShortShowsEachActionAndItsStatus(t *testing.T) {
	got := resultsShort([]Result{
		{Action: Read{Path: "internal/act/loop.go"}, Output: strings.Repeat("l\n", 212)},
		{Action: Run{Cmd: "go test ./..."}, Output: "exit 1\nFAIL\n"},
		{Action: Edit{Path: "a.go"}, Err: "old matches 0 times"},
	})
	for _, want := range []string{"1. read internal/act/loop.go: 212 lines", "2. run go test ./...: exit 1", "3. edit a.go: failed: old matches 0 times"} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %q in\n%s", want, got)
		}
	}
}

func TestLoopPrunesInsideATurnForTheChosenBrainsWindow(t *testing.T) {
	// A fake brain reads a big file each round. With a small window, the
	// requests the brain gets stop growing without bound and the old results
	// are one-liners; the Turn keeps the full results.
	var replies []string
	for i := 0; i < 12; i++ {
		replies = append(replies, fmt.Sprintf(`{"actions":[{"kind":"read","path":"big%d.txt"}],"more":true}`, i%3)) // varied by file, then repeated: see below
	}
	// Three distinct files, so the loop guard (the same set 3 rounds in a row)
	// stays quiet when the brain cycles through them.
	replies = append(replies, `{"say":"done"}`)
	b := &scripted{replies: replies}
	loop, root := newLoop(t, b)
	for i := 0; i < 3; i++ {
		write(t, root, fmt.Sprintf("big%d.txt", i), strings.Repeat("0123456789\n", 700)) // 7,700 bytes, about 1,900 tokens
	}
	var pick Pick
	loop.Chooser = &Fixed{Name: "fake", Brain: b}
	loop.Chooser = windowed{loop.Chooser, 8000}
	var notices []string
	loop.OnNotice = func(s string) { notices = append(notices, s) }
	loop.OnPick = func(p Pick) { pick = p }
	turn, err := loop.Run(context.Background(), "read them")
	if err != nil || turn.Stop != StopDone || len(turn.Rounds) != 13 {
		t.Fatalf("err=%v stop=%v rounds=%d", err, turn.Stop, len(turn.Rounds))
	}
	if pick.Window != 8000 || len(notices) == 0 || !strings.Contains(notices[0], "older results cut") {
		t.Fatalf("window=%d notices=%q", pick.Window, notices)
	}
	last := b.seen[len(b.seen)-1]
	cut := 0
	for _, m := range last.Messages {
		if strings.Contains(m.Text, "Results (cut to one line each)") {
			cut++
		}
	}
	if cut == 0 || !strings.Contains(last.Messages[2].Text, cutNote) {
		t.Errorf("the last request has %d cut results; first results message: %q", cut, last.Messages[2].Text[:60])
	}
	if got := modelfact.EstimateTokens(last.Text()); got > 8000 {
		t.Errorf("the last request is about %d tokens, past the window", got)
	}
	// The answers of the brain are all there, word for word.
	answers := 0
	for _, m := range last.Messages {
		if m.Role == brain.Assistant {
			answers++
		}
	}
	if answers != 12 {
		t.Errorf("answers kept = %d, want 12", answers)
	}
	if res := turn.Rounds[0].Results[0]; len(res.Output) < 7000 {
		t.Error("the turn's own rounds must keep the full output")
	}
}

// windowed gives every pick a window.
type windowed struct {
	Chooser
	window int
}

func (w windowed) Choose() (Pick, error) {
	p, err := w.Chooser.Choose()
	p.Window = w.window
	return p, err
}

// An old results message cut to its lines is cut in its parts too, so a tools
// brain sees one short line for each call, and the cut note once.
func TestPruneCutsThePartsOfAResultsMessage(t *testing.T) {
	rec := newRecord("", "", "", "", "", "go")
	big := strings.Repeat("x", 4000)
	for i := 0; i < 3; i++ {
		rec.add(Round{Raw: `{"say":"","actions":[],"more":true}`, Answer: Answer{More: true},
			Results: []Result{{Action: Read{Path: "a"}, Output: big}, {Action: Read{Path: "b"}, Output: big}}})
	}
	rec.prune(0, 4000, 0)
	msgs := rec.messages()
	first, last := msgs[2], msgs[len(msgs)-1]
	if len(first.Parts) != 2 || !strings.HasPrefix(first.Parts[0], cutNote) || strings.Contains(first.Parts[1], cutNote) || len(first.Parts[0]) > 300 || first.Next != "" {
		t.Errorf("an old message = %+v", first)
	}
	if len(last.Parts) != 2 || len(last.Parts[0]) < 4000 || last.Next == "" {
		t.Errorf("the newest results were cut: %d parts", len(last.Parts))
	}
}

// sizeChooser is a Fixed chooser that hears the prompt size.
type sizeChooser struct {
	*Fixed
	sizes []int
}

func (s *sizeChooser) PromptSize(tokens int) { s.sizes = append(s.sizes, tokens) }

func TestTheLoopTellsAChooserThePromptSizeBeforeItChooses(t *testing.T) {
	b := &scripted{replies: []string{`{"say":"done"}`}}
	loop, _ := newLoop(t, b)
	c := &sizeChooser{Fixed: &Fixed{Name: "fake", Brain: b}}
	loop.Chooser = c
	if _, err := loop.Run(context.Background(), "say done"); err != nil {
		t.Fatal(err)
	}
	// The system text and the request, as the prune counts them.
	if len(c.sizes) != 1 || c.sizes[0] < modelfact.EstimateTokens(loop.system()) {
		t.Errorf("sizes = %v, want one at least the system text's %d", c.sizes, modelfact.EstimateTokens(loop.system()))
	}
}
