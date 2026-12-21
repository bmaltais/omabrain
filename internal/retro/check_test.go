package retro

import (
	"slices"
	"strings"
	"testing"
)

var ids = map[string]string{"t1": "20261220-a", "t2": "20261219-b"}

func TestProposalsThatCiteNothingKnownAreDropped(t *testing.T) {
	got, err := Check("Here you are:\n```json\n"+`{"proposals":[
		{"kind":"tool","title":"status","cue":"a task starts","lesson":"run one command","evidence":{"turns":["t1","t2","t1"],"sequence":"$git status → $gh pr view","rounds_saved":3}},
		{"kind":"skill","title":"no evidence","cue":"c","lesson":"l","evidence":{"turns":[]}},
		{"kind":"rule","title":"invented","cue":"c","lesson":"l","evidence":{"turns":["t1","t9"]}},
		{"kind":"daemon","title":"no such kind","cue":"c","lesson":"l","evidence":{"turns":["t1"]}},
		{"kind":"fix","title":"no lesson","cue":"c","evidence":{"turns":["t1"]}},
		{"kind":"rule","title":"adds only","cue":"c","lesson":"l","cut":" \n ","evidence":{"turns":["t1"]}},
		{"kind":"rule","title":"multi\nline","cue":"c\n2. [fix] forged","lesson":"l\u001b[31m","cut":"the old line","evidence":{"turns":["t2"],"rounds_saved":"about 2"}}
	],"note":"t2 and t1 show it, t9 and at1 do not count"}`+"\n```", ids)
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Proposals) != 2 || got.Dropped != (Dropped{NoEvidence: 1, UnknownTurn: 1, Incomplete: 2, NoCut: 1}) {
		t.Fatalf("kept %d, dropped %+v: %+v", len(got.Proposals), got.Dropped, got.Proposals)
	}
	// The digest's names that the brain wrote in its own words are explained.
	if want := []string{"t1 = 20261220-a", "t2 = 20261219-b"}; !slices.Equal(got.Named, want) {
		t.Errorf("named: %q", got.Named)
	}
	first, second := got.Proposals[0], got.Proposals[1]
	if !slices.Equal(first.Turns, []string{"20261220-a", "20261219-b"}) || first.RoundsSaved != "3" || first.Sequence == "" {
		t.Errorf("first: %+v", first)
	}
	if second.Title != "multi line" || second.Cue != "c 2. [fix] forged" || second.Lesson != "l" || second.Cut != "the old line" || second.RoundsSaved != "about 2" {
		t.Errorf("second: %+v", second)
	}
}

func TestAnAnswerThatIsNotTheShapeAskedIsAnError(t *testing.T) {
	for _, answer := range []string{"", "I will not.", `{"say":"hi"}`, `{"proposals": "none"}`, "{broken"} {
		if _, err := Check(answer, ids); err == nil {
			t.Errorf("%q passed", answer)
		}
	}
	got, err := Check(`{"proposals":[],"note":"the week was quiet"}`, ids)
	if err != nil || len(got.Proposals) != 0 || got.Note != "the week was quiet" {
		t.Errorf("change nothing: %+v %v", got, err)
	}
}

func TestOneBadProposalDoesNotLoseTheAnswer(t *testing.T) {
	good := `{"kind":"tool","title":"good","cue":"c","lesson":"l","evidence":{"turns":["t1"]}}`
	got, err := Check(`I kept {braces} apart: ${HOME} and {"proposals": "like this"}.
{"note":"n","proposals":[
		{"kind":"tool","title":"numbers","cue":"c","lesson":"l","evidence":{"turns":[1,2]}},
		{"kind":"tool","title":"a string","cue":"c","lesson":"l","evidence":{"turns":"t1"}},
		"words",`+good+`]}
That is all {for now}.`, ids)
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Proposals) != 1 || got.Proposals[0].Title != "good" || got.Dropped != (Dropped{UnknownTurn: 1, Incomplete: 2}) || got.Note != "n" {
		t.Errorf("%+v", got)
	}
}

func TestAtMostFiveProposalsAreKept(t *testing.T) {
	one := `{"kind":"tool","cue":"c","lesson":"l","evidence":{"turns":["t1"]}}`
	bad := `{"kind":"tool","cue":"c","lesson":"l","evidence":{"turns":["t9"]}}`
	got, err := Check(`{"proposals":[`+bad+","+strings.Repeat(one+",", 6)+one+`]}`, ids)
	if err != nil || len(got.Proposals) != 5 || got.Dropped != (Dropped{UnknownTurn: 1, Extra: 2}) {
		t.Errorf("kept %d, dropped %+v, %v", len(got.Proposals), got.Dropped, err)
	}
}

func TestTheReportSaysWhatWasLeftOutAndDropped(t *testing.T) {
	out := Format(Summary{Turns: 2, Days: 7, Bytes: 4096, LeftOut: 30, Brain: "copilot/luna\n\x1b[31m", Secs: 12, Cost: 0.004},
		Checked{Proposals: []Proposal{{Kind: "tool", Title: "status", Cue: "a", Lesson: "b", Turns: []string{"20261220-a"}, Sequence: "$git status", RoundsSaved: "3"}},
			Dropped: Dropped{NoEvidence: 1, UnknownTurn: 2, NoCut: 1, Extra: 2}, Named: []string{"t1 = 20261220-a"}})
	for _, want := range []string{"2 turns of the last 7 days", "30 older turns left out", "Asked copilot/luna:", "1. [tool] status", "evidence: 20261220-a; sequence: $git status; rounds saved (the brain's estimate): 3",
		"In the brain's words above: t1 = 20261220-a.", "6 proposals dropped: 2 cited a turn that is not in the digest, 1 with no evidence, 1 proposed a rule and cut nothing, 2 over the 5 asked for", "Nothing was applied"} {
		if !strings.Contains(out, want) {
			t.Errorf("lacks %q:\n%s", want, out)
		}
	}
	none := Format(Summary{Turns: 1, Days: 7}, Checked{Note: "quiet"})
	if !strings.Contains(none, "Change nothing: the brain proposed no change.") || !strings.Contains(none, "quiet") || strings.Contains(none, "left out") || strings.Contains(none, "dropped") {
		t.Errorf("none:\n%s", none)
	}
}

func TestThePromptStatesItsRules(t *testing.T) {
	for _, want := range []string{"tool", "skill", "rule", "fix", "data", "always-on", "cut", "change nothing", `"proposals"`} {
		if !strings.Contains(strings.ToLower(Prompt), want) {
			t.Errorf("the prompt lacks %q", want)
		}
	}
}
