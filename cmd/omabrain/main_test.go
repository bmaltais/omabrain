package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"

	"github.com/bmaltais/omabrain/internal/act"
	"github.com/bmaltais/omabrain/internal/blend"
	"github.com/bmaltais/omabrain/internal/brain"
	"github.com/bmaltais/omabrain/internal/discover"
	"github.com/bmaltais/omabrain/internal/outcome"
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

// scratch is the folders and the fake brains of one run. It never reads the
// real home: discovery is replaced by the brains given.
type scratch struct {
	config, state string
	brains        map[string]*fake
}

func newScratch(t *testing.T, brains map[string]*fake) *scratch {
	t.Helper()
	return &scratch{config: t.TempDir(), state: t.TempDir(), brains: brains}
}

func (s *scratch) deps() deps {
	var found discover.Found
	for name := range s.brains {
		found.Brains = append(found.Brains, brain.Spec{Name: name, Kind: "command", Command: []string{"x"}, Source: brain.SourceFound})
	}
	sort.Slice(found.Brains, func(i, j int) bool { return found.Brains[i].Name < found.Brains[j].Name })
	return deps{options: blend.Options{ConfigDir: s.config, StateDir: s.state,
		Discover: func() discover.Found { return found },
		NewBrain: func(spec brain.Spec) (brain.Brain, error) { return s.brains[spec.Name], nil },
		Rand:     func() int { return 1 }}}
}

func (s *scratch) run(t *testing.T, args ...string) (code int, stdout, stderr string, dir string) {
	t.Helper()
	dir = t.TempDir()
	code, stdout, stderr = s.runAt(dir, "", args...)
	return code, stdout, stderr, dir
}

// runAt runs in dir with the home folder home ("" for none).
func (s *scratch) runAt(dir, home string, args ...string) (code int, stdout, stderr string) {
	var out, errw bytes.Buffer
	d := s.deps()
	d.home = home
	code = run(context.Background(), args, &out, &errw, dir, d)
	return code, out.String(), errw.String()
}

func (s *scratch) log(t *testing.T) []outcome.Line {
	t.Helper()
	ls, err := outcome.Recent(filepath.Join(s.state, blend.LogName), 100)
	if err != nil {
		t.Fatal(err)
	}
	return ls
}

// try runs one fake brain named "claude".
func try(t *testing.T, f *fake, args ...string) (code int, stdout, stderr string, dir string) {
	t.Helper()
	return newScratch(t, map[string]*fake{"claude": f}).run(t, args...)
}

var helloReplies = []string{
	`{"say":"Writing it.","actions":[{"kind":"write","path":"hello.txt","text":"hi\n"},{"kind":"run","cmd":"cat hello.txt"}],"more":true}`,
	`{"say":"hello.txt holds hi."}`,
}

func TestTextOutput(t *testing.T) {
	f := &fake{replies: helloReplies}
	code, out, errw, dir := try(t, f, "-p", "make hello", "--brain", "claude", "--model", "haiku", "--effort", "low")
	if code != 0 || errw != "omabrain: claude (pinned)\n" {
		t.Fatalf("code=%d stderr=%q", code, errw)
	}
	want := "Writing it.\n  write hello.txt: ok\n  run cat hello.txt: exit 0\n    hi\nhello.txt holds hi.\n"
	if out != want {
		t.Errorf("stdout:\n%s\nwant:\n%s", out, want)
	}
	if data, _ := os.ReadFile(filepath.Join(dir, "hello.txt")); string(data) != "hi\n" {
		t.Errorf("file = %q", data)
	}
	if got := f.seen[0]; got.Model != "haiku" || got.Effort != "low" || !strings.Contains(got.Text(), "make hello") {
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

func TestRoundLimitExitsNonZero(t *testing.T) {
	f := &fake{replies: make([]string, act.MaxRounds)}
	for i := range f.replies {
		f.replies[i] = fmt.Sprintf(`{"actions":[{"kind":"run","cmd":"true %d"}],"more":true}`, i) // varied: the loop guard stays quiet
	}
	code, _, errw, _ := try(t, f, "-p", "x")
	if code != 1 || !strings.Contains(errw, "limit of 100 rounds") {
		t.Errorf("code=%d stderr=%q", code, errw)
	}
}

func TestRepeatedActionsExitNonZeroWithTheLoopError(t *testing.T) {
	again := `{"actions":[{"kind":"run","cmd":"true"}],"more":true}`
	code, _, errw, _ := try(t, &fake{replies: []string{again, again, again}}, "-p", "x")
	if code != 1 || !strings.Contains(errw, "repeated the same actions: run true, 3 rounds in a row") {
		t.Errorf("code=%d stderr=%q", code, errw)
	}
}

func TestNoPromptStartsTheTerminalWithTheFlags(t *testing.T) {
	var got term.Config
	d := newScratch(t, map[string]*fake{"claude": {}}).deps()
	d.terminal = func(cfg term.Config) error { got = cfg; return nil }
	dir := t.TempDir()
	var out, errw bytes.Buffer
	code := run(context.Background(), []string{"--model", "haiku", "--effort", "low"}, &out, &errw, dir, d)
	if code != 0 || got.Prompt == nil || got.Dir != dir || got.Model != "haiku" || got.Effort != "low" || got.Brains == nil || got.History == nil {
		t.Errorf("code=%d config=%+v stderr=%q", code, got, errw.String())
	}
	d.terminal = func(term.Config) error { return errors.New("no terminal") }
	if code = run(context.Background(), nil, &out, &errw, dir, d); code != 1 || !strings.Contains(errw.String(), "no terminal") {
		t.Errorf("a terminal that fails: code=%d stderr=%q", code, errw.String())
	}
}

func TestBrainFlagPinsAndAnUnknownNameIsAUsageError(t *testing.T) {
	s := newScratch(t, map[string]*fake{"a": {replies: []string{`{"say":"from a"}`}}, "b": {replies: []string{`{"say":"from b"}`}}})
	code, out, errw, _ := s.run(t, "-p", "say hi", "--brain", "b")
	if code != 0 || out != "from b\n" || errw != "omabrain: b (pinned)\n" {
		t.Errorf("code=%d out=%q stderr=%q", code, out, errw)
	}
	if len(s.brains["a"].seen) != 0 {
		t.Error("the other brain was asked")
	}
	code, _, errw, _ = s.run(t, "-p", "say hi", "--brain", "nope")
	if code != 2 || !strings.Contains(errw, `"nope": not a role or a brain (known: a, b)`) {
		t.Errorf("unknown: code=%d stderr=%q", code, errw)
	}
}

func TestAFailedBrainFallsBackAndTheLogShowsDownThenTheGrade(t *testing.T) {
	down := &brain.DownError{Brain: "a", Reason: "connection refused"}
	s := newScratch(t, map[string]*fake{"a": {err: down}, "b": {replies: []string{`{"say":"from b"}`}}})
	code, out, errw, _ := s.run(t, "-p", "say hi", "--brain", "a", "--output-format", "json")
	if code != 0 {
		t.Fatalf("code=%d stderr=%q", code, errw)
	}
	var got jsonTurn
	if err := json.Unmarshal([]byte(out), &got); err != nil || got.Brain != "b" || got.Say != "from b" {
		t.Errorf("json = %+v, %v", got, err)
	}
	want := "omabrain: a (pinned)\nomabrain: a failed (connection refused), trying b...\n"
	if errw != want {
		t.Errorf("stderr = %q, want %q", errw, want)
	}
	ls := s.log(t)
	if len(ls) != 2 || ls[0].Brain != "a" || ls[0].Result != outcome.Down || ls[1].Brain != "b" || ls[1].Result != outcome.OK {
		t.Errorf("log = %+v", ls)
	}
	// Nothing left: the turn fails with the router's reason, and the exit code says so.
	s = newScratch(t, map[string]*fake{"a": {err: down}})
	code, _, errw, _ = s.run(t, "-p", "say hi")
	if code != 1 || !strings.Contains(errw, "no other brain: no brain left to take the turn") {
		t.Errorf("code=%d stderr=%q", code, errw)
	}
}

func TestNoBrainsIsAnError(t *testing.T) {
	code, _, errw, _ := newScratch(t, nil).run(t, "-p", "say hi")
	if code != 1 || !strings.Contains(errw, "no brains: none found and none declared") {
		t.Errorf("code=%d stderr=%q", code, errw)
	}
}

func TestAnUnreadableBrainsFileIsReported(t *testing.T) {
	s := newScratch(t, map[string]*fake{"a": {replies: []string{`{"say":"x"}`}}})
	if err := os.WriteFile(filepath.Join(s.config, "brains.toml"), []byte("[[brain]]\nbogus = 1\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	code, _, errw, _ := s.run(t, "-p", "say hi")
	if code != 0 || !strings.Contains(errw, "omabrain: config: brains.toml: unknown key") {
		t.Errorf("code=%d stderr=%q", code, errw)
	}
}

// promptTree is a home folder with skills, and a repository in it with an
// AGENTS.md and a private CLAUDE.local.md. It returns the repository.
func promptTree(t *testing.T) (home, repo string) {
	t.Helper()
	home = t.TempDir()
	skill := func(name, extra string) string {
		return "---\nname: " + name + "\ndescription: Does " + name + ".\n" + extra + "---\nSteps of " + name + ".\n"
	}
	for p, text := range map[string]string{
		"repo/.git/HEAD":                 "",
		"repo/AGENTS.md":                 "Rule: test first.",
		"repo/CLAUDE.local.md":           "Private rule.",
		".claude/skills/shown/SKILL.md":  skill("shown", ""),
		".claude/skills/hidden/SKILL.md": skill("hidden", "disable-model-invocation: true\n"),
		".claude/skills/broken/SKILL.md": "no frontmatter",
	} {
		if err := os.MkdirAll(filepath.Dir(filepath.Join(home, p)), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(home, p), []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return home, filepath.Join(home, "repo")
}

func TestSystemTextHasTheInstructionsAndTheCatalog(t *testing.T) {
	home, repo := promptTree(t)
	f := &fake{replies: []string{`{"say":"ok"}`}}
	code, out, errw := newScratch(t, map[string]*fake{"claude": f}).runAt(repo, home, "-p", "hi")
	if code != 0 || out != "ok\n" {
		t.Fatalf("code=%d out=%q stderr=%q", code, out, errw)
	}
	sys := f.seen[0].System
	for _, want := range []string{act.System, "Rule: test first.", "Private rule.", "- shown (", "Does shown."} {
		if !strings.Contains(sys, want) {
			t.Errorf("the system text lacks %q", want)
		}
	}
	if strings.Contains(sys, "hidden") || strings.Contains(sys, "Steps of") {
		t.Errorf("the system text holds a user-only skill, or a skill's body:\n%s", sys)
	}
	// A skill that cannot load is a notice on stderr, and the turn goes on.
	if !strings.Contains(errw, "omabrain: skill "+filepath.Join(home, ".claude/skills/broken/SKILL.md")+": skipped") || strings.Count(errw, "broken") != 1 {
		t.Errorf("stderr = %q", errw)
	}
}

func TestSkillFlagPutsTheSkillTextInTheFirstMessage(t *testing.T) {
	home, repo := promptTree(t)
	for _, name := range []string{"shown", "hidden"} { // a user-only skill is run by name too
		f := &fake{replies: []string{`{"say":"ok"}`}}
		code, _, errw := newScratch(t, map[string]*fake{"claude": f}).runAt(repo, home, "-p", "fix it", "--skill", name)
		if code != 0 {
			t.Fatalf("%s: code=%d stderr=%q", name, code, errw)
		}
		first := f.seen[0].Messages[0].Text
		i, j := strings.Index(first, "Steps of "+name+"."), strings.Index(first, "# Request\nfix it")
		if i < 0 || j < i || !strings.Contains(first, filepath.Join(home, ".claude/skills", name)) {
			t.Errorf("%s: first message:\n%s", name, first)
		}
	}
	f := &fake{}
	s := newScratch(t, map[string]*fake{"claude": f})
	if code, _, errw := s.runAt(repo, home, "-p", "x", "--skill", "nope"); code != 2 || !strings.Contains(errw, `--skill "nope": no such skill`) {
		t.Errorf("unknown skill: code=%d stderr=%q", code, errw)
	}
	if code, _, errw := s.runAt(repo, home, "--skill", "shown"); code != 2 || !strings.Contains(errw, "--skill needs -p") {
		t.Errorf("--skill alone: code=%d stderr=%q", code, errw)
	}
	if len(f.seen) != 0 {
		t.Error("a brain was asked")
	}
}

func TestContextFlagReportsAndAsksNoBrain(t *testing.T) {
	home, repo := promptTree(t)
	f := &fake{}
	code, out, errw := newScratch(t, map[string]*fake{"claude": f}).runAt(repo, home, "--context")
	if code != 0 || errw != "" || len(f.seen) != 0 {
		t.Fatalf("code=%d stderr=%q asked=%d", code, errw, len(f.seen))
	}
	for _, want := range []string{"system text for " + repo, "bytes, about", "instruction files read (2):", filepath.Join(repo, "CLAUDE.local.md"), "skills: 2 found, 1 in the catalog, 1 user-only", "warning: skill "} {
		if !strings.Contains(out, want) {
			t.Errorf("--context lacks %q:\n%s", want, out)
		}
	}
}
