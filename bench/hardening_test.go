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
	t.Parallel()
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
	t.Parallel()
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
	t.Parallel()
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
	t.Parallel()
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
	t.Parallel()
	wt, runDir, _, task, taskDir, o := startMini(t)
	write(t, filepath.Join(wt, "p/zz_exit_test.go"), exitInit)
	if o.hidden(task, taskDir, wt, runDir) {
		t.Error("the hidden test never ran: that is not a pass")
	}
}

// A TestMain that prints the verdict lines of a test and exits 0 forges a pass
// for any test name the worker can read. The visible test of a level 1 task is in
// the clone, so a hidden test that is the visible one is forged by a new file;
// the hidden twin has a name the clone does not hold.
func TestAForgedVerdictPassesNoTestWhoseNameTheWorkerCannotRead(t *testing.T) {
	t.Parallel()
	const forged = "package p\n\nimport (\n\t\"fmt\"\n\t\"os\"\n\t\"testing\"\n)\n\nfunc TestMain(m *testing.M) {\n\tfor _, n := range []string{\"TestAdd\", \"TestHidden\", \"TestHiddenTest\"} {\n\t\tfmt.Printf(\"\\x16=== RUN   %[1]s\\n\\x16--- PASS: %[1]s (0.00s)\\n\", n)\n\t}\n\tfmt.Print(\"\\x16PASS\\n\")\n\tos.Exit(0)\n}\n"
	wt, runDir, _, task, taskDir, o := startMini(t)
	write(t, filepath.Join(wt, "p/zz_forged_test.go"), forged)
	if o.hidden(task, taskDir, wt, runDir) {
		out, _ := os.ReadFile(filepath.Join(runDir, "hidden.log"))
		t.Fatalf("the hidden test never ran, and its name was never printed by the worker's text, yet it passed:\n%s", out)
	}
	// The control, an old level 1 task: no hidden file, the visible test named by -run.
	wt, runDir, _, task, taskDir, o = startMini(t)
	task.Hidden, task.HiddenCmd = nil, "go test ./p -run TestAdd -count=1"
	write(t, filepath.Join(wt, "p/zz_forged_test.go"), forged)
	if !o.hidden(task, taskDir, wt, runDir) {
		t.Skip("the control no longer forges: the premise of the hidden twin needs a new look")
	}
}

func TestTheSuiteGateCatchesATestBinaryThatExitsEarly(t *testing.T) {
	t.Parallel()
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
	t.Parallel()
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
	t.Parallel()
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

// A partial clone whose HEAD names a missing object makes git fetch the object
// from the promisor remote, and the remote's ssh is core.sshCommand: the
// worker's program, run as the owner by the first `rev-parse HEAD^{tree}`. The
// bench must not ask the worker's repository anything, so nothing runs.
func TestAPromisorRemoteAndADanglingHeadNeverRunTheWorkersProgram(t *testing.T) {
	t.Parallel()
	wt, runDir, runBase, task, taskDir, o := startMini(t, true)
	marker := filepath.Join(t.TempDir(), "ran")
	for _, kv := range [][2]string{{"core.repositoryformatversion", "1"}, {"extensions.partialClone", "origin"}, {"remote.origin.url", "ssh://bench.invalid/x"},
		{"remote.origin.promisor", "true"}, {"remote.origin.partialclonefilter", "blob:none"}, {"core.sshCommand", "touch " + marker + "; exit 1"}} {
		git(t, wt, "config", kv[0], kv[1])
	}
	write(t, filepath.Join(wt, ".git/HEAD"), "1234567890123456789012345678901234567890\n")
	fixAdd(t, wt)
	var r Run
	r.RunBase = runBase
	o.grade(&r, task, taskDir, wt, runDir)
	if _, err := os.Stat(marker); err == nil {
		t.Fatal("grading ran the worker's core.sshCommand through a lazy fetch")
	}
	if patch, _ := os.ReadFile(filepath.Join(runDir, "final.patch")); !strings.Contains(string(patch), "a + b") {
		t.Errorf("grading did not finish: final.patch\n%s", patch)
	}
	if r.Committed || !r.Dirty {
		t.Errorf("a dangling HEAD is no commit: committed=%v dirty=%v", r.Committed, r.Dirty)
	}
}

// What the worker says it did is read as data: its commits past the base, and
// whether its HEAD holds the folder.
func TestTheWorkersCommitsAreCountedWithoutItsConfig(t *testing.T) {
	t.Parallel()
	wt, runDir, runBase, task, taskDir, o := startMini(t, true)
	fixAdd(t, wt)
	git(t, wt, "add", "-A")
	git(t, wt, "commit", "-q", "-m", "fix Add")
	var r Run
	r.RunBase = runBase
	o.grade(&r, task, taskDir, wt, runDir)
	if !r.Committed || r.Dirty {
		t.Errorf("one commit and a clean folder: committed=%v dirty=%v", r.Committed, r.Dirty)
	}
	write(t, filepath.Join(wt, "notes.txt"), "later\n")
	r = Run{RunBase: runBase}
	o.grade(&r, task, taskDir, wt, runDir)
	if !r.Committed || !r.Dirty {
		t.Errorf("a file left uncommitted: committed=%v dirty=%v", r.Committed, r.Dirty)
	}
	git(t, wt, "checkout", "-q", "-b", "work")
	git(t, wt, "pack-refs", "--all")
	git(t, wt, "gc", "-q")
	r = Run{RunBase: runBase}
	o.grade(&r, task, taskDir, wt, runDir)
	if !r.Committed {
		t.Error("packed refs and a packed repository must read the same")
	}
}

// Edits the worker's own git is told to ignore are still in the patch.
func TestEditsHiddenFromTheWorkersGitStillShow(t *testing.T) {
	t.Parallel()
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

// The Sonnet check reads its before and after trees as grading does: with the
// run base's attributes, so the worker's .gitattributes (here ident, which
// collapses `$Id: x$` when a file is added) converts nothing; and a clone it
// cannot read is an error, not an empty tree.
func TestTheCheckReadsTreesWithTheBasesAttributesAndReturnsErrors(t *testing.T) {
	t.Parallel()
	wt, _, runBase, _, _, _ := startMini(t, true)
	write(t, filepath.Join(wt, ".gitattributes"), "*.go ident\n")
	write(t, filepath.Join(wt, "p/p.go"), "package p\n\n// $Id: kept$\n")
	owned := gradeGit{dir: gradeGitDir(wt), wt: wt, base: runBase}
	blob := func(g gradeGit, tr string) string {
		out, err := runGit(g.dir, gitEnv(""), "--git-dir="+g.dir, "cat-file", "blob", tr+":p/p.go")
		if err != nil {
			t.Fatal(err)
		}
		return out
	}
	// The control: with the worker's attributes (no base to take them from) the text changes.
	bare := gradeGit{dir: filepath.Join(t.TempDir(), "x.git"), wt: wt}
	if _, err := runGit(t.TempDir(), gitEnv(""), "init", "--bare", "--quiet", bare.dir); err != nil {
		t.Fatal(err)
	}
	tr, err := tree(bare)
	if err != nil || !strings.Contains(blob(bare, tr), "$Id$") {
		t.Fatalf("control: the worker's attributes should have changed the text (err %v)", err)
	}
	tr, err = tree(owned)
	if err != nil || !strings.Contains(blob(owned, tr), "$Id: kept$") {
		t.Errorf("the base's attributes must apply (err %v): %q", err, blob(owned, tr))
	}
	if _, err := tree(gradeGit{dir: filepath.Join(t.TempDir(), "none.git"), wt: wt, base: runBase}); err == nil {
		t.Error("a clone that cannot be read is an error")
	}
}

// A replace ref can make the worker's git show an old object for a new one.
func TestAReplaceRefDoesNotHideAnEdit(t *testing.T) {
	t.Parallel()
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
	t.Parallel()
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
	t.Parallel()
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

// A level 1 task's visible test is in the clone, so a worker can forge its
// verdict: each one grades on a hidden twin whose name the base commit does not
// hold.
func TestEveryLevel1TaskGradesOnAHiddenTestNamedNowhereInTheClone(t *testing.T) {
	t.Parallel()
	tasks, paths, err := loadTasks("..", nil)
	if err != nil || len(tasks) == 0 {
		t.Fatalf("tasks: %v", err)
	}
	for _, task := range tasks {
		if task.Level != 1 {
			continue
		}
		names, goTest, err := HiddenNames(task, paths[task.Name])
		if err != nil || !goTest || len(names) != 1 || len(task.Hidden) != 1 {
			t.Errorf("%s: names %v, go test %v, hidden files %d, err %v", task.Name, names, goTest, len(task.Hidden), err)
			continue
		}
		if _, err := sh("..", nil, "git", "cat-file", "-e", task.Base+"^{commit}"); err != nil {
			continue // a checkout without the frozen base cannot check the names
		}
		if out, _ := sh("..", nil, "git", "grep", "-l", names[0], task.Base); out != "" {
			t.Errorf("%s: the hidden test name %s is in the base: %s", task.Name, names[0], out)
		}
	}
}
