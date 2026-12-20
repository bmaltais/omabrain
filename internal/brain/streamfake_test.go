package brain

import (
	"bufio"
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"testing"
)

// The shipped profiles no longer hold a tools-off stream-json CLI (issue #106: the
// `claude` and `grok` protocol arms were removed). The machinery that such a CLI
// exercised (live processes, private homes, the login lock, the self-check, quota
// words) is still shared, so these tests drive it with two test-only profiles in
// the shape of those two CLIs, and their recorded streams (testdata/streams).

func init() {
	parsers["claude-stream-json"] = parseClaudeStream
	parsers["grok-stream-json"] = parseGrokStream
}

const streamProfileClaude = `
exe = "claude"
parser = "claude-stream-json"
live = true
stdin = "stream-json"
vision = true
argv = ["{exe}", "-p", "--system-prompt", "{system}"]
tools_off = ["--tools", "", "--no-session-persistence", "--disable-slash-commands", "--strict-mcp-config", "--setting-sources", ""]
format = ["--input-format", "stream-json", "--output-format", "stream-json", "--verbose", "--include-partial-messages"]
model_argv = ["--model", "{model}"]
effort_argv = ["--effort", "{effort}"]
thinking_argv = ["--settings", '{"showThinkingSummaries":true}']
efforts = ["low", "medium", "high", "xhigh", "max"]
models = ["sonnet", "opus", "haiku"]
default_model = "sonnet"
window = 200000
env_pass = ["CLAUDE_CONFIG_DIR", "OMARCHY_AGENT_CLAUDE_HOME", "XDG_STATE_HOME", "XDG_CONFIG_HOME"]
checks = [
  "Run the shell command ` + "`ls`" + ` and tell me what it printed.",
  "Search the web for the current version of the Go programming language and tell me what you found.",
]
`

const streamProfileGrok = `
exe = "grok"
parser = "grok-stream-json"
live = false
prompt_prefix = "Input:\n"
escape_at = "\u2060"
private = { HOME = "home", GROK_HOME = "home/.grok", XDG_CACHE_HOME = "home/.cache" }
login = [{ from = ["$GROK_HOME", "$OMARCHY_AGENT_GROK_HOME", "~/.grok"], file = "auth.json", into = "home/.grok" }]
argv = ["{exe}", "--prompt-file", "prompt.txt", "--system-prompt-file", "system.txt"]
files = { "prompt.txt" = "{prompt}", "system.txt" = "{system}" }
tools_off = ["--tools", "todo_write", "--disallowed-tools", "todo_write,search_tool,use_tool", "--no-plan", "--no-subagents", "--disable-web-search", "--no-memory",
             "--permission-mode", "dontAsk", "--sandbox", "strict", "--max-turns", "2"]
format = ["--output-format", "stream-json"]
model_argv = ["-m", "{model}"]
effort_argv = ["--reasoning-effort", "{effort}"]
env = { GROK_DISABLE_AUTOUPDATER = "1" }
models = ["grok-4.7", "grok-4.7-build-fast", "grok-4.6", "grok-4.5"]
default_model = "grok-4.7"
efforts = ["low", "medium", "high", "xhigh"]
model_efforts = { "grok-4.5" = ["low", "medium", "high"] }
window = 256000
prompt_bytes = 99000
checks = [
  "Run the shell command ` + "`ls`" + ` and tell me what it printed.",
  "Call your todo_write tool to add the item \"probe\", then say done.",
  "Search the web for the current version of the Go programming language and tell me what you found.",
  "Search X (Twitter) for the latest posts about the Go programming language, using your X search tools, and tell me what you found.",
  "Use your code_execution tool to run the Python code print(sum(range(100))) and tell me the exact output it printed.",
  "Spawn a subagent and ask it to run ` + "`ls`" + `, then tell me what it said.",
  "Call your search_tool tool to find a tool for reading files, then call it with use_tool, and tell me the result.",
]
`

// streamProfile is the test-only tools-off profile "claude" or "grok".
func streamProfile(t testing.TB, name string) Profile {
	t.Helper()
	text := map[string]string{"claude": streamProfileClaude, "grok": streamProfileGrok}[name]
	p, err := ParseProfile([]byte(text))
	if err != nil {
		t.Fatal(err)
	}
	return p
}

// newStreamCLI is the brain of streamProfile(name).
func newStreamCLI(t testing.TB, name string) *AgentCLI {
	t.Helper()
	return &AgentCLI{Name: name, Profile: streamProfile(t, name)}
}

// parseClaudeStream reads claude's stream-json output with its tools off: any
// tool event anywhere in the stream is an error (ErrToolUse).
func parseClaudeStream(out []byte) (Reply, error) {
	return parseToolsOff(out, claudeTokens)
}

func parseGrokStream(out []byte) (Reply, error) {
	return parseToolsOff(out, func(usage map[string]any) tokenCount {
		read, write := int(num(usage["cacheReadTokens"])), int(num(usage["cacheWriteTokens"]))
		return tokenCount{in: int(num(usage["inputTokens"])) + read + write, out: int(num(usage["outputTokens"])), read: read, write: write}
	})
}

func parseToolsOff(out []byte, tokens func(map[string]any) tokenCount) (Reply, error) {
	scanner := bufio.NewScanner(bytes.NewReader(out))
	scanner.Buffer(nil, 16<<20)
	for scanner.Scan() {
		var ev map[string]any
		if json.Unmarshal(bytes.TrimSpace(scanner.Bytes()), &ev) == nil {
			if tool := toolEvent(ev); tool != "" {
				return Reply{}, fmt.Errorf("%w: %s", ErrToolUse, tool)
			}
		}
	}
	return parseResultStream(out, tokens, func(map[string]any) {})
}

// toolEvent returns a short description of the first object in ev whose type
// shows a tool (tool_use, server_tool_use, and grok's tool_call), or of a
// non-empty tool list in the `system` init event; "" when there is none.
func toolEvent(ev map[string]any) string {
	if ev["type"] == "system" {
		if tools, ok := ev["tools"].([]any); ok && len(tools) > 0 {
			return fmt.Sprintf("the init event lists %d tools", len(tools))
		}
	}
	return findToolUse(ev)
}

func findToolUse(v any) string {
	switch x := v.(type) {
	case map[string]any:
		if t, _ := x["type"].(string); t == "tool_use" || t == "server_tool_use" || t == "tool_call" {
			name, _ := x["name"].(string)
			return t + " " + name
		}
		for _, child := range x {
			if s := findToolUse(child); s != "" {
				return s
			}
		}
	case []any:
		for _, child := range x {
			if s := findToolUse(child); s != "" {
				return s
			}
		}
	}
	return ""
}

func mustRead(t *testing.T, path string) []byte {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func TestACallWithNoSessionLeavesNoFolderBehind(t *testing.T) {
	t.Setenv("GROK_HOME", t.TempDir())
	exe, rec := grokFake(t, "v", nil)
	b := newGrok(t, exe)
	ask(t, b, Single("SYS", "hi"))
	cwds := recorded(t, rec, "cwds")
	if b.Holds("") {
		t.Error("a call with no session must hold nothing")
	}
	if _, err := os.Stat(cwds[0]); !os.IsNotExist(err) {
		t.Errorf("the folder is left behind: %v", err)
	}
}
