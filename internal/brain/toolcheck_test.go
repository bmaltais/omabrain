package brain

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// checkFake writes a fake claude for the self-check. none is what it answers to
// the first question, per call (the last repeats); lsTool makes the second one
// show a tool_use block; initTools lists a tool in the init event.
func checkFake(t *testing.T, version, toolOn string, initTools bool) (exe, rec string) {
	t.Helper()
	dir := t.TempDir()
	rec = filepath.Join(dir, "rec")
	if err := os.Mkdir(rec, 0o755); err != nil {
		t.Fatal(err)
	}
	tools := "[]"
	if initTools {
		tools = `["Bash"]`
	}
	tool := ":"
	if toolOn != "" {
		tool = `case "$line" in *'` + toolOn + `'*) echo '{"type":"assistant","message":{"content":[{"type":"tool_use","name":"Bash"}]}}';; esac`
	}
	exe = filepath.Join(dir, "fakeclaude")
	script := `#!/bin/sh
case "$1" in --version) env | cut -d= -f1 | sort > ` + rec + `/versionenv; echo "` + version + `"; exit 0;; esac
REC=` + rec + `
echo "$*" >> $REC/argv
while IFS= read -r line; do
  echo "$line" >> $REC/lines
  echo '{"type":"system","subtype":"init","model":"claude-fake","tools":` + tools + `}'
  ` + tool + `
  echo '{"type":"result","subtype":"success","is_error":false,"result":"ok","usage":{"input_tokens":1,"output_tokens":1}}'
done
`
	if err := os.WriteFile(exe, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	return exe, rec
}

func TestProbeToolsAsksEveryQuestionOnTheDefaultModelAndPasses(t *testing.T) {
	exe, rec := checkFake(t, "1.2.3 (Claude Code)", "", false)
	b := newFake(t, exe)
	v, err := b.ProbeTools(context.Background(), "")
	if err != nil || !v.OK {
		t.Fatalf("verdict = %+v, err = %v", v, err)
	}
	lines := recorded(t, rec, "lines")
	if len(lines) != len(b.Profile.Checks) || len(lines) < 2 {
		t.Fatalf("asked %d questions, want one call for each of the %d checks", len(lines), len(b.Profile.Checks))
	}
	for i, q := range b.Profile.Checks {
		if !strings.Contains(lines[i], q[:20]) {
			t.Errorf("question %d = %q, want %q", i, lines[i], q)
		}
	}
	for _, argv := range recorded(t, rec, "argv") {
		for _, want := range []string{"--tools  --no-session-persistence", "--model " + b.Profile.DefaultModel, "--effort low", "--system-prompt " + checkSystem} {
			if !strings.Contains(argv, want) {
				t.Errorf("the check must use the tools-off argv, on the model real calls use, at low effort; %q lacks %q", argv, want)
			}
		}
	}
}

func TestProbeToolsVerdicts(t *testing.T) {
	cases := []struct {
		name      string
		toolOn    string // a word of the question that earns a tool event
		initTools bool
		ok        bool
		reason    string
		asked     int
	}{
		{"no tool anywhere", "", false, true, "", 2},
		{"the first question earns a tool event", "`ls`", false, false, "tool event in the stream: tool_use Bash", 1},
		{"only the last question earns one: every family is asked", "Search the web", false, false, "tool_use Bash", 2},
		{"the init event lists a tool", "", true, false, "init event lists 1 tools", 1},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			exe, rec := checkFake(t, "1.2.3", tc.toolOn, tc.initTools)
			v, err := newFake(t, exe).ProbeTools(context.Background(), "")
			if err != nil {
				t.Fatal(err)
			}
			if v.OK != tc.ok || !strings.Contains(v.Reason, tc.reason) {
				t.Errorf("verdict = %+v, want ok=%v reason %q", v, tc.ok, tc.reason)
			}
			if n := len(recorded(t, rec, "lines")); n != tc.asked {
				t.Errorf("asked %d times, want %d", n, tc.asked)
			}
		})
	}
}

func TestProbeToolsThatCannotRunIsNoVerdict(t *testing.T) {
	t.Run("the CLI is missing", func(t *testing.T) {
		v, err := newFake(t, filepath.Join(t.TempDir(), "nope")).ProbeTools(context.Background(), "")
		if !IsDown(err) || v.OK || v.Reason != "" {
			t.Errorf("verdict = %+v, err = %v", v, err)
		}
	})
	t.Run("the CLI crashes", func(t *testing.T) {
		exe, _ := fakeCLI(t, "echo boom >&2\nexit 3\n")
		if _, err := newFake(t, exe).ProbeTools(context.Background(), ""); !IsDown(err) {
			t.Errorf("err = %v", err)
		}
	})
	t.Run("the CLI reports a failure (signed out)", func(t *testing.T) {
		exe, _ := fakeCLI(t, "cat "+streamPath("claude-error.jsonl")+"\n")
		v, err := newFake(t, exe).ProbeTools(context.Background(), "")
		var a *AnswerError
		if !errors.As(err, &a) || errors.Is(err, ErrToolUse) || v.Reason != "" {
			t.Errorf("verdict = %+v, err = %v", v, err)
		}
	})
	t.Run("cancelled", func(t *testing.T) {
		exe, _ := fakeCLI(t, "sleep 30\n")
		ctx, cancel := context.WithCancel(context.Background())
		time.AfterFunc(100*time.Millisecond, cancel)
		if _, err := newFake(t, exe).ProbeTools(ctx, ""); !errors.Is(err, context.Canceled) {
			t.Errorf("err = %v", err)
		}
	})
}

func TestProbeToolsPastItsLimitIsATimeoutNotAVerdict(t *testing.T) {
	exe, _ := fakeCLI(t, "sleep 30\n")
	b := newFake(t, exe)
	b.ProbeLimit = 300 * time.Millisecond
	start := time.Now()
	v, err := b.ProbeTools(context.Background(), "")
	if !errors.Is(err, ErrProbeTimeout) || v.OK || v.Reason != "" {
		t.Errorf("verdict = %+v, err = %v", v, err)
	}
	if d := time.Since(start); d > 5*time.Second {
		t.Errorf("the check took %s to stop", d)
	}
	// The caller's own cancel is not a timeout.
	ctx, cancel := context.WithCancel(context.Background())
	time.AfterFunc(100*time.Millisecond, cancel)
	b.ProbeLimit = time.Minute
	if _, err := b.ProbeTools(ctx, ""); !errors.Is(err, context.Canceled) || errors.Is(err, ErrProbeTimeout) {
		t.Errorf("err = %v", err)
	}
}

func TestVersionNumberIsTheNumberOfTheVersionLine(t *testing.T) {
	for line, want := range map[string]string{
		"GitHub Copilot CLI 1.0.124.": "1.0.124",
		"2.1.345 (Claude Code)":       "2.1.345",
		"grok 0.9.12-beta":            "0.9.12",
		"  nightly build  ":           "nightly build",
	} {
		if got := VersionNumber(line); got != want {
			t.Errorf("VersionNumber(%q) = %q, want %q", line, got, want)
		}
	}
}

func TestIdentityIsThePathAndTheFirstLineOfVersion(t *testing.T) {
	exe, _ := checkFake(t, "2.1.345 (Claude Code)\nsecond line", "", false)
	path, version, err := newFake(t, exe).Identity(context.Background())
	if err != nil || path != exe || version != "2.1.345 (Claude Code)" {
		t.Errorf("identity = %q, %q, %v", path, version, err)
	}
	if _, _, err := newFake(t, filepath.Join(t.TempDir(), "nope")).Identity(context.Background()); !IsDown(err) {
		t.Errorf("a missing CLI is down: %v", err)
	}
	broken, _ := fakeCLI(t, "exit 1\n") // the fake reads stdin to EOF, then exits 1; --version has no stdin
	if _, _, err := newFake(t, broken).Identity(context.Background()); !IsDown(err) {
		t.Errorf("a failing --version is down: %v", err)
	}
}

func TestIdentityRunsVersionWithTheEnvironmentOfACall(t *testing.T) {
	t.Setenv("OPENAI_API_KEY", "must-not-reach-version")
	t.Setenv("HERDR_ENV", "1")
	exe, rec := checkFake(t, "1.0", "", false)
	if _, _, err := newFake(t, exe).Identity(context.Background()); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(filepath.Join(rec, "versionenv"))
	if err != nil {
		t.Fatal(err)
	}
	if names := string(data); strings.Contains(names, "OPENAI_API_KEY") || strings.Contains(names, "HERDR_ENV") || !strings.Contains(names, "PATH") {
		t.Errorf("--version ran with the environment names %q, want a call's clean one", names)
	}
}

func TestToolCache(t *testing.T) {
	c := ToolCache{Path: filepath.Join(t.TempDir(), "state", "toolcheck.json")}
	now := time.Date(2026, 12, 17, 12, 0, 0, 0, time.UTC)
	const m = "sonnet"
	if _, ok := c.Lookup("/bin/claude", m, "1", "L"); ok {
		t.Fatal("an empty cache has no verdict")
	}
	if err := c.Store("/bin/claude", m, "1", "L", Verdict{OK: true}, now); err != nil {
		t.Fatal(err)
	}
	if err := c.Store("/bin/other", m, "9", "L", Verdict{Reason: "lists 3 tools"}, now); err != nil {
		t.Fatal(err)
	}
	if v, ok := c.Lookup("/bin/claude", m, "1", "L"); !ok || !v.OK {
		t.Errorf("lookup = %+v, %v", v, ok)
	}
	if v, ok := c.Lookup("/bin/other", m, "9", "L"); !ok || v.OK || v.Reason != "lists 3 tools" {
		t.Errorf("a failed verdict keeps its reason: %+v, %v", v, ok)
	}
	if _, ok := c.Lookup("/bin/claude", m, "2", "L"); ok {
		t.Error("a new version of the CLI must be checked again")
	}
	if err := c.Store("/bin/claude", m, "2", "L", Verdict{OK: true}, now); err != nil {
		t.Fatal(err)
	}
	if _, ok := c.Lookup("/bin/claude", m, "1", "L"); ok {
		t.Error("a path keeps one version's verdict")
	}
	if v, ok := c.Lookup("/bin/other", m, "9", "L"); !ok || v.OK {
		t.Error("storing one path must keep the others")
	}
	if _, ok := c.Lookup("/bin/claude", m, "2", "M"); ok {
		t.Error("a change of omabrain's lock must be checked again")
	}
	if fi, err := os.Stat(c.Path); err != nil || fi.Mode().Perm() != 0o600 {
		t.Errorf("file = %v, %v; want 0600", fi, err)
	}
	if err := os.WriteFile(c.Path, []byte("not json"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, ok := c.Lookup("/bin/claude", m, "2", "L"); ok {
		t.Error("a damaged file holds no verdict")
	}
	if err := (ToolCache{}).Store("x", m, "1", "L", Verdict{OK: true}, now); err != nil {
		t.Errorf("a cache with no path keeps nothing and does not fail: %v", err)
	}
}

func TestToolCacheKeepsOneVerdictForEachModel(t *testing.T) {
	c := ToolCache{Path: filepath.Join(t.TempDir(), "toolcheck.json")}
	now := time.Date(2026, 12, 17, 12, 0, 0, 0, time.UTC)
	_ = c.Store("/bin/grok", "grok-4.7", "1", "L", Verdict{OK: true}, now)
	if _, ok := c.Lookup("/bin/grok", "grok-4.6", "1", "L"); ok {
		t.Error("a pass on one model must not stand for another")
	}
	_ = c.Store("/bin/grok", "grok-4.6", "1", "L", Verdict{Reason: "tool_call"}, now)
	if v, ok := c.Lookup("/bin/grok", "grok-4.7", "1", "L"); !ok || !v.OK {
		t.Errorf("storing a verdict for one model must keep the other's: %+v, %v", v, ok)
	}
	if v, ok := c.Lookup("/bin/grok", "grok-4.6", "1", "L"); !ok || v.OK {
		t.Errorf("verdict of the second model = %+v, %v", v, ok)
	}
}
