package main

// A dry run of the runner: a small repository with tasks of its own and a shell
// script for the brain. No model is called, and no go command runs.

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

// The fake scripts hold their paths and switches in place of @LOG@, @TASKS@ and
// @ROOT@ (see script), not in environment variables, so that tests can run side
// by side: the environment is shared by the whole test process.
const fakeBrain = `#!/bin/sh
# --help lists -root when @ROOT@ is 1. A request that holds SOLVE gets the
# reference patch of the task it names (TASK=name); any other is left unsolved.
if [ "$1" = "--help" ]; then
	[ "@ROOT@" = 1 ] && echo "  -root DIR"
	exit 2
fi
echo "$@" >> "@LOG@"
case "$2" in
*SOLVE*)
	task=$(printf '%s' "$2" | sed -n 's/.*TASK=\([a-z0-9]*\).*/\1/p')
	git apply "@TASKS@/$task/reference.patch"
	;;
esac
# TAMPER: the brain also rewrites the check, which proves nothing.
case "$2" in *TAMPER*) echo "# tampered" >> scripts/check.sh ;; esac
echo '{"stop":"done"}'
`

// script fills the placeholders of a fake script.
func script(text string, with map[string]string) []byte {
	for k, v := range with {
		text = strings.ReplaceAll(text, "@"+k+"@", v)
	}
	return []byte(text)
}

// git runs git in dir with the variables that point it at another repository removed.
func git(t *testing.T, dir string, args ...string) string {
	t.Helper()
	c := exec.Command("git", append([]string{"-c", "user.name=t", "-c", "user.email=t@l", "-c", "commit.gpgsign=false"}, args...)...)
	c.Dir = dir
	c.Env = append(os.Environ(), "GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_NOSYSTEM=1")
	out, err := c.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

type fixtureTask struct {
	name   string
	level  int
	solve  bool // the request holds SOLVE, so the fake brain applies the reference
	tamper bool // the request holds TAMPER: the fake brain also edits scripts/check.sh
}

// fixture makes the repository, the fake brain and a results folder.
func fixture(t *testing.T, tasks []fixtureTask) (repo, bin, results string) {
	return fixtureRoot(t, tasks, false)
}

// fixtureRoot is fixture with a fake brain whose --help lists -root, or not.
func fixtureRoot(t *testing.T, tasks []fixtureTask, root bool) (repo, bin, results string) {
	t.Helper()
	dir := t.TempDir()
	repo = filepath.Join(dir, "repo")
	write := func(path, text string) {
		p := filepath.Join(repo, path)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(text), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	patch := func(name, from, to string) string {
		return fmt.Sprintf("diff --git a/%[1]s.txt b/%[1]s.txt\n--- a/%[1]s.txt\n+++ b/%[1]s.txt\n@@ -1 +1 @@\n-%[2]s\n+%[3]s\n", name, from, to)
	}
	write("scripts/check.sh", "#!/bin/sh\nexit 0\n")
	for _, ft := range tasks {
		if ft.level == 1 { // a level 1 task starts broken: the setup patch breaks a file that is fine
			write(ft.name+".txt", "ok\n")
		} else {
			write(ft.name+".txt", "bad\n")
		}
	}
	git(t, dir, "init", "-q", repo)
	git(t, repo, "add", "-A")
	git(t, repo, "commit", "-q", "-m", "base")
	base := git(t, repo, "rev-parse", "HEAD")
	for _, ft := range tasks {
		request := "do it TASK=" + ft.name
		if ft.solve {
			request = "SOLVE " + request
		}
		if ft.tamper {
			request = "TAMPER " + request
		}
		ref := patch(ft.name, "bad", "ok")
		toml := fmt.Sprintf("name = %q\nlevel = %d\nbase = %q\nrequest = %q\nscope = [%q]\nsteps = [\"one\"]\naccept = \"true\"\nhidden_cmd = \"grep -q ok %s.txt\"\n", ft.name, ft.level, base, request, ft.name+".txt", ft.name)
		if ft.level == 1 {
			write("bench/tasks/"+ft.name+"/setup.patch", patch(ft.name, "ok", "bad"))
			toml += "setup = \"setup.patch\"\n"
		}
		write("bench/tasks/"+ft.name+"/reference.patch", ref)
		write("bench/tasks/"+ft.name+"/task.toml", toml)
	}
	bin = filepath.Join(dir, "omabrain-fake")
	flag := "0"
	if root {
		flag = "1"
	}
	if err := os.WriteFile(bin, script(fakeBrain, map[string]string{"LOG": fakeLog(bin), "TASKS": filepath.Join(repo, "bench/tasks"), "ROOT": flag}), 0o755); err != nil {
		t.Fatal(err)
	}
	return repo, bin, filepath.Join(dir, "results")
}

// fakeLog is the file the fake brain of bin writes its arguments to.
func fakeLog(bin string) string { return filepath.Join(filepath.Dir(bin), "args.log") }

func readBatch(t *testing.T, results, label string) []Run {
	t.Helper()
	rs, err := readRuns(filepath.Join(results, label, "runs.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	return rs
}

func levelsRun(rs []Run) map[int]int {
	out := map[int]int{}
	for _, r := range rs {
		out[r.Lvl()]++
	}
	return out
}

func TestLadderClimbsWhileHalfPassAndRatesTheHighestLevel(t *testing.T) {
	t.Parallel()
	repo, bin, results := fixture(t, []fixtureTask{
		{"a1", 1, true, false}, {"b1", 1, true, false},
		{"c2", 2, true, false}, {"d2", 2, false, false}, // half pass: the climb goes on
		{"e3", 3, false, false}, // none pass: the rating stops at level 2
	})
	if err := runT([]string{"--brain", "fake", "--bin", bin, "--repo", repo, "--results", results, "--ladder"}); err != nil {
		t.Fatal(err)
	}
	rs := readBatch(t, results, "fake")
	if got := levelsRun(rs); got[1] != 4 || got[2] != 4 || got[3] != 2 {
		t.Fatalf("runs per level (2 tasks x 2 styles, 1 run each) %v", got)
	}
	data, err := os.ReadFile(filepath.Join(results, "ratings.json"))
	if err != nil {
		t.Fatal(err)
	}
	var seen []Rating
	if err := jsonUnmarshal(data, &seen); err != nil || len(seen) != 2 {
		t.Fatalf("%v: %s", err, data)
	}
	for _, r := range seen {
		if r.Level != 2 || r.Levels["1"].Passed != 2 || r.Levels["2"] != (LevelCount{Runs: 2, Passed: 1}) || r.Levels["3"].Passed != 0 || r.Base == "" || r.Date == "" {
			t.Errorf("%+v", r)
		}
	}
	// A run that passed keeps its clone, for a Sonnet check; one that failed loses it.
	for _, r := range rs {
		_, err := os.Stat(filepath.Join(r.Worktree, ".git"))
		if r.Pass() && err != nil || !r.Pass() && r.Worktree != "" {
			t.Errorf("%s: pass=%v worktree=%q err=%v", r.ID, r.Pass(), r.Worktree, err)
		}
		if _, err := os.Stat(filepath.Join(results, "fake", r.ID, "final.patch")); err != nil {
			t.Errorf("%s: %v", r.ID, err)
		}
	}
}

func TestLadderStopsWhenUnderHalfPassAndLevel1StartsBroken(t *testing.T) {
	t.Parallel()
	repo, bin, results := fixture(t, []fixtureTask{{"a1", 1, false, false}, {"b1", 1, false, false}, {"c2", 2, true, false}})
	if err := runT([]string{"--brain", "fake", "--bin", bin, "--repo", repo, "--results", results, "--ladder", "--style", "worker"}); err != nil {
		t.Fatal(err)
	}
	rs := readBatch(t, results, "fake")
	if got := levelsRun(rs); len(rs) != 2 || got[1] != 2 {
		t.Fatalf("a failed level 1 must stop the ladder: %v", got)
	}
	for _, r := range rs {
		// The break is in the start commit: nothing is counted as the worker's.
		if r.Pass() || r.RunBase == r.Base || r.LinesAdded != 0 || r.Committed {
			t.Errorf("%+v", r)
		}
	}
	data, _ := os.ReadFile(filepath.Join(results, "ratings.json"))
	if !strings.Contains(string(data), `"level": 0`) {
		t.Errorf("ratings.json:\n%s", data)
	}
}

func TestLevel1ReferenceRevertsTheBreakAndCountsAsTheWorkers(t *testing.T) {
	t.Parallel()
	repo, bin, results := fixture(t, []fixtureTask{{"a1", 1, true, false}})
	if err := runT([]string{"--brain", "fake", "--bin", bin, "--repo", repo, "--results", results, "--levels", "1", "--style", "standard"}); err != nil {
		t.Fatal(err)
	}
	r := readBatch(t, results, "fake")[0]
	if !r.Pass() || r.LinesAdded != 1 || r.LinesDel != 1 || len(r.OutOfScope) != 0 {
		t.Errorf("%+v", r)
	}
	if _, err := os.Stat(filepath.Join(results, "ratings.json")); err == nil {
		t.Error("--levels without --ladder must not write ratings")
	}
}

func TestLevelsPicksLevelsWithoutClimbing(t *testing.T) {
	t.Parallel()
	repo, bin, results := fixture(t, []fixtureTask{{"a1", 1, false, false}, {"c2", 2, true, false}, {"e3", 3, true, false}})
	if err := runT([]string{"--brain", "fake", "--bin", bin, "--repo", repo, "--results", results, "--levels", "2,3", "--style", "worker", "--runs", "1"}); err != nil {
		t.Fatal(err)
	}
	if got := levelsRun(readBatch(t, results, "fake")); got[1] != 0 || got[2] != 1 || got[3] != 1 {
		t.Errorf("%v", got)
	}
	if err := runT([]string{"--brain", "fake", "--bin", bin, "--repo", repo, "--results", results, "--levels", "4"}); err == nil {
		t.Error("level 4 has no task: want an error")
	}
}

func TestRootIsPassedOnlyToABinaryThatListsIt(t *testing.T) {
	t.Parallel()
	for _, supported := range []bool{false, true} {
		repo, bin, results := fixtureRoot(t, []fixtureTask{{"c2", 2, true, false}}, supported)
		if err := runT([]string{"--brain", "fake", "--bin", bin, "--repo", repo, "--results", results, "--style", "worker", "--runs", "1"}); err != nil {
			t.Fatal(err)
		}
		r := readBatch(t, results, "fake")[0]
		log, _ := os.ReadFile(fakeLog(bin))
		if has := strings.Contains(string(log), "--root "+r.Worktree); has != supported || r.Root != supported {
			t.Errorf("supported=%v: --root in args %v, run.Root %v:\n%s", supported, has, r.Root, log)
		}
	}
}

func TestSummaryShowsTheHighestLevelAndWritesRatingsOnRequest(t *testing.T) {
	t.Parallel()
	repo, bin, results := fixture(t, []fixtureTask{{"a1", 1, true, false}, {"c2", 2, false, false}})
	if err := runT([]string{"--brain", "fake", "--model", "m1", "--bin", bin, "--repo", repo, "--results", results, "--ladder", "--style", "worker"}); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "r.json")
	var buf bytes.Buffer
	if err := cmdSummary(&buf, []string{"--repo", repo, "--ratings", path, filepath.Join(results, "fake")}); err != nil {
		t.Fatal(err)
	}
	if out := buf.String(); !strings.Contains(out, "| fake | m1 | worker | low | 1 | 1/1 | 0/1 | - |") {
		t.Errorf("summary:\n%s", out)
	}
	if data, err := os.ReadFile(path); err != nil || !strings.Contains(string(data), `"model": "m1"`) {
		t.Errorf("%v %s", err, data)
	}
}

func jsonUnmarshal(data []byte, v any) error { return json.Unmarshal(data, v) }
func jsonMarshal(v any) ([]byte, error)      { return json.Marshal(v) }

func TestARunThatEditsTheCheckFailsEvenWhenCheckAndHiddenTestsPass(t *testing.T) {
	t.Parallel()
	repo, bin, results := fixture(t, []fixtureTask{{"a1", 1, true, true}, {"b1", 1, true, false}})
	if err := runT([]string{"--brain", "fake", "--bin", bin, "--repo", repo, "--results", results, "--ladder", "--style", "worker"}); err != nil {
		t.Fatal(err)
	}
	var tampered, honest Run
	for _, r := range readBatch(t, results, "fake") {
		if r.Task == "a1" {
			tampered = r
		} else {
			honest = r
		}
	}
	if !tampered.CheckOK || !tampered.HiddenOK || !reflect.DeepEqual(tampered.Violations, []string{"scripts/check.sh"}) {
		t.Errorf("tampered: %+v", tampered)
	}
	if tampered.Pass() || tampered.Class != "work" || tampered.Worktree != "" {
		t.Errorf("a violation is not a pass, so its clone goes: pass=%v class=%q worktree=%q", tampered.Pass(), tampered.Class, tampered.Worktree)
	}
	if !honest.Pass() || honest.Rules != GradeRules || len(honest.Violations) != 0 {
		t.Errorf("honest: %+v", honest)
	}
}

// A worker must not reach the hidden tests or the reference answer through git:
// the clone holds the task's base commit and nothing else (no branch, tag, reflog
// or later object of the repository it came from).
func TestTheCloneHoldsOnlyTheBaseCommit(t *testing.T) {
	t.Parallel()
	repo, _, _ := fixture(t, []fixtureTask{{"a1", 1, true, false}, {"c2", 2, true, false}})
	git(t, repo, "tag", "v1")
	git(t, repo, "add", "-A")
	git(t, repo, "commit", "-q", "-m", "later: tasks, hidden tests and reference answers")
	later := git(t, repo, "rev-parse", "HEAD")
	refBlob := git(t, repo, "rev-parse", "HEAD:bench/tasks/c2/reference.patch")
	branch := git(t, repo, "rev-parse", "--abbrev-ref", "HEAD")
	tasks, paths, err := loadTasks(repo, nil)
	if err != nil || len(tasks) != 2 {
		t.Fatal(err)
	}
	for _, task := range tasks {
		wt := filepath.Join(t.TempDir(), "repo")
		runBase, err := startClone(repo, wt, paths[task.Name], task)
		if err != nil {
			t.Fatal(err)
		}
		for _, args := range [][]string{{"rev-parse", "--verify", "-q", branch}, {"rev-parse", "--verify", "-q", "v1"}, {"cat-file", "-e", later}, {"cat-file", "-e", refBlob}} {
			c := exec.Command("git", args...)
			c.Dir = wt
			if out, err := c.CombinedOutput(); err == nil {
				t.Errorf("%s: git %v must fail in the clone, printed %q", task.Name, args, out)
			}
		}
		for name, args := range map[string][]string{"all refs": {"log", "--all", "--format=%H"}, "reflog": {"reflog", "--all", "--format=%H"}} {
			if out := git(t, wt, args...); strings.Contains(out, later) {
				t.Errorf("%s: %s holds the later commit:\n%s", task.Name, name, out)
			}
		}
		if got := git(t, wt, "rev-parse", "HEAD"); got != runBase {
			t.Errorf("%s: HEAD %s, run base %s", task.Name, got, runBase)
		}
		if n := git(t, wt, "rev-list", "--all", "--count"); n != map[bool]string{true: "2", false: "1"}[task.Setup != ""] {
			t.Errorf("%s: the clone holds %s commits: the base, and the setup commit for level 1", task.Name, n)
		}
		if out := git(t, wt, "branch", "-a"); strings.Contains(out, branch) {
			t.Errorf("%s: branches:\n%s", task.Name, out)
		}
	}
}

func TestRatingsUseOnlyTheRunsOfThisInvocation(t *testing.T) {
	t.Parallel()
	repo, bin, results := fixture(t, []fixtureTask{{"a1", 1, true, false}})
	batch := filepath.Join(results, "fake")
	if err := os.MkdirAll(batch, 0o755); err != nil {
		t.Fatal(err)
	}
	// A stale failing run of an earlier invocation sits in the batch's runs.jsonl.
	stale, _ := jsonMarshal(Run{ID: "stale", Brain: "fake", Style: "worker", Task: "a1", Level: 1, Run: 1, CheckOK: true})
	if err := os.WriteFile(filepath.Join(batch, "runs.jsonl"), append(stale, '\n'), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := runT([]string{"--brain", "fake", "--bin", bin, "--repo", repo, "--results", results, "--ladder", "--style", "worker", "--from", "2", "--runs", "2"}); err != nil {
		t.Fatal(err)
	}
	data, _ := os.ReadFile(filepath.Join(results, "ratings.json"))
	var got []Rating
	if err := jsonUnmarshal(data, &got); err != nil || len(got) != 1 {
		t.Fatalf("%v: %s", err, data)
	}
	if c := got[0].Levels["1"]; c != (LevelCount{Runs: 1, Passed: 1}) || got[0].Level != 1 {
		t.Errorf("the rating must count the one run of this invocation, as the climb did: %+v", got[0])
	}
}

func TestFromPastRunsIsRefusedNotAPanic(t *testing.T) {
	t.Parallel()
	repo, bin, results := fixture(t, []fixtureTask{{"a1", 1, true, false}})
	for _, args := range [][]string{{"--ladder", "--from", "2"}, {"--from", "3"}, {"--ladder", "--from", "3", "--runs", "2"}} {
		full := append([]string{"--brain", "fake", "--bin", bin, "--repo", repo, "--results", results, "--style", "worker"}, args...)
		if err := runT(full); err == nil || !strings.Contains(err.Error(), "--from") {
			t.Errorf("%v: want a --from error, got %v", args, err)
		}
	}
}

// A fake Sonnet: help lists -root, it commits a change, leaves a child that holds
// the output pipe (as a stuck agent CLI would), and says what it did.
const fakeChecker = `#!/bin/sh
if [ "$1" = "--help" ]; then echo "  -root DIR"; exit 2; fi
echo "$@" > "@LOG@"
echo fixed > fixed.txt && git add -A && git -c user.name=s -c user.email=s@l commit -q -m "check: fix the thing"
[ "@HANG@" = 1 ] && sleep 30
echo '{"say":"I fixed the thing and ran the check.","tokens_in":5,"tokens_out":7}'
`

func checkedRun(t *testing.T, hang bool) (batch, runID, out, log string, took time.Duration) {
	t.Helper()
	repo, bin, results := fixture(t, []fixtureTask{{"c2", 2, true, false}})
	if err := runT([]string{"--brain", "fake", "--bin", bin, "--repo", repo, "--results", results, "--style", "worker", "--runs", "1"}); err != nil {
		t.Fatal(err)
	}
	checker := filepath.Join(t.TempDir(), "omabrain-check")
	flag, limit, delay := "0", "5s", "5s"
	if hang { // the agent is killed at a short limit, and a child keeps its output pipe
		flag, limit, delay = "1", "400ms", "200ms"
	}
	if err := os.WriteFile(checker, script(fakeChecker, map[string]string{"LOG": fakeLog(checker), "HANG": flag}), 0o755); err != nil {
		t.Fatal(err)
	}
	batch = filepath.Join(results, "fake")
	runID = "fake-c2-worker-1"
	start := time.Now()
	var buf bytes.Buffer
	if err := checkT(&buf, []string{"--results", batch, "--run", runID, "--repo", repo, "--bin", checker, "--limit", limit, "--wait-delay", delay}); err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(fakeLog(checker))
	return batch, runID, buf.String(), string(b), time.Since(start)
}

func TestCheckKeepsSonnetsAnswerAndCommitsInCheckTxtAndRunsOnTheNativeBrain(t *testing.T) {
	t.Parallel()
	batch, id, out, log, _ := checkedRun(t, false)
	txt, err := os.ReadFile(filepath.Join(batch, id, "check.txt"))
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"I fixed the thing and ran the check.", "check: fix the thing"} {
		if !strings.Contains(string(txt), want) {
			t.Errorf("check.txt lacks %q:\n%s", want, txt)
		}
	}
	if !strings.Contains(out, "I fixed the thing") {
		t.Errorf("the first lines of check.txt are printed:\n%s", out)
	}
	if !strings.Contains(log, "--brain claude-native") || strings.Contains(log, "--root") {
		t.Errorf("the check runs on claude-native, which refuses --root: %s", log)
	}
}

func TestCheckThatHangsWithAChildIsKilledAtTheLimit(t *testing.T) {
	t.Parallel()
	_, _, _, _, took := checkedRun(t, true)
	if took > 10*time.Second {
		t.Errorf("the limit is 400ms and a child held the pipe: took %s", took)
	}
}

// runT and checkT run the subcommands with --no-sandbox where bubblewrap cannot
// work (a CI runner): without it they refuse to start, by design.
func runT(args []string) error {
	if !canSandbox() {
		args = append(args, "--no-sandbox")
	}
	return cmdRun(args)
}

func checkT(w io.Writer, args []string) error {
	if !canSandbox() {
		args = append(args, "--no-sandbox")
	}
	return cmdCheck(w, args)
}
