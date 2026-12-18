package main

// The native arm of the bench: the Copilot CLI run in its own harness, tools on,
// in the task's clone, graded exactly as an omabrain run is. It answers one
// question (workbench omabrain/native-bench.md): does a model do clearly better
// in the harness it was trained on than behind omabrain's JSON action protocol?

import (
	"bufio"
	"bytes"
	"encoding/json"
	"fmt"
	"path/filepath"
	"strings"
)

// NativeBrain is the brain name a native run is recorded under.
const NativeBrain = "copilot-native"

// NativeStyle is the style a native run is recorded under: the request as typed,
// with no omabrain system text.
const NativeStyle = "native"

// MaxNativeCredits stops a runaway native session (one credit is one US cent).
const MaxNativeCredits = 200

// nativeArgv is the Copilot CLI's argv for one task: a non-interactive prompt in
// the working folder with the tools allowed, so the model edits, runs and commits
// as it was trained to. Paths stay verified (no --allow-all-paths) and no folder
// is added. `git push` is denied; the built-in GitHub MCP server is off (the task
// is local). usage is where the CLI writes its final usage statistics.
func nativeArgv(request, model, effort, usage string) []string {
	argv := []string{"-p", request, "--allow-all-tools", "--deny-tool=shell(git push)", "--disable-builtin-mcps", "--no-ask-user",
		"--no-color", "--no-auto-update", "--trust-folder", "--output-format", "json", "--stream", "off",
		"--max-ai-credits", fmt.Sprint(MaxNativeCredits)}
	if model != "" {
		argv = append(argv, "--model", model)
	}
	if effort != "" {
		argv = append(argv, "--reasoning-effort", effort)
	}
	if usage != "" {
		argv = append(argv, "--usage-output-file", usage)
	}
	return argv
}

// nativeEnv is the environment of a native run: the owner's, less what points a
// program at the screen or at another git repository, with the CLI's own state
// (sessions, logs, config) in the run's folder so that nothing is written to
// ~/.copilot. The login is the keyring's (HOME), as for omabrain's copilot brain.
func nativeEnv(environ []string, runDir string) []string {
	var out []string
	for _, kv := range environ {
		k, _, _ := strings.Cut(kv, "=")
		if k == "DISPLAY" || k == "WAYLAND_DISPLAY" || k == "XAUTHORITY" || strings.HasPrefix(k, "GIT_") || k == "COPILOT_HOME" || k == "XDG_CONFIG_HOME" || k == "COPILOT_AUTO_UPDATE" {
			continue
		}
		out = append(out, kv)
	}
	return append(out, "COPILOT_HOME="+filepath.Join(runDir, "copilot-home"), "XDG_CONFIG_HOME="+filepath.Join(runDir, "xdg-config"), "COPILOT_AUTO_UPDATE=false")
}

// NativeResult is what a native run's JSONL stream says about the session.
type NativeResult struct {
	Turns     int     // assistant turns (one model call each, with its tool calls)
	ToolCalls int     // tool.execution_start events
	TokensOut int     // output tokens over the assistant messages
	Credits   float64 // AI credits: the last usage checkpoint's nano-credits / 1e9
	Model     string
	Answer    string // the last non-empty assistant message
	Ended     bool   // the result event came
	Exit      int    // its exitCode
}

// ParseNative reads `copilot --output-format json` (JSONL). A line that is not
// an event is skipped.
func ParseNative(out []byte) NativeResult {
	var r NativeResult
	sc := bufio.NewScanner(bytes.NewReader(out))
	sc.Buffer(nil, 64<<20)
	for sc.Scan() {
		var ev struct {
			Type string         `json:"type"`
			Data map[string]any `json:"data"`
			Exit float64        `json:"exitCode"`
		}
		if json.Unmarshal(bytes.TrimSpace(sc.Bytes()), &ev) != nil {
			continue
		}
		switch ev.Type {
		case "assistant.turn_start":
			r.Turns++
		case "tool.execution_start":
			r.ToolCalls++
		case "assistant.message":
			if text, _ := ev.Data["content"].(string); text != "" {
				r.Answer = text
			}
			if m, _ := ev.Data["model"].(string); m != "" {
				r.Model = m
			}
			if n, _ := ev.Data["outputTokens"].(float64); n > 0 {
				r.TokensOut += int(n)
			}
		case "session.usage_checkpoint":
			if n, _ := ev.Data["totalNanoAiu"].(float64); n > 0 {
				r.Credits = n / 1e9
			}
		case "result":
			r.Ended, r.Exit = true, int(ev.Exit)
		}
	}
	return r
}

// Failure says why the session did not end well, "" when it did.
func (r NativeResult) Failure() string {
	switch {
	case !r.Ended:
		return "no result event"
	case r.Exit != 0:
		return fmt.Sprintf("the CLI exited with code %d", r.Exit)
	}
	return ""
}

// nativeFill fills the process measures of a native run from the CLI's stream:
// Rounds and Calls are its assistant turns, ToolCalls its tool calls. Error says
// why a session did not end well; Stop is "done" when it did.
func nativeFill(r *Run, stdout []byte, runErr error, timedOut bool) {
	n := ParseNative(stdout)
	r.Rounds, r.Calls, r.ToolCalls, r.TokensOut = n.Turns, n.Turns, n.ToolCalls, n.TokensOut
	r.CostUSD = n.Credits * 0.01
	if r.Model == "" {
		r.Model = n.Model
	}
	switch {
	case timedOut:
		r.Stop, r.Error = "timeout", "the time limit ended the session"
	case n.Failure() != "":
		r.Stop, r.Error = "error", n.Failure()
		if runErr != nil && n.Ended {
			r.Error += ": " + runErr.Error()
		}
	default:
		r.Stop = "done"
	}
}
