package main

import (
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

// Regrade grades a run from before GradeRules by the current rules, from the
// run's final.patch and the task as it is now (no rerun, no model). The stored
// check and hidden verdicts stay: they came from the same tree. A run already
// graded by the current rules is returned as it is.
func Regrade(r Run, t Task, runDir string) (Run, error) {
	if r.Rules >= GradeRules {
		return r, nil
	}
	patch, err := os.ReadFile(filepath.Join(runDir, "final.patch"))
	if err != nil {
		return r, fmt.Errorf("%s: %w", r.ID, err)
	}
	changes := ParsePatch(string(patch))
	r.OutOfScope = OutOfScope(Paths(changes), t.Allowed())
	r.Violations = Violations(changes, t.Scope)
	r.Rules = GradeRules
	r.Class = r.Kind()
	return r, nil
}

// readGraded reads a batch's runs.jsonl with each old run regraded. olds holds
// the run as it was stored, by ID, for those that were regraded.
func readGraded(dir string, tasks map[string]Task) (runs []Run, olds map[string]Run, err error) {
	stored, err := readRuns(filepath.Join(dir, "runs.jsonl"))
	if err != nil {
		return nil, nil, err
	}
	olds = map[string]Run{}
	for _, r := range stored {
		if r.Rules >= GradeRules {
			runs = append(runs, r)
			continue
		}
		t, ok := tasks[r.Task]
		if !ok {
			return nil, nil, fmt.Errorf("%s: no task %q in --repo", r.ID, r.Task)
		}
		g, err := Regrade(r, t, filepath.Join(dir, r.ID))
		if err != nil {
			return nil, nil, err
		}
		olds[r.ID] = r
		runs = append(runs, g)
	}
	return runs, olds, nil
}

func taskMap(repo string) (map[string]Task, error) {
	abs, _ := filepath.Abs(repo)
	tasks, _, err := loadTasks(abs, nil)
	if err != nil || len(tasks) == 0 {
		return nil, fmt.Errorf("no tasks in %s (%v)", repo, err)
	}
	m := map[string]Task{}
	for _, t := range tasks {
		m[t.Name] = t
	}
	return m, nil
}

// oldPass is what Pass said before the rules: the two free gates.
func oldPass(r Run) bool { return r.CheckOK && r.HiddenOK }

// cmdRegrade prints which past passes the current rules fail, and writes the
// ratings of the regraded runs to a new file (default ratings-regraded.json
// beside the first batch's folder). It changes no batch and no ratings.json.
func cmdRegrade(w io.Writer, args []string) error {
	fs := flag.NewFlagSet("regrade", flag.ExitOnError)
	repo := fs.String("repo", ".", "the omabrain checkout that holds bench/tasks (the scopes)")
	out := fs.String("out", "", "the ratings file to write (default: ratings-regraded.json beside the first batch folder)")
	fs.Parse(args)
	if fs.NArg() == 0 {
		return fmt.Errorf("usage: bench regrade [--repo DIR] [--out FILE] BATCH...")
	}
	tasks, err := taskMap(*repo)
	if err != nil {
		return err
	}
	if *out == "" {
		abs, _ := filepath.Abs(fs.Arg(0))
		*out = filepath.Join(filepath.Dir(abs), "ratings-regraded.json")
	}
	var before, after []Run
	changed := 0
	for _, dir := range fs.Args() {
		runs, olds, err := readGraded(dir, tasks)
		if err != nil {
			return err
		}
		for _, r := range runs {
			o, regraded := olds[r.ID]
			if !regraded {
				o = r
			}
			o.TestsLost, o.Violations = nil, nil // the first rules: Pass was check and hidden only
			before, after = append(before, o), append(after, r)
			if oldPass(o) && !r.Pass() {
				changed++
				why := slices.Concat(r.Violations, prefixAll("lost ", r.TestsLost))
				fmt.Fprintf(w, "%s: pass -> FAIL (%s)\n", r.ID, strings.Join(why, ", "))
			}
		}
	}
	fmt.Fprintf(w, "%d of %d runs change from pass to fail\n", changed, len(after))
	day := time.Now().UTC().Format("2006-01-02")
	was, now := Rate(before, day), Rate(after, day)
	byKey := map[string]Rating{}
	for _, r := range was {
		byKey[r.Key()] = r
	}
	for _, r := range now {
		fmt.Fprintf(w, "%s: level %d -> %d\n", r.Key(), byKey[r.Key()].Level, r.Level)
	}
	if err := os.MkdirAll(filepath.Dir(*out), 0o755); err != nil {
		return err
	}
	_ = os.Remove(*out) // a fresh file: the regraded ratings only, never merged into old ones
	return WriteRatings(*out, now)
}

func prefixAll(p string, s []string) []string {
	var out []string
	for _, x := range s {
		out = append(out, p+x)
	}
	return out
}
