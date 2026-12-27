package brain

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/bmaltais/omabrain/internal/gitfact"
)

// The grok-native tests run the fake native CLI (native_fake_test.go) as
// `grok agent stdio`, on streams recorded from grok 1.0.106 on 2026-12-18
// (testdata/streams/grok-native-*.jsonl, cut of the notices that carry no call
// and the ids of the tokens; the folders are /work/repo and /work/outside.txt).

func newGrokNative(t *testing.T, script ...string) (b *AgentCLI, dir, rec string) {
	t.Helper()
	// A login of the person's, to be copied into the brain's private home.
	person := t.TempDir()
	t.Setenv("HOME", person)
	t.Setenv("GROK_HOME", "")
	if err := os.MkdirAll(filepath.Join(person, ".grok"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(person, ".grok", "auth.json"), []byte(`{"token":"person"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	b, dir, rec = newNativeOf(t, "grok-native", script...)
	run := func(args ...string) {
		cmd := exec.Command("git", args...)
		cmd.Dir, cmd.Env = dir, append(gitfact.CleanEnv(os.Environ()), "GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_NOSYSTEM=1")
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	run("init", "-q")
	run("config", "user.name", "Test Person")
	run("config", "user.email", "person@example.com")
	return b, dir, rec
}

func grokReq(dir string, msgs []Message) Request {
	return Request{System: "SYS @a", Messages: msgs, Model: "grok-4.7", Effort: "low", Session: "s", Dir: dir}
}

func TestGrokNativeProfile(t *testing.T) {
	p, err := LoadProfile("grok-native")
	if err != nil {
		t.Fatal(err)
	}
	if !p.Native() || p.Base != "" || p.Provider("grok-native") != "grok" || p.Exe != "grok" || !p.Live || p.Dialect != "acp" {
		t.Errorf("native %v, base %q, provider %q, exe %q, live %v, dialect %q", p.Native(), p.Base, p.Provider("grok-native"), p.Exe, p.Live, p.Dialect)
	}
	if p.DefaultModel != "grok-4.7" || !slices.Equal(p.Models, []string{"grok-4.7", "grok-4.7-build-fast", "grok-4.6", "grok-4.5"}) || !slices.Equal(p.Efforts, []string{"low", "medium", "high", "xhigh"}) ||
		!slices.Equal(p.ModelEfforts["grok-4.5"], []string{"low", "medium", "high"}) || p.Window != 256000 || p.PromptBytes != 99000 {
		t.Errorf("the catalog is grok's: %+v", p)
	}
	if len(p.ToolsOff) != 0 || len(p.Checks) != 0 || len(p.Argv) != 4 || p.Argv[1] != "agent" || p.Argv[3] != "stdio" {
		t.Errorf("a native profile has no tool lock and no self-check: %+v", p)
	}
	if cfg := p.Files["home/.grok/config.toml"]; len(p.Files) != 1 || !strings.Contains(cfg, "[permission]\nask = [\"Bash\"]") {
		t.Errorf("without its ask rule grok runs read-only commands unasked, and no hook judges them: %q", p.Files)
	}
	if p.EscapeAt != "" || p.PromptPrefix != "Input:\n" || !p.GitIdentity || p.DenyTools["use_tool"] == "" {
		t.Errorf("the prompt keeps its first line (a leading / is a slash command) and not the @ mark: %q %q %v %v", p.EscapeAt, p.PromptPrefix, p.GitIdentity, p.DenyTools)
	}
	// The home and the login are grok's: private to the brain, with the login copied in.
	if len(p.Login) != 1 || p.Private["HOME"] == "" || p.Private["GROK_HOME"] == "" {
		t.Errorf("home and login: %v %v", p.Private, p.Login)
	}
	argv, err := p.Command("/bin/grok", "SYS", "grok-4.7", "high")
	if err != nil || strings.Join(argv, " ") != "/bin/grok agent --no-leader stdio" {
		t.Errorf("argv = %v, %v: the system text, the model and the effort go over ACP, not on the command line", argv, err)
	}
	for name, data := range map[string]string{
		"acp config with a bad key":    "exe = \"grok\"\nargv = [\"{exe}\"]\nmode = \"native\"\ndialect = \"acp\"\nlive = true\nacp_config = { speed = \"x\" }",
		"acp session on a plain stdin": "exe = \"grok\"\nargv = [\"{exe}\"]\nchecks = [\"q\"]\nstdin = \"text\"\nacp_session = { rules = \"x\" }",
		"grok with its tools off":      "exe = \"grok\"\nargv = [\"{exe}\"]\nchecks = [\"q\"]\ndialect = \"acp\"\nlive = true",
	} {
		if _, err := ParseProfile([]byte(data)); err == nil {
			t.Errorf("%s was accepted", name)
		}
	}
}

func TestToolBookReadsARecordedGrokTurn(t *testing.T) {
	// grok 1.0.106, grok-4.7: an edit, a shell command, a read, and an edit of a file outside the folder.
	calls := bookOf(t, "grok-native-edit.jsonl", "/work/repo").all()
	if len(calls) != 4 {
		t.Fatalf("calls = %+v", calls)
	}
	edit, git, read, outside := calls[0], calls[1], calls[2], calls[3]
	if edit.Kind != "edit" || edit.Tool != "search_replace" || edit.Status != "completed" || edit.Denied != "" || !slices.Equal(edit.Paths, []string{"/work/repo/hello.txt"}) ||
		edit.Title != "Edit `/work/repo/hello.txt`" {
		t.Errorf("edit = %+v", edit)
	}
	if git.Kind != "execute" || git.Input != "git config user.name" || git.Output != "probe\n" || git.Exit != 0 || git.Status != "completed" || git.Title != "Execute `git config user.name`" {
		t.Errorf("shell = %+v", git)
	}
	if read.Kind != "read" || read.Status != "completed" || !strings.Contains(read.Output, "seed") || !slices.Equal(read.Paths, []string{"/work/repo/seed.txt"}) {
		t.Errorf("read = %+v", read)
	}
	if outside.Kind != "edit" || outside.Denied != "" || !slices.Equal(outside.Paths, []string{"/work/outside.txt"}) {
		t.Errorf("an edit outside the folder is a plain edit: %+v", outside)
	}
}

func TestOutputOfAFailingCommandWithNothingToSay(t *testing.T) {
	book := newToolBook("/work/repo")
	for _, line := range []string{
		`{"method":"session/update","params":{"update":{"sessionUpdate":"tool_call","toolCallId":"c","title":"run_terminal_command","rawInput":{"command":"false"},"_meta":{"x.ai/tool":{"name":"run_terminal_command"}}}}}`,
		`{"method":"session/update","params":{"update":{"sessionUpdate":"tool_call_update","toolCallId":"c","kind":"execute","title":"Execute ` + "`false`" + `","rawInput":{"command":"false"}}}}`,
		`{"method":"session/update","params":{"update":{"sessionUpdate":"tool_call_update","toolCallId":"c","status":"in_progress","rawOutput":{"type":"Bash","exit_code":0}}}}`,
		`{"method":"session/update","params":{"update":{"sessionUpdate":"tool_call_update","toolCallId":"c","status":"completed","content":[{"type":"content","content":{"type":"text","text":""}}],"rawOutput":{"type":"Bash","exit_code":1}}}}`,
	} {
		m, _ := decodeACP([]byte(line))
		book.feed(m)
	}
	if c := book.all()[0]; c.Exit != 1 || c.Status != "completed" || c.Title != "Execute `false`" || c.Tool != "run_terminal_command" {
		t.Errorf("call = %+v", c)
	}
}

func TestGrokNativeBrainRunsItsToolsAndAllowsAnEditOutside(t *testing.T) {
	b, dir, rec := newGrokNative(t, "grok-native-edit.jsonl")
	var heard []string
	req := grokReq(dir, []Message{{Role: User, Text: "do four steps"}})
	req.OnTool = func(c ToolCall) { heard = append(heard, c.Kind+" "+c.Status) }
	r := ask(t, b, req)

	// What the prompt cost, in its own response (the usage is the prompt's, not a sum), and the last message of the main session.
	if r.Format != FormatNative || r.Model != "grok-4.7" || r.TokensIn != 77355 || r.CacheRead != 61824 || r.TokensOut != 481 || r.Context != 17764 ||
		r.CostUSD < 0.0220 || r.CostUSD > 0.0221 || !strings.HasPrefix(r.Text, "Done.") {
		t.Errorf("reply = %+v", r)
	}
	if r.Unfinished || len(r.Tools) != 4 {
		t.Errorf("no call was refused, so the round is finished: %+v", r)
	}
	// All three permission requests were allowed, the edit outside the folder included.
	answers := recorded(t, rec, "answers.jsonl")
	if len(answers) != 3 || strings.Contains(strings.Join(answers, ""), "reject") {
		t.Errorf("answers = %q, want the edit, the shell command and the edit outside allowed", answers)
	}
	if got := r.Tools[3]; got.Denied != "" {
		t.Errorf("the edit outside = %+v", got)
	}
	if len(heard) < 8 || heard[0] != "edit pending" { // grok's first word of a call has no kind, but its tool's
		t.Errorf("heard %q", heard)
	}

	// The session: no fs and no terminal offered, so grok runs its own tools; the system text is in `rules`, the model and the effort are config options.
	var init struct {
		Caps struct {
			FS       struct{ ReadTextFile, WriteTextFile bool } `json:"fs"`
			Terminal bool                                       `json:"terminal"`
			Meta     any                                        `json:"_meta"`
		} `json:"clientCapabilities"`
	}
	if err := json.Unmarshal([]byte(recorded(t, rec, "initializes.jsonl")[0]), &init); err != nil || init.Caps.FS.ReadTextFile || init.Caps.FS.WriteTextFile || init.Caps.Terminal || init.Caps.Meta != nil {
		t.Errorf("initialize = %+v, %v", init, err)
	}
	var session struct {
		Cwd  string
		Meta struct{ Rules string } `json:"_meta"`
	}
	if err := json.Unmarshal([]byte(recorded(t, rec, "sessions.jsonl")[0]), &session); err != nil || session.Cwd != dir || session.Meta.Rules != "SYS @a" {
		t.Errorf("session/new = %+v, %v (the system text is whole: grok-native sets no @ mark)", session, err)
	}
	opts := recorded(t, rec, "options.jsonl")
	if len(opts) != 2 || !strings.Contains(opts[0], `"configId":"model"`) || !strings.Contains(opts[0], `"value":"grok-4.7"`) ||
		!strings.Contains(opts[1], `"configId":"reasoning_effort"`) || !strings.Contains(opts[1], `"value":"low"`) {
		t.Errorf("config options = %q", opts)
	}
	prompts := recorded(t, rec, "prompts.jsonl")
	if len(prompts) != 1 || !strings.Contains(prompts[0], `"text":"Input:\ndo four steps"`) {
		t.Errorf("prompts = %q (the first line keeps a leading slash from being a command)", prompts)
	}

	// The process: in the folder, the home and login private to the brain, the person's git identity in its environment.
	var start struct {
		Args              []string
		Cwd, Home, Login  string
		GrokHome          string `json:"grok_home"`
		Author, Committer string
	}
	if err := json.Unmarshal([]byte(recorded(t, rec, "starts.jsonl")[0]), &start); err != nil {
		t.Fatal(err)
	}
	brainHome := filepath.Join(os.Getenv("XDG_STATE_HOME"), "omabrain", "homes", "grok-native-test")
	if start.Cwd != dir || start.Home != filepath.Join(brainHome, "home") || start.GrokHome != filepath.Join(brainHome, "home", ".grok") || start.Login != `{"token":"person"}` {
		t.Errorf("start = %+v, want cwd %s and home %s", start, dir, brainHome)
	}
	if start.Author != "Test Person <person@example.com>" || start.Committer != start.Author {
		t.Errorf("the identity of the person's git config: author %q committer %q", start.Author, start.Committer)
	}
	if !slices.Equal(start.Args, []string{"agent", "--no-leader", "stdio"}) {
		t.Errorf("argv = %v", start.Args)
	}
	if entries, _ := os.ReadDir(dir); len(entries) != 1 || entries[0].Name() != ".git" {
		t.Errorf("the working folder holds %v: the brain writes nothing there", entries)
	}
	b.Release("s")
	if _, err := os.Stat(brainHome); err != nil {
		t.Errorf("the home went with the process: %v", err)
	}
}

func TestGrokNativeSubagentCallIsRoutedAndRejected(t *testing.T) {
	script := strings.Join([]string{
		`{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"S1","update":{"sessionUpdate":"agent_thought_chunk","content":{"type":"text","text":"Spawning a subagent."}}}}`,
		`{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"S1","update":{"sessionUpdate":"tool_call","toolCallId":"child-1","title":"spawn_subagent","rawInput":{"description":"Create sub.txt with hi","prompt":"Create sub.txt in /work/repo with hi.","background":false},"_meta":{"x.ai/tool":{"name":"spawn_subagent","kind":"task"}}}}}`,
		`{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"S1","update":{"sessionUpdate":"tool_call_update","toolCallId":"child-1","kind":"other","title":"Create sub.txt with hi","rawInput":{"description":"Create sub.txt with hi","prompt":"Create sub.txt in /work/repo with hi.","run_in_background":false},"_meta":{"x.ai/tool":{"name":"spawn_subagent","kind":"task"}}}}}`,
		`{"jsonrpc":"2.0","id":0,"method":"session/request_permission","params":{"sessionId":"S1","toolCall":{"toolCallId":"child-1","kind":"other","title":"Create sub.txt with hi","rawInput":{"description":"Create sub.txt with hi","prompt":"Create sub.txt in /work/repo with hi.","run_in_background":false},"_meta":{"x.ai/tool":{"name":"spawn_subagent","kind":"task"}}},"options":[{"optionId":"allow-once","kind":"allow_once"},{"optionId":"reject-once","kind":"reject_once"}]}}`,
		`{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"S1","update":{"sessionUpdate":"tool_call_update","toolCallId":"child-1","status":"failed","content":[{"type":"content","content":{"type":"text","text":"User rejected the execution for tool spawn_subagent"}}],"_meta":{"toolNotRun":"rejected"}}}}`,
		`{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"S1","update":{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"PINEAPPLE"}}}}`,
		`{"jsonrpc":"2.0","id":ID,"result":{"stopReason":"cancelled"}}`,
	}, "\n")
	b, dir, rec := newGrokNative(t, script)
	var requested SubagentRequest
	req := grokReq(dir, []Message{{Role: User, Text: "have a sub-agent make sub.txt"}})
	req.OnSubagent = func(_ context.Context, child SubagentRequest) SubagentResult {
		requested = child
		return SubagentResult{Brain: "local", Summary: "Child summary."}
	}
	r := ask(t, b, req)

	if requested.Description != "Create sub.txt with hi" || requested.Prompt != "Create sub.txt in "+dir+" with hi." {
		t.Errorf("routed request = %+v", requested)
	}
	if len(r.Tools) != 1 || r.Tools[0].Tool != "spawn_subagent" || r.Tools[0].Denied != "routed by omabrain" ||
		r.Tools[0].Subagent == nil || r.Tools[0].Subagent.Result == nil || r.Tools[0].Subagent.Result.Summary != "Child summary." {
		t.Errorf("routed call = %+v", r.Tools)
	}
	if answers := recorded(t, rec, "answers.jsonl"); len(answers) != 1 || !strings.Contains(answers[0], `"optionId":"reject-once"`) {
		t.Errorf("answers = %q: the provider's subagent call must be rejected", answers)
	}
	if strings.TrimSpace(r.Text) != "" || !r.Unfinished {
		t.Errorf("reply = %+v: the denied call needs a continuation with the child summary", r)
	}
}

func TestGrokNativeRefusesTheMetaToolThatReachesTheAccountsConnectors(t *testing.T) {
	// use_tool asks permission as an `other` call, which the rule allows: the profile refuses it by name. Recorded with a tool that does not exist.
	b, dir, rec := newGrokNative(t, "grok-native-usetool.jsonl")
	r := ask(t, b, grokReq(dir, []Message{{Role: User, Text: "use a tool"}}))
	answers := recorded(t, rec, "answers.jsonl")
	if len(answers) != 1 || !strings.Contains(answers[0], `"optionId":"reject-once"`) {
		t.Fatalf("answers = %q, want the refusal", answers)
	}
	if len(r.Tools) != 1 || !strings.Contains(r.Tools[0].Denied, "use_tool is not allowed") || r.Tools[0].Status != "failed" || !r.Unfinished {
		t.Errorf("reply = %+v", r)
	}
}

func TestGrokNativeProcessIsKeptAndANewModelOrEffortStartsAnother(t *testing.T) {
	edit := string(fixture(t, "grok-native-usetool.jsonl"))
	b, dir, rec := newGrokNative(t, edit, edit, edit)
	msgs := []Message{{Role: User, Text: "request"}}
	r1 := ask(t, b, grokReq(dir, msgs))
	msgs = append(msgs, Message{Role: Assistant, Text: NoAnswer(r1.Text)}, Message{Role: User, Text: "Continue."})
	r2 := ask(t, b, grokReq(dir, msgs))
	if r1.Fresh != 0 || r2.Fresh != 1 || len(recorded(t, rec, "starts.jsonl")) != 1 {
		t.Errorf("fresh %d then %d, starts %d: the process is kept", r1.Fresh, r2.Fresh, len(recorded(t, rec, "starts.jsonl")))
	}
	// The model and the effort are not on the command line, but they are what the process was started with.
	req := grokReq(dir, msgs)
	req.Effort = "high"
	if r3 := ask(t, b, req); !r3.Replayed || len(recorded(t, rec, "starts.jsonl")) != 2 {
		t.Errorf("a new effort must start a new process: %+v", r3)
	}
}

func TestGrokNativeLoginIsCopiedBackAndTheLockIsNotHeldWhileItLives(t *testing.T) {
	b, dir, rec := newGrokNative(t, "grok-native-usetool.jsonl")
	person := os.Getenv("HOME")
	if err := os.WriteFile(filepath.Join(rec, "refresh"), []byte(`{"token":"refreshed"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	ask(t, b, grokReq(dir, []Message{{Role: User, Text: "q"}}))

	// The process lives between rounds; another call of the login (another brain) must not wait for it.
	lock, err := b.Profile.lockLogin(withTimeout(t, time.Second))
	if err != nil {
		t.Fatalf("the process holds the login lock while it lives: %v", err)
	}
	lock()

	// When it ends, what it refreshed goes back to the person's file, under the lock.
	b.Release("s")
	got, err := os.ReadFile(filepath.Join(person, ".grok", "auth.json"))
	if err != nil || string(got) != `{"token":"refreshed"}` {
		t.Errorf("the person's login = %q, %v, want the refreshed one", got, err)
	}
}

func withTimeout(t *testing.T, d time.Duration) context.Context {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), d)
	t.Cleanup(cancel)
	return ctx
}

func TestGrokNativeCancelledPromptWithNoRefusalIsUnfinished(t *testing.T) {
	// The CLI ended the prompt itself (cancelled) after some words and a call: the loop asks for the rest.
	cancelled := `{"jsonrpc":"2.0","id":ID,"result":{"stopReason":"cancelled","_meta":{"sessionId":"S1"}}}`
	b, dir, _ := newGrokNative(t, `{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"S1","update":{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"half"}}}}`+"\n"+cancelled)
	if r := ask(t, b, grokReq(dir, []Message{{Role: User, Text: "q"}})); !r.Unfinished || r.Text != "half" {
		t.Errorf("reply = %+v", r)
	}
}
