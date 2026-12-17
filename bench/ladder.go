package main

// The ladder: tasks in levels, and a rating of each brain, model and style by
// the highest level it passed (bench/README.md, "The ladder" and "ratings.json").

import (
	"cmp"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"
)

// LegacyLevel is the level of a run or task that has none: the first three
// tasks (version, gradeshell, repairs) were level 3 once the ladder was made.
const LegacyLevel = 3

// Lvl is the run's level; a run from before the ladder reads as LegacyLevel.
func (r Run) Lvl() int {
	if r.Level == 0 {
		return LegacyLevel
	}
	return r.Level
}

// LevelPassed is the climb rule: at least half of the runs of a level pass
// (check.sh and the hidden tests, Run.Pass). A level with no runs is not passed.
func LevelPassed(runs []Run) bool {
	pass := 0
	for _, r := range runs {
		if r.Pass() {
			pass++
		}
	}
	return len(runs) > 0 && pass*2 >= len(runs)
}

// ParseLevels reads "1,2" into levels in ascending order; "" is none (all).
func ParseLevels(s string) ([]int, error) {
	var out []int
	for _, f := range strings.Split(s, ",") {
		if f = strings.TrimSpace(f); f == "" {
			continue
		}
		n, err := strconv.Atoi(f)
		if err != nil || n < 1 {
			return nil, fmt.Errorf("level %q: want a whole number from 1", f)
		}
		if !slices.Contains(out, n) {
			out = append(out, n)
		}
	}
	slices.Sort(out)
	return out, nil
}

// LevelCount is how many runs a brain made at one level, and how many passed.
type LevelCount struct {
	Runs   int `json:"runs"`
	Passed int `json:"passed"`
}

// Rating is one entry of ratings.json: how far one brain, with one model and
// one prompt style, climbed. Nothing in it is specific to one host: a hosted
// brain is rated the same way.
type Rating struct {
	Brain  string                `json:"brain"`
	Model  string                `json:"model"`
	Style  string                `json:"style"`
	Effort string                `json:"effort"` // the effort asked of the brain (--effort), low by default
	Level  int                   `json:"level"`  // the highest level passed, 0 for none
	Levels map[string]LevelCount `json:"levels"` // "1", "2", "3": run and pass counts
	Date   string                `json:"date"`   // YYYY-MM-DD (UTC) of the rating
	Base   string                `json:"base"`   // the frozen base commit of the tasks
}

// DefaultEffort is the effort of a run or rating that records none: every run
// before the effort was recorded asked for low.
const DefaultEffort = "low"

// Key identifies a rating: brain, model, style and effort (the same model at a
// higher effort is a different worker).
func (r Rating) Key() string {
	return r.Brain + "|" + r.Model + "|" + r.Style + "|" + cmp.Or(r.Effort, DefaultEffort)
}

// Rate makes one Rating for each brain, model, style and effort of runs. Level is the
// highest L such that every level from 1 to L has runs and at least half of
// them passed; a level that was not run stops the climb.
func Rate(runs []Run, date string) []Rating {
	type key struct{ brain, model, style, effort string }
	groups := map[key][]Run{}
	for _, r := range runs {
		k := key{r.Brain, r.Model, r.Style, cmp.Or(r.Effort, DefaultEffort)}
		groups[k] = append(groups[k], r)
	}
	var out []Rating
	for k, rs := range groups {
		byLevel := map[int][]Run{}
		top := 0
		base := ""
		for _, r := range rs {
			byLevel[r.Lvl()] = append(byLevel[r.Lvl()], r)
			top = max(top, r.Lvl())
			if r.Base != "" {
				base = r.Base
			}
		}
		rt := Rating{Brain: k.brain, Model: k.model, Style: k.style, Effort: k.effort, Levels: map[string]LevelCount{}, Date: date, Base: base}
		for l := 1; l <= top; l++ {
			c := LevelCount{Runs: len(byLevel[l])}
			for _, r := range byLevel[l] {
				if r.Pass() {
					c.Passed++
				}
			}
			if c.Runs > 0 {
				rt.Levels[strconv.Itoa(l)] = c
			}
		}
		for l := 1; l <= top && LevelPassed(byLevel[l]); l++ {
			rt.Level = l
		}
		out = append(out, rt)
	}
	sortRatings(out)
	return out
}

func sortRatings(rs []Rating) {
	sort.Slice(rs, func(i, j int) bool { return rs[i].Key() < rs[j].Key() })
}

// MergeRatings is old with each rating of fresh put in its place: the newest
// wins for a key.
func MergeRatings(old, fresh []Rating) []Rating {
	byKey := map[string]Rating{}
	for _, r := range old {
		byKey[r.Key()] = r
	}
	for _, r := range fresh {
		byKey[r.Key()] = r
	}
	out := make([]Rating, 0, len(byKey))
	for _, r := range byKey {
		out = append(out, r)
	}
	sortRatings(out)
	return out
}

// WriteRatings merges fresh into the ratings file at path (created if it is
// missing) and writes it back, in one rename so a reader never sees half a file.
func WriteRatings(path string, fresh []Rating) error {
	var old []Rating
	if data, err := os.ReadFile(path); err == nil {
		if err := json.Unmarshal(data, &old); err != nil {
			return fmt.Errorf("%s: %w", path, err)
		}
	} else if !os.IsNotExist(err) {
		return err
	}
	data, err := json.MarshalIndent(MergeRatings(old, fresh), "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, append(data, '\n'), 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}
