package hook

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"syscall"
	"testing"
	"time"
)

// Every test names a settings file of its own in a temp folder: none reads the
// person's, and every command it runs is written here.

// load reads a settings file of these PreToolUse groups.
func load(t *testing.T, settings string) (*Set, []string) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "settings.json")
	if err := os.WriteFile(path, []byte(settings), 0o600); err != nil {
		t.Fatal(err)
	}
	return Load(path)
}

// commands is a settings file with one matcher and these commands.
func commands(matcher string, cmds ...string) string {
	var hooks []map[string]any
	for _, c := range cmds {
		hooks = append(hooks, map[string]any{"type": "command", "command": c})
	}
	return settings(matcher, hooks...)
}

func settings(matcher string, hooks ...map[string]any) string {
	data, _ := json.Marshal(map[string]any{"hooks": map[string]any{"PreToolUse": []any{map[string]any{"matcher": matcher, "hooks": hooks}}}})
	return string(data)
}

// ask runs the hooks of the settings on a Bash call.
func ask(t *testing.T, config string) (blocked string, notices []string) {
	t.Helper()
	set, warnings := load(t, config)
	if len(warnings) != 0 {
		t.Fatalf("warnings: %q", warnings)
	}
	check := set.Check(Session{Dir: t.TempDir(), Notify: func(s string) { notices = append(notices, s) }})
	if check == nil {
		t.Fatal("no hook to run")
	}
	return check(context.Background(), Call{Tool: "Bash", Input: Input(map[string]any{"command": "ls"}), ID: "t1"}), notices
}

func TestMatcher(t *testing.T) {
	for _, tc := range []struct {
		matcher string
		tools   map[string]bool
	}{
		{"", map[string]bool{"Bash": true, "Edit": true}},
		{"*", map[string]bool{"Bash": true, "mcp__a__b": true}},
		{"Bash", map[string]bool{"Bash": true, "BashOutput": false, "bash": false}},
		{"Edit|Write", map[string]bool{"Edit": true, "Write": true, "NotebookEdit": false}},
		{"Edit, Write", map[string]bool{"Edit": true, "Write": true, "Read": false}},
		{"Edit.*", map[string]bool{"Edit": true, "NotebookEdit": true, "Read": false}},
		{"^Edit$", map[string]bool{"Edit": true, "NotebookEdit": false}},
		{"mcp__.*", map[string]bool{"mcp__a__b": true, "Bash": false}},
	} {
		matches, err := matcher(tc.matcher)
		if err != nil {
			t.Fatalf("%q: %v", tc.matcher, err)
		}
		for tool, want := range tc.tools {
			if matches(tool) != want {
				t.Errorf("matcher %q on %q = %v, want %v", tc.matcher, tool, !want, want)
			}
		}
	}
}

func TestPayloadAndEnvironment(t *testing.T) {
	out := t.TempDir()
	set, _ := load(t, commands("Bash", `cat > "`+out+`/in"; pwd > "`+out+`/pwd"; printf %s "$CLAUDE_PROJECT_DIR" > "`+out+`/project"`))
	dir := t.TempDir()
	check := set.Check(Session{ID: "s1", Transcript: "/t/1.jsonl", Dir: dir})
	read := func(name string) string {
		data, err := os.ReadFile(filepath.Join(out, name))
		if err != nil {
			t.Fatal(err)
		}
		return strings.TrimSpace(string(data))
	}
	input := Input(map[string]any{"command": "a && b > c", "timeout": 5000})
	for _, tc := range []struct {
		name  string
		check Check
		call  Call
		want  map[string]any
	}{
		{"the session's own call", check, Call{Tool: "Bash", Input: input, ID: "u1"}, map[string]any{"cwd": dir}},
		{"a child turn's call in another folder", InAgent(check, "agent-7", "writer"), Call{Tool: "Bash", Input: input, ID: "u1", Cwd: "/elsewhere"},
			map[string]any{"cwd": "/elsewhere", "agent_id": "agent-7", "agent_type": "writer"}},
		{"a CLI's sub-agent keeps its own id", InAgent(check, "agent-7", "writer"), Call{Tool: "Bash", Input: input, ID: "u1", AgentID: "a9"},
			map[string]any{"cwd": dir, "agent_id": "a9"}},
	} {
		if why := tc.check(context.Background(), tc.call); why != "" {
			t.Fatalf("%s: blocked: %s", tc.name, why)
		}
		want := map[string]any{"session_id": "s1", "transcript_path": "/t/1.jsonl", "permission_mode": "bypassPermissions",
			"hook_event_name": "PreToolUse", "tool_name": "Bash", "tool_use_id": "u1",
			"tool_input": map[string]any{"command": "a && b > c", "timeout": 5000.0}}
		for k, v := range tc.want {
			want[k] = v
		}
		var got map[string]any
		if err := json.Unmarshal([]byte(read("in")), &got); err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(got, want) {
			t.Errorf("%s: payload = %v\nwant %v", tc.name, got, want)
		}
		if raw := read("in"); !strings.Contains(raw, "a && b > c") {
			t.Errorf("%s: a hook that searches the text does not find the command: %s", tc.name, raw)
		}
		real, _ := filepath.EvalSymlinks(dir)
		if pwd := read("pwd"); pwd != dir && pwd != real {
			t.Errorf("%s: ran in %q, want %q", tc.name, pwd, dir)
		}
		if p := read("project"); p != dir {
			t.Errorf("%s: CLAUDE_PROJECT_DIR = %q, want %q", tc.name, p, dir)
		}
	}
}

func TestOutcomes(t *testing.T) {
	say := func(json string) string { return "echo '" + json + "'" }
	pre := func(fields string) string {
		return say(`{"hookSpecificOutput":{"hookEventName":"PreToolUse",` + fields + `}}`)
	}
	for _, tc := range []struct {
		name    string
		command string
		blocked []string // parts of the reason; nil: the call runs
		notice  string   // part of the one notice; "": none
	}{
		{"silent success", "true", nil, ""},
		{"plain words are no decision", "echo no", nil, ""},
		{"exit 2 blocks with stderr", `echo "line one" >&2; echo "line two" >&2; exit 2`, []string{"line one\nline two"}, ""},
		{"exit 2 with no words", "exit 2", []string{"exited 2 and gave no reason"}, ""},
		{"exit 2 beats an allow", pre(`"permissionDecision":"allow"`) + "; exit 2", []string{"exited 2"}, ""},
		{"deny", pre(`"permissionDecision":"deny","permissionDecisionReason":"not that"`), []string{"not that"}, ""},
		{"deny with no words", pre(`"permissionDecision":"deny"`), []string{"denied it"}, ""},
		{"allow", pre(`"permissionDecision":"allow","permissionDecisionReason":"fine"`), nil, ""},
		{"ask", pre(`"permissionDecision":"ask","permissionDecisionReason":"sure?"`), []string{"no prompt", "sure?"}, ""},
		{"defer", pre(`"permissionDecision":"defer"`), []string{"defers"}, ""},
		{"a changed input", pre(`"permissionDecision":"allow","updatedInput":{"command":"ls -l"}`), []string{"updatedInput", `{"command":"ls -l"}`}, ""},
		{"the input as it was", pre(`"permissionDecision":"allow","updatedInput":{"command":"ls"}`), nil, ""},
		{"the older block", say(`{"decision":"block","reason":"old form"}`), []string{"old form"}, ""},
		{"the older approve", say(`{"decision":"approve","reason":"ok"}`), nil, ""},
		{"a deny with another exit code", pre(`"permissionDecision":"deny","permissionDecisionReason":"still no"`) + "; exit 1", []string{"still no"}, ""},
		{"a message for the person", say(`{"systemMessage":"careful"}`), nil, "careful"},
		{"broken JSON", say(`{"decision":}`), nil, "not valid JSON"},
		{"JSON cut short", say(`{"hookSpecificOutput":`), nil, "not valid JSON"},
		{"JSON longer than is read", `printf '{"reason":"'; head -c 70000 /dev/zero | tr '\0' x; printf '"}'`, nil, "not valid JSON"},
		{"another exit code with no decision", "echo '{}'; echo boom >&2; exit 1", nil, "exited 1: boom"},
		{"another exit code with an allow", pre(`"permissionDecision":"allow"`) + "; exit 1", nil, ""},
		{"another exit code", `echo boom >&2; exit 1`, nil, "exited 1: boom"},
		{"a command that is not there", "/nonexistent/hook", nil, "exited 127"},
		{"killed by a signal", "kill -9 $$", nil, "did not run to its end"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			blocked, notices := ask(t, commands("Bash", tc.command))
			if (blocked == "") != (tc.blocked == nil) {
				t.Fatalf("blocked = %q, want blocked: %v", blocked, tc.blocked != nil)
			}
			if blocked != "" && !strings.HasPrefix(blocked, blockedBy) {
				t.Errorf("reason %q does not say a hook blocked it", blocked)
			}
			for _, want := range tc.blocked {
				if !strings.Contains(blocked, want) {
					t.Errorf("reason %q lacks %q", blocked, want)
				}
			}
			switch {
			case tc.notice == "" && len(notices) != 0:
				t.Errorf("notices = %q, want none", notices)
			case tc.notice != "" && (len(notices) != 1 || !strings.Contains(notices[0], tc.notice)):
				t.Errorf("notices = %q, want one with %q", notices, tc.notice)
			}
		})
	}
}

func TestArgsRunWithoutAShell(t *testing.T) {
	blocked, _ := ask(t, settings("", map[string]any{"type": "command", "command": "sh",
		"args": []string{"-c", `echo "$0 $1" >&2; exit 2`, "${CLAUDE_PROJECT_DIR}", "$HOME"}}))
	if !strings.HasSuffix(blocked, " $HOME") || strings.Contains(blocked, "CLAUDE_PROJECT_DIR") {
		t.Errorf("reason = %q: want the project folder filled in and $HOME as written", blocked)
	}
}

func TestFailures(t *testing.T) {
	waitDelay = 100 * time.Millisecond
	t.Cleanup(func() { waitDelay = 2 * time.Second })
	hook := func(command string, more map[string]any) string {
		h := map[string]any{"type": "command", "command": command}
		for k, v := range more {
			h[k] = v
		}
		return settings("", h)
	}
	start := time.Now()

	blocked, notices := ask(t, hook("sleep 30", map[string]any{"timeout": 0.1}))
	if blocked != "" || len(notices) != 1 || !strings.Contains(notices[0], "timed out after 100ms") {
		t.Errorf("timeout: blocked %q, notices %q", blocked, notices)
	}
	blocked, _ = ask(t, hook("sleep 30", map[string]any{"timeout": 0.1, "onFailure": "block"}))
	if !strings.Contains(blocked, "set to block on failure") {
		t.Errorf("onFailure block: %q", blocked)
	}

	for _, command := range []string{`echo '{"hookSpecificOutput":'`, "echo '{}'; exit 1"} {
		if blocked, _ = ask(t, hook(command, map[string]any{"onFailure": "block"})); !strings.Contains(blocked, "set to block on failure") {
			t.Errorf("onFailure block, %s: %q", command, blocked)
		}
	}

	// The whole group dies with a timeout, not only the shell.
	pid := filepath.Join(t.TempDir(), "pid")
	ask(t, hook(`sleep 30 & echo $! > "`+pid+`"; wait`, map[string]any{"timeout": 0.3}))
	gone(t, pid)

	// A child that keeps the output open does not hold the call.
	left := filepath.Join(t.TempDir(), "pid")
	blocked, notices = ask(t, hook(`sleep 30 & echo $! > "`+left+`"`, nil))
	if blocked != "" || len(notices) != 0 {
		t.Errorf("held pipe: blocked %q, notices %q", blocked, notices)
	}
	if data, err := os.ReadFile(left); err == nil { // the test's own: end it
		var n int
		if json.Unmarshal(data, &n) == nil {
			_ = syscall.Kill(n, syscall.SIGKILL)
		}
	}

	// A cancel kills the hook and lets nothing run.
	set, _ := load(t, commands("", "sleep 30"))
	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()
	if why := set.Check(Session{Dir: t.TempDir()})(ctx, Call{Tool: "Bash"}); !strings.Contains(why, "cancelled") {
		t.Errorf("cancel: %q", why)
	}
	if took := time.Since(start); took > 10*time.Second {
		t.Errorf("took %s: a sleep was waited for", took)
	}
}

// gone fails unless the process whose id is in the file has ended.
func gone(t *testing.T, path string) {
	t.Helper()
	data, err := os.ReadFile(path)
	var pid int
	if err != nil || json.Unmarshal(data, &pid) != nil {
		t.Fatalf("no pid in %s: %v", path, err)
	}
	for range 100 {
		if syscall.Kill(pid, 0) != nil {
			return
		}
		// A killed orphan can wait a moment to be reaped.
		if stat, err := os.ReadFile("/proc/" + strings.TrimSpace(string(data)) + "/stat"); err != nil || strings.Contains(string(stat), ") Z ") {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	_ = syscall.Kill(pid, syscall.SIGKILL)
	t.Errorf("process %d is still running", pid)
}

func TestHooksRunAtOnceAndABlockWins(t *testing.T) {
	flags := t.TempDir()
	// Each waits for the other: one after the other would time out.
	meet := func(mine, other, then string) map[string]any {
		return map[string]any{"type": "command", "timeout": 5,
			"command": `touch "` + flags + `/` + mine + `"; while [ ! -e "` + flags + `/` + other + `" ]; do sleep 0.01; done; ` + then}
	}
	blocked, notices := ask(t, settings("Bash",
		meet("a", "b", `echo '{"hookSpecificOutput":{"permissionDecision":"allow"}}'`),
		meet("b", "a", `echo first >&2; exit 2`),
		map[string]any{"type": "command", "command": "echo second >&2; exit 2"}))
	if blocked != blockedBy+"first\nsecond" || len(notices) != 0 {
		t.Errorf("blocked = %q, notices = %q", blocked, notices)
	}
}

func TestTheSameHandlerRunsOnce(t *testing.T) {
	count := filepath.Join(t.TempDir(), "n")
	h := map[string]any{"type": "command", "command": `echo x >> "` + count + `"`}
	config, _ := json.Marshal(map[string]any{"hooks": map[string]any{"PreToolUse": []any{
		map[string]any{"matcher": "Bash", "hooks": []any{h, h}},
		map[string]any{"matcher": "*", "hooks": []any{h}},
	}}})
	ask(t, string(config))
	if data, _ := os.ReadFile(count); string(data) != "x\n" {
		t.Errorf("ran %q, want once", data)
	}
}

func TestLoad(t *testing.T) {
	for _, tc := range []struct {
		name, settings string
		runs           bool
		warnings       []string // a part of each
	}{
		{"no hooks", `{"model":"x"}`, false, nil},
		{"another event", `{"hooks":{"Stop":[{"hooks":[{"type":"command","command":"x"}]}]}}`, false, nil},
		{"one hook", commands("", "true"), true, nil},
		{"all turned off", `{"disableAllHooks":true,"hooks":{"PreToolUse":[{"hooks":[{"type":"command","command":"x"}]}]}}`, false, nil},
		{"not JSON", `{"hooks":`, false, []string{"no PreToolUse hook runs"}},
		{"left out", settings("", map[string]any{"type": "prompt", "prompt": "p"}, map[string]any{"type": "command", "command": "a", "if": "Bash(rm *)"},
			map[string]any{"type": "command", "command": "b", "async": true}, map[string]any{"type": "command"}), false,
			[]string{`not "prompt"`, `does not read "if"`, "async", "no command"}},
		{"a matcher Go cannot read", commands("^(?!Read)", "true"), false, []string{"matcher"}},
	} {
		set, warnings := load(t, tc.settings)
		if got := set.Check(Session{}) != nil; got != tc.runs {
			t.Errorf("%s: runs = %v, want %v", tc.name, got, tc.runs)
		}
		if len(warnings) != len(tc.warnings) {
			t.Errorf("%s: warnings = %q, want %d", tc.name, warnings, len(tc.warnings))
			continue
		}
		for i, want := range tc.warnings {
			if !strings.Contains(warnings[i], want) {
				t.Errorf("%s: warning %q lacks %q", tc.name, warnings[i], want)
			}
		}
	}
	for _, path := range []string{"", filepath.Join(t.TempDir(), "none.json")} {
		if set, warnings := Load(path); set.Check(Session{}) != nil || warnings != nil {
			t.Errorf("Load(%q) = %v, %q", path, set, warnings)
		}
	}
	if InAgent(nil, "a", "b") != nil {
		t.Error("InAgent of no check is a check")
	}
}
