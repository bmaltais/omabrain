package brain

import (
	"os"
	"testing"
)

// The shipped profiles no longer hold a tools-off stream-json CLI (issue #106: the
// `claude` and `grok` protocol arms were removed). The machinery that such a CLI
// exercised (live processes, private homes, the login lock, the self-check, quota
// words) is still shared, so these tests drive it with two test-only profiles in
// the shape of those two CLIs, and their recorded streams (testdata/streams). Their
// parsers are test-only too, handed to parseProfile.

const streamProfileClaude = `
exe = "claude"
dialect = "claude"
live = true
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
	parse := map[string]Parser{"claude": parseClaudeText, "grok": parseGrokText}[name]
	p, err := parseProfile([]byte(text), parse)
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
