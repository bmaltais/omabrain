package main

import (
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// cmdVerify proves each task's reference answer: in a clone at the run's start
// (base plus the setup commit) the hidden tests must fail, and after
// reference.patch they must pass. It calls no model.
func cmdVerify(args []string) error {
	fs := flag.NewFlagSet("verify", flag.ExitOnError)
	root := fs.String("repo", ".", "the omabrain checkout that holds bench/ and the base commit")
	taskNames := fs.String("tasks", "", "comma list of task names (default all)")
	noSandbox := fs.Bool("no-sandbox", false, "run check.sh and the hidden tests in a scratch environment as the owner, when bubblewrap cannot make the sandbox")
	fs.Parse(args)
	sandbox, err := sandboxFor(*noSandbox)
	if err != nil {
		return err
	}
	absRoot, _ := filepath.Abs(*root)
	tasks, paths, err := loadTasks(absRoot, strings.Split(strings.Trim(*taskNames, ","), ","))
	if err != nil || len(tasks) == 0 {
		return fmt.Errorf("no tasks (%v)", err)
	}
	tmp, err := os.MkdirTemp("", "bench-verify-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(tmp)
	bad := 0
	fmt.Println("| level | task | hidden tests at the start | after reference.patch |")
	fmt.Println("|---|---|---|---|")
	for i, t := range tasks {
		wt := filepath.Join(tmp, t.Name, "repo")
		if _, err := startClone(absRoot, wt, paths[t.Name], t); err != nil {
			return err
		}
		o := runOpts{root: absRoot, sandbox: sandbox}
		before := o.hidden(t, paths[t.Name], wt, filepath.Join(tmp, t.Name))
		if _, err := sh(wt, nil, "git", "apply", filepath.Join(paths[t.Name], "reference.patch")); err != nil {
			return fmt.Errorf("%s: reference.patch: %w", t.Name, err)
		}
		after := o.hidden(t, paths[t.Name], wt, filepath.Join(tmp, t.Name))
		if i == 0 {
			// Once: every plain test of the base reports pass in the suite gate, so the gate
			// asks for no name that a plain go test never runs.
			_, suite := baseTests(absRoot, t.Base)
			if ok, out := o.check(wt, suite); !ok {
				return fmt.Errorf("%s: scripts/check.sh and the suite gate fail with the reference applied:\n%s", t.Name, out)
			}
		}
		verdict := func(pass, want bool) string {
			if pass == want {
				return map[bool]string{true: "pass (ok)", false: "FAIL (ok)"}[pass]
			}
			bad++
			return map[bool]string{true: "pass (WRONG)", false: "FAIL (WRONG)"}[pass]
		}
		fmt.Printf("| %d | %s | %s | %s |\n", t.Level, t.Name, verdict(before, false), verdict(after, true))
	}
	if bad > 0 {
		return fmt.Errorf("%d reference answers are wrong", bad)
	}
	return nil
}
