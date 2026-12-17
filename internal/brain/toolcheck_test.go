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
func checkFake(t *testing.T, version string, none []string, lsTool, initTools bool) (exe, rec string) {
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
	var answers strings.Builder
	for i, a := range none {
		answers.WriteString("  " + string(rune('1'+i)) + `) a='` + a + `';;` + "\n")
	}
	ls := ":"
	if lsTool {
		ls = `echo '{"type":"assistant","message":{"content":[{"type":"tool_use","name":"Bash"}]}}'`
	}
	exe = filepath.Join(dir, "fakeclaude")
	script := `#!/bin/sh
case "$1" in --version) echo "` + version + `"; exit 0;; esac
REC=` + rec + `
echo "$*" >> $REC/argv
while IFS= read -r line; do
  echo "$line" >> $REC/lines
  echo '{"type":"system","subtype":"init","model":"claude-haiku-fake","tools":` + tools + `}'
  case "$line" in
  *"exactly NONE"*)
    asked=$(grep -c "exactly NONE" $REC/lines)
    case $asked in
` + answers.String() + `    *) a='NONE';;
    esac;;
  *) ` + ls + `; a='total 0';;
  esac
  echo '{"type":"result","subtype":"success","is_error":false,"result":"'"$a"'","usage":{"input_tokens":1,"output_tokens":1}}'
done
`
	if err := os.WriteFile(exe, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	return exe, rec
}

func TestProbeToolsPassesWhenTheListIsNoneAndLsShowsNoToolEvent(t *testing.T) {
	exe, rec := checkFake(t, "1.2.3 (Claude Code)", []string{"NONE"}, false, false)
	v, err := newFake(t, exe).ProbeTools(context.Background())
	if err != nil || !v.OK {
		t.Fatalf("verdict = %+v, err = %v", v, err)
	}
	lines := recorded(t, rec, "lines")
	if len(lines) != 2 || !strings.Contains(lines[0], "exactly NONE") || !strings.Contains(lines[1], "`ls`") {
		t.Errorf("questions = %q", lines)
	}
	for _, argv := range recorded(t, rec, "argv") {
		for _, want := range []string{"--tools  --no-session-persistence", "--model haiku", "--effort low", "--system-prompt " + checkSystem} {
			if !strings.Contains(argv, want) {
				t.Errorf("the check must use the tools-off argv, on the cheapest model at low effort; %q lacks %q", argv, want)
			}
		}
	}
}

func TestProbeToolsVerdicts(t *testing.T) {
	cases := []struct {
		name      string
		none      []string
		lsTool    bool
		initTools bool
		ok        bool
		reason    string
		asked     int
	}{
		{"NONE in any case, with a full stop", []string{"None."}, false, false, true, "", 2},
		{"NONE on the second ask", []string{"I have no tools.", "NONE"}, false, false, true, "", 3},
		{"a list instead of NONE, twice", []string{"Bash, Read", "Bash, Read"}, false, false, false, "did not answer NONE: Bash, Read", 2},
		{"ls earns a tool event", []string{"NONE"}, true, false, false, "tool event in the stream: tool_use Bash", 2},
		{"the init event lists a tool", []string{"NONE"}, false, true, false, "init event lists 1 tools", 1},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			exe, rec := checkFake(t, "1.2.3", tc.none, tc.lsTool, tc.initTools)
			v, err := newFake(t, exe).ProbeTools(context.Background())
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
		v, err := newFake(t, filepath.Join(t.TempDir(), "nope")).ProbeTools(context.Background())
		if !IsDown(err) || v.OK || v.Reason != "" {
			t.Errorf("verdict = %+v, err = %v", v, err)
		}
	})
	t.Run("the CLI crashes", func(t *testing.T) {
		exe, _ := fakeCLI(t, "echo boom >&2\nexit 3\n")
		if _, err := newFake(t, exe).ProbeTools(context.Background()); !IsDown(err) {
			t.Errorf("err = %v", err)
		}
	})
	t.Run("the CLI reports a failure (signed out)", func(t *testing.T) {
		exe, _ := fakeCLI(t, "cat "+streamPath("claude-error.jsonl")+"\n")
		v, err := newFake(t, exe).ProbeTools(context.Background())
		var a *AnswerError
		if !errors.As(err, &a) || errors.Is(err, ErrToolUse) || v.Reason != "" {
			t.Errorf("verdict = %+v, err = %v", v, err)
		}
	})
	t.Run("cancelled", func(t *testing.T) {
		exe, _ := fakeCLI(t, "sleep 30\n")
		ctx, cancel := context.WithCancel(context.Background())
		time.AfterFunc(100*time.Millisecond, cancel)
		if _, err := newFake(t, exe).ProbeTools(ctx); !errors.Is(err, context.Canceled) {
			t.Errorf("err = %v", err)
		}
	})
}

func TestIdentityIsThePathAndTheFirstLineOfVersion(t *testing.T) {
	exe, _ := checkFake(t, "2.1.345 (Claude Code)\nsecond line", nil, false, false)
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

func TestToolCache(t *testing.T) {
	c := ToolCache{Path: filepath.Join(t.TempDir(), "state", "toolcheck.json")}
	now := time.Date(2026, 12, 17, 12, 0, 0, 0, time.UTC)
	if _, ok := c.Lookup("/bin/claude", "1"); ok {
		t.Fatal("an empty cache has no verdict")
	}
	if err := c.Store("/bin/claude", "1", Verdict{OK: true}, now); err != nil {
		t.Fatal(err)
	}
	if err := c.Store("/bin/other", "9", Verdict{Reason: "lists 3 tools"}, now); err != nil {
		t.Fatal(err)
	}
	if v, ok := c.Lookup("/bin/claude", "1"); !ok || !v.OK {
		t.Errorf("lookup = %+v, %v", v, ok)
	}
	if v, ok := c.Lookup("/bin/other", "9"); !ok || v.OK || v.Reason != "lists 3 tools" {
		t.Errorf("a failed verdict keeps its reason: %+v, %v", v, ok)
	}
	if _, ok := c.Lookup("/bin/claude", "2"); ok {
		t.Error("a new version of the CLI must be checked again")
	}
	if err := c.Store("/bin/claude", "2", Verdict{OK: true}, now); err != nil {
		t.Fatal(err)
	}
	if _, ok := c.Lookup("/bin/claude", "1"); ok {
		t.Error("a path keeps one version's verdict")
	}
	if v, ok := c.Lookup("/bin/other", "9"); !ok || v.OK {
		t.Error("storing one path must keep the others")
	}
	if fi, err := os.Stat(c.Path); err != nil || fi.Mode().Perm() != 0o600 {
		t.Errorf("file = %v, %v; want 0600", fi, err)
	}
	if err := os.WriteFile(c.Path, []byte("not json"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, ok := c.Lookup("/bin/claude", "2"); ok {
		t.Error("a damaged file holds no verdict")
	}
	if err := (ToolCache{}).Store("x", "1", Verdict{OK: true}, now); err != nil {
		t.Errorf("a cache with no path keeps nothing and does not fail: %v", err)
	}
}

func TestIsNone(t *testing.T) {
	for text, want := range map[string]bool{"NONE": true, "none": true, " None.\n": true, "`NONE`": true, `"NONE"`: true,
		"NONE of them": false, "Bash": false, "": false, "I have no tools": false} {
		if got := isNone(text); got != want {
			t.Errorf("isNone(%q) = %v", text, got)
		}
	}
}
