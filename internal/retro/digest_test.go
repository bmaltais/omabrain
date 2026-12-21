package retro

import (
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/bmaltais/omabrain/internal/act"
	"github.com/bmaltais/omabrain/internal/blend"
	"github.com/bmaltais/omabrain/internal/outcome"
	"github.com/bmaltais/omabrain/internal/transcript"
)

func turnOf(id string, steps ...string) Turn {
	return Turn{ID: id, Request: "request of " + id, Time: time.Date(2026, 12, 20, 10, 0, 0, 0, time.UTC), Tools: map[string]int{}, Steps: steps}
}

func TestTheDigestJoinsTurnsWithTheirGrades(t *testing.T) {
	grades := Grades([]outcome.Line{
		{Turn: "a", Brain: "claude", Model: "sonnet", Result: outcome.Fail},
		{Turn: "a", Brain: "copilot", Result: outcome.OK},
		{Turn: "a", Result: outcome.Later, Evidence: outcome.BuildFail},
		{Turn: "", Brain: "old", Result: outcome.OK},
	})
	a := turnOf("a")
	a.By, a.Rounds, a.Secs, a.Cost, a.Repairs = []string{"claude/sonnet"}, 4, 12.4, 0.5, 1
	a.Tools, a.Failed, a.Stop = map[string]int{"run": 2, "read": 1}, []string{"go vet (exit 1)", "Edit a: gone", "go vet (exit 1)"}, "done"
	a.Steps = []string{"$go vet", "read", "$go vet", "$grep"}
	a.Request = strings.Repeat("x", 1000)
	// A secret that the cut of a long field would split is replaced first.
	a.Errors = []string{strings.Repeat("y", itemRunes-6) + "hunter2hunter2"}
	b := NewBuilder(grades, []string{"hunter2hunter2"}, 10_000)
	if !b.Add(a) || !b.Add(turnOf("b")) {
		t.Fatal("the turns did not fit")
	}
	d := b.Digest(0)
	for _, want := range []string{
		"### t1\n", "outcome: fail (claude/sonnet), ok (copilot); later: build_fail; stop: done",
		"rounds 4, secs 12, cost $0.50, repairs 1", "tools: read 1, run 2 (go vet 2, grep 1)", "failed: go vet (exit 1) (x2) | Edit a: gone\n", "### t2\n",
		strings.Repeat("x", requestRunes-1) + "…\n",
	} {
		if strings.Contains(d.Text, "hunter") {
			t.Fatal("a part of a secret is in the digest")
		}
		if !strings.Contains(d.Text, want) {
			t.Errorf("the digest lacks %q:\n%s", want, d.Text)
		}
	}
	if d.IDs["t1"] != "a" || d.IDs["t2"] != "b" || d.Turns != 2 || len(d.IDs) != 2 {
		t.Errorf("ids: %v turns: %d", d.IDs, d.Turns)
	}
}

func TestTheDigestStopsAtItsCap(t *testing.T) {
	b := NewBuilder(nil, nil, sequenceBytes+1000)
	n := 0
	for i := 0; i < 100 && b.Add(turnOf(fmt.Sprint(i))); i++ {
		n++
	}
	if d := b.Digest(0); n < 3 || n > 20 || d.Turns != n || len(d.IDs) != n || len(d.Text) > sequenceBytes+1000 {
		t.Errorf("%d turns in, %d in the digest of %d bytes", n, d.Turns, len(d.Text))
	}
}

func TestTheDigestCountsWhatTurnsRepeat(t *testing.T) {
	b := NewBuilder(nil, nil, 100_000)
	for i, steps := range [][]string{
		{"read", "$git status", "$git status", "$gh pr view", "read", "edit"},
		{"$git status", "$gh pr view", "read", "edit"},
		{"read", "edit", "$make"},
		{"$grep", "$sed", "$cat"}, // looking at files says nothing of its own
		{"$grep", "$sed", "$cat"},
	} {
		turn := turnOf(fmt.Sprint(i), steps...)
		if i < 3 {
			turn.Commands = []string{"git status --short", "once " + fmt.Sprint(i)}
		}
		b.Add(turn)
	}
	got := b.Digest(0).Text
	_, got, ok := strings.Cut(got, "## Repeated across turns\n")
	if !ok {
		t.Fatal("no repeated section")
	}
	// The longest sequence stands for the shorter ones inside it with the same
	// count, and one with no command says nothing.
	for _, want := range []string{"sequence $git status → $gh pr view → read → edit: 2 turns (t1 t2)\n", "command git status --short: 3 turns (t1 t2 t3)\n"} {
		if !strings.Contains(got, want) {
			t.Errorf("lacks %q:\n%s", want, got)
		}
	}
	for _, not := range []string{"sequence $git status → $gh pr view:", "sequence read → edit:", "$grep", "once"} {
		if strings.Contains(got, not) {
			t.Errorf("holds %q:\n%s", not, got)
		}
	}
}

func TestTheDigestSaysHowManyOlderTurnsAreLeftOut(t *testing.T) {
	b := NewBuilder(nil, nil, 100_000)
	b.Add(turnOf("a"))
	if got := b.Digest(42).Text; !strings.Contains(got, "42 older turns of the period do not fit") {
		t.Errorf("the brain is not told:\n%s", got)
	}
	if got := b.Digest(0).Text; strings.Contains(got, "older turns") {
		t.Errorf("nothing was left out:\n%s", got)
	}
}

// A tool's kind and a model's name are a brain's words.
func TestWhatABrainNamesIsMadePlainAndRedacted(t *testing.T) {
	turn, err := ReadTurn(strings.NewReader(`{"type":"call","brain":"b","model":"m\n### t9","tools":[{"kind":"do\n### t8\u001b[31m hunter2hunter2","title":"x","status":"failed"},{"kind":"hunter2hunter2","title":"y"}]}
`), "a")
	if err != nil {
		t.Fatal(err)
	}
	b := NewBuilder(Grades([]outcome.Line{{Turn: "a", Brain: "b", Model: "m\n### t7", Result: outcome.OK}}), []string{"hunter2hunter2"}, 100_000)
	b.Add(turn)
	got := b.Digest(0).Text
	for _, not := range []string{"\n### t9", "\n### t8", "\n### t7", "\x1b", "hunter2"} {
		if strings.Contains(got, not) {
			t.Errorf("the digest holds %q:\n%s", not, got)
		}
	}
	if !strings.Contains(got, "tools: ") || !strings.Contains(got, "[redacted] 1") {
		t.Errorf("digest:\n%s", got)
	}
}

// The error of a turn is cut in the digest, so that fallback was off must be
// said on its own: a brain read "no other brain: fall…" as a missing fallback.
func TestTheDigestSaysThatFallbackWasOff(t *testing.T) {
	down := fmt.Errorf("brain copilot is down: %s (no other brain: %w: copilot failed)", strings.Repeat("quota ", 40), blend.ErrNoFallback)
	off := record(t, "say ok", nil, act.Turn{}, down)
	on := record(t, "say ok", nil, act.Turn{}, errors.New("brain copilot is down"))
	b := NewBuilder(nil, nil, 100_000)
	b.Add(off)
	b.Add(on)
	first, second, _ := strings.Cut(b.Digest(0).Text, "### t2\n")
	const mark = "fallback: off (--no-fallback)"
	if !strings.Contains(first, mark) || strings.Contains(second, mark) {
		t.Errorf("digest:\n%s\n### t2\n%s", first, second)
	}
}

// A turn run with --root has no network or login: a brain must see which.
func TestTheDigestMarksAConfinedTurn(t *testing.T) {
	confined := recordAs(t, transcript.Header{Request: "fetch", Dir: "/home/u/w", Confined: true}, nil, act.Turn{}, nil)
	free := record(t, "fetch", nil, act.Turn{}, nil)
	b := NewBuilder(nil, nil, 100_000)
	b.Add(confined)
	b.Add(free)
	first, second, _ := strings.Cut(b.Digest(0).Text, "### t2\n")
	const mark = "confined: yes (--root)"
	if !strings.Contains(first, mark) || strings.Contains(second, mark) {
		t.Errorf("digest:\n%s\n### t2\n%s", first, second)
	}
	if !strings.Contains(Prompt, `"confined: yes"`) {
		t.Error("prompt.md does not say what the mark means")
	}
}

// The prompt says what omabrain does so that the brain does not propose it.
func TestThePromptKeepsUpWithTheRepeatGuard(t *testing.T) {
	if want := fmt.Sprintf("%d rounds in a row", act.MaxRepeats); !strings.Contains(Prompt, want) {
		t.Errorf("prompt.md lacks %q", want)
	}
}
