package main

import (
	"bytes"
	"context"
	"strings"
	"testing"

	"github.com/bmaltais/omabrain/internal/term"
)

func TestPContinueGoesOnWithTheSavedTaskAndSavesIt(t *testing.T) {
	f := &fake{replies: []string{`{"say":"noted"}`, `{"say":"the blue lantern"}`}}
	s := newScratch(t, map[string]*fake{"claude": f})
	dir := t.TempDir()
	code, _, errw := s.runAt(dir, "", "-p", "remember the blue lantern", "--continue")
	if code != 0 || !strings.Contains(errw, "--continue: no saved task in this folder") {
		t.Fatalf("first: code=%d stderr=%q", code, errw)
	}
	code, out, errw := s.runAt(dir, "", "-p", "what did I ask?", "-c")
	if code != 0 || out != "the blue lantern\n" || !strings.Contains(errw, "continuing the last task of this folder (first request: remember the blue lantern)") {
		t.Fatalf("second: code=%d stdout=%q stderr=%q", code, out, errw)
	}
	if len(f.seen) != 2 || !strings.Contains(f.seen[1].Text(), "remember the blue lantern") {
		t.Fatalf("the saved task was not sent: %d calls", len(f.seen))
	}
	all, err := term.ListTasks(s.state, dir)
	if err != nil || len(all) != 1 || all[0].Requests != 2 {
		t.Fatalf("saved tasks = %d (err %v), want 1 with 2 requests", len(all), err)
	}
}

func TestPWithoutContinueSavesNothing(t *testing.T) {
	s := newScratch(t, map[string]*fake{"claude": {replies: []string{`{"say":"ok"}`}}})
	code, _, errw, dir := s.run(t, "-p", "hello")
	all, _ := term.ListTasks(s.state, dir)
	if code != 0 || len(all) != 0 {
		t.Fatalf("code=%d saved=%d stderr=%q", code, len(all), errw)
	}
}

func TestContinueReachesTheTerminal(t *testing.T) {
	for _, flag := range []string{"--continue", "-c"} {
		var got term.Config
		s := newScratch(t, map[string]*fake{"claude": {}})
		d := s.deps()
		d.terminal = func(cfg term.Config) error { got = cfg; return nil }
		var out, errw bytes.Buffer
		if code := run(context.Background(), []string{flag}, &out, &errw, t.TempDir(), d); code != 0 || !got.Continue || got.StateDir != s.state {
			t.Errorf("%s: code=%d continue=%v state=%q stderr=%q", flag, code, got.Continue, got.StateDir, errw.String())
		}
	}
}

func TestPResumeListsTheSavedTasks(t *testing.T) {
	f := &fake{replies: []string{`{"say":"noted"}`}}
	s := newScratch(t, map[string]*fake{"claude": f})
	dir := t.TempDir()
	code, out, _ := s.runAt(dir, "", "-p", "/resume")
	if code != 0 || !strings.Contains(out, "no saved task in this folder") {
		t.Fatalf("empty: code=%d stdout=%q", code, out)
	}
	s.runAt(dir, "", "-p", "remember the blue lantern", "-c")
	code, out, _ = s.runAt(dir, "", "-p", "/resume")
	if code != 0 || !strings.Contains(out, "1 request · ") || !strings.Contains(out, "remember the blue lantern") {
		t.Fatalf("listed: code=%d stdout=%q", code, out)
	}
}
