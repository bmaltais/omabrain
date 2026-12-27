package route

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/bmaltais/omabrain/internal/outcome"
)

var now = time.Date(2026, 12, 17, 12, 0, 0, 0, time.UTC)

// o builds an outcome line for role chat, task edit, ended secsAgo before now.
func o(brain string, res outcome.Result, secs, cost float64) outcome.Line {
	return outcome.Line{Time: now.Add(-time.Hour), Role: "chat", Task: "edit", Brain: brain, Result: res, Secs: secs, Cost: cost}
}

func cands(names ...string) []Candidate {
	var cs []Candidate
	for _, n := range names {
		cs = append(cs, Candidate{Name: n})
	}
	return cs
}

func in(cs []Candidate, lines ...outcome.Line) Input {
	return Input{Role: "chat", Task: "edit", Candidates: cs, Outcomes: lines, Now: now, Rand: 1}
}

func TestPick(t *testing.T) {
	vision := Candidate{Name: "eye", Does: []string{"vision"}}
	tests := []struct {
		name string
		in   Input
		want string // brain; "" means an error
	}{
		{"one candidate", in(cands("a")), "a"},
		{"the better pass rate wins", in(cands("a", "b"),
			o("a", outcome.Fail, 1, 0), o("a", outcome.Fail, 1, 0),
			o("b", outcome.OK, 1, 0), o("b", outcome.OK, 1, 0)), "b"},
		{"more passes beat fewer at the same rate", in(cands("a", "b"),
			o("a", outcome.OK, 1, 0),
			o("b", outcome.OK, 1, 0), o("b", outcome.OK, 1, 0), o("b", outcome.OK, 1, 0)), "b"},
		{"a cost lowers the score", in(cands("a", "b"),
			o("a", outcome.OK, 1, 2.0), o("a", outcome.OK, 1, 2.0),
			o("b", outcome.OK, 1, 0), o("b", outcome.OK, 1, 0)), "b"},
		{"time lowers the score", in(cands("a", "b"),
			o("a", outcome.OK, 200, 0), o("a", outcome.OK, 200, 0),
			o("b", outcome.OK, 5, 0), o("b", outcome.OK, 5, 0)), "b"},
		{"a pass beats a free but failing brain", in(cands("free", "paid"),
			o("free", outcome.Fail, 1, 0), o("free", outcome.Fail, 1, 0),
			o("paid", outcome.OK, 20, 0.26)), "paid"},
		{"a corrected line takes a pass back", in(cands("a", "b"),
			o("a", outcome.OK, 1, 0), o("a", outcome.OK, 1, 0), o("a", outcome.Corrected, 0, 0),
			o("b", outcome.OK, 1, 0), o("b", outcome.OK, 1, 0)), "b"},
		{"a pass taken back twice does not go below nothing", in(cands("a", "b"),
			o("a", outcome.Corrected, 0, 0), o("a", outcome.Corrected, 0, 0), o("a", outcome.OK, 1, 0),
			o("b", outcome.Fail, 1, 0)), "a"},

		// No outcomes: score 0. It loses to a proven pass, beats a proven failure.
		{"an unmeasured brain does not beat a proven one", in(cands("new", "proven"),
			o("proven", outcome.OK, 3, 0.05)), "proven"},
		{"an unmeasured brain beats one that only fails", in(cands("old", "new"),
			o("old", outcome.Fail, 3, 0.01), o("old", outcome.Fail, 3, 0.01)), "new"},
		{"a tie goes to the fewer tries", in(cands("old", "new"),
			o("old", outcome.Fail, 0, 0)), "new"},
		{"a full tie goes to the cheaper", in([]Candidate{{Name: "dear", Cost: 2}, {Name: "cheap", Cost: 1}}), "cheap"},
		{"a full tie of price goes to the first", in(cands("first", "second")), "first"},

		{"the need filters", func() Input {
			i := in([]Candidate{{Name: "blind"}, vision})
			i.Need = NeedVision
			return i
		}(), "eye"},
		{"text needs nothing", func() Input {
			i := in([]Candidate{{Name: "blind"}})
			i.Need = NeedText
			return i
		}(), "blind"},
		{"no brain can see", func() Input {
			i := in(cands("blind"))
			i.Need = NeedVision
			return i
		}(), ""},

		{"blocked is dropped", in([]Candidate{{Name: "a", Blocked: true}, {Name: "b"}},
			o("a", outcome.OK, 1, 0), o("b", outcome.Fail, 1, 0)), "b"},
		{"tried is dropped", func() Input {
			i := in(cands("a", "b"), o("a", outcome.OK, 1, 0))
			i.Tried = []string{"a"}
			return i
		}(), "b"},
		{"all tried", func() Input {
			i := in(cands("a"))
			i.Tried = []string{"a"}
			return i
		}(), ""},
		{"all blocked", in([]Candidate{{Name: "a", Blocked: true}}), ""},
		{"no candidates", in(nil), ""},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, err := PickV1(tc.in)
			if tc.want == "" {
				if !errors.Is(err, ErrNoBrain) {
					t.Fatalf("got %+v, %v; want ErrNoBrain", got, err)
				}
				return
			}
			if err != nil || got.Brain != tc.want {
				t.Fatalf("got %+v, %v; want %s", got, err, tc.want)
			}
		})
	}
}

func TestPickIsDeterministic(t *testing.T) {
	i := in(cands("a", "b", "c"), o("a", outcome.OK, 1, 0), o("b", outcome.OK, 1, 0))
	first, _ := PickV1(i)
	for n := 0; n < 20; n++ {
		if got, _ := PickV1(i); got != first {
			t.Fatalf("run %d: %+v, first was %+v", n, got, first)
		}
	}
}

// In these cases b has only failed, so a (unmeasured, score 0) is the pick
// whenever it is up.
func TestDownWindow(t *testing.T) {
	at := func(l outcome.Line, ago time.Duration) outcome.Line {
		l.Time = now.Add(-ago)
		return l
	}
	bFails := []outcome.Line{o("b", outcome.Fail, 1, 0), o("b", outcome.Fail, 1, 0)}
	aDown := o("a", outcome.Down, 0, 0)
	tests := []struct {
		name  string
		lines []outcome.Line
		want  string
	}{
		{"up with no down line", nil, "a"},
		{"down 10 s ago sits out", []outcome.Line{at(aDown, 10*time.Second)}, "b"},
		{"down exactly 60 s ago still sits out", []outcome.Line{at(aDown, 60*time.Second)}, "b"},
		{"down 61 s ago is back", []outcome.Line{at(aDown, 61*time.Second)}, "a"},
		{"a later answer ends the window", []outcome.Line{
			at(aDown, 10*time.Second), at(o("a", outcome.OK, 1, 0), 5*time.Second)}, "a"},
		{"a down line is not a try", []outcome.Line{at(aDown, time.Hour), at(aDown, 2*time.Hour)}, "a"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, err := PickV1(in(cands("a", "b"), append(append([]outcome.Line{}, bFails...), tc.lines...)...))
			if err != nil || got.Brain != tc.want {
				t.Fatalf("got %+v, %v; want %s", got, err, tc.want)
			}
		})
	}
}

func TestRoleAndTaskOutcomesBeatAllOutcomes(t *testing.T) {
	other := func(brain string, res outcome.Result) outcome.Line {
		l := o(brain, res, 1, 0)
		l.Task = "build" // another task of the same role
		return l
	}
	// a is great overall but failed this role and task; b is mediocre overall
	// and never tried here. The role+task lines of a (a fail) are used for a, and
	// b falls back to all of its lines.
	lines := []outcome.Line{
		other("a", outcome.OK), other("a", outcome.OK), other("a", outcome.OK), other("a", outcome.OK),
		o("a", outcome.Fail, 1, 0), o("a", outcome.Fail, 1, 0),
		other("b", outcome.OK), other("b", outcome.Fail),
	}
	got, err := PickV1(in(cands("a", "b"), lines...))
	if err != nil || got.Brain != "b" {
		t.Fatalf("got %+v, %v; want b (a failed this task)", got, err)
	}
	// Without a's role+task lines, a's four passes decide.
	got, _ = PickV1(in(cands("a", "b"), lines[:4]...))
	if got.Brain != "a" {
		t.Fatalf("got %+v; want a on its overall record", got)
	}
	// A line of another role does not count as this role's.
	l := o("a", outcome.Fail, 1, 0)
	l.Role = "review"
	got, _ = PickV1(in(cands("a", "b"), append(append([]outcome.Line{}, lines[:4]...), l, l)...))
	if got.Brain != "a" {
		t.Fatalf("got %+v; a's failures were for another role", got)
	}
}

func TestExploration(t *testing.T) {
	lines := []outcome.Line{
		o("proven", outcome.OK, 1, 0), o("proven", outcome.OK, 1, 0), o("proven", outcome.OK, 1, 0),
		o("tried", outcome.OK, 1, 0),
	}
	cs := cands("proven", "tried", "never")
	tests := []struct {
		rand int
		want string
	}{
		{1, "proven"}, {9, "proven"}, {11, "proven"},
		{0, "never"}, {10, "never"}, {-10, "never"}, {120, "never"},
	}
	for _, tc := range tests {
		i := in(cs, lines...)
		i.Rand = tc.rand
		got, err := PickV1(i)
		if err != nil || got.Brain != tc.want {
			t.Errorf("rand %d: got %+v, %v; want %s", tc.rand, got, err, tc.want)
		}
	}

	// Exploring takes the least tried among those left, not a dropped brain.
	i := in(cs, lines...)
	i.Rand, i.Tried = 0, []string{"never"}
	if got, _ := PickV1(i); got.Brain != "tried" {
		t.Errorf("got %+v; want tried (never was tried this turn)", got)
	}
	// The least tried, counted over this role and task.
	i = in(cands("a", "b"), o("a", outcome.OK, 1, 0), o("a", outcome.OK, 1, 0), o("b", outcome.OK, 1, 0))
	i.Rand = 0
	if got, _ := PickV1(i); got.Brain != "b" {
		t.Errorf("got %+v; want b (one try against two)", got)
	}
}

func TestPins(t *testing.T) {
	roles := map[string]Pin{
		"chat":   {Brain: "pinned", Model: "m1", Effort: "high"},
		"review": {Effort: "low"},
	}
	base := func() Input {
		i := in([]Candidate{{Name: "pinned"}, {Name: "best"}},
			o("pinned", outcome.Fail, 1, 0), o("best", outcome.OK, 1, 0))
		i.Roles = roles
		return i
	}
	t.Run("a pin wins over a better score", func(t *testing.T) {
		got, err := PickV1(base())
		want := Choice{Brain: "pinned", Model: "m1", Effort: "high", Why: "pinned"}
		if err != nil || got != want {
			t.Fatalf("got %+v, %v; want %+v", got, err, want)
		}
	})
	t.Run("a pin wins when exploring or down", func(t *testing.T) {
		i := base()
		i.Rand = 0
		i.Outcomes = append(i.Outcomes, o("pinned", outcome.Down, 0, 0))
		i.Outcomes[len(i.Outcomes)-1].Time = now.Add(-time.Second)
		if got, _ := PickV1(i); got.Brain != "pinned" {
			t.Fatalf("got %+v", got)
		}
	})
	t.Run("a pin that cannot take the input does not win", func(t *testing.T) {
		i := base()
		i.Need = NeedVision
		i.Candidates[1].Does = []string{NeedVision}
		for _, pick := range []func(Input) (Choice, error){Pick, PickV1} {
			if got, err := pick(i); err != nil || got.Brain != "best" || got.Why != "fallback" || got.Effort != "high" {
				t.Fatalf("got %+v, %v", got, err)
			}
		}
		i.Candidates[1].Does = nil
		if _, err := Pick(i); !errors.Is(err, ErrNoBrain) {
			t.Fatalf("no brain can see: %v", err)
		}
		// With a fallback list, only its brains may take the turn.
		i.Candidates[1].Does = []string{NeedVision}
		i.Roles = map[string]Pin{"chat": {Brain: "pinned", Fallback: []string{"best"}}}
		if got, err := Pick(i); err != nil || got.Brain != "best" || got.Why != "fallback" {
			t.Fatalf("with a list: %+v, %v", got, err)
		}
	})
	t.Run("a tried pin falls back, keeping the effort, not the model", func(t *testing.T) {
		i := base()
		i.Tried = []string{"pinned"}
		got, err := PickV1(i)
		want := Choice{Brain: "best", Effort: "high", Why: "best score"}
		if err != nil || got != want {
			t.Fatalf("got %+v, %v; want %+v", got, err, want)
		}
	})
	t.Run("a blocked pin falls back", func(t *testing.T) {
		i := base()
		i.Candidates[0].Blocked = true
		if got, _ := PickV1(i); got.Brain != "best" {
			t.Fatalf("got %+v", got)
		}
	})
	t.Run("a pin of a brain that is not there is an error", func(t *testing.T) {
		i := base()
		i.Roles = map[string]Pin{"chat": {Brain: "typo"}}
		_, err := PickV1(i)
		if err == nil || !strings.Contains(err.Error(), `"typo"`) || errors.Is(err, ErrNoBrain) {
			t.Fatalf("got %v", err)
		}
	})
	t.Run("an effort-only pin applies to the routed brain", func(t *testing.T) {
		i := base()
		i.Role = "review"
		got, err := PickV1(i)
		if err != nil || got.Brain != "best" || got.Effort != "low" || got.Model != "" {
			t.Fatalf("got %+v, %v", got, err)
		}
	})
	t.Run("a role with no entry is unpinned", func(t *testing.T) {
		i := base()
		i.Role = "other"
		got, _ := PickV1(i)
		if got.Brain != "best" || got.Effort != "" {
			t.Fatalf("got %+v", got)
		}
	})
}

func TestNoBrainErrorSaysWhy(t *testing.T) {
	i := in([]Candidate{{Name: "a", Blocked: true}, {Name: "b"}, {Name: "c"}, {Name: "d"}})
	i.Need = NeedVision
	i.Tried = []string{"c"}
	i.Candidates[0].Does = []string{"vision"}
	i.Candidates[3].Does = []string{"vision"}
	i.Outcomes = []outcome.Line{func() outcome.Line {
		l := o("d", outcome.Down, 0, 0)
		l.Time = now.Add(-time.Second)
		return l
	}()}
	_, err := PickV1(i)
	if !errors.Is(err, ErrNoBrain) {
		t.Fatal(err)
	}
	for _, want := range []string{"4 candidates", "2 cannot do vision", "1 blocked", "1 down"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error %q lacks %q", err, want)
		}
	}
}

func TestRecordCountsAsThePickerDoes(t *testing.T) {
	lines := []outcome.Line{
		o("a", outcome.OK, 1, 0), o("a", outcome.OK, 1, 0), o("a", outcome.Fail, 1, 0),
		o("a", outcome.Down, 1, 0), o("a", outcome.Corrected, 1, 0), o("b", outcome.OK, 1, 0),
	}
	if p, n := Record(lines, "a"); p != 1 || n != 3 {
		t.Errorf("a = %d/%d, want 1/3 (a correction takes a pass back, a down counts for nothing)", p, n)
	}
	if p, n := Record(lines, "none"); p != 0 || n != 0 {
		t.Errorf("none = %d/%d", p, n)
	}
}

func TestPickFallbackList(t *testing.T) {
	pin := func(tried ...string) Input {
		cs := cands("claude", "copilot", "grok", "gx10")
		// gx10 has the best record: the list must still never reach it.
		i := in(cs, o("gx10", outcome.OK, 1, 0), o("gx10", outcome.OK, 1, 0))
		i.Tried = tried
		i.Roles = map[string]Pin{"chat": {Brain: "claude", Model: "sonnet", Effort: "high",
			EffortBy: map[string]string{"grok": "low"}, Fallback: []string{"copilot", "ghost", "grok"}}}
		return i
	}
	for _, tc := range []struct {
		name         string
		in           Input
		brain, why   string
		model, effrt string
	}{
		{"the pin comes first", pin(), "claude", "pinned", "sonnet", "high"},
		{"then the first of the list, at the role's effort and its own model", pin("claude"), "copilot", "fallback", "", "high"},
		{"an unknown name is skipped, the next takes its own effort", pin("claude", "copilot"), "grok", "fallback", "", "low"},
	} {
		got, err := PickV1(tc.in)
		if err != nil || got.Brain != tc.brain || got.Why != tc.why || got.Model != tc.model || got.Effort != tc.effrt {
			t.Errorf("%s: got %+v, %v", tc.name, got, err)
		}
	}
	// A pinned brain that is not here at all (logged out, not found) falls to the list.
	gone := pin()
	gone.Candidates = gone.Candidates[1:]
	if got, err := PickV1(gone); err != nil || got.Brain != "copilot" || got.Why != "fallback" {
		t.Errorf("missing pin: got %+v, %v", got, err)
	}
	// A blocked brain of the list is passed over.
	in2 := pin("claude")
	in2.Candidates[1].Blocked = true
	if got, err := PickV1(in2); err != nil || got.Brain != "grok" {
		t.Errorf("blocked first fallback: got %+v, %v", got, err)
	}
	// The list is spent: an error that wraps ErrNoBrain and says what each did,
	// though gx10 is free and has a record.
	_, err := PickV1(pin("claude", "copilot", "grok"))
	if !errors.Is(err, ErrNoBrain) {
		t.Fatalf("spent list: err = %v", err)
	}
	for _, want := range []string{`role "chat"`, "claude tried", "copilot tried", "ghost not a brain here", "grok tried"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("spent list: %q lacks %q", err, want)
		}
	}
	// An empty list means no other brain at all.
	empty := pin("claude")
	empty.Roles = map[string]Pin{"chat": {Brain: "claude", Fallback: []string{}}}
	if _, err := PickV1(empty); !errors.Is(err, ErrNoBrain) {
		t.Errorf("empty list: err = %v", err)
	}
	// Without the key the router still scores the rest.
	none := pin("claude")
	none.Roles = map[string]Pin{"chat": {Brain: "claude"}}
	if got, err := PickV1(none); err != nil || got.Brain != "gx10" {
		t.Errorf("no key: got %+v, %v", got, err)
	}
}
