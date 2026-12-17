package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/bmaltais/omabrain/internal/act"
	"github.com/bmaltais/omabrain/internal/brain"
	"github.com/bmaltais/omabrain/internal/term"
)

type fake struct {
	replies []string
	seen    []brain.Request
	err     error
}

func (f *fake) Ask(_ context.Context, req brain.Request) (brain.Reply, error) {
	f.seen = append(f.seen, req)
	if f.err != nil {
		return brain.Reply{}, f.err
	}
	return brain.Reply{Text: f.replies[len(f.seen)-1], Model: "fake-1", TokensIn: 7, TokensOut: 3, CostUSD: 0.01}, nil
}

func try(t *testing.T, f *fake, args ...string) (code int, stdout, stderr string, dir string) {
	t.Helper()
	dir = t.TempDir()
	var out, errw bytes.Buffer
	code = run(context.Background(), args, &out, &errw, dir, deps{newBrain: func() (act.Brain, error) { return f, nil }})
	return code, out.String(), errw.String(), dir
}

var helloReplies = []string{
	`{"say":"Writing it.","actions":[{"kind":"write","path":"hello.txt","text":"hi\n"},{"kind":"run","cmd":"cat hello.txt"}],"more":true}`,
	`{"say":"hello.txt holds hi."}`,
}

func TestTextOutput(t *testing.T) {
	f := &fake{replies: helloReplies}
	code, out, errw, dir := try(t, f, "-p", "make hello", "--model", "haiku", "--effort", "low")
	if code != 0 || errw != "" {
		t.Fatalf("code=%d stderr=%q", code, errw)
	}
	want := "Writing it.\n  write hello.txt: ok\n  run cat hello.txt: exit 0\n    hi\nhello.txt holds hi.\n"
	if out != want {
		t.Errorf("stdout:\n%s\nwant:\n%s", out, want)
	}
	if data, _ := os.ReadFile(filepath.Join(dir, "hello.txt")); string(data) != "hi\n" {
		t.Errorf("file = %q", data)
	}
	if got := f.seen[0]; got.Model != "haiku" || got.Effort != "low" || !strings.Contains(got.Prompt, "make hello") {
		t.Errorf("request = %+v", got)
	}
}

func TestJSONOutput(t *testing.T) {
	code, out, _, _ := try(t, &fake{replies: helloReplies}, "-p", "x", "--output-format", "json")
	if code != 0 {
		t.Fatalf("code = %d", code)
	}
	var got jsonTurn
	if err := json.Unmarshal([]byte(out), &got); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	if got.Say != "hello.txt holds hi." || got.Stop != act.StopDone || len(got.Rounds) != 2 || got.TokensIn != 14 || got.CostUSD != 0.02 || got.Model != "fake-1" {
		t.Errorf("json = %+v", got)
	}
	if a := got.Rounds[0].Actions; len(a) != 2 || a[1].Kind != "run" || !strings.Contains(a[1].Output, "hi") || !a[1].OK {
		t.Errorf("actions = %+v", a)
	}
}

func TestFailures(t *testing.T) {
	down := &brain.DownError{Brain: "claude", Reason: "cannot find \"claude\" on PATH"}
	code, _, errw, _ := try(t, &fake{err: down}, "-p", "x")
	if code != 1 || !strings.Contains(errw, "is down") {
		t.Errorf("down: code=%d stderr=%q", code, errw)
	}
	code, out, _, _ := try(t, &fake{err: down}, "-p", "x", "--output-format", "json")
	var got jsonTurn
	if code != 1 || json.Unmarshal([]byte(out), &got) != nil || !strings.Contains(got.Error, "is down") {
		t.Errorf("down json: code=%d out=%q", code, out)
	}
	code, _, errw, _ = try(t, &fake{replies: []string{"x", "x", "x"}}, "-p", "x")
	if code != 1 || !strings.Contains(errw, "stayed invalid") {
		t.Errorf("repairs: code=%d stderr=%q", code, errw)
	}
	code, _, errw, _ = try(t, &fake{}, "-p", "x", "--output-format", "stream-json")
	if code != 2 || !strings.Contains(errw, "stream-json") {
		t.Errorf("stream-json: code=%d stderr=%q", code, errw)
	}
	code, _, _, _ = try(t, &fake{}, "--nope")
	if code != 2 {
		t.Errorf("bad flag: code=%d", code)
	}
}

func TestBrainThatCannotStartIsAnError(t *testing.T) {
	var out, errw bytes.Buffer
	code := run(context.Background(), []string{"-p", "x"}, &out, &errw, t.TempDir(), deps{newBrain: func() (act.Brain, error) { return nil, errors.New("no profile") }})
	if code != 1 || !strings.Contains(errw.String(), "no profile") {
		t.Errorf("code=%d stderr=%q", code, errw.String())
	}
}

func TestRoundLimitExitsNonZero(t *testing.T) {
	again := `{"actions":[{"kind":"run","cmd":"true"}],"more":true}`
	f := &fake{replies: make([]string, act.MaxRounds)}
	for i := range f.replies {
		f.replies[i] = again
	}
	code, _, errw, _ := try(t, f, "-p", "x")
	if code != 1 || !strings.Contains(errw, "limit of 20 rounds") {
		t.Errorf("code=%d stderr=%q", code, errw)
	}
}

func TestNoPromptStartsTheTerminalWithTheFlags(t *testing.T) {
	var got term.Config
	d := deps{
		newBrain: func() (act.Brain, error) { return &fake{}, nil },
		terminal: func(cfg term.Config) error { got = cfg; return nil },
	}
	dir := t.TempDir()
	var out, errw bytes.Buffer
	code := run(context.Background(), []string{"--model", "haiku", "--effort", "low"}, &out, &errw, dir, d)
	if code != 0 || got.Dir != dir || got.Model != "haiku" || got.Effort != "low" || got.Brain == nil || got.History == nil {
		t.Errorf("code=%d config=%+v stderr=%q", code, got, errw.String())
	}
	d.terminal = func(term.Config) error { return errors.New("no terminal") }
	if code = run(context.Background(), nil, &out, &errw, dir, d); code != 1 || !strings.Contains(errw.String(), "no terminal") {
		t.Errorf("a terminal that fails: code=%d stderr=%q", code, errw.String())
	}
}
