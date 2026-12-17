package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func runs(level int, passes ...bool) []Run {
	var out []Run
	for _, p := range passes {
		out = append(out, Run{Brain: "b", Style: "worker", Level: level, CheckOK: true, HiddenOK: p, Base: "abc"})
	}
	return out
}

func TestLevelPassedIsAtLeastHalf(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		runs []Run
		want bool
	}{
		"none":           {nil, false},
		"one of one":     {runs(1, true), true},
		"none of one":    {runs(1, false), false},
		"half":           {runs(1, true, false), true},
		"under half":     {runs(1, true, false, false), false},
		"three of six":   {runs(1, true, true, true, false, false, false), true},
		"check.sh fails": {[]Run{{CheckOK: false, HiddenOK: true}}, false},
	} {
		if got := LevelPassed(c.runs); got != c.want {
			t.Errorf("%s: %v, want %v", name, got, c.want)
		}
	}
}

func TestParseLevels(t *testing.T) {
	t.Parallel()
	got, err := ParseLevels("3, 1,3")
	if err != nil || !reflect.DeepEqual(got, []int{1, 3}) {
		t.Errorf("got %v, %v", got, err)
	}
	if got, err := ParseLevels(""); err != nil || got != nil {
		t.Errorf("empty: %v, %v", got, err)
	}
	for _, bad := range []string{"x", "0", "1,-2"} {
		if _, err := ParseLevels(bad); err == nil {
			t.Errorf("%q: want an error", bad)
		}
	}
}

func TestRateClimbsOneLevelAtATime(t *testing.T) {
	t.Parallel()
	var rs []Run
	rs = append(rs, runs(1, true, true)...)
	rs = append(rs, runs(2, true, false)...) // half: passed
	rs = append(rs, runs(3, false, false)...)
	got := Rate(rs, "2026-12-17")
	if len(got) != 1 || got[0].Level != 2 || got[0].Date != "2026-12-17" || got[0].Base != "abc" {
		t.Fatalf("%+v", got)
	}
	if want := (LevelCount{Runs: 2, Passed: 1}); got[0].Levels["2"] != want || got[0].Levels["3"].Passed != 0 {
		t.Errorf("levels %+v", got[0].Levels)
	}
	// A level that was not run stops the climb, even when a higher one passed.
	skipped := Rate(append(runs(1, true), runs(3, true)...), "d")
	if skipped[0].Level != 1 {
		t.Errorf("level 2 was not run: level %d", skipped[0].Level)
	}
	// Level 1 failing leaves nothing passed.
	if low := Rate(append(runs(1, false), runs(2, true)...), "d"); low[0].Level != 0 {
		t.Errorf("level 1 failed: level %d", low[0].Level)
	}
}

func TestRateSeparatesBrainModelAndStyleAndReadsOldRunsAsLevel3(t *testing.T) {
	t.Parallel()
	old := Run{Brain: "b", Style: "standard", CheckOK: true, HiddenOK: true} // no level: from before the ladder
	if old.Lvl() != 3 {
		t.Fatalf("Lvl = %d", old.Lvl())
	}
	rs := []Run{old, {Brain: "b", Model: "m", Style: "standard", Level: 1, CheckOK: true, HiddenOK: true}, {Brain: "b", Style: "worker", Level: 1}}
	got := Rate(rs, "d")
	if len(got) != 3 {
		t.Fatalf("want 3 ratings, got %+v", got)
	}
	keys := []string{got[0].Key(), got[1].Key(), got[2].Key()}
	if want := []string{"b|m|standard|low", "b||standard|low", "b||worker|low"}; !reflect.DeepEqual(keys, want) {
		t.Errorf("keys %v, want %v", keys, want)
	}
	if got[0].Level != 1 || got[1].Level != 0 {
		t.Errorf("levels: %+v", got)
	}
}

func TestWriteRatingsMergesAndTheNewestWinsPerKey(t *testing.T) {
	t.Parallel()
	path := filepath.Join(t.TempDir(), "sub", "ratings.json")
	other := Rating{Brain: "claude", Model: "sonnet", Style: "standard", Level: 3, Date: "2026-12-01"}
	if err := WriteRatings(path, []Rating{other, {Brain: "b", Style: "worker", Level: 1, Date: "2026-12-10"}}); err != nil {
		t.Fatal(err)
	}
	if err := WriteRatings(path, []Rating{{Brain: "b", Style: "worker", Level: 2, Date: "2026-12-17", Levels: map[string]LevelCount{"1": {Runs: 2, Passed: 2}}}}); err != nil {
		t.Fatal(err)
	}
	data, _ := os.ReadFile(path)
	var got []Rating
	if err := json.Unmarshal(data, &got); err != nil || len(got) != 2 {
		t.Fatalf("%v %s", err, data)
	}
	if got[0].Brain != "b" || got[0].Level != 2 || got[0].Date != "2026-12-17" || got[1].Brain != "claude" || got[1].Level != 3 {
		t.Errorf("%+v", got)
	}
	for _, key := range []string{`"brain"`, `"model"`, `"style"`, `"level"`, `"levels"`, `"date"`, `"base"`} {
		if !strings.Contains(string(data), key) {
			t.Errorf("ratings.json lacks %s:\n%s", key, data)
		}
	}
}

func TestEffortIsPartOfTheRatingKey(t *testing.T) {
	t.Parallel()
	var rs []Run
	for _, e := range []string{"", "high"} { // a run from before the effort was recorded was run at low
		for _, r := range runs(1, true) {
			r.Effort = e
			rs = append(rs, r)
		}
	}
	rs = append(rs, func() Run { r := runs(1, false)[0]; r.Effort = "low"; return r }())
	got := Rate(rs, "2026-12-17")
	if len(got) != 2 || got[0].Effort != "high" || got[1].Effort != "low" {
		t.Fatalf("one rating for each effort: %+v", got)
	}
	if got[1].Levels["1"] != (LevelCount{Runs: 2, Passed: 1}) || got[1].Key() != "b||worker|low" || got[0].Key() != "b||worker|high" {
		t.Errorf("an unrecorded effort reads as low: %+v", got[1])
	}
	// A rating file from before has no effort: a new low rating replaces it, a high one sits beside it.
	merged := MergeRatings([]Rating{{Brain: "b", Style: "worker", Level: 3}}, got)
	if len(merged) != 2 || merged[1].Level != 1 {
		t.Errorf("%+v", merged)
	}
}
