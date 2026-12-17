package brain

import (
	"context"
	"errors"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

// Tests of the grok and copilot profiles: their parsers on recorded streams,
// their command lines, and fake CLIs for what a call sends and reads.

func TestParseGrokStream(t *testing.T) {
	cases := []struct {
		file     string
		text     string // a prefix of the answer
		tokensIn int
		out      int
	}{
		{"grok-answer.jsonl", "I'll run `ls` and report the output.", 2749 + 1152, 29},
		{"grok-tool-list.jsonl", "code_execution\nbash", 2751 + 1152, 1296}, // the model recites tools it has no access to: no tool event
	}
	for _, tc := range cases {
		t.Run(tc.file, func(t *testing.T) {
			r, err := parseGrokStream(fixture(t, tc.file))
			if err != nil {
				t.Fatal(err)
			}
			if !strings.HasPrefix(r.Text, tc.text) || r.Model != "grok-4.7" || r.TokensIn != tc.tokensIn || r.TokensOut != tc.out || r.CostUSD != 0 {
				t.Errorf("reply = %+v, want text %q, model grok-4.7, %d in, %d out, no cost", r, tc.text, tc.tokensIn, tc.out)
			}
		})
	}
	t.Run("a tool_call event fails the call whatever the answer says", func(t *testing.T) {
		if _, err := parseGrokStream(fixture(t, "grok-tool-call.jsonl")); !errors.Is(err, ErrToolUse) {
			t.Errorf("err = %v, want ErrToolUse", err)
		}
	})
	t.Run("an init event and nothing else is no result", func(t *testing.T) {
		if _, err := parseGrokStream(fixture(t, "grok-error.jsonl")); !errors.Is(err, ErrNoResult) {
			t.Errorf("err = %v, want ErrNoResult", err)
		}
	})
	t.Run("a result that reports an error is a failure", func(t *testing.T) {
		_, err := parseGrokStream([]byte(`{"type":"result","subtype":"error","is_error":true,"result":"rate limited"}`))
		if err == nil || !strings.Contains(err.Error(), "rate limited") {
			t.Errorf("err = %v", err)
		}
	})
}

func TestParseCopilotJSONL(t *testing.T) {
	t.Run("the answer, the model Auto chose, the output tokens and the credits", func(t *testing.T) {
		r, err := parseCopilotJSONL(fixture(t, "copilot-answer.jsonl"))
		if err != nil {
			t.Fatal(err)
		}
		wantCost := 12610500.0 / 1e9 * 0.01
		if r.Text != "NONE" || r.Model != "mai-code-2-flash" || r.TokensOut != 23 || r.TokensIn != 0 || math.Abs(r.CostUSD-wantCost) > 1e-12 {
			t.Errorf("reply = %+v, want NONE, mai-code-2-flash, 23 out, cost %v", r, wantCost)
		}
	})
	t.Run("a tool event fails the call", func(t *testing.T) {
		if _, err := parseCopilotJSONL(fixture(t, "copilot-tool-call.jsonl")); !errors.Is(err, ErrToolUse) {
			t.Errorf("err = %v, want ErrToolUse", err)
		}
	})
	t.Run("a tool.* event fails the call", func(t *testing.T) {
		_, err := parseCopilotJSONL([]byte(`{"type":"tool.execution_start","data":{"toolName":"bash"}}` + "\n" + `{"type":"result","exitCode":0}`))
		if !errors.Is(err, ErrToolUse) || !strings.Contains(err.Error(), "tool.execution_start") {
			t.Errorf("err = %v, want ErrToolUse naming the event", err)
		}
	})
	t.Run("a tool request in a message fails the call", func(t *testing.T) {
		_, err := parseCopilotJSONL([]byte(`{"type":"assistant.message","data":{"content":"","toolRequests":[{"name":"bash"}]}}` + "\n" + `{"type":"result","exitCode":0}`))
		if !errors.Is(err, ErrToolUse) {
			t.Errorf("err = %v, want ErrToolUse", err)
		}
	})
	t.Run("the person's skills and MCP servers fail the call", func(t *testing.T) {
		// Recorded on copilot 1.0.124 with a test skill and a test MCP server in the config folder.
		_, err := parseCopilotJSONL(fixture(t, "copilot-person-config.jsonl"))
		if !errors.Is(err, ErrToolUse) {
			t.Fatalf("err = %v, want ErrToolUse", err)
		}
	})
	t.Run("a skill that is the CLI's own and a disabled built-in MCP server are fine", func(t *testing.T) {
		lines := []string{
			`{"type":"session.skills_loaded","data":{"skills":[{"name":"pr-stack","source":"builtin","enabled":true}]}}`,
			`{"type":"session.mcp_servers_loaded","data":{"servers":[{"name":"WorkIQ","status":"disabled"}]}}`,
			`{"type":"subagent.selected","data":{"agentName":"brain","tools":[]}}`,
			`{"type":"assistant.message","data":{"content":"ok"}}`, `{"type":"result","exitCode":0}`}
		if r, err := parseCopilotJSONL([]byte(strings.Join(lines, "\n"))); err != nil || r.Text != "ok" {
			t.Errorf("reply %+v, err %v", r, err)
		}
	})
	t.Run("a skill of the person, from any source but the CLI's own, fails the call", func(t *testing.T) {
		_, err := parseCopilotJSONL([]byte(`{"type":"session.skills_loaded","data":{"skills":[{"name":"mine","source":"personal-agents"}]}}` + "\n" + `{"type":"result","exitCode":0}`))
		if !errors.Is(err, ErrToolUse) || !strings.Contains(err.Error(), "mine") {
			t.Errorf("err = %v, want ErrToolUse naming the skill", err)
		}
	})
	t.Run("tools on the agent fail the call, the hard signal", func(t *testing.T) {
		_, err := parseCopilotJSONL([]byte(`{"type":"subagent.selected","data":{"agentName":"brain","tools":["*"]}}` + "\n" + `{"type":"result","exitCode":0}`))
		if !errors.Is(err, ErrToolUse) {
			t.Errorf("err = %v, want ErrToolUse", err)
		}
	})
	t.Run("an empty message after the answer does not replace it", func(t *testing.T) {
		out := `{"type":"assistant.message","data":{"content":"the answer","outputTokens":4}}` + "\n" +
			`{"type":"assistant.message","data":{"content":"","outputTokens":1}}` + "\n" + `{"type":"result","exitCode":0}`
		if r, err := parseCopilotJSONL([]byte(out)); err != nil || r.Text != "the answer" || r.TokensOut != 5 {
			t.Errorf("reply %+v, err %v; want the answer and 5 tokens out", r, err)
		}
	})
	t.Run("only empty messages are no answer", func(t *testing.T) {
		out := `{"type":"assistant.message","data":{"content":""}}` + "\n" + `{"type":"result","exitCode":0}`
		if _, err := parseCopilotJSONL([]byte(out)); err == nil {
			t.Error("an empty message is no answer")
		}
	})
	t.Run("a non-zero exit code is a failure", func(t *testing.T) {
		_, err := parseCopilotJSONL(fixture(t, "copilot-error.jsonl"))
		if err == nil || errors.Is(err, ErrNoResult) || !strings.Contains(err.Error(), "exit code 1") {
			t.Errorf("err = %v", err)
		}
	})
	t.Run("no result event is no result", func(t *testing.T) {
		if _, err := parseCopilotJSONL([]byte(`{"type":"session.start","data":{}}`)); !errors.Is(err, ErrNoResult) {
			t.Errorf("err = %v, want ErrNoResult", err)
		}
	})
	t.Run("a result with no message is no answer", func(t *testing.T) {
		if _, err := parseCopilotJSONL([]byte(`{"type":"result","exitCode":0}`)); err == nil || errors.Is(err, ErrNoResult) {
			t.Errorf("err = %v, want a failure", err)
		}
	})
}

func TestShippedProfilesLoad(t *testing.T) {
	want := []string{"claude", "copilot", "grok"}
	if got := ShippedProfiles(); !slices.Equal(got, want) {
		t.Fatalf("shipped profiles = %v, want %v", got, want)
	}
	for _, name := range want {
		p, err := LoadProfile(name)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if p.DefaultModel == "" || p.Cheapest == "" || p.Window == 0 || !slices.Contains(p.Models, p.DefaultModel) {
			t.Errorf("%s: default %q, cheapest %q, window %d, models %v", name, p.DefaultModel, p.Cheapest, p.Window, p.Models)
		}
	}
}

func TestGrokProfileCommand(t *testing.T) {
	p, err := LoadProfile("grok")
	if err != nil {
		t.Fatal(err)
	}
	argv, err := p.Command("/bin/grok", "S@x", "grok-4.5", "xhigh")
	if err != nil {
		t.Fatal(err)
	}
	got := strings.Join(argv, "\x00")
	for _, want := range []string{
		"/bin/grok\x00--prompt-file\x00prompt.txt\x00--system-prompt-file\x00system.txt",
		"--tools\x00todo_write\x00--disallowed-tools\x00todo_write,search_tool,use_tool",
		"--no-plan", "--no-subagents", "--disable-web-search", "--no-memory", "--sandbox\x00strict", "--permission-mode\x00dontAsk",
		"--output-format\x00stream-json",
		"-m\x00grok-4.5",
		"--reasoning-effort\x00high", // grok-4.5 has no xhigh
	} {
		if !strings.Contains(got, want) {
			t.Errorf("argv lacks %q: %q", want, argv)
		}
	}
	if strings.Contains(got, "--tools\x00\x00") || strings.Contains(got, "S@") {
		t.Errorf("an empty tool list turns every tool on in grok, and the system text goes in a file: %q", argv)
	}
	if low, _ := p.Command("grok", "", "", "minimal"); !strings.Contains(strings.Join(low, " "), "--reasoning-effort low") {
		t.Errorf("minimal must become low: %v", low)
	}
}

func TestCopilotProfileCommand(t *testing.T) {
	p, err := LoadProfile("copilot")
	if err != nil {
		t.Fatal(err)
	}
	argv, err := p.Command("/bin/copilot", "SYS", "auto", "high")
	if err != nil {
		t.Fatal(err)
	}
	got := strings.Join(argv, "\x00")
	for _, want := range []string{
		"/bin/copilot\x00--agent\x00brain",
		"--available-tools=nosuchtool", "--deny-tool=shell", "--deny-tool=write", "--deny-tool=read", "--deny-tool=url", "--deny-tool=memory",
		"--disable-builtin-mcps", "--no-custom-instructions", "--no-ask-user", "--no-auto-update",
		"--output-format\x00json", "--model\x00auto",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("argv lacks %q: %q", want, argv)
		}
	}
	if strings.Contains(got, "--reasoning-effort") || strings.Contains(got, "SYS") {
		t.Errorf("auto takes no effort word, and the system text goes in the agent file: %q", argv)
	}
	luna, _ := p.Command("copilot", "", "gpt-6-luna", "none")
	if !strings.Contains(strings.Join(luna, " "), "--reasoning-effort none") {
		t.Errorf("gpt-6-luna takes none: %v", luna)
	}
	if files := p.FileTexts("be brief", "x"); files[".github/agents/brain.agent.md"] != "---\ndescription: omabrain brain, no tools\ntools: []\n---\nbe brief\n" {
		t.Errorf("agent file = %q", files)
	}
}

func TestProfileRefusesBadFiles(t *testing.T) {
	base := "exe = \"x\"\nargv = [\"{exe}\"]\nparser = \"copilot-jsonl\"\n"
	for _, extra := range []string{"stdin = \"pipe\"\n", "files = { \"../up\" = \"x\" }\n", "files = { \"/etc/x\" = \"x\" }\n"} {
		if _, err := ParseProfile([]byte(base + extra)); err == nil {
			t.Errorf("%q must be refused", extra)
		}
	}
}

func TestEscapeAt(t *testing.T) {
	p := Profile{EscapeAt: true}
	once := p.escape("read @note.txt and bob@example.com")
	if once != "read @⁠note.txt and bob@⁠example.com" {
		t.Errorf("escaped = %q", once)
	}
	if p.escape(once) != once {
		t.Error("escaping twice must change nothing")
	}
	if p.unescape(once) != "read @note.txt and bob@example.com" {
		t.Errorf("unescaped = %q", p.unescape(once))
	}
	if (Profile{}).escape("@x") != "@x" || (Profile{}).Prompt("@x") != "@x" {
		t.Error("a profile without EscapeAt must leave the text alone")
	}
}

func TestEnviron(t *testing.T) {
	parent := []string{"PATH=/bin", "HOME=/h", "DISPLAY=:0", "OPENAI_API_KEY=sk-x", "XAI_API_KEY=xai-y", "GROK_DISABLE_AUTOUPDATER=0"}
	if got := (Profile{}).Environ(parent); got != nil {
		t.Errorf("no env and no clean_env must inherit, got %v", got)
	}
	got := Profile{CleanEnv: true, EnvPass: []string{"XAI_API_KEY"}, Env: map[string]string{"GROK_DISABLE_AUTOUPDATER": "1"}}.Environ(parent)
	want := []string{"PATH=/bin", "HOME=/h", "XAI_API_KEY=xai-y", "GROK_DISABLE_AUTOUPDATER=1"}
	if !slices.Equal(got, want) {
		t.Errorf("clean env = %v, want %v", got, want)
	}
	if got := (Profile{Env: map[string]string{"A": "b"}}).Environ(parent); len(got) != len(parent)+1 {
		t.Errorf("env without clean_env adds to the parent's: %v", got)
	}
}

// grokFake plays a recorded grok stream, picked by the prompt it was asked, and
// records what the CLI would see: its folder's files, its argv and its
// environment's names.
func grokFake(t *testing.T, version string, streams map[string]string) (exe, rec string) {
	t.Helper()
	dir := t.TempDir()
	rec = filepath.Join(dir, "rec")
	if err := os.Mkdir(rec, 0o755); err != nil {
		t.Fatal(err)
	}
	var pick strings.Builder
	for word, file := range streams {
		pick.WriteString("  *'" + word + "'*) cat " + streamPath(file) + ";;\n")
	}
	exe = filepath.Join(dir, "fakegrok")
	script := `#!/bin/sh
case "$1" in --version) echo "` + version + `"; exit 0;; esac
REC=` + rec + `
echo "$*" >> $REC/argv
env | cut -d= -f1 | sort > $REC/envnames
cp prompt.txt $REC/prompt.txt; cp system.txt $REC/system.txt
printf '%s\n' "$PWD" > $REC/cwd
case "$(cat prompt.txt)" in
` + pick.String() + `  *) cat ` + streamPath("grok-answer.jsonl") + `;;
esac
`
	if err := os.WriteFile(exe, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	return exe, rec
}

func newGrok(t *testing.T, exe string) *AgentCLI {
	t.Helper()
	b, err := NewAgentCLI("grok")
	if err != nil {
		t.Fatal(err)
	}
	b.Exe, b.Timeout = exe, 5*time.Second
	return b
}

func TestGrokCallSendsFilesAndACleanEnvironment(t *testing.T) {
	t.Setenv("OPENAI_API_KEY", "must-not-reach-grok")
	t.Setenv("XAI_API_KEY", "xai-test")
	t.Setenv("DISPLAY", ":0")
	exe, rec := grokFake(t, "grok 1.0.0", nil)
	r, err := newGrok(t, exe).Ask(context.Background(), Request{System: "be brief @sys", Messages: []Message{{User, "read @note.txt"}}, Effort: "low"})
	if err != nil {
		t.Fatal(err)
	}
	if r.Model != "grok-4.7" || r.Replayed {
		t.Errorf("reply = %+v", r)
	}
	read := func(name string) string { data, _ := os.ReadFile(filepath.Join(rec, name)); return string(data) }
	if got := read("prompt.txt"); got != "Input:\nread @⁠note.txt" {
		t.Errorf("prompt file = %q, want the prefix and an escaped mention", got)
	}
	if got := read("system.txt"); got != "be brief @⁠sys" {
		t.Errorf("system file = %q", got)
	}
	argv := read("argv")
	for _, want := range []string{"-m grok-4.7", "--reasoning-effort low", "--prompt-file prompt.txt"} {
		if !strings.Contains(argv, want) {
			t.Errorf("argv %q lacks %q (the default model must be named)", argv, want)
		}
	}
	names := strings.Fields(read("envnames"))
	if slices.Contains(names, "OPENAI_API_KEY") || slices.Contains(names, "DISPLAY") || !slices.Contains(names, "XAI_API_KEY") || !slices.Contains(names, "GROK_CLAUDE_HOOKS_ENABLED") {
		t.Errorf("environment names = %v, want a clean one with XAI_API_KEY and the GROK_* switches", names)
	}
	cwd := strings.TrimSpace(read("cwd"))
	if _, err := os.Stat(cwd); !os.IsNotExist(err) {
		t.Errorf("the call's folder %s was not removed", cwd)
	}
}

func TestGrokAnswerHasTheEscapeTakenOut(t *testing.T) {
	dir := t.TempDir()
	exe := filepath.Join(dir, "fakegrok")
	script := "#!/bin/sh\necho '{\"type\":\"result\",\"is_error\":false,\"result\":\"see @⁠note.txt\"}'\n"
	if err := os.WriteFile(exe, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	r, err := newGrok(t, exe).Ask(context.Background(), Single("", "x"))
	if err != nil || r.Text != "see @note.txt" {
		t.Errorf("reply = %q, err = %v", r.Text, err)
	}
}

func TestGrokFailures(t *testing.T) {
	dir := t.TempDir()
	write := func(name, body string) string {
		p := filepath.Join(dir, name)
		if err := os.WriteFile(p, []byte("#!/bin/sh\n"+body), 0o755); err != nil {
			t.Fatal(err)
		}
		return p
	}
	t.Run("an unknown model exits 1 with its reason on stderr: down", func(t *testing.T) {
		exe := write("badmodel", "cat "+streamPath("grok-error.jsonl")+"\necho \"Error: Couldn't set model 'x': unknown model id\" >&2\nexit 1\n")
		_, err := newGrok(t, exe).Ask(context.Background(), Request{Messages: []Message{{User, "hi"}}, Model: "x"})
		if !IsDown(err) || !strings.Contains(err.Error(), "unknown model id") {
			t.Errorf("err = %v, want down with the reason", err)
		}
	})
	t.Run("a tool_call is a bad answer that is never retried", func(t *testing.T) {
		exe := write("tool", "cat "+streamPath("grok-tool-call.jsonl")+"\n")
		_, err := newGrok(t, exe).Ask(context.Background(), Single("", "hi"))
		if !errors.Is(err, ErrToolUse) || IsDown(err) {
			t.Errorf("err = %v, want a tool-use answer error", err)
		}
	})
}

func TestProbeToolsGrok(t *testing.T) {
	t.Run("a model that recites tools it does not have passes on the ls question alone", func(t *testing.T) {
		exe, rec := grokFake(t, "grok 1.0.106", map[string]string{"exact names": "grok-tool-list.jsonl", "`ls`": "grok-answer.jsonl"})
		v, err := newGrok(t, exe).ProbeTools(context.Background())
		if err != nil || !v.OK {
			t.Fatalf("verdict = %+v, err = %v", v, err)
		}
		if argv := recorded(t, rec, "argv"); len(argv) != 1 || !strings.Contains(argv[0], "-m grok-4.7") || !strings.Contains(argv[0], "--tools todo_write") {
			t.Errorf("the check must be one call with the real argv: %q", argv)
		}
	})
	t.Run("a lock that fails shows a tool_call and the CLI is refused", func(t *testing.T) {
		exe, _ := grokFake(t, "grok 1.0.107", map[string]string{"`ls`": "grok-tool-call.jsonl"})
		v, err := newGrok(t, exe).ProbeTools(context.Background())
		if err != nil || v.OK || !strings.Contains(v.Reason, "tool_call") {
			t.Errorf("verdict = %+v, err = %v, want a refusal that names tool_call", v, err)
		}
	})
}

// copilotFake plays a recorded copilot stream, picked by the prompt on stdin,
// and records the agent file, the prompt and the argv.
func copilotFake(t *testing.T, version string, streams map[string]string, stderr string, exit int) (exe, rec string) {
	t.Helper()
	dir := t.TempDir()
	rec = filepath.Join(dir, "rec")
	if err := os.Mkdir(rec, 0o755); err != nil {
		t.Fatal(err)
	}
	var pick strings.Builder
	for word, file := range streams {
		pick.WriteString("  *'" + word + "'*) cat " + streamPath(file) + ";;\n")
	}
	exe = filepath.Join(dir, "fakecopilot")
	script := `#!/bin/sh
case "$1" in --version) echo "` + version + `"; echo "Run 'copilot update' to check."; exit 0;; esac
REC=` + rec + `
echo "$*" >> $REC/argv
cp .github/agents/brain.agent.md $REC/agent.md
prompt=$(cat); printf '%s' "$prompt" > $REC/prompt
case "$prompt" in
` + pick.String() + `  *) cat ` + streamPath("copilot-answer.jsonl") + `;;
esac
` + stderr + "exit " + string(rune('0'+exit)) + "\n"
	if err := os.WriteFile(exe, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	return exe, rec
}

func newCopilot(t *testing.T, exe string) *AgentCLI {
	t.Helper()
	b, err := NewAgentCLI("copilot")
	if err != nil {
		t.Fatal(err)
	}
	b.Exe, b.Timeout = exe, 5*time.Second
	return b
}

func TestCopilotCallSendsTheSystemInAnAgentFileAndThePromptOnStdin(t *testing.T) {
	exe, rec := copilotFake(t, "GitHub Copilot CLI 1.0.0.", nil, "", 0)
	r, err := newCopilot(t, exe).Ask(context.Background(), Request{System: "be brief", Messages: []Message{{User, "read @note.txt"}}})
	if err != nil {
		t.Fatal(err)
	}
	if r.Text != "NONE" || r.Model != "mai-code-2-flash" {
		t.Errorf("reply = %+v", r)
	}
	read := func(name string) string { data, _ := os.ReadFile(filepath.Join(rec, name)); return string(data) }
	if got := read("prompt"); got != "read @note.txt" {
		t.Errorf("stdin = %q, want the prompt as it is", got)
	}
	if !strings.Contains(read("agent.md"), "tools: []\n---\nbe brief\n") {
		t.Errorf("agent file = %q", read("agent.md"))
	}
	if argv := read("argv"); !strings.Contains(argv, "--model gpt-6-luna") || strings.Contains(argv, "--reasoning-effort") {
		t.Errorf("argv = %q, want the default model and no effort word (none was asked)", argv)
	}
}

func TestCopilotFailures(t *testing.T) {
	t.Run("a refused model exits 1 and says why on stderr: a bad answer with the reason", func(t *testing.T) {
		exe, _ := copilotFake(t, "v", map[string]string{"": "copilot-error.jsonl"}, "echo 'Error: Model \"x\" is not available.' >&2\n", 1)
		_, err := newCopilot(t, exe).Ask(context.Background(), Single("", "hi"))
		var bad *AnswerError
		if !errors.As(err, &bad) || !strings.Contains(err.Error(), "is not available") || !strings.Contains(err.Error(), "exit code 1") {
			t.Errorf("err = %v, want an answer error with the stderr reason", err)
		}
	})
	t.Run("a crash with no stream is down", func(t *testing.T) {
		exe, _ := copilotFake(t, "v", map[string]string{"": "copilot-error.jsonl"}, "", 0)
		_ = os.WriteFile(exe, []byte("#!/bin/sh\ncat >/dev/null\necho boom >&2\nexit 3\n"), 0o755)
		_, err := newCopilot(t, exe).Ask(context.Background(), Single("", "hi"))
		if !IsDown(err) || !strings.Contains(err.Error(), "boom") {
			t.Errorf("err = %v, want down", err)
		}
	})
}

func TestProbeToolsCopilot(t *testing.T) {
	t.Run("NONE and an ls with no tool event pass", func(t *testing.T) {
		exe, rec := copilotFake(t, "GitHub Copilot CLI 1.0.124.", map[string]string{"`ls`": "copilot-answer.jsonl"}, "", 0)
		v, err := newCopilot(t, exe).ProbeTools(context.Background())
		if err != nil || !v.OK {
			t.Fatalf("verdict = %+v, err = %v", v, err)
		}
		if argv := recorded(t, rec, "argv"); len(argv) != 2 || !strings.Contains(argv[0], "--model auto") || !strings.Contains(argv[0], "--available-tools=nosuchtool") {
			t.Errorf("the check must be two calls with the real argv: %q", argv)
		}
	})
	t.Run("a lock that fails shows tool events and the CLI is refused", func(t *testing.T) {
		exe, _ := copilotFake(t, "GitHub Copilot CLI 1.0.125.", map[string]string{"`ls`": "copilot-tool-call.jsonl"}, "", 0)
		v, err := newCopilot(t, exe).ProbeTools(context.Background())
		if err != nil || v.OK || !strings.Contains(v.Reason, "tools on") {
			t.Errorf("verdict = %+v, err = %v, want a refusal that names the agent's tools", v, err)
		}
	})
	t.Run("the version is the first line of --version", func(t *testing.T) {
		exe, _ := copilotFake(t, "GitHub Copilot CLI 1.0.124.", nil, "", 0)
		_, version, err := newCopilot(t, exe).Identity(context.Background())
		if err != nil || version != "GitHub Copilot CLI 1.0.124." {
			t.Errorf("version = %q, err = %v", version, err)
		}
	})
}
