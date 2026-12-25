package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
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

// cliFake is a fake agent CLI whose tools-off check passes.
type cliFake struct{ *fake }

func (cliFake) Identity(context.Context) (string, string, error) { return "/fake/bin/cli", "1.0", nil }
func (cliFake) Lock() string                                     { return "L1" }
func (cliFake) Model(chosen string) string                       { return chosen }
func (cliFake) ProbeTools(context.Context, string) (brain.Verdict, error) {
	return brain.Verdict{OK: true}, nil
}

// scratch is the folders and the fake brains of one run. It never reads the
// real home: discovery is replaced by the brains given.
type scratch struct {
	config, state string
	brains        map[string]*fake
	specs         map[string]brain.Spec // a brain not here is found as a command brain
	transcript    string                // the file the last run named on stderr
	temps         []string              // the folders a retro takes for temporary ones
}

func newScratch(t *testing.T, brains map[string]*fake) *scratch {
	t.Helper()
	return &scratch{config: t.TempDir(), state: t.TempDir(), brains: brains}
}

func (s *scratch) deps() deps {
	var found discover.Found
	for name := range s.brains {
		spec, ok := s.specs[name]
		if !ok {
			spec = brain.Spec{Kind: "command", Command: []string{"x"}}
		}
		spec.Name, spec.Source = name, brain.SourceFound
		found.Brains = append(found.Brains, spec)
	}
	sort.Slice(found.Brains, func(i, j int) bool { return found.Brains[i].Name < found.Brains[j].Name })
	return deps{temps: s.temps, Getenv: os.Getenv, options: blend.Options{ConfigDir: s.config, StateDir: s.state,
		Discover: func() discover.Found { return found },
		NewBrain: func(spec brain.Spec) (brain.Brain, error) {
			if spec.Kind == "agent-cli" { // as a real one, its tools-off lock can be checked
				return cliFake{s.brains[spec.Name]}, nil
			}
			return s.brains[spec.Name], nil
		},
		Rand: func() int { return 1 }}}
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
	return code, out.String(), s.withoutTranscript(errw.String())
}

// withoutTranscript removes the line that names the transcript from stderr,
// and keeps its path in s.transcript, so that the tests of the other lines
// need not know it (TestATurnLeavesATranscriptAndAGitLine tests it).
func (s *scratch) withoutTranscript(stderr string) string {
	const mark = "omabrain: transcript "
	var kept []string
	s.transcript = ""
	for _, l := range strings.SplitAfter(stderr, "\n") {
		if path, ok := strings.CutPrefix(l, mark); ok {
			s.transcript = strings.TrimSpace(path)
			continue
		}
		kept = append(kept, l)
	}
	return strings.Join(kept, "")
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
	if code != 1 || !strings.Contains(errw, fmt.Sprintf("limit of %d rounds", act.MaxRounds)) {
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
		code, _, errw := newScratch(t, map[string]*fake{"claude": f}).runAt(repo, home, "-p", "explain it", "--skill", name)
		if code != 0 {
			t.Fatalf("%s: code=%d stderr=%q", name, code, errw)
		}
		first := f.seen[0].Messages[0].Text
		i, j := strings.Index(first, "Steps of "+name+"."), strings.Index(first, "# Request\nexplain it")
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

func TestStyleWorkerHasTheShortTextAndNoUserFiles(t *testing.T) {
	home, repo := promptTree(t)
	s := newScratch(t, map[string]*fake{"claude": {}})
	_, std, _ := s.runAt(repo, home, "--context")
	code, out, errw := s.runAt(repo, home, "--context", "--style", "worker")
	if code != 0 || errw != "" || !strings.Contains(out, "instruction files read (2):") || !strings.Contains(out, "skills: 0 found") {
		t.Errorf("worker --context: code=%d stderr=%q\n%s", code, errw, out)
	}
	if !strings.Contains(std, "skills: 2 found") {
		t.Errorf("standard --context lacks the user skills:\n%s\n%s", out, std)
	}
	if code, _, errw := s.runAt(repo, home, "--style", "nope"); code != 2 || !strings.Contains(errw, `unknown style "nope"`) {
		t.Errorf("unknown style: code=%d stderr=%q", code, errw)
	}
	if !strings.HasPrefix(act.WorkerSystem, "You are the coding worker") {
		t.Errorf("worker text: %q", act.WorkerSystem)
	}
}

// gitScratch is a repository with one commit, in an environment of its own:
// no global config, no signing, and none of the variables that would point git
// at the repository the tests run in.
func gitScratch(t *testing.T) string {
	t.Helper()
	t.Setenv("HOME", t.TempDir())
	t.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	for _, k := range []string{"GIT_AUTHOR", "GIT_COMMITTER"} {
		t.Setenv(k+"_NAME", "T")
		t.Setenv(k+"_EMAIL", "t@example.com")
	}
	for _, k := range []string{"GIT_DIR", "GIT_INDEX_FILE", "GIT_WORK_TREE", "GIT_OBJECT_DIRECTORY", "GIT_COMMON_DIR", "GIT_PREFIX"} {
		t.Setenv(k, "") // restored at the end of the test, then unset for it
		os.Unsetenv(k)
	}
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "notes.txt"), []byte("teh\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{{"init", "-q", "-b", "main"}, {"add", "-A"}, {"-c", "commit.gpgsign=false", "commit", "-q", "-m", "first"}} {
		cmd := exec.Command("git", args...)
		cmd.Dir = dir
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	return dir
}

var commitReplies = []string{
	`{"say":"Fixing it.","actions":[{"kind":"write","path":"notes.txt","text":"the\n"},{"kind":"run","cmd":"git add -A && git -c commit.gpgsign=false commit -q -m 'Fix the typo in notes.txt'"}],"more":true}`,
	`{"say":"Fixed and committed."}`,
}

func TestATurnLeavesATranscriptAndAGitLine(t *testing.T) {
	dir := gitScratch(t)
	s := newScratch(t, map[string]*fake{"claude": {replies: commitReplies}})
	code, out, errw := s.runAt(dir, "", "-p", "fix the typo in notes.txt", "--brain", "claude")
	if code != 0 || !strings.HasSuffix(out, "Fixed and committed.\n") {
		t.Fatalf("code=%d out=%q stderr=%q", code, out, errw)
	}
	if want := "git: 1 new commit (Fix the typo in notes.txt), nothing uncommitted\n"; !strings.HasSuffix(errw, want) || strings.Contains(out, "git:") {
		t.Errorf("stderr = %q, want it to end with the git line, and stdout to hold none", errw)
	}
	if !strings.HasPrefix(s.transcript, filepath.Join(s.state, "transcripts")) {
		t.Fatalf("the transcript line is missing or elsewhere: %q", s.transcript)
	}
	data, err := os.ReadFile(s.transcript)
	if err != nil {
		t.Fatal(err)
	}
	var types []string
	for _, l := range strings.Split(strings.TrimSpace(string(data)), "\n") {
		var m struct{ Type string }
		if err := json.Unmarshal([]byte(l), &m); err != nil {
			t.Fatalf("%q: %v", l, err)
		}
		types = append(types, m.Type)
	}
	if strings.Join(types, " ") != "start call call end" {
		t.Errorf("transcript lines = %v, want a start, the two calls, an end", types)
	}
	if !strings.Contains(string(data), "Fixed and committed.") || !strings.Contains(string(data), "Fix the typo in notes.txt") {
		t.Errorf("the transcript lacks the raw replies:\n%s", data)
	}
}

// What a brain, a command or git wrote must not reach the person's terminal as
// escape sequences (SGR 8 hides text), in -p as in the terminal.
func TestTextOutputIsMadePlain(t *testing.T) {
	dir := gitScratch(t)
	s := newScratch(t, map[string]*fake{
		"a": {err: &brain.DownError{Brain: "a", Reason: "down \x1b[8mhard"}},
		"b": {replies: []string{
			`{"say":"Doing \u001b[8mit.","actions":[{"kind":"write","path":"a\u001b[8m.txt","text":"x\n"},{"kind":"run","cmd":"printf '\\033[8mred\\n'; git add -A && git -c commit.gpgsign=false commit -q -m \"$(printf 'hide \\033[8mme')\""}],"more":true}`,
			`{"say":"Done."}`,
		}},
	})
	code, out, errw := s.runAt(dir, "", "-p", "go", "--brain", "a")
	if code != 0 || strings.Contains(out+errw, "\x1b") {
		t.Fatalf("code=%d out=%q stderr=%q", code, out, errw)
	}
	for _, want := range []string{"Doing it.", "write a.txt: ok", "    red"} {
		if !strings.Contains(out, want) {
			t.Errorf("stdout = %q, want %q in it", out, want)
		}
	}
	for _, want := range []string{"a failed (down hard), trying b", "(hide me)"} {
		if !strings.Contains(errw, want) {
			t.Errorf("stderr = %q, want %q in it", errw, want)
		}
	}
}

func TestJSONHoldsTheGitLineAndTheTranscriptPath(t *testing.T) {
	dir := gitScratch(t)
	s := newScratch(t, map[string]*fake{"claude": {replies: commitReplies}})
	code, out, errw := s.runAt(dir, "", "-p", "fix the typo in notes.txt", "--brain", "claude", "--output-format", "json")
	var got jsonTurn
	if err := json.Unmarshal([]byte(out), &got); code != 0 || err != nil {
		t.Fatalf("code=%d err=%v stderr=%q\n%s", code, err, errw, out)
	}
	if got.Git != "git: 1 new commit (Fix the typo in notes.txt), nothing uncommitted" || got.Transcript != s.transcript || got.Transcript == "" {
		t.Errorf("git = %q, transcript = %q (stderr named %q)", got.Git, got.Transcript, s.transcript)
	}
	if strings.Contains(errw, "git:") {
		t.Errorf("stderr repeats the git line in json mode: %q", errw)
	}
}

func TestNoGitLineOutsideARepositoryOrWhenNothingChanged(t *testing.T) {
	gitScratch(t) // the environment only
	t.Setenv("GIT_CEILING_DIRECTORIES", filepath.Dir(t.TempDir()))
	s := newScratch(t, map[string]*fake{"claude": {replies: []string{`{"say":"hello"}`}}})
	if code, _, errw, _ := s.run(t, "-p", "say hello"); code != 0 || strings.Contains(errw, "git:") {
		t.Errorf("outside git: code=%d stderr=%q", code, errw)
	}
	dir := gitScratch(t)
	s = newScratch(t, map[string]*fake{"claude": {replies: []string{`{"say":"hello"}`}}})
	if code, _, errw := s.runAt(dir, "", "-p", "say hello"); code != 0 || strings.Contains(errw, "git:") {
		t.Errorf("a turn that changed nothing: code=%d stderr=%q", code, errw)
	}
}

func TestNoFallbackFailsTheTurnOfAPinnedBrainThatFails(t *testing.T) {
	a := &fake{err: &brain.DownError{Brain: "a", Reason: "timed out after 10m0s"}}
	b := &fake{replies: helloReplies}
	s := newScratch(t, map[string]*fake{"a": a, "b": b})
	code, _, errw, _ := s.run(t, "-p", "make hello", "--brain", "a", "--no-fallback")
	if code != 1 || !strings.Contains(errw, "fallback is off") || strings.Contains(errw, "trying") || len(b.seen) != 0 {
		t.Errorf("code=%d stderr=%q b asked %d times", code, errw, len(b.seen))
	}
	// Without the flag the turn falls back to b and finishes.
	a2, b2 := &fake{err: a.err}, &fake{replies: helloReplies}
	code, _, errw, _ = newScratch(t, map[string]*fake{"a": a2, "b": b2}).run(t, "-p", "make hello", "--brain", "a")
	if code != 0 || !strings.Contains(errw, "trying b") {
		t.Errorf("with fallback: code=%d stderr=%q", code, errw)
	}
}

func TestNoFallbackReachesTheTerminal(t *testing.T) {
	var got term.Config
	d := newScratch(t, map[string]*fake{"claude": {}}).deps()
	d.terminal = func(cfg term.Config) error { got = cfg; return nil }
	var out, errw bytes.Buffer
	if code := run(context.Background(), []string{"--no-fallback"}, &out, &errw, t.TempDir(), d); code != 0 || !got.NoFallback {
		t.Errorf("code=%d config=%+v stderr=%q", code, got, errw.String())
	}
}

// effortTables pins, for every task type, an effort of high, with an entry of
// its own for alpha (minimal) and beta (low).
const effortTables = "[%s]\neffort = \"high\"\n[%s.effort_by_brain]\nalpha = \"minimal\"\nbeta = \"low\"\n"

func effortRoles() string {
	var out string
	for _, r := range []string{"build", "edit", "chat"} {
		out += strings.ReplaceAll(effortTables, "%s", r)
	}
	return out
}

// The effort of -p: a request's /effort and --effort beat effort_by_brain,
// which beats the role's effort; a fallback brain gets its own entry unless a
// request's or --effort's value was given; --no-fallback holds with both.
func TestEffortPrecedenceWithPAndFallback(t *testing.T) {
	down := &brain.DownError{Brain: "beta", Reason: "refused"}
	for _, tc := range []struct {
		name string
		args []string
		beta string // the effort the pinned brain is asked at
	}{
		{"the table beats the role's effort", []string{"-p", "say hi", "--brain", "beta"}, "low"},
		{"--effort beats the table", []string{"-p", "say hi", "--brain", "beta", "--effort", "max"}, "max"},
		{"/effort beats the table", []string{"-p", "/effort xhigh /beta say hi"}, "xhigh"},
		{"/effort beats --effort", []string{"-p", "/effort xhigh /beta say hi", "--effort", "max"}, "xhigh"},
	} {
		beta, alpha := &fake{replies: []string{`{"say":"hi"}`}}, &fake{replies: []string{`{"say":"hi"}`}}
		s := newScratch(t, map[string]*fake{"alpha": alpha, "beta": beta})
		writeRoles(t, s, effortRoles())
		if code, _, errw, _ := s.run(t, tc.args...); code != 0 || len(beta.seen) != 1 || beta.seen[0].Effort != tc.beta || len(alpha.seen) != 0 {
			t.Errorf("%s: code=%d stderr=%q beta=%v alpha asked %d times", tc.name, code, errw, efforts(beta), len(alpha.seen))
		}
	}
	for _, tc := range []struct {
		name  string
		args  []string
		alpha string
	}{
		{"a fallback takes its own entry", []string{"-p", "say hi", "--brain", "beta"}, "minimal"},
		{"--effort holds for the fallback", []string{"-p", "say hi", "--brain", "beta", "--effort", "max"}, "max"},
		{"/effort holds for the fallback", []string{"-p", "/effort xhigh /beta say hi"}, "xhigh"},
	} {
		beta, alpha := &fake{err: down}, &fake{replies: []string{`{"say":"hi"}`}}
		s := newScratch(t, map[string]*fake{"alpha": alpha, "beta": beta})
		writeRoles(t, s, effortRoles())
		code, _, errw, _ := s.run(t, tc.args...)
		if code != 0 || len(alpha.seen) != 1 || alpha.seen[0].Effort != tc.alpha || !strings.Contains(errw, "trying alpha") {
			t.Errorf("%s: code=%d stderr=%q alpha=%v", tc.name, code, errw, efforts(alpha))
		}
	}
}

func TestNoFallbackHoldsWithEffortAndWithASlashNameInP(t *testing.T) {
	down := &brain.DownError{Brain: "beta", Reason: "refused"}
	for name, args := range map[string][]string{
		"/effort":              {"-p", "/effort high /beta say hi", "--no-fallback"},
		"/NAME text":           {"-p", "/beta say hi", "--no-fallback"},
		"--brain":              {"-p", "say hi", "--brain", "beta", "--no-fallback"},
		"--effort":             {"-p", "/beta say hi", "--effort", "max", "--no-fallback"},
		"/effort and --effort": {"-p", "/effort high /beta say hi", "--effort", "max", "--no-fallback"},
	} {
		beta, alpha := &fake{err: down}, &fake{replies: []string{`{"say":"hi"}`}}
		s := newScratch(t, map[string]*fake{"alpha": alpha, "beta": beta})
		writeRoles(t, s, effortRoles())
		code, _, errw, _ := s.run(t, args...)
		if code != 1 || !strings.Contains(errw, "fallback is off") || strings.Contains(errw, "trying") || len(alpha.seen) != 0 {
			t.Errorf("%s: code=%d stderr=%q alpha asked %d times", name, code, errw, len(alpha.seen))
		}
	}
}

func writeRoles(t *testing.T, s *scratch, text string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(s.config, "roles.toml"), []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
}

func efforts(f *fake) []string {
	var out []string
	for _, r := range f.seen {
		out = append(out, r.Effort)
	}
	return out
}

func TestDemoStartsTheTerminalInAScratchHome(t *testing.T) {
	var got term.Config
	var home string
	d := newScratch(t, map[string]*fake{"claude": {}}).deps()
	d.terminal = func(cfg term.Config) error { got, home = cfg, os.Getenv("HOME"); return nil }
	person := os.Getenv("HOME")
	var out, errw bytes.Buffer
	code := run(context.Background(), []string{"--demo", "--demo-speed", "0"}, &out, &errw, t.TempDir(), d)
	if code != 0 || got.Home == person || home != got.Home || !strings.HasPrefix(got.Dir, got.Home) || len(got.Replay) == 0 || got.ReplaySpeed != 0 {
		t.Errorf("code=%d home=%q config=%+v stderr=%q", code, home, got, errw.String())
	}
	if _, err := os.Stat(got.Home); !os.IsNotExist(err) || os.Getenv("HOME") != person {
		t.Errorf("after the demo: scratch home %v, HOME %q", err, os.Getenv("HOME"))
	}
	for _, args := range [][]string{{"--demo", "-p", "hi"}, {"--demo", "--demo-speed", "-1"}, {"--demo", "extra"}} {
		if code := run(context.Background(), args, &out, &errw, t.TempDir(), d); code != 2 {
			t.Errorf("%v: code %d, want 2", args, code)
		}
	}
}

// The folder of a confined run is the worker's: an AGENTS.md it left there, or
// a link, must not read a file outside the folder into the next run's prompt.
func TestRootKeepsTheInstructionFilesInsideTheFolder(t *testing.T) {
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	home, root := filepath.Join(base, "home"), filepath.Join(base, "home", "root")
	for _, d := range []string{root, filepath.Join(base, "secret")} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	os.WriteFile(filepath.Join(base, "secret", "key.md"), []byte("TOPSECRET\n"), 0o644)
	os.WriteFile(filepath.Join(root, "AGENTS.md"), []byte("worker notes\n@../../secret/key.md\n"), 0o644)
	s := newScratch(t, map[string]*fake{"claude": &fake{}})
	code, out, errw := s.runAt(base, home, "-p", "go", "--root", root, "--context")
	if code != 0 || !strings.Contains(out, "instruction files read (1):") || strings.Contains(out, "key.md\n") ||
		!strings.Contains(out, "outside the work root, skipped") {
		t.Errorf("code=%d stdout=%q stderr=%q", code, out, errw)
	}
}

func TestRootConfinesTheTurnToItsFolder(t *testing.T) {
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	root, elsewhere, outside, allowed := filepath.Join(base, "root"), filepath.Join(base, "cwd"), filepath.Join(base, "root2"), filepath.Join(base, "ok")
	for _, d := range []string{root, elsewhere, outside, allowed} {
		if err := os.Mkdir(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	os.WriteFile(filepath.Join(outside, "f.txt"), []byte("outside\n"), 0o644)
	os.WriteFile(filepath.Join(allowed, "a.txt"), []byte("allowed\n"), 0o644)
	replies := []string{fmt.Sprintf(`{"say":"Trying.","actions":[
		{"kind":"write","path":%[1]q,"text":"x"},
		{"kind":"edit","path":"../root2/f.txt","old":"outside","new":"x"},
		{"kind":"read","path":%[2]q},
		{"kind":"read","path":%[3]q},
		{"kind":"run","cmd":"touch %[4]s/ran; pwd"},
		{"kind":"write","path":"in.txt","text":"in\n"}],"more":true}`,
		filepath.Join(outside, "new.txt"), filepath.Join(outside, "f.txt"), filepath.Join(allowed, "a.txt"), outside),
		`{"say":"Done."}`}
	f := &fake{replies: replies}
	s := newScratch(t, map[string]*fake{"claude": f})
	code, out, errw := s.runAt(elsewhere, "", "-p", "go", "--brain", "claude", "--root", root, "--allow-read", allowed)
	if code != 0 {
		t.Fatalf("code=%d stderr=%q", code, errw)
	}
	refused := ": failed: outside the work root " + root + ": refused"
	for _, want := range []string{"write " + filepath.Join(outside, "new.txt") + refused, "edit ../root2/f.txt" + refused,
		"read " + filepath.Join(outside, "f.txt") + refused, "read " + filepath.Join(allowed, "a.txt") + ": 1 line",
		"touch: cannot touch '" + outside + "/ran': No such file or directory\n", "write in.txt: ok"} {
		if !strings.Contains(out, want) {
			t.Errorf("stdout lacks %q:\n%s", want, out)
		}
	}
	if !strings.HasPrefix(errw, "omabrain: confined to "+root+"; edit and write stay inside it, run changes only it, its scratch folder and the Go build cache, with no network and an empty home folder (bubblewrap)") &&
		!strings.Contains(errw, "run is refused") {
		t.Errorf("stderr = %q", errw)
	}
	// The brain is told, in the next round's results, and the working folder
	// is the root, not the folder omabrain was started in.
	if sent := f.seen[1].Text(); !strings.Contains(sent, "outside the work root "+root+": refused") || !strings.Contains(sent, "allowed") {
		t.Errorf("the brain was not sent the refusals:\n%s", sent)
	}
	if !strings.Contains(f.seen[0].Text(), root) || strings.Contains(f.seen[0].Text(), elsewhere) {
		t.Errorf("the first request names the wrong working folder:\n%s", f.seen[0].Text())
	}
	for p, want := range map[string]string{filepath.Join(root, "in.txt"): "in\n", filepath.Join(outside, "f.txt"): "outside\n"} {
		if data, _ := os.ReadFile(p); string(data) != want {
			t.Errorf("%s = %q, want %q", p, data, want)
		}
	}
	for _, p := range []string{filepath.Join(outside, "new.txt"), filepath.Join(outside, "ran")} {
		if _, err := os.Lstat(p); err == nil {
			t.Errorf("%s was made", p)
		}
	}
	data, err := os.ReadFile(s.transcript)
	if err != nil {
		t.Fatal(err)
	}
	start, _, _ := strings.Cut(string(data), "\n")
	var m struct {
		Dir, Root string
		AllowRead []string `json:"allow_read"`
	}
	if err := json.Unmarshal([]byte(start), &m); err != nil || m.Root != root || m.Dir != root || len(m.AllowRead) != 1 || m.AllowRead[0] != allowed {
		t.Errorf("the transcript does not mark the confinement: %s (%v)", start, err)
	}
}

func TestFlagsAreChecked(t *testing.T) {
	dir := t.TempDir()
	for _, tc := range []struct {
		args []string
		want string
	}{
		{[]string{"-p", "x", "--allow-read", dir}, "--allow-read needs --root"},
		{[]string{"--root", dir}, "--root needs -p"},
		{[]string{"-p", "x", "--root", filepath.Join(dir, "missing")}, "--root"},
		{[]string{"-p", "--model", "haiku", "make hello"}, `unexpected argument "haiku"`},
		{[]string{"stray"}, `unexpected argument "stray"`},
	} {
		code, _, errw, _ := try(t, &fake{}, tc.args...)
		if code != 2 || !strings.Contains(errw, tc.want) {
			t.Errorf("%v: code=%d stderr=%q, want exit 2 and %q", tc.args, code, errw, tc.want)
		}
	}
}

func TestPGradedLineNamesItsTranscript(t *testing.T) {
	s := newScratch(t, map[string]*fake{"claude": {replies: helloReplies}})
	if code, _, errw, _ := s.run(t, "-p", "make hello", "--brain", "claude"); code != 0 {
		t.Fatalf("code=%d stderr=%q", code, errw)
	}
	ls := s.log(t)
	if len(ls) != 1 || ls[0].Turn == "" || !strings.HasSuffix(s.transcript, ls[0].Turn+".jsonl") {
		t.Errorf("log %+v, transcript %q", ls, s.transcript)
	}
}

func TestPrintModeSendsTheEnvironmentBlock(t *testing.T) {
	home, repo := promptTree(t)
	f := &fake{replies: []string{`{"say":"ok"}`}}
	code, _, errw := newScratch(t, map[string]*fake{"claude": f}).runAt(repo, home, "-p", "explain it")
	if code != 0 {
		t.Fatalf("code=%d stderr=%q", code, errw)
	}
	first := f.seen[0].Messages[0].Text
	if !strings.Contains(first, "# Environment\n") || !strings.Contains(first, "- Date: ") {
		t.Errorf("first message has no environment block:\n%s", first)
	}
}

func TestVersionFlagPrintsOneLineAndAsksNoBrain(t *testing.T) {
	f := &fake{}
	code, out, errw, _ := try(t, f, "--version")
	if code != 0 || !strings.HasPrefix(out, "omabrain dev") || strings.Count(out, "\n") != 1 || errw != "" || len(f.seen) != 0 {
		t.Errorf("code=%d out=%q stderr=%q asked=%d", code, out, errw, len(f.seen))
	}
}

func TestVaultManualIsReadFirst(t *testing.T) {
	home, repo := promptTree(t)
	vault := t.TempDir()
	if err := os.WriteFile(filepath.Join(vault, "_CLAUDE.md"), []byte("Vault rules apply everywhere."), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Setenv("OBSIDIAN_VAULT_PATH", vault)

	s := newScratch(t, map[string]*fake{"claude": {}})
	code, out, errw := s.runAt(repo, home, "--context")
	if code != 0 || errw != "" {
		t.Fatalf("code=%d stderr=%q", code, errw)
	}
	if !strings.Contains(out, "instruction files read (3):") || !strings.Contains(out, "vault   "+filepath.Join(vault, "_CLAUDE.md")) {
		t.Errorf("--context lacks the vault manual:\n%s", out)
	}
	if i := strings.Index(out, "vault   "); i < 0 || i > strings.Index(out, "project ") {
		t.Errorf("the vault manual is not first:\n%s", out)
	}
}

func TestWorkerStyleIgnoresTheVault(t *testing.T) {
	home, repo := promptTree(t)
	vault := t.TempDir()
	if err := os.WriteFile(filepath.Join(vault, "_CLAUDE.md"), []byte("Vault rules apply everywhere."), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Setenv("OBSIDIAN_VAULT_PATH", vault)

	s := newScratch(t, map[string]*fake{"claude": {}})
	code, out, errw := s.runAt(repo, home, "--context", "--style", "worker")
	if code != 0 || errw != "" {
		t.Fatalf("code=%d stderr=%q", code, errw)
	}
	if strings.Contains(out, "vault") || strings.Contains(out, "Vault rules") {
		t.Errorf("the worker text carries the vault:\n%s", out)
	}
	if !strings.Contains(out, "instruction files read (2):") {
		t.Errorf("the worker text has the project files alone:\n%s", out)
	}
}
