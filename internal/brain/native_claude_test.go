package brain

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

// The claude-native tests run the fake native CLI (native_fake_test.go) as `claude -p ... --permission-prompt-tool stdio`,
// on streams recorded from claude 2.1.353 (haiku) on 2026-12-20 (testdata/streams/claude-native-*.jsonl, cut of the
// partial messages, the thinking, the ids and the account's fields; the folders are /work/repo and /work/outside.txt).

const claudeLogin = `{"claudeAiOauth":{"accessToken":"a","refreshToken":"r"}}`

// newClaudeNative makes a claude-native brain over the fake CLI, with the person's login in
// their own `~/.claude` (a scratch home).
func newClaudeNative(t *testing.T, script ...string) (b *AgentCLI, dir, rec string) {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("CLAUDE_CONFIG_DIR", "")
	t.Setenv("OMARCHY_AGENT_CLAUDE_HOME", "")
	if err := os.MkdirAll(filepath.Join(home, ".claude"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(home, ".claude", ".credentials.json"), []byte(claudeLogin), 0o600); err != nil {
		t.Fatal(err)
	}
	return newNativeOf(t, "claude-native", script...)
}

func claudeReq(dir string, msgs []Message) Request {
	return Request{System: "SYS @a", Messages: msgs, Model: "haiku", Effort: "low", Session: "s", Dir: dir}
}

// claudeBookOf feeds the lines of a recording to a tool book of the folder dir, and returns what each line said.
func claudeBookOf(t *testing.T, name, dir string, deny map[string]string) (book *toolBook, asks []claudeAsk, heard []ToolCall) {
	t.Helper()
	book = newToolBook(dir)
	book.deny = deny
	for _, line := range bytes.Split(fixture(t, name), []byte("\n")) {
		if ask := book.feedClaude(line, func(c ToolCall) { heard = append(heard, c) }); ask != nil {
			asks = append(asks, *ask)
		}
	}
	return book, asks, heard
}

func TestClaudeNativeProfile(t *testing.T) {
	p, err := LoadProfile("claude-native")
	if err != nil {
		t.Fatal(err)
	}
	if !p.Native() || p.Base != "" || p.Provider("claude-native") != "claude" || p.Exe != "claude" || !p.Live || p.Stdin != "stream-json" || p.Parser != "claude-stream-json" || !p.Vision {
		t.Errorf("native %v, base %q, provider %q, exe %q, live %v, stdin %q, parser %q, vision %v", p.Native(), p.Base, p.Provider("claude-native"), p.Exe, p.Live, p.Stdin, p.Parser, p.Vision)
	}
	// A call that names no model runs sonnet, never the CLI's own default (Opus on a subscription).
	if !slices.Equal(p.Models, []string{"sonnet", "opus", "haiku"}) || p.DefaultModel != "sonnet" || !slices.Equal(p.Efforts, []string{"low", "medium", "high", "xhigh", "max"}) || p.Window != 200000 ||
		!slices.Equal(p.EnvPass, []string{"CLAUDE_CONFIG_DIR", "OMARCHY_AGENT_CLAUDE_HOME", "XDG_STATE_HOME", "XDG_CONFIG_HOME"}) {
		t.Errorf("the catalog and the environment are claude's: %+v", p)
	}
	if len(p.ToolsOff) != 0 || len(p.Checks) != 0 {
		t.Errorf("a native profile has no tool lock and no self-check: %+v %+v", p.ToolsOff, p.Checks)
	}
	// The person's folders stay out: a config folder of the brain's home, the login copied into it from the person's.
	if p.Private["CLAUDE_CONFIG_DIR"] != "claude" || len(p.Login) != 1 || p.Login[0].File != ".credentials.json" || p.Login[0].Into != "claude" ||
		!slices.Equal(p.Login[0].From, []string{"$CLAUDE_CONFIG_DIR", "$OMARCHY_AGENT_CLAUDE_HOME", "~/.claude"}) {
		t.Errorf("home and login: %v %v", p.Private, p.Login)
	}
	argv, err := p.Command("/bin/claude", "SYS", "haiku", "high")
	if err != nil {
		t.Fatal(err)
	}
	has := func(words ...string) bool { return containsRun(argv, words) }
	for _, want := range [][]string{
		{"--append-system-prompt", "SYS"}, {"--permission-prompt-tool", "stdio"}, {"--permission-mode", "default"}, {"--setting-sources", ""}, {"--strict-mcp-config"},
		{"--input-format", "stream-json"}, {"--output-format", "stream-json"}, {"--model", "haiku"}, {"--effort", "high"}, {"--settings", `{"permissions":{"ask":["Bash","Agent"]}}`},
	} {
		if !has(want...) {
			t.Errorf("argv %q lacks %q", argv, want)
		}
	}
	if slices.Contains(argv, "--system-prompt") {
		t.Errorf("the CLI's own prompt is kept, so its tools' instructions stay: %q", argv)
	}
	// The thinking switch replaces the one --settings of the command (two flags do not merge), so it holds the ask rule too.
	if len(p.ThinkingArgv) != 2 || !strings.Contains(p.ThinkingArgv[1], `"showThinkingSummaries":true`) || !strings.Contains(p.ThinkingArgv[1], `"ask":["Bash","Agent"]`) {
		t.Errorf("thinking_argv = %q", p.ThinkingArgv)
	}
	tools := p.Argv[slices.Index(p.Argv, "--tools")+1]
	for _, name := range []string{"Bash", "Read", "Write", "Edit", "Glob", "Grep"} {
		if !slices.Contains(strings.Split(tools, ","), name) {
			t.Errorf("--tools %q lacks %s", tools, name)
		}
	}
	for _, name := range []string{"CronCreate", "RemoteTrigger", "SendMessage", "Skill", "EnterWorktree"} {
		if slices.Contains(strings.Split(tools, ","), name) {
			t.Errorf("--tools %q holds %s", tools, name)
		}
	}
}

// containsRun reports whether words appear in argv one after another.
func containsRun(argv, words []string) bool {
	for i := 0; i+len(words) <= len(argv); i++ {
		if slices.Equal(argv[i:i+len(words)], words) {
			return true
		}
	}
	return false
}

func TestClaudeKinds(t *testing.T) {
	for tool, want := range map[string]string{"Read": "read", "Write": "edit", "Edit": "edit", "MultiEdit": "edit", "NotebookEdit": "edit", "Glob": "search", "Grep": "search",
		"WebSearch": "search", "WebFetch": "fetch", "Bash": "execute", "TodoWrite": "think", "EnterPlanMode": "switch_mode", "Agent": "other", "Task": "other", "Skill": "other", "mcp__x__y": "other"} {
		if got := claudeKind(tool); got != want {
			t.Errorf("%s is %q, want %q", tool, got, want)
		}
	}
	// Every kind ends in what Approve knows, and notebook_path is a path.
	if got := inputPaths(json.RawMessage(`{"notebook_path":"/work/n.ipynb","cell_id":"c"}`)); !slices.Equal(got, []string{"/work/n.ipynb"}) {
		t.Errorf("a notebook's path = %v", got)
	}
}

func TestToolBookReadsARecordedClaudeEdit(t *testing.T) {
	// claude 2.1.353, haiku: two reads (no permission asked), an edit, a write and a shell command that writes (each asked).
	book, asks, heard := claudeBookOf(t, "claude-native-edit.jsonl", "/work/repo", nil)
	calls := book.all()
	if len(calls) != 5 || len(asks) != 3 {
		t.Fatalf("calls = %+v, asks = %+v", calls, asks)
	}
	seed, claudeMd, edit, write, run := calls[0], calls[1], calls[2], calls[3], calls[4]
	if seed.Kind != "read" || seed.Tool != "Read" || seed.Status != "completed" || !slices.Equal(seed.Paths, []string{"/work/repo/seed.txt"}) || !strings.Contains(seed.Output, "alpha beta") {
		t.Errorf("seed = %+v", seed)
	}
	if claudeMd.Kind != "read" || claudeMd.Denied != "" {
		t.Errorf("claudeMd = %+v", claudeMd)
	}
	if edit.Kind != "edit" || edit.Tool != "Edit" || edit.Status != "completed" || edit.Denied != "" || !slices.Equal(edit.Paths, []string{"/work/repo/seed.txt"}) ||
		!strings.Contains(edit.Input, `"new_string":"alpha gamma"`) || !strings.Contains(edit.Output, "updated successfully") {
		t.Errorf("edit = %+v", edit)
	}
	if write.Kind != "edit" || write.Tool != "Write" || !slices.Equal(write.Paths, []string{"/work/repo/new.txt"}) || write.Status != "completed" {
		t.Errorf("write = %+v", write)
	}
	if run.Kind != "execute" || run.Tool != "Bash" || run.Status != "completed" || run.Exit != 0 || run.Input != "cat seed.txt new.txt > both.txt && cat both.txt" ||
		run.Output != "alpha gamma\nhello" || run.Title != "Concatenate seed and new files and print result" {
		t.Errorf("run = %+v", run)
	}
	// Each call is heard when it appears (before its request is answered) and when it ends; a call that asks is heard once more, judged.
	var editHeard []string
	for _, c := range heard {
		if c.Tool == "Edit" {
			editHeard = append(editHeard, c.Status)
		}
	}
	if !slices.Equal(editHeard, []string{"in_progress", "in_progress", "completed"}) {
		t.Errorf("the edit was heard as %v", editHeard)
	}
	if asks[0].subtype != "can_use_tool" || asks[0].id != "req-1" || asks[0].denied != "" {
		t.Errorf("asks = %+v", asks)
	}
}

func TestToolBookReadsARecordedClaudeDenyAndFailure(t *testing.T) {
	// A write the client refused (the model sees a tool error with the reason), and a command that exits 2 (read-only: it asked nothing).
	book, asks, _ := claudeBookOf(t, "claude-native-deny.jsonl", "/work/repo", map[string]string{"Write": "the probe says no"})
	calls := book.all()
	if len(calls) != 2 || len(asks) != 1 {
		t.Fatalf("calls = %+v, asks = %+v", calls, asks)
	}
	write, run := calls[0], calls[1]
	if write.Tool != "Write" || write.Status != "failed" || !strings.Contains(write.Denied, "the tool Write is not allowed: the probe says no") || asks[0].denied != write.Denied {
		t.Errorf("write = %+v, ask = %+v", write, asks[0])
	}
	if run.Kind != "execute" || run.Status != "failed" || run.Exit != 2 || run.Denied != "" || run.Output != "ls: cannot access 'nosuchfile': No such file or directory" {
		t.Errorf("a command that fails = %+v", run)
	}
}

func TestToolBookReadsARecordedClaudeSubagentAndAnEditOutsideTheFolder(t *testing.T) {
	// A shell command that asks (the ask rule), a write outside the folder (allowed, like the other native brains), and a sub-agent whose own calls ask too.
	book, asks, _ := claudeBookOf(t, "claude-native-subagent.jsonl", "/work/repo", nil)
	calls := book.all()
	if len(calls) != 5 || len(asks) != 4 {
		t.Fatalf("calls = %+v, asks = %d", calls, len(asks))
	}
	ls, outside, agent, subWrite, subRun := calls[0], calls[1], calls[2], calls[3], calls[4]
	if ls.Kind != "execute" || ls.Input != "ls" || ls.Status != "completed" || ls.Output != "CLAUDE.md\nseed.txt" {
		t.Errorf("ls = %+v", ls)
	}
	if outside.Kind != "edit" || outside.Denied != "" || !slices.Equal(outside.Paths, []string{"/work/outside.txt"}) || outside.Status != "completed" {
		t.Errorf("a write outside the folder is a plain edit: %+v", outside)
	}
	if agent.Tool != "Agent" || agent.Kind != "other" || agent.Subagent != nil || agent.Status != "completed" || !strings.Contains(agent.Output, "Subagent hand-back") {
		t.Errorf("agent = %+v: it is shown, not routed", agent)
	}
	if subWrite.Kind != "edit" || subWrite.Status != "completed" || !slices.Equal(subWrite.Paths, []string{"/work/repo/sub.txt"}) || subRun.Kind != "execute" || subRun.Output != "sub-ran" {
		t.Errorf("the sub-agent's calls are ordinary calls: %+v %+v", subWrite, subRun)
	}
}

func TestClaudeNativeBrainRunsItsToolsAndAnswersEachRequest(t *testing.T) {
	b, dir, rec := newClaudeNative(t, "claude-native-edit.jsonl")
	var heard []string
	req := claudeReq(dir, []Message{{Role: User, Text: "do three steps"}})
	req.OnTool = func(c ToolCall) { heard = append(heard, c.Tool+" "+c.Status) }
	r := ask(t, b, req)

	// The usage is the result's, summed over the turn's model calls; the context is the last model call's; the cost is the process's total.
	if r.Format != FormatNative || r.TokensIn != 8+13904+40001 || r.TokensOut != 763 || r.CacheRead != 40001 || r.CacheWrite != 13904 || r.Context != 2+171+13733 ||
		r.Window != 1000000 || r.CostUSD != 0.0035631100000000004 || r.Model != "claude-haiku-5-5" || !strings.HasSuffix(r.Text, "PINEAPPLE") {
		t.Errorf("reply = %+v", r)
	}
	if r.Unfinished || len(r.Tools) != 5 || heard[0] != "Read in_progress" {
		t.Errorf("tools %d, unfinished %v, heard %q", len(r.Tools), r.Unfinished, heard)
	}
	// Three calls asked (the edit, the write, the shell command that writes), and all were allowed by the id they came with.
	answers := recorded(t, rec, "answers.jsonl")
	if len(answers) != 3 || strings.Contains(strings.Join(answers, ""), "deny") || !strings.Contains(answers[0], `"request_id":"req-1"`) || !strings.Contains(answers[2], `"request_id":"req-3"`) ||
		!strings.Contains(answers[0], `"type":"control_response"`) || !strings.Contains(answers[0], `"behavior":"allow"`) || !strings.Contains(answers[0], `"subtype":"success"`) {
		t.Errorf("answers = %q", answers)
	}
	// The prompt is one stream-json user line.
	prompts := recorded(t, rec, "prompts.jsonl")
	if len(prompts) != 1 || prompts[0] != `{"message":{"content":[{"text":"do three steps","type":"text"}],"role":"user"},"type":"user"}` {
		t.Errorf("prompts = %q", prompts)
	}

	// The process: in the working folder, the config folder in the brain's home with the person's login copied in, the system text on the command line, no display.
	var start struct {
		Args      []string
		Cwd       string
		ConfigDir string `json:"config_dir"`
		Login     string
		Home      string
		Env       []string
	}
	if err := json.Unmarshal([]byte(recorded(t, rec, "starts.jsonl")[0]), &start); err != nil {
		t.Fatal(err)
	}
	brainHome := filepath.Join(os.Getenv("XDG_STATE_HOME"), "omabrain", "homes", "claude-native-test")
	if start.Cwd != dir || start.ConfigDir != filepath.Join(brainHome, "claude") || start.Login != claudeLogin || start.Home != os.Getenv("HOME") {
		t.Errorf("start = %+v, want cwd %s and config folder in %s", start, dir, brainHome)
	}
	if !containsRun(start.Args, []string{"--append-system-prompt", "SYS @a"}) || !containsRun(start.Args, []string{"--model", "haiku", "--effort", "low"}) {
		t.Errorf("args = %q", start.Args)
	}
	for _, kv := range start.Env {
		if name, _, _ := strings.Cut(kv, "="); name == "DISPLAY" || name == "WAYLAND_DISPLAY" || name == "XAUTHORITY" || name == "CLAUDE_CODE_ENTRYPOINT" || name == "CLAUDECODE" {
			t.Errorf("the environment holds %s", kv)
		}
	}
	if info, err := os.Stat(filepath.Join(brainHome, "claude", ".credentials.json")); err != nil || info.Mode().Perm() != 0o600 {
		t.Errorf("login file: %v %v", info, err)
	}
	// The fake CLI makes the one file of its allowed Write; nothing else is in the folder (the brain writes nothing there).
	if entries, _ := os.ReadDir(dir); len(entries) != 1 || entries[0].Name() != "new.txt" {
		t.Errorf("the working folder holds %v, want only the allowed write's new.txt", entries)
	}
}

func TestClaudeNativeRefusesACallAndTheModelIsToldWhy(t *testing.T) {
	b, dir, rec := newClaudeNative(t, "claude-native-deny.jsonl")
	b.Profile.DenyTools = map[string]string{"Write": "it is not allowed in this test"}
	r := ask(t, b, claudeReq(dir, []Message{{Role: User, Text: "write denied.txt"}}))
	answers := recorded(t, rec, "answers.jsonl")
	if len(answers) != 1 || !strings.Contains(answers[0], `"behavior":"deny"`) || !strings.Contains(answers[0], `"message":"omabrain: the tool Write is not allowed: it is not allowed in this test"`) ||
		!strings.Contains(answers[0], `"request_id":"req-1"`) {
		t.Fatalf("answers = %q, want the refusal", answers)
	}
	if len(r.Tools) != 2 || r.Tools[0].Denied == "" || r.Tools[0].Status != "failed" || !r.Unfinished {
		t.Errorf("reply = %+v: a refused call leaves the round unfinished", r)
	}
	// The fake CLI writes the file of a Write it is allowed, so this bites; the live test proves it with the real CLI.
	if _, err := os.Stat(filepath.Join(dir, "denied.txt")); err == nil {
		t.Error("the refused file exists")
	}
	b2, dir2, _ := newClaudeNative(t, "claude-native-deny.jsonl")
	ask(t, b2, claudeReq(dir2, []Message{{Role: User, Text: "write denied.txt"}}))
	if data, err := os.ReadFile(filepath.Join(dir2, "denied.txt")); err != nil || string(data) != "x\n" {
		t.Errorf("with no refusal the fake CLI writes the file: %q, %v", data, err)
	}
}

func TestClaudeNativeDeniesARequestItCannotJudge(t *testing.T) {
	for name, request := range map[string]string{
		"no tool_use_id": `{"type":"control_request","request_id":"req-5","request":{"subtype":"can_use_tool","tool_name":"Write","input":{"file_path":"/work/repo/x.txt","content":"x"}}}`,
		"no tool_name":   `{"type":"control_request","request_id":"req-5","request":{"subtype":"can_use_tool","tool_use_id":"toolu_5","input":{}}}`,
	} {
		b, dir, rec := newClaudeNative(t, request+"\n"+`{"type":"result","subtype":"success","is_error":false,"stop_reason":"end_turn","result":"ok","total_cost_usd":0,"usage":{}}`)
		ask(t, b, claudeReq(dir, []Message{{Role: User, Text: "q"}}))
		answers := recorded(t, rec, "answers.jsonl")
		if len(answers) != 1 || !strings.Contains(answers[0], `"behavior":"deny"`) || strings.Contains(answers[0], `"behavior":"allow"`) || !strings.Contains(answers[0], `"request_id":"req-5"`) {
			t.Errorf("%s: answers = %q, want a refusal", name, answers)
		}
		if _, err := os.Stat(filepath.Join(dir, "x.txt")); err == nil {
			t.Errorf("%s: the file was written", name)
		}
	}
	// A request of another subtype is answered with an error, never allowed.
	b, dir, rec := newClaudeNative(t, `{"type":"control_request","request_id":"req-6","request":{"subtype":"mystery"}}`+"\n"+`{"type":"result","subtype":"success","is_error":false,"stop_reason":"end_turn","result":"ok","total_cost_usd":0,"usage":{}}`)
	ask(t, b, claudeReq(dir, []Message{{Role: User, Text: "q"}}))
	if answers := recorded(t, rec, "answers.jsonl"); len(answers) != 1 || !strings.Contains(answers[0], `"subtype":"error"`) || strings.Contains(answers[0], "allow") {
		t.Errorf("unknown subtype: answers = %q", answers)
	}
}

func TestClaudeNativeRefusesAModeChangeByTheRule(t *testing.T) {
	request := `{"type":"control_request","request_id":"req-9","request":{"subtype":"can_use_tool","tool_name":"EnterPlanMode","input":{},"tool_use_id":"toolu_9"}}`
	b, dir, rec := newClaudeNative(t, request+"\n"+`{"type":"result","subtype":"success","is_error":false,"stop_reason":"end_turn","result":"ok","total_cost_usd":0,"usage":{}}`)
	r := ask(t, b, claudeReq(dir, []Message{{Role: User, Text: "plan"}}))
	answers := recorded(t, rec, "answers.jsonl")
	if len(answers) != 1 || !strings.Contains(answers[0], `"behavior":"deny"`) || !strings.Contains(answers[0], "permission mode") {
		t.Fatalf("answers = %q", answers)
	}
	if len(r.Tools) != 1 || r.Tools[0].Kind != "switch_mode" || r.Tools[0].Denied == "" || !r.Unfinished {
		t.Errorf("reply = %+v", r)
	}
}

func TestClaudeNativeKeepsOneProcessForTheTask(t *testing.T) {
	result := func(text string) string {
		return `{"type":"result","subtype":"success","is_error":false,"stop_reason":"end_turn","result":"` + text + `","total_cost_usd":0.01,"usage":{"input_tokens":1,"output_tokens":1}}`
	}
	b, dir, rec := newClaudeNative(t, result("one"), result("two"))
	msgs := []Message{{Role: User, Text: "first"}}
	r := ask(t, b, claudeReq(dir, msgs))
	msgs = append(msgs, Message{Role: Assistant, Text: r.Text}, Message{Role: User, Text: "second"})
	r2 := ask(t, b, claudeReq(dir, msgs))
	if r.Text != "one" || r2.Text != "two" {
		t.Errorf("answers = %q %q", r.Text, r2.Text)
	}
	if starts := recorded(t, rec, "starts.jsonl"); len(starts) != 1 {
		t.Errorf("%d processes for one task, want 1", len(starts))
	}
	if prompts := recorded(t, rec, "prompts.jsonl"); len(prompts) != 2 || !strings.Contains(prompts[1], `"text":"second"`) {
		t.Errorf("prompts = %q: the second is only what is new", prompts)
	}
	// The cost is a sum since the start: the second call is charged only what it added (0.01 again in the stream, so nothing).
	if r2.CostUSD != 0 {
		t.Errorf("second cost = %v", r2.CostUSD)
	}
}

func TestClaudeNativeRefusesALeftoverRequest(t *testing.T) {
	// A background sub-agent's request that comes after the turn's result has no prompt waiting for it: the CLI waits for an answer, so it gets a refusal.
	in := &sink{}
	p := &liveProc{stdin: in, lines: make(chan []byte, 4), exited: make(chan struct{}), native: true}
	p.lines <- []byte(`{"type":"control_request","request_id":"req-7","request":{"subtype":"can_use_tool","tool_name":"Write","input":{"file_path":"/work/a.txt"},"tool_use_id":"toolu_7"}}` + "\n")
	p.lines <- []byte(`{"type":"system","subtype":"status"}` + "\n")
	if !p.inStep() {
		t.Fatal("a process with leftover lines and no result is in step")
	}
	deadline := time.Now().Add(2 * time.Second)
	for !strings.Contains(in.String(), `"request_id":"req-7"`) && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	if got := in.String(); !strings.Contains(got, `"request_id":"req-7"`) || !strings.Contains(got, `"behavior":"deny"`) || strings.Contains(got, `"behavior":"allow"`) {
		t.Errorf("the leftover request was answered with %q, want the refusal", got)
	}
}

func TestClaudeNativeAnswersARequestItDoesNotServeWithAnError(t *testing.T) {
	in := &sink{}
	p := &liveProc{stdin: in, native: true, book: newToolBook("/work")}
	p.claudeAnswer(context.Background(), []byte(`{"type":"control_request","request_id":"req-3","request":{"subtype":"hook_callback","callback_id":"cb1"}}`+"\n"))
	deadline := time.Now().Add(2 * time.Second)
	for !strings.Contains(in.String(), "req-3") && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	if got := in.String(); !strings.Contains(got, `"subtype":"error"`) || !strings.Contains(got, `"request_id":"req-3"`) || !strings.Contains(got, "hook_callback") {
		t.Errorf("answer = %q", got)
	}
}

func TestClaudeNativeLoginRefreshGoesBackToThePersonsFile(t *testing.T) {
	b, dir, _ := newClaudeNative(t, `{"type":"result","subtype":"success","is_error":false,"stop_reason":"end_turn","result":"ok","total_cost_usd":0,"usage":{}}`)
	ask(t, b, claudeReq(dir, []Message{{Role: User, Text: "q"}}))
	private := filepath.Join(os.Getenv("XDG_STATE_HOME"), "omabrain", "homes", "claude-native-test", "claude", ".credentials.json")
	refreshed := `{"claudeAiOauth":{"accessToken":"a2","refreshToken":"r2"}}`
	if err := os.WriteFile(private, []byte(refreshed), 0o600); err != nil {
		t.Fatal(err)
	}
	b.Release("s") // the process ends: the refresh it made goes back, so the person's own claude is not left with a spent refresh token
	got, err := os.ReadFile(filepath.Join(os.Getenv("HOME"), ".claude", ".credentials.json"))
	if err != nil || string(got) != refreshed {
		t.Errorf("the person's login = %q, %v", got, err)
	}
}

func TestParseClaudeNativeCases(t *testing.T) {
	line := func(s string) string { return s + "\n" }
	assistant := func(parent, usage string) string {
		return line(`{"type":"assistant","message":{"role":"assistant","content":[{"type":"text","text":"x"}],"usage":` + usage + `},"parent_tool_use_id":` + parent + `}`)
	}
	result := func(stop string) string {
		return line(`{"type":"result","subtype":"success","is_error":false,"stop_reason":"` + stop + `","result":"done","total_cost_usd":0.5,"usage":{"input_tokens":10,"cache_read_input_tokens":90,"output_tokens":3}}`)
	}
	init := line(`{"type":"system","subtype":"init","model":"claude-haiku-5-5","tools":["Bash","Read"]}`)
	r, err := parseClaudeNative([]byte(init + assistant("null", `{"input_tokens":1,"cache_read_input_tokens":100,"cache_creation_input_tokens":9,"output_tokens":1}`) +
		assistant(`"toolu_1"`, `{"input_tokens":5,"cache_read_input_tokens":5000}`) + result("end_turn")))
	if err != nil || r.Context != 110 || r.TokensIn != 100 || r.Text != "done" || r.Model != "claude-haiku-5-5" || r.Truncated || r.Format != FormatNative {
		t.Errorf("a sub-agent's usage is not the context, and the tools list is no fault: %+v, %v", r, err)
	}
	if r, _ := parseClaudeNative([]byte(init + result("max_tokens"))); !r.Truncated {
		t.Errorf("max_tokens: %+v", r)
	}
	if _, err := parseClaudeNative([]byte(init)); err != ErrNoResult {
		t.Errorf("no result: %v", err)
	}
	if _, err := parseClaudeNative([]byte(init + line(`{"type":"result","subtype":"error_max_turns","is_error":true,"result":"too many turns"}`))); err == nil || !strings.Contains(err.Error(), "too many turns") {
		t.Errorf("an error result: %v", err)
	}
	// The same stream is a broken lock for the tools-off brain.
	if _, err := parseClaudeStream([]byte(init + assistant("null", `{}`))); err == nil {
		t.Error("the tools-off parser accepted a tools list")
	}
}

func TestTwoClaudeNativeSessionsDoNotLoseARefreshedLogin(t *testing.T) {
	// The brain's home is shared by every process: A refreshes the login in it (R1 to R2), B starts while the person's file still holds
	// the spent R1, and A ends. B must not copy R1 over R2, and the person's file must end with R2.
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("CLAUDE_CONFIG_DIR", "")
	t.Setenv("OMARCHY_AGENT_CLAUDE_HOME", "")
	person := filepath.Join(home, ".claude", ".credentials.json")
	write := func(path, text string, at time.Time) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.Chtimes(path, at, at); err != nil {
			t.Fatal(err)
		}
	}
	r := func(n string) string { return `{"claudeAiOauth":{"refreshToken":"` + n + `"}}` }
	t0 := time.Now().Add(-time.Hour)
	write(person, r("R1"), t0)
	p, err := LoadProfile("claude-native")
	if err != nil {
		t.Fatal(err)
	}
	brainHome := t.TempDir()
	private := filepath.Join(brainHome, "claude", ".credentials.json")
	read := func(path string) string {
		data, _ := os.ReadFile(path)
		return string(data)
	}

	a, err := p.preparePrivate(brainHome, os.Environ()) // A starts: the person's R1 is copied in
	if err != nil || read(private) != r("R1") {
		t.Fatalf("A's copy = %q, %v", read(private), err)
	}
	write(private, r("R2"), time.Now()) // A's CLI refreshes
	b, err := p.preparePrivate(brainHome, os.Environ())
	if err != nil || read(private) != r("R2") {
		t.Fatalf("B's start copied the spent token over the refreshed one: %q, %v", read(private), err)
	}
	a[0].syncBack() // A ends
	if got := read(person); got != r("R2") {
		t.Errorf("the person's login = %q, want R2", got)
	}
	b[0].syncBack() // B ends: the person's file is no longer the one it copied, so it leaves it
	if got := read(person); got != r("R2") {
		t.Errorf("after B the person's login = %q, want R2", got)
	}

	// The person's own claude refreshes (R3, newer than the private copy): the next start copies it in.
	write(person, r("R3"), time.Now().Add(time.Minute))
	if _, err := p.preparePrivate(brainHome, os.Environ()); err != nil || read(private) != r("R3") {
		t.Errorf("a newer login of the person was not copied in: %q, %v", read(private), err)
	}
	// A private copy that is cut off is not kept: the person's is copied.
	write(private, `{"claudeAi`, time.Now().Add(time.Hour))
	if _, err := p.preparePrivate(brainHome, os.Environ()); err != nil || read(private) != r("R3") {
		t.Errorf("a partial private login was kept: %q, %v", read(private), err)
	}
}

func TestAnEndingNativeProcessCopiesTheLoginBackUnderTheLoginLock(t *testing.T) {
	person := filepath.Join(t.TempDir(), "login.json")
	private := filepath.Join(t.TempDir(), "login.json")
	for path, text := range map[string]string{person: `{"v":1}`, private: `{"v":2}`} {
		if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	var events []string
	p := &liveProc{login: []loginCopy{{src: person, dst: private, orig: []byte(`{"v":1}`)}}, relock: func(context.Context) (func(), error) {
		events = append(events, "lock")
		return func() { events = append(events, "unlock") }, nil
	}}
	p.syncLogin()
	if got, _ := os.ReadFile(person); string(got) != `{"v":2}` || strings.Join(events, ",") != "lock,unlock" {
		t.Errorf("person's login %q, events %v: the copy back is made between lock and unlock", got, events)
	}
	// A process that holds the lock for its life does not take it again.
	events = nil
	p.unlock, p.relock = func() {}, nil
	p.syncLogin()
	if len(events) != 0 {
		t.Errorf("events = %v", events)
	}
}

var runnerDef = AgentDef{Name: "runner", Description: "Runs commands and returns clean output.", Prompt: "Only run the command; return its output."}

func TestClaudeNativeTellsTheCLIOfOmabrainsAgents(t *testing.T) {
	p, err := LoadProfile("claude-native")
	if err != nil {
		t.Fatal(err)
	}
	args, err := p.AgentArgs([]AgentDef{runnerDef, {Name: "bare", Prompt: "x"}})
	want := `{"bare":{"description":"bare","prompt":"x"},"runner":{"description":"Runs commands and returns clean output.","prompt":"Only run the command; return its output."}}`
	if err != nil || !slices.Equal(args, []string{"--agents", want}) {
		t.Errorf("agent args = %q, %v; want --agents with %s (sorted, a definition with no description named by its name)", args, err, want)
	}
	if none, err := p.AgentArgs(nil); err != nil || none != nil {
		t.Errorf("no definitions: %q, %v", none, err)
	}
	if _, err := p.AgentArgs([]AgentDef{{Name: "big", Prompt: strings.Repeat("x", maxWord)}}); err == nil {
		t.Error("a definition too long for a command word was accepted")
	}

	// The command line of a real call carries them (and another set is another process).
	b, dir, rec := newClaudeNative(t, `{"type":"result","subtype":"success","is_error":false,"stop_reason":"end_turn","result":"ok","total_cost_usd":0,"usage":{}}`)
	req := claudeReq(dir, []Message{{Role: User, Text: "q"}})
	req.Agents = []AgentDef{runnerDef}
	ask(t, b, req)
	var start struct{ Args []string }
	if err := json.Unmarshal([]byte(recorded(t, rec, "starts.jsonl")[0]), &start); err != nil {
		t.Fatal(err)
	}
	if !containsRun(start.Args, []string{"--agents", `{"runner":{"description":"Runs commands and returns clean output.","prompt":"Only run the command; return its output."}}`}) {
		t.Errorf("the CLI was started with %q", start.Args)
	}
}

func TestClaudeNativeRoutesAnAgentCallThatNamesADefinition(t *testing.T) {
	// A real stream (claude 2.1.353, haiku): the CLI lists `runner` among its agents, and its Agent tool asks
	// before it starts one, naming the type `subagent_type`.
	b, dir, rec := newClaudeNative(t, "claude-native-agent.jsonl")
	var requests []SubagentRequest
	var heard []ToolCall
	req := claudeReq(dir, []Message{{Role: User, Text: "use the runner agent"}})
	req.Agents = []AgentDef{runnerDef}
	req.OnTool = func(c ToolCall) { heard = append(heard, c) }
	req.OnSubagent = func(_ context.Context, r SubagentRequest) SubagentResult {
		requests = append(requests, r)
		return SubagentResult{Brain: "claude-native", Model: "haiku", Summary: "hi", Commands: []SubagentCommand{{Line: "echo hi", Exit: 0}}}
	}
	r := ask(t, b, req)

	if len(requests) != 1 || requests[0].ID != "toolu_01" || requests[0].Agent != "runner" || requests[0].Prompt != "run echo hi" || requests[0].Description != "Run echo hi" {
		t.Fatalf("routed requests = %+v", requests)
	}
	// The CLI is refused its own run, and told why: the reason is the child's report.
	answers := recorded(t, rec, "answers.jsonl")
	if len(answers) != 1 || !strings.Contains(answers[0], `"behavior":"deny"`) || strings.Contains(answers[0], `"behavior":"allow"`) ||
		!strings.Contains(answers[0], "run by omabrain as a child turn of the agent runner") || !strings.Contains(answers[0], `Agent runner routed to claude-native/haiku\nSummary:\nhi\nCommands:\necho hi: exit 0`) {
		t.Errorf("answers = %q", answers)
	}
	if len(r.Tools) != 1 {
		t.Fatalf("tools = %+v", r.Tools)
	}
	call := r.Tools[0]
	if call.Tool != "Agent" || call.Denied != "routed by omabrain" || call.Status != "failed" || call.Subagent == nil || call.Subagent.Result == nil || call.Subagent.Result.Summary != "hi" || call.Subagent.Request.Agent != "runner" {
		t.Errorf("the call = %+v", call)
	}
	if last := heard[len(heard)-1]; last.Subagent == nil || last.Subagent.Result == nil {
		t.Errorf("the finished routed call was not heard: %+v", heard)
	}
	// The refusal carried the report and the model answered from it: the round is finished, so the loop adds no paid round.
	if r.Unfinished {
		t.Errorf("a routed Agent call left the round unfinished: %+v", r)
	}
}

func TestClaudeNativeLeavesAnAgentCallOfTheCLIsOwnToTheCLI(t *testing.T) {
	// An Agent call naming no definition (a type of the CLI's own) is allowed, as before: the CLI runs it, and the call says so.
	b, dir, rec := newClaudeNative(t, "claude-native-agent-own.jsonl")
	req := claudeReq(dir, []Message{{Role: User, Text: "look around"}})
	req.Agents = []AgentDef{runnerDef}
	req.OnSubagent = func(context.Context, SubagentRequest) SubagentResult {
		t.Error("a call naming no definition was routed")
		return SubagentResult{}
	}
	r := ask(t, b, req)
	answers := recorded(t, rec, "answers.jsonl")
	if len(answers) != 1 || !strings.Contains(answers[0], `"behavior":"allow"`) {
		t.Errorf("answers = %q, want the call allowed", answers)
	}
	if len(r.Tools) != 1 || r.Tools[0].Denied != "" || r.Tools[0].Subagent != nil || r.Tools[0].Status != "completed" || !strings.Contains(r.Tools[0].Title, "run by the CLI itself, not routed by omabrain") {
		t.Errorf("tools = %+v", r.Tools)
	}
}

func TestSubagentInputReadsClaudesSubagentType(t *testing.T) {
	got := subagentInput([]byte(`{"description":"d","prompt":"p","subagent_type":"runner","run_in_background":true}`), "t1")
	if got != (SubagentRequest{ID: "t1", Agent: "runner", Description: "d", Prompt: "p", Background: true}) {
		t.Errorf("request = %+v", got)
	}
	if got := subagentInput([]byte(`{"agent":"a","subagent_type":"b","prompt":"p"}`), "t2"); got.Agent != "a" {
		t.Errorf("agent = %q, want the named field first", got.Agent)
	}
}
