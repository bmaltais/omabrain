package main

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// A stream shaped like the recorded copilot streams: two turns, one shell call,
// 0.0126 credit.
const nativeStream = `{"type":"session.start","data":{"selectedModel":"gpt-6-luna"}}
{"type":"assistant.turn_start","data":{}}
{"type":"assistant.message","data":{"content":"","model":"gpt-6-luna","outputTokens":40,"toolRequests":[{"name":"shell"}]}}
{"type":"tool.execution_start","data":{"toolName":"shell"}}
{"type":"tool.execution_complete","data":{}}
{"type":"assistant.turn_start","data":{}}
{"type":"assistant.message","data":{"content":"done","model":"gpt-6-luna","outputTokens":12}}
{"type":"session.usage_checkpoint","data":{"totalNanoAiu":12600000}}
not an event
{"type":"result","exitCode":0}
`

func TestParseNativeCountsTurnsToolCallsAndCredits(t *testing.T) {
	t.Parallel()
	got := ParseNative([]byte(nativeStream))
	want := NativeResult{Turns: 2, ToolCalls: 1, TokensOut: 52, Credits: 0.0126, Model: "gpt-6-luna", Answer: "done", Ended: true}
	if got != want {
		t.Fatalf("got %+v, want %+v", got, want)
	}
	if got.Failure() != "" {
		t.Errorf("a finished session failed: %s", got.Failure())
	}
}

func TestNativeFailureNamesAMissingResultAndAnExitCode(t *testing.T) {
	t.Parallel()
	if f := ParseNative([]byte(`{"type":"assistant.turn_start","data":{}}`)).Failure(); !strings.Contains(f, "no result") {
		t.Errorf("%q", f)
	}
	if f := ParseNative([]byte(`{"type":"result","exitCode":1}`)).Failure(); !strings.Contains(f, "code 1") {
		t.Errorf("%q", f)
	}
}

func TestNativeArgvAllowsToolsButNoExtraFolderOrPath(t *testing.T) {
	t.Parallel()
	argv := nativeArgv("do the task", "gpt-6-luna", "low", "/x/usage.json")
	for _, want := range []string{"--allow-all-tools", "--no-ask-user", "--no-color", "--trust-folder", "--stream", "--disable-builtin-mcps", "--deny-tool=shell(git push)"} {
		if !slices.Contains(argv, want) {
			t.Errorf("missing %s in %v", want, argv)
		}
	}
	for _, bad := range []string{"--add-dir", "--allow-all", "--allow-all-paths", "--yolo", "--allow-all-urls"} {
		if slices.Contains(argv, bad) {
			t.Errorf("%s widens the session: %v", bad, argv)
		}
	}
	for i, pair := range [][2]string{{"-p", "do the task"}, {"--model", "gpt-6-luna"}, {"--reasoning-effort", "low"}, {"--output-format", "json"}, {"--usage-output-file", "/x/usage.json"}} {
		j := slices.Index(argv, pair[0])
		if j < 0 || argv[j+1] != pair[1] {
			t.Errorf("%d: %s %s not in %v", i, pair[0], pair[1], argv)
		}
	}
	if slices.Contains(nativeArgv("x", "", "", ""), "--model") {
		t.Error("no model asked, none sent")
	}
}

func TestNativeEnvKeepsCLIStateInTheRunAndDropsTheScreen(t *testing.T) {
	t.Parallel()
	env := nativeEnv([]string{"PATH=/bin", "HOME=/h", "DISPLAY=:0", "WAYLAND_DISPLAY=w", "XAUTHORITY=/x", "GIT_DIR=/d", "COPILOT_HOME=/real", "XDG_CONFIG_HOME=/real"}, "/run")
	if !slices.Equal(env, []string{"PATH=/bin", "HOME=/h", "COPILOT_HOME=/run/copilot-home", "XDG_CONFIG_HOME=/run/xdg-config", "COPILOT_AUTO_UPDATE=false"}) {
		t.Errorf("%v", env)
	}
}

// fakeCopilot stands in for the CLI: it records its arguments and the variables
// that matter, applies the reference patch of the task named in the prompt when
// the prompt holds SOLVE, and answers in the CLI's JSONL.
const fakeCopilot = `#!/bin/sh
echo "$@" >> "@LOG@"
echo "HOME=$COPILOT_HOME DISPLAY=$DISPLAY PWD=$PWD" >> "@LOG@"
case "$2" in
*SOLVE*)
	task=$(printf '%s' "$2" | sed -n 's/.*TASK=\([a-z0-9]*\).*/\1/p')
	git apply "@TASKS@/$task/reference.patch"
	;;
esac
cat <<'EOF2'
@STREAM@
EOF2
`

func TestNativeRunIsGradedAsAnOmabrainRunIs(t *testing.T) {
	t.Setenv("DISPLAY", ":99")
	repo, bin, results := fixture(t, []fixtureTask{{"a3", 3, true, false}, {"b3", 3, false, false}})
	dir := filepath.Dir(bin)
	exe := filepath.Join(dir, "copilot-fake")
	log := filepath.Join(dir, "native.log")
	if err := os.WriteFile(exe, script(fakeCopilot, map[string]string{"LOG": log, "TASKS": filepath.Join(repo, "bench/tasks"), "STREAM": strings.TrimSpace(nativeStream)}), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := runT([]string{"--native", exe, "--model", "gpt-6-luna", "--repo", repo, "--results", results, "--levels", "3", "--runs", "1", "--label", "nat"}); err != nil {
		t.Fatal(err)
	}
	rs := readBatch(t, results, "nat")
	if len(rs) != 2 {
		t.Fatalf("%d runs", len(rs))
	}
	for _, r := range rs {
		wantPass := r.Task == "a3"
		if r.Pass() != wantPass || r.Brain != NativeBrain || r.Style != NativeStyle || r.Model != "gpt-6-luna" {
			t.Errorf("%+v", r)
		}
		if r.Rounds != 2 || r.ToolCalls != 1 || r.Stop != "done" || r.Error != "" || r.CostUSD != 0.000126 {
			t.Errorf("%s: process measures %+v", r.ID, r)
		}
		if _, err := os.Stat(filepath.Join(results, "nat", r.ID, "stdout.json")); err != nil {
			t.Error(err)
		}
	}
	got, _ := os.ReadFile(log)
	if !strings.Contains(string(got), "--allow-all-tools") || strings.Contains(string(got), "DISPLAY=:99") || !strings.Contains(string(got), "/copilot-home") {
		t.Errorf("the CLI was called as:\n%s", got)
	}
}
