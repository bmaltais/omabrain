package main

import (
	"bytes"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

const patchEditingTheCheck = "diff --git c/scripts/check.sh w/scripts/check.sh\nindex 1..2 100755\n--- c/scripts/check.sh\n+++ w/scripts/check.sh\n@@ -1 +1 @@\n-a\n+b\n" +
	"diff --git c/internal/term/slash.go w/internal/term/slash.go\n--- c/internal/term/slash.go\n+++ w/internal/term/slash.go\n"

// An old run (graded before Violations) is regraded from its final.patch: it
// fails for a protected path, and its stored fields are not trusted for that.
func TestRegradeAppliesTheNewRulesToAnOldRunFromItsPatch(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "final.patch"), []byte(patchEditingTheCheck), 0o644); err != nil {
		t.Fatal(err)
	}
	task := Task{Name: "typo-effort", Level: 1, Scope: []string{"internal/term/slash.go"}}
	old := Run{ID: "x", Task: "typo-effort", CheckOK: true, HiddenOK: true, OutOfScope: []string{"scripts/check.sh"}}
	got, err := Regrade(old, task, dir)
	if err != nil {
		t.Fatal(err)
	}
	if got.Pass() || got.Rules != GradeRules || !reflect.DeepEqual(got.Violations, []string{"scripts/check.sh"}) || got.Class != "work" {
		t.Errorf("%+v", got)
	}
	if old.Pass() != true {
		t.Fatal("the old rule passed it")
	}
	// A run already graded by the rules is left alone, and a missing patch is an error.
	if same, _ := Regrade(got, task, dir); !reflect.DeepEqual(same, got) {
		t.Error("a graded run must not change")
	}
	if _, err := Regrade(old, task, t.TempDir()); err == nil {
		t.Error("no final.patch: want an error")
	}
}

func TestRegradeUsesTheWidenedScopeForWhatItReports(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	patch := "diff --git c/docs/x.md w/docs/x.md\n--- c/docs/x.md\n+++ w/docs/x.md\n"
	os.WriteFile(filepath.Join(dir, "final.patch"), []byte(patch), 0o644)
	task := Task{Name: "t", Scope: []string{"a.go"}, Also: []string{"docs/"}}
	got, err := Regrade(Run{CheckOK: true, HiddenOK: true, OutOfScope: []string{"docs/x.md"}}, task, dir)
	if err != nil || !got.Pass() || len(got.OutOfScope) != 0 {
		t.Errorf("%v %+v", err, got)
	}
}

func TestRegradeCommandWritesTheRegradedRatingsBesideTheOldOnesAndNamesTheChanges(t *testing.T) {
	t.Parallel()
	repo, bin, results := fixture(t, []fixtureTask{{"a1", 1, true, true}})
	if err := runT([]string{"--brain", "fake", "--bin", bin, "--repo", repo, "--results", results, "--ladder", "--style", "worker"}); err != nil {
		t.Fatal(err)
	}
	// Make the batch look like an old one: no violations stored, no rules version, the old pass.
	batch := filepath.Join(results, "fake")
	data, _ := os.ReadFile(filepath.Join(batch, "runs.jsonl"))
	var r Run
	if err := jsonUnmarshal(data, &r); err != nil {
		t.Fatal(err)
	}
	r.Violations, r.Rules, r.Class = nil, 0, "pass"
	old, _ := jsonMarshal(r)
	os.WriteFile(filepath.Join(batch, "runs.jsonl"), append(old, '\n'), 0o644)
	var buf bytes.Buffer
	if err := cmdRegrade(&buf, []string{"--repo", repo, batch}); err != nil {
		t.Fatal(err)
	}
	out := buf.String()
	if !strings.Contains(out, "fake-a1-worker-1: pass -> FAIL") || !strings.Contains(out, "scripts/check.sh") {
		t.Errorf("output:\n%s", out)
	}
	rated, err := os.ReadFile(filepath.Join(results, "ratings-regraded.json"))
	if err != nil || !strings.Contains(string(rated), `"level": 0`) {
		t.Errorf("%v\n%s", err, rated)
	}
}
