package term

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
)

func TestTaskStoreRoundTripsThePromptRecord(t *testing.T) {
	first := &fakeBrain{replies: []string{`{"say":"noted"}`, `{"say":"you asked about the blue lantern"}`}}
	r := newRig(t, first)
	r.run(r.enter("remember the blue lantern"))

	saved, err := SaveTask(r.state, r.dir, "", &r.m.task, r.m.watch)
	if err != nil {
		t.Fatal(err)
	}
	if mode, err := os.Stat(filepath.Join(r.state, taskDir, taskFilename(r.dir, saved.ID))); err != nil || mode.Mode().Perm() != 0o600 {
		t.Fatalf("saved task mode = %v, err = %v", mode, err)
	}

	loaded, ok, err := LoadTask(r.state, r.dir)
	if err != nil || !ok {
		t.Fatalf("LoadTask = (%v, %v)", ok, err)
	}
	if loaded.ID != saved.ID || loaded.FirstRequest != "remember the blue lantern" || loaded.Requests != 1 {
		t.Fatalf("loaded metadata = %+v", loaded)
	}

	nextBrain := &fakeBrain{replies: []string{`{"say":"you asked about the blue lantern"}`}}
	next := newRig(t, nextBrain)
	next.m.dir = r.dir
	next.m.task = loaded.Task
	next.run(next.enter("what did I ask before?"))
	if len(nextBrain.seen) != 1 || !strings.Contains(nextBrain.seen[0].Text(), "remember the blue lantern") {
		t.Fatalf("loaded task was not sent to the brain: %+v", nextBrain.seen)
	}
}

func TestTaskStoreCapsHistoryPerFolder(t *testing.T) {
	r := newRig(t, &fakeBrain{replies: []string{`{"say":"saved"}`}})
	r.run(r.enter("first saved request"))
	for range maxSavedTasks + 1 {
		if _, err := SaveTask(r.state, r.dir, "", &r.m.task, nil); err != nil {
			t.Fatal(err)
		}
	}
	got, err := ListTasks(r.state, r.dir)
	if err != nil || len(got) != maxSavedTasks {
		t.Fatalf("ListTasks = %d tasks, err = %v", len(got), err)
	}
	other, err := ListTasks(r.state, filepath.Join(r.dir, "other"))
	if err != nil || len(other) != 0 {
		t.Fatalf("other folder tasks = %d, err = %v", len(other), err)
	}
}

func TestResumePickerOpensPicksAndCancels(t *testing.T) {
	b := &fakeBrain{replies: []string{
		`{"say":"old done"}`, `{"say":"new done"}`, `{"say":"current done"}`, `{"say":"loaded old task"}`,
	}}
	r := newRig(t, b)
	// The end of each turn saves its task; /clear starts a file of its own.
	r.run(r.enter("older task request"))
	r.run(r.enter("/clear"))
	r.run(r.enter("newer task request"))
	r.run(r.enter("/clear"))
	r.run(r.enter("current task request"))

	r.run(r.enter("/resume"))
	if r.m.resuming == nil {
		t.Fatalf("/resume did not open a picker: %s", r.m.View().Content)
	}
	view := strings.Join(r.view(), "\n")
	for _, want := range []string{"resume a saved task", "older task request", "newer task request"} {
		if !strings.Contains(view, want) {
			t.Errorf("picker lacks %q:\n%s", want, view)
		}
	}
	current := r.m.task.Len()
	r.press(tea.KeyEscape, 0)
	if r.m.resuming != nil {
		t.Fatal("Esc left the resume picker open")
	}
	if after := r.m.task.Len(); after != current {
		t.Fatalf("cancel replaced the current task: %d -> %d", current, after)
	}

	r.run(r.enter("/resume"))
	r.press(tea.KeyDown, 0) // the older task is the second row
	r.run(r.update(tea.KeyPressMsg{Code: tea.KeyEnter}))
	if r.m.resuming != nil {
		t.Fatal("Enter left the resume picker open")
	}
	r.run(r.enter("what did I ask before?"))
	if !strings.Contains(b.seen[len(b.seen)-1].Text(), "older task request") || strings.Contains(b.seen[len(b.seen)-1].Text(), "newer task request") {
		t.Errorf("picked task was not loaded:\n%s", b.seen[len(b.seen)-1].Text())
	}
}
