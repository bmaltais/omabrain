package term

import (
	"strings"
	"testing"
)

func continuing(t *testing.T, from *rig) *rig {
	t.Helper()
	return newRigCfg(t, map[string]*fakeBrain{"claude": {replies: []string{`{"say":"you asked about the blue lantern"}`}}}, func(c *Config) {
		c.StateDir, c.Dir, c.Continue = from.state, from.dir, true
	})
}

func TestContinueLoadsTheNewestTaskAndSaysSo(t *testing.T) {
	first := newRig(t, &fakeBrain{replies: []string{`{"say":"noted"}`}})
	first.run(first.enter("remember the blue lantern"))

	next := continuing(t, first)
	next.run(next.m.greet())
	// The notice wraps, so its words are compared with the line breaks and gutter removed.
	flat := strings.Join(strings.Fields(strings.ReplaceAll(next.text(), "│", " ")), " ")
	if !strings.Contains(flat, "continuing the last task of this folder: 1 request · just now · remember the blue lantern") {
		t.Fatalf("the banner does not say which task was loaded:\n%s", next.text())
	}
	next.run(next.enter("what did I ask before?"))
	if !strings.Contains(next.text(), "you asked about the blue lantern") {
		t.Fatalf("the follow-up was not answered:\n%s", next.text())
	}
}

func TestContinueWithNothingSavedSaysSo(t *testing.T) {
	r := newRig(t, &fakeBrain{})
	next := continuing(t, r)
	next.run(next.m.greet())
	if !strings.Contains(next.text(), "no saved task in this folder; starting a new task") || next.m.task.Len() != 0 {
		t.Fatalf("notice = %q, task %d", next.text(), next.m.task.Len())
	}
}

func TestATaskKeepsOneFileAndClearStartsANewOne(t *testing.T) {
	r := newRig(t, &fakeBrain{replies: []string{`{"say":"a"}`, `{"say":"b"}`, `{"say":"c"}`}})
	count := func() int {
		all, err := ListTasks(r.state, r.dir)
		if err != nil {
			t.Fatal(err)
		}
		return len(all)
	}
	r.run(r.enter("first"))
	r.run(r.enter("second"))
	if n := count(); n != 1 {
		t.Fatalf("two turns of one task made %d files, want 1", n)
	}
	r.run(r.enter("/clear"))
	r.run(r.enter("third"))
	if n := count(); n != 2 {
		t.Fatalf("/clear then a turn made %d files, want 2", n)
	}
	all, _ := ListTasks(r.state, r.dir)
	if all[0].Requests != 1 || all[1].Requests != 2 {
		t.Errorf("requests = %d (newest), %d (older); want 1 and 2", all[0].Requests, all[1].Requests)
	}
}

func TestNoStateFolderSavesNothingAndResumeSaysSo(t *testing.T) {
	r := newRigCfg(t, map[string]*fakeBrain{"claude": {replies: []string{`{"say":"a"}`}}}, func(c *Config) { c.StateDir = "" })
	r.run(r.enter("first"))
	r.run(r.enter("/resume"))
	if r.m.resuming != nil || !strings.Contains(r.text(), "no state folder") {
		t.Fatalf("output = %q", r.text())
	}
}

func TestResumeWithNoOtherTaskOpensNoPicker(t *testing.T) {
	r := newRig(t, &fakeBrain{replies: []string{`{"say":"a"}`}})
	r.run(r.enter("only task"))
	r.run(r.enter("/resume"))
	if r.m.resuming != nil || !strings.Contains(r.text(), "no other saved task in this folder") {
		t.Fatalf("output = %q", r.text())
	}
}
