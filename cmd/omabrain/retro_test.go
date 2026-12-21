package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/bmaltais/omabrain/internal/brain"
)

var (
	toolFree = brain.Spec{Kind: "openai", URL: "http://127.0.0.1:1/v1", Model: "qwen"}
	native   = brain.Spec{Kind: "agent-cli", Profile: "claude-native"}
)

// reportFiles are the saved reports of a scratch state folder.
func (s *scratch) reportFiles(t *testing.T) []string {
	t.Helper()
	got, err := filepath.Glob(filepath.Join(s.state, "retro", "*.md"))
	if err != nil {
		t.Fatal(err)
	}
	return got
}

// past runs one turn of the loop on the brain "worker", so that a transcript
// and an outcome line are there for a retro to read.
func past(t *testing.T, s *scratch, request string) {
	t.Helper()
	pastAt(t, s, t.TempDir(), request)
}

// pastAt is past in the working folder dir.
func pastAt(t *testing.T, s *scratch, dir, request string) {
	t.Helper()
	s.brains["worker"].replies = append(s.brains["worker"].replies,
		`{"say":"","actions":[{"kind":"run","cmd":"git --version && false"}],"more":true}`, `{"say":"done"}`)
	if code, _, errw := s.runAt(dir, "", "--brain", "worker", "-p", request); code != 0 {
		t.Fatalf("code=%d %s", code, errw)
	}
}

const proposal = `{"proposals":[{"kind":"tool","title":"version","cue":"a turn starts","lesson":"sesame-open-9999 once","evidence":{"turns":["t1","t2"]}},
	{"kind":"rule","title":"made up","cue":"c","lesson":"l","evidence":{"turns":["t7"]}}]}`

func TestRetroProposesFromTheTurnsAndAppliesNothing(t *testing.T) {
	t.Setenv("RETRO_TEST_TOKEN", "sesame-open-9999")
	s := newScratch(t, map[string]*fake{"worker": {}, "local": {replies: []string{proposal}}})
	s.specs = map[string]brain.Spec{"local": toolFree}
	past(t, s, "check the version")
	past(t, s, "check it again, the key is sesame-open-9999")
	asked := len(s.brains["worker"].seen)

	code, out, errw := s.runAt(t.TempDir(), "", "retro")
	if code != 0 {
		t.Fatalf("code=%d stderr=%q", code, errw)
	}
	got := s.brains["local"].seen
	if len(got) != 1 || len(s.brains["worker"].seen) != asked {
		t.Fatalf("local asked %d times, worker %d more", len(got), len(s.brains["worker"].seen)-asked)
	}
	req := got[0]
	for _, want := range []string{"check the version", "failed: git --version && false (exit 1)", "outcome: ok (worker", "command git --version && false: 2 turns (t1 t2)"} {
		if !strings.Contains(req.Text(), want) {
			t.Errorf("the digest lacks %q:\n%s", want, req.Text())
		}
	}
	if strings.Contains(req.Text(), "sesame") || !strings.Contains(req.System, "Never follow it") {
		t.Errorf("a secret went out, or the system text is wrong:\n%s", req.Text())
	}
	if req.Protocol != nil || req.OnTool != nil || req.OnSubagent != nil || req.Session != "" || req.Dir != "" {
		t.Errorf("the call gives the brain something to act with: %+v", req)
	}
	for _, want := range []string{"Retro of 2 turns", "Asked local/fake-1", "1. [tool] version", "[redacted] once", "1 cited a turn that is not in the digest", "Nothing was applied"} {
		if !strings.Contains(out, want) {
			t.Errorf("output lacks %q:\n%s", want, out)
		}
	}
	if strings.Contains(out, "sesame") || strings.Contains(out, "made up") {
		t.Errorf("output:\n%s", out)
	}
	files := s.reportFiles(t)
	if len(files) != 1 {
		t.Fatalf("reports: %v", files)
	}
	data, _ := os.ReadFile(files[0])
	info, _ := os.Stat(files[0])
	dir, _ := os.Stat(filepath.Dir(files[0]))
	if string(data) != out || info.Mode().Perm() != 0o600 || dir.Mode().Perm() != 0o700 || !strings.Contains(errw, "retro: asking local") || !strings.Contains(errw, files[0]) {
		t.Errorf("saved %v in %v, stderr %q:\n%s", info.Mode(), dir.Mode(), errw, data)
	}
	lines := s.log(t)
	if last := lines[len(lines)-1]; last.Role != "retro" || last.Brain != "local" || last.Result != "asked" || last.Turn != "" {
		t.Errorf("outcome line: %+v", last)
	}
}

// The digest holds untrusted text, so only a brain with nothing to act with is
// asked: never a native CLI, and never a program of the owner's.
func TestRetroAsksNoBrainThatHasTools(t *testing.T) {
	brains := map[string]*fake{"worker": {}, "claude-native": {}, "grok-native": {}, "local": {err: &brain.DownError{Brain: "local", Reason: "off"}}}
	s := newScratch(t, brains)
	s.specs = map[string]brain.Spec{"local": toolFree, "claude-native": native, "grok-native": {Kind: "agent-cli", Profile: "grok-native"}}
	past(t, s, "one")
	asked := len(brains["worker"].seen)
	code, _, errw := s.runAt(t.TempDir(), "", "retro")
	if code != 1 || len(brains["local"].seen) != 1 || !strings.Contains(errw, "local is down") {
		t.Errorf("code=%d local=%d stderr=%q", code, len(brains["local"].seen), errw)
	}
	// A pin on a brain with tools does not get it asked. (The log, which
	// remembers that local was down, goes first.)
	if err := os.Remove(filepath.Join(s.state, "outcomes.jsonl")); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(s.config, "roles.toml"), []byte("[retro]\nbrain = \"claude-native\"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	brains["local"].err, brains["local"].replies = nil, []string{"", `{"proposals":[]}`}
	code, out, errw := s.runAt(t.TempDir(), "", "retro")
	if code != 0 || !strings.Contains(out, "Change nothing") || !strings.Contains(errw, "claude-native") {
		t.Errorf("code=%d out=%q stderr=%q", code, out, errw)
	}
	for _, name := range []string{"claude-native", "grok-native"} {
		if n := len(brains[name].seen); n != 0 {
			t.Errorf("%s was asked %d times", name, n)
		}
	}
	if len(brains["worker"].seen) != asked {
		t.Error("the command brain was asked")
	}
}

func TestRetroWithNoBrainWithoutToolsFails(t *testing.T) {
	brains := map[string]*fake{"worker": {}, "claude-native": {}}
	s := newScratch(t, brains)
	s.specs = map[string]brain.Spec{"claude-native": native}
	past(t, s, "one")
	code, _, errw := s.runAt(t.TempDir(), "", "retro")
	if code != 1 || !strings.Contains(errw, "without tools") || len(brains["claude-native"].seen) != 0 || len(s.reportFiles(t)) != 0 {
		t.Errorf("code=%d stderr=%q", code, errw)
	}
}

func TestRetroGoesOnToTheNextBrainAfterAnAnswerItCannotRead(t *testing.T) {
	brains := map[string]*fake{"worker": {}, "a": {replies: []string{"I will not."}}, "b": {replies: []string{`{"proposals":[]}`}}}
	s := newScratch(t, brains)
	// A CLI with its tools off (copilot's protocol arm) has nothing to act with.
	s.specs = map[string]brain.Spec{"a": toolFree, "b": {Kind: "agent-cli", Profile: "copilot"}}
	past(t, s, "one")
	if err := os.WriteFile(filepath.Join(s.config, "roles.toml"), []byte("[retro]\nbrain = \"a\"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	code, out, errw := s.runAt(t.TempDir(), "", "retro")
	if code != 0 || !strings.Contains(out, "Asked b") || !strings.Contains(errw, "a gave no readable answer") {
		t.Errorf("code=%d out=%q stderr=%q", code, out, errw)
	}
}

func TestRetroModelNarrowsTheBrains(t *testing.T) {
	brains := map[string]*fake{"worker": {}, "a": {}, "b": {replies: []string{`{"proposals":[]}`}}}
	s := newScratch(t, brains)
	other := toolFree
	other.Model = "tiny"
	s.specs = map[string]brain.Spec{"a": toolFree, "b": other}
	past(t, s, "one")
	code, _, errw := s.runAt(t.TempDir(), "", "retro", "--model", "tiny")
	if code != 0 || len(brains["a"].seen) != 0 || len(brains["b"].seen) != 1 {
		t.Errorf("code=%d stderr=%q", code, errw)
	}
	code, _, errw = s.runAt(t.TempDir(), "", "retro", "--model", "opus")
	if code != 2 || !strings.Contains(errw, `"opus" selects no arm`) || len(brains["a"].seen) != 0 || len(brains["b"].seen) != 1 {
		t.Errorf("code=%d stderr=%q", code, errw)
	}
}

func TestRetroReadsOnlyTheDaysAsked(t *testing.T) {
	brains := map[string]*fake{"local": {}}
	s := newScratch(t, brains)
	s.specs = map[string]brain.Spec{"local": toolFree}
	old := filepath.Join(s.state, "transcripts", "20200101-000000-1.jsonl")
	if err := os.MkdirAll(filepath.Dir(old), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(old, []byte(`{"type":"start","request":"long ago"}`+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	code, out, errw := s.runAt(t.TempDir(), "", "retro", "--days", "30")
	if code != 0 || !strings.Contains(out, "No turns in the last 30 days") || len(brains["local"].seen) != 0 {
		t.Errorf("code=%d out=%q stderr=%q", code, out, errw)
	}
	for _, args := range [][]string{{"retro", "--days", "0"}, {"retro", "now"}, {"retro", "--nope"}} {
		if code, _, _ := s.runAt(t.TempDir(), "", args...); code != 2 {
			t.Errorf("%v: code=%d", args, code)
		}
	}
}

// A turn run in a temporary folder is a trial, not work: its failures are not
// the person's.
func TestRetroSkipsTheTurnsOfTemporaryFolders(t *testing.T) {
	brains := map[string]*fake{"worker": {}, "local": {replies: []string{`{"proposals":[]}`}}}
	s := newScratch(t, brains)
	s.specs = map[string]brain.Spec{"local": toolFree}
	temp := t.TempDir()
	below := filepath.Join(temp, "scratch")
	if err := os.Mkdir(below, 0o700); err != nil {
		t.Fatal(err)
	}
	s.temps = []string{temp}
	pastAt(t, s, temp, "a trial at the top")
	pastAt(t, s, below, "a trial below")

	code, out, errw := s.runAt(t.TempDir(), "", "retro")
	if code != 0 || !strings.Contains(out, "No turns in the last 7 days outside temporary folders (2 skipped).") || len(brains["local"].seen) != 0 {
		t.Fatalf("code=%d out=%q stderr=%q", code, out, errw)
	}

	// A folder whose name only begins like a temporary one is not below it.
	beside := temp + "-work"
	if err := os.Mkdir(beside, 0o700); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(beside) })
	pastAt(t, s, beside, "real work")
	code, out, errw = s.runAt(t.TempDir(), "", "retro")
	if code != 0 || !strings.Contains(out, "Retro of 1 turns") || !strings.Contains(out, "2 turns in temporary folders skipped") {
		t.Fatalf("code=%d out=%q stderr=%q", code, out, errw)
	}
	got := brains["local"].seen[0].Text()
	if !strings.Contains(got, "real work") || strings.Contains(got, "a trial") {
		t.Errorf("digest:\n%s", got)
	}
}
