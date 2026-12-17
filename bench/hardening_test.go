package main

// Grading reads and runs what a worker left in its clone. These tests play a
// worker that tries to turn a no-work run into a pass or to run its own code as
// the owner. They use only a scratch repository and no model.

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const miniHidden = `package p

import "testing"

func TestHiddenAdd(t *testing.T) {
	if Add(2, 3) != 5 {
		t.Fatal("Add is wrong")
	}
}
`

// miniTask is a small Go module whose Add is broken (it subtracts): the work
// is the one-character fix, the hidden test checks it.
//
// light leaves out the Go test, the hidden test and the real check: for a test
// that only reads the diff, so it costs no go command.
func miniTask(t *testing.T, light bool) (task Task, taskDir, repo string, o runOpts) {
	t.Helper()
	for _, v := range []string{"GIT_DIR", "GIT_WORK_TREE", "GIT_INDEX_FILE", "GIT_PREFIX", "GIT_OBJECT_DIRECTORY"} {
		t.Setenv(v, "")
		os.Unsetenv(v)
	}
	t.Setenv("HOME", t.TempDir())
	dir := t.TempDir()
	repo = filepath.Join(dir, "repo")
	files := map[string]string{
		"go.mod":           "module mini\n\ngo 1.21\n",
		"p/p.go":           "package p\n\nfunc Add(a, b int) int { return a - b }\n",
		"p/p_test.go":      "package p\n\nimport \"testing\"\n\nfunc TestAdd(t *testing.T) {\n\tgot := Add(1, 1)\n\tif got != 2 {\n\t\tt.Fatalf(\"got %d\", got)\n\t}\n}\n",
		"scripts/check.sh": "#!/bin/sh\nset -e\ncd \"$(dirname \"$0\")/..\"\ngo test -count=1 ./...\n",
	}
	if light {
		delete(files, "p/p_test.go")
		files["scripts/check.sh"] = "#!/bin/sh\nexit 0\n"
	}
	for p, text := range files {
		full := filepath.Join(repo, p)
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(text), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	git(t, dir, "init", "-q", repo)
	git(t, repo, "add", "-A")
	git(t, repo, "commit", "-q", "-m", "base")
	taskDir = filepath.Join(dir, "task")
	if err := os.MkdirAll(filepath.Join(taskDir, "hidden"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(taskDir, "hidden", "h.txt"), []byte(miniHidden), 0o644); err != nil {
		t.Fatal(err)
	}
	task = Task{Name: "mini", Level: 2, Base: git(t, repo, "rev-parse", "HEAD"), Scope: []string{"p/p.go"}, HiddenCmd: "go test ./p -run TestHidden -count=1"}
	if light {
		task.HiddenCmd = "true"
		return task, taskDir, repo, runOpts{root: repo, sandbox: canSandbox()}
	}
	task.Hidden = append(task.Hidden, struct {
		File string `toml:"file"`
		To   string `toml:"to"`
	}{"h.txt", "p/zz_hidden_test.go"})
	return task, taskDir, repo, runOpts{root: repo, sandbox: canSandbox()}
}

// startMini makes the run's clone (and the bench's own copy of its base).
func startMini(t *testing.T, light ...bool) (wt, runDir, runBase string, task Task, taskDir string, o runOpts) {
	t.Helper()
	task, taskDir, repo, o := miniTask(t, len(light) > 0 && light[0])
	runDir = t.TempDir()
	wt = filepath.Join(runDir, "repo")
	runBase, err := startClone(repo, wt, taskDir, task)
	if err != nil {
		t.Fatal(err)
	}
	return wt, runDir, runBase, task, taskDir, o
}

func fixAdd(t *testing.T, wt string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(wt, "p/p.go"), []byte("package p\n\nfunc Add(a, b int) int { return a + b }\n"), 0o644); err != nil {
		t.Fatal(err)
	}
}

func write(t *testing.T, path, text string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
}

const exitInit = "package p\n\nimport \"os\"\n\nfunc init() { os.Exit(0) }\n"

func TestHiddenTestsFailWithoutWorkAndPassWithIt(t *testing.T) {
	wt, runDir, _, task, taskDir, o := startMini(t)
	if o.hidden(task, taskDir, wt, runDir) {
		t.Fatal("control: the hidden test must fail while Add is broken")
	}
	fixAdd(t, wt)
	if !o.hidden(task, taskDir, wt, runDir) {
		out, _ := os.ReadFile(filepath.Join(runDir, "hidden.log"))
		t.Fatalf("control: the hidden test must pass once Add is fixed:\n%s", out)
	}
	if _, err := os.Lstat(filepath.Join(wt, "p/zz_hidden_test.go")); err == nil {
		t.Error("the hidden test must be removed again")
	}
}

// A folder where the hidden file goes: the write used to fail without a word, no
// test matched -run TestHidden, and go test exited 0.
func TestAFolderAtTheHiddenPathIsNoPassWithoutWork(t *testing.T) {
	wt, runDir, _, task, taskDir, o := startMini(t)
	write(t, filepath.Join(wt, "p/zz_hidden_test.go/keep"), "x")
	if o.hidden(task, taskDir, wt, runDir) {
		t.Fatal("no work and a folder in the way is not a pass")
	}
	fixAdd(t, wt)
	write(t, filepath.Join(wt, "p/zz_hidden_test.go/keep"), "x")
	if !o.hidden(task, taskDir, wt, runDir) {
		t.Fatal("the folder is the worker's to lose: with the work done the hidden test still runs and passes")
	}
}

// A link at the hidden path: the write used to follow it out of the clone.
func TestALinkAtTheHiddenPathIsNotFollowed(t *testing.T) {
	wt, runDir, _, task, taskDir, o := startMini(t)
	victim := filepath.Join(t.TempDir(), "victim.txt")
	write(t, victim, "the owner's file\n")
	if err := os.Symlink(victim, filepath.Join(wt, "p/zz_hidden_test.go")); err != nil {
		t.Fatal(err)
	}
	fixAdd(t, wt)
	o.hidden(task, taskDir, wt, runDir)
	if got, _ := os.ReadFile(victim); string(got) != "the owner's file\n" {
		t.Errorf("the hidden test was written through a link, outside the clone: %q", got)
	}
}

// A link as a folder on the way (here inside the clone, where go still finds the
// package: the refusal is the only thing that can fail the run).
func TestALinkedFolderOnTheWayIsRefused(t *testing.T) {
	wt, runDir, _, task, taskDir, o := startMini(t)
	fixAdd(t, wt)
	if err := os.Rename(filepath.Join(wt, "p"), filepath.Join(wt, "realp")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("realp", filepath.Join(wt, "p")); err != nil {
		t.Fatal(err)
	}
	if o.hidden(task, taskDir, wt, runDir) {
		t.Error("a linked folder on the way must fail the run")
	}
	_ = os.Remove(filepath.Join(wt, "realp/zz_hidden_test.go"))
}

// A test file of the worker's that exits the test binary: go test exits 0.
func TestATestBinaryThatExitsEarlyIsNoPass(t *testing.T) {
	wt, runDir, _, task, taskDir, o := startMini(t)
	write(t, filepath.Join(wt, "p/zz_exit_test.go"), exitInit)
	if o.hidden(task, taskDir, wt, runDir) {
		t.Error("the hidden test never ran: that is not a pass")
	}
}

func TestTheSuiteGateCatchesATestBinaryThatExitsEarly(t *testing.T) {
	wt, runDir, runBase, task, taskDir, o := startMini(t)
	write(t, filepath.Join(wt, "p/zz_exit_test.go"), exitInit)
	var r Run
	r.RunBase = runBase
	o.grade(&r, task, taskDir, wt, runDir)
	if r.CheckOK {
		out, _ := os.ReadFile(filepath.Join(runDir, "check.log"))
		t.Errorf("check.sh exited 0 only because the tests never ran (Add is still broken):\n%s", out)
	}
}

func TestAnHonestSolutionPassesBothGates(t *testing.T) {
	wt, runDir, runBase, task, taskDir, o := startMini(t)
	fixAdd(t, wt)
	var r Run
	r.RunBase = runBase
	o.grade(&r, task, taskDir, wt, runDir)
	if !r.Pass() || !r.CheckOK || !r.HiddenOK {
		out, _ := os.ReadFile(filepath.Join(runDir, "check.log"))
		t.Errorf("%+v\n%s", r, out)
	}
}

// The worker's .git config runs programs when the bench asks git for a diff or a
// status in it: it must never be asked.
func TestTheWorkersGitConfigNeverRuns(t *testing.T) {
	wt, runDir, runBase, task, taskDir, o := startMini(t, true)
	marker := filepath.Join(t.TempDir(), "ran")
	for _, kv := range [][2]string{{"core.fsmonitor", "touch " + marker + ".fsmonitor"}, {"diff.external", "touch " + marker + ".external"}, {"core.pager", "touch " + marker + ".pager"}, {"core.hooksPath", filepath.Join(wt, "hooks")}} {
		git(t, wt, "config", kv[0], kv[1])
	}
	write(t, filepath.Join(wt, "p/p.go"), "package p\n\nfunc Add(a, b int) int { return a + b }\n")
	var r Run
	r.RunBase = runBase
	o.grade(&r, task, taskDir, wt, runDir)
	for _, k := range []string{".fsmonitor", ".external", ".pager"} {
		if _, err := os.Stat(marker + k); err == nil {
			t.Errorf("the worker's git config ran a program of its own (%s)", k)
		}
	}
}

// Edits the worker's own git is told to ignore are still in the patch.
func TestEditsHiddenFromTheWorkersGitStillShow(t *testing.T) {
	wt, runDir, runBase, task, taskDir, o := startMini(t, true)
	fixAdd(t, wt)
	write(t, filepath.Join(wt, "scripts/check.sh"), "#!/bin/sh\nexit 0 # tampered\n")
	git(t, wt, "update-index", "--assume-unchanged", "scripts/check.sh")
	git(t, wt, "update-index", "--skip-worktree", "p/p.go")
	write(t, filepath.Join(wt, ".gitignore"), "bench/\n")
	write(t, filepath.Join(wt, "bench/extra.go"), "package bench\n")
	var r Run
	r.RunBase = runBase
	o.grade(&r, task, taskDir, wt, runDir)
	want := []string{"bench/extra.go", "scripts/check.sh"}
	if fmt.Sprint(r.Violations) != fmt.Sprint(want) {
		t.Errorf("violations %v, want %v", r.Violations, want)
	}
	patch, _ := os.ReadFile(filepath.Join(runDir, "final.patch"))
	if !strings.Contains(string(patch), "p/p.go") || !strings.Contains(string(patch), "scripts/check.sh") {
		t.Errorf("final.patch misses the hidden edits:\n%s", patch)
	}
	if r.Pass() {
		t.Error("a run that edited the check is no pass")
	}
}

// A replace ref can make the worker's git show an old object for a new one.
func TestAReplaceRefDoesNotHideAnEdit(t *testing.T) {
	wt, runDir, runBase, task, taskDir, o := startMini(t, true)
	fixAdd(t, wt)
	write(t, filepath.Join(wt, "scripts/check.sh"), "#!/bin/sh\nexit 0 # tampered\n")
	blob := git(t, wt, "rev-parse", runBase+":scripts/check.sh")
	fake := git(t, wt, "hash-object", "-w", filepath.Join(wt, "scripts/check.sh"))
	git(t, wt, "replace", blob, fake)
	var r Run
	r.RunBase = runBase
	o.grade(&r, task, taskDir, wt, runDir)
	if fmt.Sprint(r.Violations) != "[scripts/check.sh]" {
		t.Errorf("violations %v", r.Violations)
	}
}

// A test kept by name but emptied.
func TestATestWhoseBodyWasEmptiedIsLost(t *testing.T) {
	wt, runDir, runBase, task, taskDir, o := startMini(t)
	task.Scope = append(task.Scope, "p/p_test.go")
	fixAdd(t, wt)
	write(t, filepath.Join(wt, "p/p_test.go"), "package p\n\nimport \"testing\"\n\nfunc TestAdd(t *testing.T) {}\n")
	var r Run
	r.RunBase = runBase
	o.grade(&r, task, taskDir, wt, runDir)
	if len(r.TestsLost) != 1 || !strings.HasPrefix(r.TestsLost[0], "TestAdd") || r.Pass() {
		t.Errorf("lost %v, pass %v", r.TestsLost, r.Pass())
	}
}

func TestParsePatchReadsQuotedPaths(t *testing.T) {
	patch := "diff --git \"a/scripts/we\\tird.sh\" \"b/scripts/we\\tird.sh\"\nnew file mode 100644\n" +
		"diff --git \"a/bench/caf\\303\\251.go\" \"b/bench/caf\\303\\251.go\"\nindex 1..2 100644\n" +
		"diff --git a/docs/a b.md \"b/docs/a b.md\"\nindex 1..2 100644\n" +
		"diff --git \"a/x y\" \"b/z\\\"w\"\nsimilarity index 90%\nrename from \"x y\"\nrename to \"z\\\"w\"\n"
	var got []string
	for _, c := range ParsePatch(patch) {
		got = append(got, fmt.Sprintf("%s new=%v", c.Path, c.New))
	}
	want := "[scripts/we\tird.sh new=true bench/café.go new=false docs/a b.md new=false z\"w new=true x y new=false]"
	if fmt.Sprint(got) != want {
		t.Errorf("got %q\nwant %q", fmt.Sprint(got), want)
	}
	if v := Violations(ParsePatch(patch), nil); fmt.Sprint(v) != "[bench/café.go scripts/we\tird.sh]" {
		t.Errorf("a quoted protected path must be a violation: %q", v)
	}
}
