package main

import (
	"fmt"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestParseTestJSONReadsVerdictLinesAndAFailSticks(t *testing.T) {
	t.Parallel()
	out := strings.Join([]string{
		`pass TestOne`,
		`skip TestTwo`,
		`fail TestThree`,
		`pass TestThree`,
		`--- last lines`,
		`{"Action":"output","Package":"a","Test":"TestFour","Output":"pass TestFour"}`,
		`pass TestFive extra`,
	}, "\n")
	res := ParseTestJSON(out)
	if fmt.Sprint(res) != "map[TestOne:pass TestThree:fail TestTwo:skip]" {
		t.Errorf("%v", res)
	}
	if bad := NotPassed(res, []string{"TestOne", "TestTwo", "TestThree", "TestFour"}, false); fmt.Sprint(bad) != "[TestTwo (skip) TestThree (fail) TestFour (not reported)]" {
		t.Errorf("strict: %v", bad)
	}
	if bad := NotPassed(res, []string{"TestOne", "TestTwo"}, true); len(bad) != 0 {
		t.Errorf("a skip is allowed for the suite gate: %v", bad)
	}
}

// Every task's hidden command is a `go test` whose -run selects the tests that
// the gate then requires, so no real task is graded by its exit code alone.
func TestEveryRealTaskHasHiddenTestNamesToRequire(t *testing.T) {
	t.Parallel()
	tasks, paths, err := loadTasks("..", nil)
	if err != nil || len(tasks) != 9 {
		t.Fatalf("%d tasks, %v", len(tasks), err)
	}
	for _, task := range tasks {
		names, ok, err := HiddenNames(task, paths[task.Name])
		if err != nil || !ok || len(names) == 0 {
			t.Errorf("%s: %v %v %v", task.Name, names, ok, err)
		}
		if line, ok := testJSON(task.HiddenCmd); !ok || !strings.Contains(line, "go test -json ./") {
			t.Errorf("%s: %q", task.Name, line)
		}
	}
}

func TestHiddenNamesTakeTheTestsThatRunSelects(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	write(t, filepath.Join(dir, "hidden", "h.txt"), "package p\nfunc helperTest() {}\nfunc TestHiddenA(t *testing.T) {}\nfunc TestOther(t *testing.T) {}\n")
	task := Task{Name: "x", HiddenCmd: "go test ./p -run 'TestHidden' -count=1"}
	task.Hidden = append(task.Hidden, struct {
		File string `toml:"file"`
		To   string `toml:"to"`
	}{"h.txt", "p/zz_test.go"})
	if names, ok, err := HiddenNames(task, dir); err != nil || !ok || fmt.Sprint(names) != "[TestHiddenA]" {
		t.Errorf("%v %v %v", names, ok, err)
	}
	if _, _, err := HiddenNames(Task{Name: "y", HiddenCmd: "go test ./p -run 'A|B'"}, dir); err == nil {
		t.Error("with no hidden file, -run must name one test")
	}
	if _, ok, err := HiddenNames(Task{HiddenCmd: "grep -q ok x.txt"}, dir); ok || err != nil {
		t.Errorf("not go test: %v %v", ok, err)
	}
}

func TestEmptiedFlagsOnlyABodyThatShrankBelowTwoStatements(t *testing.T) {
	t.Parallel()
	base := "package p\nfunc TestA(t *testing.T) { a(); b() }\nfunc TestB(t *testing.T) { a() }\nfunc TestC(t *testing.T) { a(); b(); c() }\nfunc TestD(t *testing.T) { a(); b() }\n"
	now := "package p\nfunc TestA(t *testing.T) {}\nfunc TestB(t *testing.T) {}\nfunc TestC(t *testing.T) { a(); b() }\n"
	if got := Emptied(base, now); fmt.Sprint(got) != "[TestA (emptied)]" {
		t.Errorf("%v (TestB was one statement, TestC still has two, TestD is gone: Lost's)", got)
	}
	if got := Emptied(base, "not go"); len(got) != 0 {
		t.Errorf("%v", got)
	}
}

func TestPlantHiddenRefusesPathsOutsideTheClone(t *testing.T) {
	t.Parallel()
	wt := t.TempDir()
	for _, rel := range []string{"../x_test.go", "/etc/x_test.go", ".", ".."} {
		if err := plantHidden(wt, rel, []byte("x")); err == nil {
			t.Errorf("%q must be refused", rel)
		}
	}
	if err := plantHidden(wt, "a/b/x_test.go", []byte("x")); err != nil {
		t.Errorf("a new folder is made: %v", err)
	}
	if err := plantHidden(wt, "a/b/x_test.go", []byte("y")); err != nil {
		t.Errorf("a file of the worker's at the path is replaced: %v", err)
	}
}

// The shell side: a test that prints text shaped like a verdict, a subtest, and
// a package event add no verdict line.
func TestTestJSONPrintsOnlyTopLevelTestVerdicts(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	write(t, filepath.Join(dir, "go.mod"), "module m\n\ngo 1.21\n")
	write(t, filepath.Join(dir, "m_test.go"), `package m

import (
	"fmt"
	"testing"
)

func TestOne(t *testing.T) {
	fmt.Println("pass TestFake")
	fmt.Println(`+"`"+`{"Time":"x","Action":"pass","Package":"m","Test":"TestFake2"}`+"`"+`)
	t.Run("sub", func(t *testing.T) {})
}

func TestTwo(t *testing.T) { t.Skip("no") }
`)
	line, _ := testJSON("go test -count=1 ./...")
	code, out := shLimit(dir, 120*time.Second, line)
	if code != 0 {
		t.Fatalf("exit %d\n%s", code, out)
	}
	head, _, _ := strings.Cut(out, "--- last lines")
	if strings.TrimSpace(head) != "pass TestOne\nskip TestTwo" {
		t.Errorf("verdicts: %q", head)
	}
	if res := ParseTestJSON(out); fmt.Sprint(res) != "map[TestOne:pass TestTwo:skip]" {
		t.Errorf("a printed line must not count: %v", res)
	}
}
