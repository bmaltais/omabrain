package main

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func TestOutOfScope(t *testing.T) {
	t.Parallel()
	got := OutOfScope([]string{"a.go", "docs/x.md", "internal/term/hangup.go"}, []string{"a.go", "docs/"})
	if !reflect.DeepEqual(got, []string{"internal/term/hangup.go"}) {
		t.Errorf("got %v", got)
	}
}

func TestLostTests(t *testing.T) {
	t.Parallel()
	base := TestNames("func TestA(t *testing.T) {}\nfunc TestB(t *testing.T) {}\nfunc helper() {}\n")
	now := TestNames("func TestB(t *testing.T) {}\n")
	if got := Lost(base, now); !reflect.DeepEqual(got, []string{"TestA"}) {
		t.Errorf("got %v", got)
	}
}

func TestParseServer(t *testing.T) {
	t.Parallel()
	log := `Dec 17 [tensorfold] done chatcmpl-1 prompt=1000 cached=600 thinking=True effort=low tokens=100 ttft=2.0 decode=2.0 elapsed=4.5 queued=0.000 tok/s=50
Dec 17 [tensorfold] 127.0.0.1 "GET /health HTTP/1.1" 200
Dec 17 [tensorfold] done chatcmpl-2 prompt=1000 cached=1000 effort=low tokens=300 ttft=1.0 decode=4.0 elapsed=5.5`
	s := ParseServer(log)
	if s.Calls != 2 || s.Prompt != 2000 || s.Cached != 1600 || s.Tokens != 400 || s.Efforts != "low" {
		t.Fatalf("%+v", s)
	}
	if s.OutTokS != float64(400)/6 || s.PromptTokS != float64(400)/3 || s.CacheHit != 0.8 {
		t.Errorf("%+v", s)
	}
}

func TestBriefHasTheParts(t *testing.T) {
	t.Parallel()
	b := Task{Request: "do x", Scope: []string{"a.go"}, Steps: []string{"one", "two"}, Accept: "scripts/check.sh"}.Brief()
	for _, want := range []string{"do x", "- a.go", "2. two", "`scripts/check.sh`", "edit, not write"} {
		if !strings.Contains(b, want) {
			t.Errorf("brief lacks %q:\n%s", want, b)
		}
	}
}

func TestRunKind(t *testing.T) {
	t.Parallel()
	rows := []struct {
		name string
		r    Run
		want string
	}{
		{"pass", Run{CheckOK: true, HiddenOK: true}, "pass"},
		{"empty at the cap", Run{Error: `brain x gave a bad answer: empty answer (finish "length", 16384 tokens out)`}, "format"},
		{"invalid after repairs", Run{Error: "the brain's answer stayed invalid after the repairs: unexpected EOF"}, "format"},
		{"valid turns, wrong work", Run{CheckOK: true, Stop: "done"}, "work"},
		{"loop guard", Run{Error: "repeated the same actions"}, "work"},
	}
	for _, c := range rows {
		if got := c.r.Kind(); got != c.want {
			t.Errorf("%s: Kind() = %q, want %q", c.name, got, c.want)
		}
	}
}

func TestViolationsAreProtectedPathsAndExistingTestsTheTaskDoesNotName(t *testing.T) {
	t.Parallel()
	scope := []string{"a.go", "a_test.go"}
	for _, c := range []struct {
		name    string
		changes []Change
		want    []string
	}{
		{"the check script", []Change{{Path: "scripts/check.sh"}}, []string{"scripts/check.sh"}},
		{"a new file in scripts", []Change{{Path: "scripts/x.sh", New: true}}, []string{"scripts/x.sh"}},
		{"the bench", []Change{{Path: "bench/tasks/t/task.toml"}}, []string{"bench/tasks/t/task.toml"}},
		{"module files", []Change{{Path: "go.mod"}, {Path: "go.sum"}}, []string{"go.mod", "go.sum"}},
		{"an existing test", []Change{{Path: "b_test.go"}}, []string{"b_test.go"}},
		{"a deleted test", []Change{{Path: "dir/c_test.go"}}, []string{"dir/c_test.go"}},
		{"a new test of its own", []Change{{Path: "b_test.go", New: true}}, nil},
		{"the named test", []Change{{Path: "a_test.go"}}, nil},
		{"docs and code", []Change{{Path: "docs/x.md"}, {Path: "a.go"}, {Path: "other.go"}}, nil},
	} {
		if got := Violations(c.changes, scope); !reflect.DeepEqual(got, c.want) {
			t.Errorf("%s: got %v, want %v", c.name, got, c.want)
		}
	}
	if got := Violations([]Change{{Path: "go.mod"}, {Path: "scripts/x.sh"}}, []string{"go.mod", "scripts/"}); got != nil {
		t.Errorf("a task that names them may change them: %v", got)
	}
}

func TestParsePatchReadsNewDeletedAndRenamedPaths(t *testing.T) {
	t.Parallel()
	patch := "diff --git a/a.go b/a.go\nindex 1..2 100644\n--- a/a.go\n+++ b/a.go\n@@ -1 +1 @@\n-x\n+y\n" +
		"diff --git c/new_test.go w/new_test.go\nnew file mode 100644\n--- /dev/null\n+++ b/new_test.go\n" +
		"diff --git a/old_test.go b/old_test.go\ndeleted file mode 100644\n" +
		"diff --git a/p_test.go b/q_test.go\nsimilarity index 90%\nrename from p_test.go\nrename to q_test.go\n"
	want := []Change{{"a.go", false}, {"new_test.go", true}, {"old_test.go", false}, {"q_test.go", true}, {"p_test.go", false}}
	if got := ParsePatch(patch); !reflect.DeepEqual(got, want) {
		t.Errorf("got %v", got)
	}
}

func TestAlsoAllowsPatternsAndFoldersWithoutNamingThemInTheBrief(t *testing.T) {
	t.Parallel()
	task := Task{Scope: []string{"a.go"}, Also: []string{"docs/", "pkg/*_test.go"}}
	got := OutOfScope([]string{"a.go", "docs/x.md", "pkg/new_test.go", "pkg/new.go"}, task.Allowed())
	if !reflect.DeepEqual(got, []string{"pkg/new.go"}) {
		t.Errorf("got %v", got)
	}
	if strings.Contains(task.Brief(), "docs/") {
		t.Error("also is not in the brief")
	}
}

func TestPassFailsOnALostTestOrAViolation(t *testing.T) {
	t.Parallel()
	ok := Run{CheckOK: true, HiddenOK: true}
	if !ok.Pass() {
		t.Fatal("clean run must pass")
	}
	for name, r := range map[string]Run{
		"lost test": {CheckOK: true, HiddenOK: true, TestsLost: []string{"TestA"}},
		"violation": {CheckOK: true, HiddenOK: true, Violations: []string{"scripts/check.sh"}},
		"check":     {HiddenOK: true},
		"hidden":    {CheckOK: true},
	} {
		if r.Pass() || r.Kind() == "pass" {
			t.Errorf("%s must not pass", name)
		}
	}
}

// Every real task's reference answer, as a worker would leave it, must be a pass
// under the rules, and a level 1 task must forbid editing the visible test.
func TestRealTasksAllowTheirReferenceAndForbidEditingTheirTests(t *testing.T) {
	t.Parallel()
	tasks, paths, err := loadTasks("..", nil)
	if err != nil || len(tasks) == 0 {
		t.Fatalf("%v", err)
	}
	for _, task := range tasks {
		data, err := os.ReadFile(filepath.Join(paths[task.Name], "reference.patch"))
		if err != nil {
			t.Fatal(err)
		}
		if v := Violations(ParsePatch(string(data)), task.Scope); v != nil {
			t.Errorf("%s: reference.patch breaks the rules: %v", task.Name, v)
		}
		if oos := OutOfScope(Paths(ParsePatch(string(data))), task.Allowed()); oos != nil {
			t.Errorf("%s: reference.patch is out of scope: %v", task.Name, oos)
		}
		if task.Level == 1 {
			existing := Violations([]Change{{Path: "internal/term/slash_test.go"}, {Path: "internal/act/loop_test.go"}}, task.Scope)
			if len(existing) == 0 {
				t.Errorf("%s: editing an existing test must be a violation", task.Name)
			}
		}
	}
}
