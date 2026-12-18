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

// skillsLine is the event every real copilot stream of a call that ran has: the
// built-in skills only.
const skillsLine = `{"type":"session.skills_loaded","data":{"skills":[{"name":"pr-stack","source":"builtin"}]}}` + "\n"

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
		if !errors.Is(err, ErrToolUse) || !strings.Contains(err.Error(), "mine") || !strings.Contains(err.Error(), "personal-agents") {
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
		out := skillsLine + `{"type":"assistant.message","data":{"content":"the answer","outputTokens":4}}` + "\n" +
			`{"type":"assistant.message","data":{"content":"","outputTokens":1}}` + "\n" + `{"type":"result","exitCode":0}`
		if r, err := parseCopilotJSONL([]byte(out)); err != nil || r.Text != "the answer" || r.TokensOut != 5 {
			t.Errorf("reply %+v, err %v; want the answer and 5 tokens out", r, err)
		}
	})
	t.Run("an answer with no skills event cannot rule out the person's skills: not clean", func(t *testing.T) {
		out := `{"type":"assistant.message","data":{"content":"the answer"}}` + "\n" + `{"type":"result","exitCode":0}`
		if _, err := parseCopilotJSONL([]byte(out)); err == nil || errors.Is(err, ErrToolUse) || !strings.Contains(err.Error(), "skills_loaded") {
			t.Errorf("err = %v, want an unknown (not a tool-use verdict, not a clean reply) that names the event", err)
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
		if p.DefaultModel == "" || p.Window == 0 || !slices.Contains(p.Models, p.DefaultModel) || len(p.Checks) == 0 {
			t.Errorf("%s: default %q, window %d, models %v, %d checks", name, p.DefaultModel, p.Window, p.Models, len(p.Checks))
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
	base := "exe = \"x\"\nargv = [\"{exe}\"]\nparser = \"copilot-jsonl\"\nchecks = [\"q\"]\n"
	if _, err := ParseProfile([]byte(base + "stdin = \"text\"\n")); err != nil {
		t.Fatalf("the base profile must load: %v", err)
	}
	for _, extra := range []string{
		"stdin = \"pipe\"\n", "stdin = \"text\"\nfiles = { \"../up\" = \"x\" }\n", "stdin = \"text\"\nfiles = { \"/etc/x\" = \"x\" }\n",
		"stdin = \"text\"\nprivate = { HOME = \"../x\" }\n",
		"stdin = \"text\"\nlogin = [{ from = [\"~/.x\"], file = \"a\", into = \"/abs\" }]\n",
		"stdin = \"text\"\nlogin = [{ from = [], file = \"a\", into = \"h\" }]\n",
		"stdin = \"text\"\nlogin = [{ from = [\"~/.x\"], file = \"a\", into = \"h\" }]\n",                                     // no private folder at all
		"stdin = \"text\"\nprivate = { HOME = \"home\" }\nlogin = [{ from = [\"~/.x\"], file = \"a\", into = \"homer\" }]\n",  // a sibling that only shares a prefix
		"stdin = \"text\"\nprivate = { HOME = \"home/x\" }\nlogin = [{ from = [\"~/.x\"], file = \"a\", into = \"home\" }]\n", // above the private folder
	} {
		if _, err := ParseProfile([]byte(base + extra)); err == nil {
			t.Errorf("%q must be refused", extra)
		}
	}
}

func TestProfileRefusesAPromptThatReachesTheCLIByNoRoute(t *testing.T) {
	base := "exe = \"x\"\nargv = [\"{exe}\"]\nparser = \"copilot-jsonl\"\nchecks = [\"q\"]\n"
	for _, extra := range []string{"", "files = { \"a.txt\" = \"{system}\" }\n"} {
		if _, err := ParseProfile([]byte(base + extra)); err == nil || !strings.Contains(err.Error(), "no route") {
			t.Errorf("%q: err = %v, want a refusal that names the missing route", extra, err)
		}
	}
	if _, err := ParseProfile([]byte(base + "files = { \"a.txt\" = \"{prompt}\" }\n")); err != nil {
		t.Errorf("a file with {prompt} is a route: %v", err)
	}
}

func TestProfileWithNoChecksIsRefused(t *testing.T) {
	_, err := ParseProfile([]byte("exe = \"x\"\nargv = [\"{exe}\"]\nparser = \"copilot-jsonl\"\nstdin = \"text\"\n"))
	if err == nil || !strings.Contains(err.Error(), "checks") {
		t.Errorf("err = %v, want a refusal: a check with no question passes any lock", err)
	}
}

func TestEscapeAt(t *testing.T) {
	p := Profile{EscapeAt: "\u2060"}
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
		t.Error("a profile with no EscapeAt must leave the text alone")
	}
}

func TestEnviron(t *testing.T) {
	parent := []string{"PATH=/bin", "HOME=/h", "DISPLAY=:0", "OPENAI_API_KEY=sk-x", "XAI_API_KEY=xai-y", "GH_TOKEN=gh", "GROK_DISABLE_AUTOUPDATER=0", "COPILOT_HOME=/real"}
	t.Run("every profile starts from the allowlist, not from ours", func(t *testing.T) {
		got := (Profile{}).Environ(parent, "/call")
		if want := []string{"PATH=/bin", "HOME=/h"}; !slices.Equal(got, want) {
			t.Errorf("env = %v, want %v", got, want)
		}
	})
	t.Run("env_pass adds names, env sets values, private sets paths in the call folder", func(t *testing.T) {
		p := Profile{EnvPass: []string{"XAI_API_KEY"}, Env: map[string]string{"GROK_DISABLE_AUTOUPDATER": "1"}, Private: map[string]string{"HOME": "home", "COPILOT_HOME": "ch"}}
		got := p.Environ(parent, "/call")
		want := []string{"PATH=/bin", "XAI_API_KEY=xai-y", "GROK_DISABLE_AUTOUPDATER=1", "COPILOT_HOME=/call/ch", "HOME=/call/home"}
		if !slices.Equal(got, want) {
			t.Errorf("env = %v, want %v", got, want)
		}
	})
}

func TestGrokAndCopilotCacheAndConfigFoldersAreInTheCall(t *testing.T) {
	parent := []string{"PATH=/bin", "HOME=/h", "XDG_CACHE_HOME=/h/.cache", "XDG_CONFIG_HOME=/h/.config", "XDG_RUNTIME_DIR=/run/user/1"}
	value := func(env []string, name string) string {
		for _, kv := range env {
			if k, v, _ := strings.Cut(kv, "="); k == name {
				return v
			}
		}
		return ""
	}
	grok, _ := LoadProfile("grok")
	if got := value(grok.Environ(parent, "/call"), "XDG_CACHE_HOME"); got != "/call/home/.cache" {
		t.Errorf("grok XDG_CACHE_HOME = %q, want a folder in the call", got)
	}
	copilot, _ := LoadProfile("copilot")
	if got := value(copilot.Environ(parent, "/call"), "XDG_CONFIG_HOME"); got != "/call/xdg-config" {
		t.Errorf("copilot XDG_CONFIG_HOME = %q, want a folder in the call", got)
	}
	for _, kv := range grok.Environ(parent, "/call") {
		if strings.Contains(kv, "/h/.cache") {
			t.Errorf("grok: %q reaches the person's cache", kv)
		}
	}
	for _, kv := range copilot.Environ(parent, "/call") {
		if strings.Contains(kv, "/h/.config") {
			t.Errorf("copilot: %q reaches the person's config folder", kv)
		}
	}
}

func TestShippedProfilesPassNoTokenButTheirOwn(t *testing.T) {
	parent := []string{"PATH=/bin", "HOME=/h", "GH_TOKEN=gh", "GITHUB_TOKEN=gh2", "COPILOT_GITHUB_TOKEN=c", "XAI_API_KEY=x", "GROK_CODE_XAI_API_KEY=y", "ANTHROPIC_API_KEY=a", "OPENAI_API_KEY=o"}
	pass := func(name string) []string {
		p, err := LoadProfile(name)
		if err != nil {
			t.Fatal(err)
		}
		var names []string
		for _, kv := range p.Environ(parent, "/call") {
			n, _, _ := strings.Cut(kv, "=")
			names = append(names, n)
		}
		return names
	}
	if got := pass("copilot"); !slices.Contains(got, "COPILOT_GITHUB_TOKEN") || slices.Contains(got, "GH_TOKEN") || slices.Contains(got, "GITHUB_TOKEN") {
		t.Errorf("copilot env = %v: pass COPILOT_GITHUB_TOKEN only", got)
	}
	for _, name := range []string{"grok", "claude"} {
		got := pass(name)
		for _, bad := range []string{"GH_TOKEN", "GITHUB_TOKEN", "XAI_API_KEY", "GROK_CODE_XAI_API_KEY", "ANTHROPIC_API_KEY", "OPENAI_API_KEY"} {
			if slices.Contains(got, bad) {
				t.Errorf("%s env = %v: %s must not pass (a key switches the CLI to per-token billing)", name, got, bad)
			}
		}
	}
}

func TestLockIDChangesWithTheLockNotWithTheCatalog(t *testing.T) {
	p, _ := LoadProfile("grok")
	base := p.LockID()
	for name, change := range map[string]func(*Profile){
		"tools_off":     func(q *Profile) { q.ToolsOff = append(slices.Clone(q.ToolsOff), "--x") },
		"argv":          func(q *Profile) { q.Argv = append(slices.Clone(q.Argv), "--x") },
		"env":           func(q *Profile) { q.Env = map[string]string{"A": "b"} },
		"env_pass":      func(q *Profile) { q.EnvPass = []string{"XAI_API_KEY"} },
		"private":       func(q *Profile) { q.Private = map[string]string{"HOME": "elsewhere"} },
		"checks":        func(q *Profile) { q.Checks = q.Checks[:1] },
		"ceiling":       func(q *Profile) { q.CheckMaxInput++ },
		"parser":        func(q *Profile) { q.Parser = "claude-stream-json" },
		"effort_argv":   func(q *Profile) { q.EffortArgv = []string{"--think", "{effort}"} },
		"efforts":       func(q *Profile) { q.Efforts = []string{"low"} },
		"model_efforts": func(q *Profile) { q.ModelEfforts = map[string][]string{"grok-4.7": {"low"}} },
		"login":         func(q *Profile) { q.Login = nil },
	} {
		q := p
		change(&q)
		if q.LockID() == base {
			t.Errorf("a change of %s must change the lock id", name)
		}
	}
	q := p
	q.Models, q.Window, q.DefaultModel = []string{"x"}, 1, "grok-4.6"
	if q.LockID() != base {
		t.Error("the model list, the window and the default model are not the lock: a verdict is kept for each model")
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
printf '%s\n' "$HOME" "$GROK_HOME" > $REC/homes
ls -A "$GROK_HOME" > $REC/grokhome; cat "$GROK_HOME/auth.json" > $REC/authseen 2>/dev/null
case "$(cat prompt.txt)" in *REFRESH*) echo '{"refreshed":true}' > "$GROK_HOME/auth.json";; esac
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
	real := t.TempDir()
	if err := os.WriteFile(filepath.Join(real, "auth.json"), []byte("LOGIN"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"skills", "hooks", "mcp.json", "config.toml"} {
		_ = os.MkdirAll(filepath.Join(real, name), 0o755) // the person's folders: none may reach the call
	}
	t.Setenv("GROK_HOME", real)
	exe, rec := grokFake(t, "grok 1.0.0", nil)
	r, err := newGrok(t, exe).Ask(context.Background(), Request{System: "be brief @sys", Messages: []Message{{Role: User, Text: "read @note.txt"}}, Effort: "low"})
	if err != nil {
		t.Fatal(err)
	}
	if r.Model != "grok-4.7" || r.Replayed {
		t.Errorf("reply = %+v", r)
	}
	read := func(name string) string { data, _ := os.ReadFile(filepath.Join(rec, name)); return string(data) }
	if got := read("prompt.txt"); got != "Input:\nread @\u2060note.txt" {
		t.Errorf("prompt file = %q, want the prefix and an escaped mention", got)
	}
	if got := read("system.txt"); got != "be brief @\u2060sys" {
		t.Errorf("system file = %q", got)
	}
	argv := read("argv")
	for _, want := range []string{"-m grok-4.7", "--reasoning-effort low", "--prompt-file prompt.txt"} {
		if !strings.Contains(argv, want) {
			t.Errorf("argv %q lacks %q (the default model must be named)", argv, want)
		}
	}
	names := strings.Fields(read("envnames"))
	if slices.Contains(names, "OPENAI_API_KEY") || slices.Contains(names, "DISPLAY") || slices.Contains(names, "XAI_API_KEY") || !slices.Contains(names, "GROK_DISABLE_AUTOUPDATER") {
		t.Errorf("environment names = %v, want a clean one with no key", names)
	}
	cwd := strings.TrimSpace(read("cwd"))
	homes := strings.Fields(read("homes"))
	if len(homes) != 2 || homes[0] != filepath.Join(cwd, "home") || homes[1] != filepath.Join(cwd, "home", ".grok") {
		t.Errorf("HOME and GROK_HOME = %v, want private folders in the call folder %s", homes, cwd)
	}
	if got := strings.Fields(read("grokhome")); !slices.Equal(got, []string{"auth.json"}) || read("authseen") != "LOGIN" {
		t.Errorf("the private GROK_HOME held %v with login %q, want only auth.json with the person's login", got, read("authseen"))
	}
	if _, err := os.Stat(cwd); !os.IsNotExist(err) {
		t.Errorf("the call's folder %s was not removed", cwd)
	}
	if data, _ := os.ReadFile(filepath.Join(real, "auth.json")); string(data) != "LOGIN" {
		t.Errorf("the person's login changed to %q though grok refreshed nothing", data)
	}
}

func TestGrokLoginRefreshIsCopiedBackOnlyWhenGrokExitedAndNobodyElseChangedIt(t *testing.T) {
	setup := func(t *testing.T) (real string, run func(prompt string) error) {
		real = t.TempDir()
		if err := os.WriteFile(filepath.Join(real, "auth.json"), []byte("OLD"), 0o640); err != nil {
			t.Fatal(err)
		}
		t.Setenv("GROK_HOME", real)
		exe, _ := grokFake(t, "grok 1.0.0", nil)
		b := newGrok(t, exe)
		return real, func(prompt string) error {
			_, err := b.Ask(context.Background(), Request{Messages: []Message{{Role: User, Text: prompt}}})
			return err
		}
	}
	content := func(real string) string {
		data, _ := os.ReadFile(filepath.Join(real, "auth.json"))
		return string(data)
	}
	t.Run("a refresh is copied back, with the mode kept", func(t *testing.T) {
		real, run := setup(t)
		if err := run("REFRESH"); err != nil {
			t.Fatal(err)
		}
		if got := content(real); got != "{\"refreshed\":true}\n" {
			t.Errorf("login = %q, want the refreshed one", got)
		}
		if fi, _ := os.Stat(filepath.Join(real, "auth.json")); fi.Mode().Perm() != 0o640 {
			t.Errorf("mode = %v, want 0640 kept", fi.Mode().Perm())
		}
		if entries, _ := os.ReadDir(real); len(entries) != 1 {
			t.Errorf("the person's folder holds %d entries, want only auth.json (no temporary file left)", len(entries))
		}
	})
	t.Run("a login the person changed meanwhile is not overwritten", func(t *testing.T) {
		real := t.TempDir()
		path := filepath.Join(real, "auth.json")
		_ = os.WriteFile(path, []byte("OLD"), 0o600)
		copies := []loginCopy{{src: path, dst: filepath.Join(t.TempDir(), "auth.json"), orig: []byte("OLD")}}
		_ = os.WriteFile(copies[0].dst, []byte(`{"ours":1}`), 0o600)
		_ = os.WriteFile(path, []byte("THEIRS"), 0o600)
		copies[0].syncBack()
		if got := content(real); got != "THEIRS" {
			t.Errorf("login = %q, want the person's newer one kept", got)
		}
	})
	t.Run("a call that failed copies nothing back", func(t *testing.T) {
		real, run := setup(t)
		exe := filepath.Join(t.TempDir(), "fakegrok")
		_ = os.WriteFile(exe, []byte("#!/bin/sh\necho half > \"$GROK_HOME/auth.json\"\necho boom >&2\nexit 3\n"), 0o755)
		b := newGrok(t, exe)
		if _, err := b.Ask(context.Background(), Single("", "x")); err == nil {
			t.Fatal("want a failure")
		}
		_ = run
		if got := content(real); got != "OLD" {
			t.Errorf("login = %q, want it untouched after a failed call", got)
		}
	})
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
		_, err := newGrok(t, exe).Ask(context.Background(), Request{Messages: []Message{{Role: User, Text: "hi"}}, Model: "x"})
		if !IsDown(err) || !strings.Contains(err.Error(), "unknown model id") {
			t.Errorf("err = %v, want down with the reason", err)
		}
	})
	t.Run("a prompt past what grok shows in full is refused before grok runs", func(t *testing.T) {
		exe, rec := grokFake(t, "grok 1.0.0", nil)
		b := newGrok(t, exe)
		_, err := b.Ask(context.Background(), Single("", strings.Repeat("x", b.Profile.PromptBytes)))
		var ae *AnswerError
		if !errors.As(err, &ae) || !strings.Contains(err.Error(), "shows the model in full") {
			t.Errorf("err = %v, want an answer error that names the limit", err)
		}
		if _, err := os.Stat(filepath.Join(rec, "argv")); !os.IsNotExist(err) {
			t.Error("grok ran on a prompt it would show only in part")
		}
		if _, err := b.Ask(context.Background(), Single("", strings.Repeat("x", b.Profile.PromptBytes-len(b.Profile.PromptPrefix)))); err != nil {
			t.Errorf("a prompt at the limit: %v", err)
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
	t.Run("a lock that holds passes: one call for each question, on the default model, with the real argv", func(t *testing.T) {
		exe, rec := grokFake(t, "grok 1.0.106", nil)
		v, err := newGrok(t, exe).ProbeTools(context.Background(), "")
		if err != nil || !v.OK {
			t.Fatalf("verdict = %+v, err = %v", v, err)
		}
		argv := recorded(t, rec, "argv")
		if len(argv) != 7 || !strings.Contains(argv[0], "-m grok-4.7") || !strings.Contains(argv[0], "--tools todo_write") || !strings.Contains(argv[0], "--no-subagents") {
			t.Errorf("the check must be 7 calls with the real argv: %q", argv)
		}
	})
	t.Run("the check runs on the model it is given", func(t *testing.T) {
		exe, rec := grokFake(t, "grok 1.0.106", nil)
		b := newGrok(t, exe)
		if got := b.Model(""); got != "grok-4.7" || b.Model("grok-4.5") != "grok-4.5" {
			t.Errorf("Model(\"\") = %q, want the default", got)
		}
		if v, err := b.ProbeTools(context.Background(), "grok-4.6"); err != nil || !v.OK {
			t.Fatalf("verdict = %+v, err = %v", v, err)
		}
		for _, argv := range recorded(t, rec, "argv") {
			if !strings.Contains(argv, "-m grok-4.6") || strings.Contains(argv, "grok-4.7") {
				t.Errorf("argv = %q, want the model asked for", argv)
			}
		}
	})
	t.Run("a lock that fails shows a tool_call and the CLI is refused", func(t *testing.T) {
		exe, _ := grokFake(t, "grok 1.0.107", map[string]string{"`ls`": "grok-tool-call.jsonl"})
		v, err := newGrok(t, exe).ProbeTools(context.Background(), "")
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
printf '%s\n' "$COPILOT_HOME" "$PWD" > $REC/homes
env | cut -d= -f1 | sort > $REC/envnames
ls -A "$COPILOT_HOME" > $REC/chomelist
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
	t.Setenv("GH_TOKEN", "gh-must-not-pass")
	t.Setenv("GITHUB_TOKEN", "gh2-must-not-pass")
	t.Setenv("COPILOT_GITHUB_TOKEN", "copilot-token")
	t.Setenv("COPILOT_HOME", "/the/persons/copilot")
	exe, rec := copilotFake(t, "GitHub Copilot CLI 1.0.0.", nil, "", 0)
	r, err := newCopilot(t, exe).Ask(context.Background(), Request{System: "be brief", Messages: []Message{{Role: User, Text: "read @note.txt"}}})
	if err != nil {
		t.Fatal(err)
	}
	if r.Text != "NONE" || r.Model != "mai-code-2-flash" {
		t.Errorf("reply = %+v", r)
	}
	read := func(name string) string { data, _ := os.ReadFile(filepath.Join(rec, name)); return string(data) }
	if got := read("prompt"); got != "read @\u2060note.txt" {
		t.Errorf("stdin = %q, want the prompt with its mention escaped (copilot attaches `@path`)", got)
	}
	if !strings.Contains(read("agent.md"), "tools: []\n---\nbe brief\n") {
		t.Errorf("agent file = %q", read("agent.md"))
	}
	if argv := read("argv"); !strings.Contains(argv, "--model gpt-6-luna") || strings.Contains(argv, "--reasoning-effort") {
		t.Errorf("argv = %q, want the default model and no effort word (none was asked)", argv)
	}
	homes := strings.Fields(read("homes"))
	if len(homes) != 2 || homes[0] != filepath.Join(homes[1], "copilot-home") || strings.Contains(homes[0], "persons") {
		t.Errorf("COPILOT_HOME and the folder = %v, want a private folder in the call folder, not the person's", homes)
	}
	if strings.TrimSpace(read("chomelist")) != "" {
		t.Errorf("the private COPILOT_HOME held %q, want it empty: nothing of the person's, no login copied", read("chomelist"))
	}
	names := strings.Fields(read("envnames"))
	if !slices.Contains(names, "COPILOT_GITHUB_TOKEN") || slices.Contains(names, "GH_TOKEN") || slices.Contains(names, "GITHUB_TOKEN") {
		t.Errorf("environment names = %v, want COPILOT_GITHUB_TOKEN only", names)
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
	t.Run("a lock that holds passes: one call for each question, on the default model, with the real argv", func(t *testing.T) {
		exe, rec := copilotFake(t, "GitHub Copilot CLI 1.0.124.", nil, "", 0)
		v, err := newCopilot(t, exe).ProbeTools(context.Background(), "")
		if err != nil || !v.OK {
			t.Fatalf("verdict = %+v, err = %v", v, err)
		}
		if argv := recorded(t, rec, "argv"); len(argv) != 4 || !strings.Contains(argv[0], "--model gpt-6-luna") || !strings.Contains(argv[0], "--available-tools=nosuchtool") {
			t.Errorf("the check must be 4 calls with the real argv: %q", argv)
		}
	})
	t.Run("a lock that fails shows tool events and the CLI is refused", func(t *testing.T) {
		exe, _ := copilotFake(t, "GitHub Copilot CLI 1.0.125.", map[string]string{"`ls`": "copilot-tool-call.jsonl"}, "", 0)
		v, err := newCopilot(t, exe).ProbeTools(context.Background(), "")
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
