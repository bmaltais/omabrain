package brain

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// The agy-native tests run the fake native CLI (native_fake_test.go) as `agy acp`,
// on streams recorded from agy 1.6.1 on 2026-12-20 (testdata/streams/agy-native-*.jsonl,
// cut of the notices that carry no call, and of the session ids; the folders are
// /work/repo and /work/outside.txt). The login is a fake `secret-tool` that answers for
// agy's keyring entry.

const agyToken = `{"token":{"access_token":"a","refresh_token":"r"}}`

func newAgyNative(t *testing.T, script ...string) (b *AgentCLI, dir, rec string) {
	t.Helper()
	t.Setenv("HOME", t.TempDir())
	bin := t.TempDir()
	tool := "#!/bin/sh\n[ \"$*\" = \"lookup service gemini username antigravity-unified\" ] && printf '%s' '" + agyToken + "'\n"
	if err := os.WriteFile(filepath.Join(bin, "secret-tool"), []byte(tool), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	return newNativeOf(t, "agy-native", script...)
}

func agyReq(dir string, msgs []Message) Request {
	return Request{System: "SYS @a", Messages: msgs, Model: "gemini-helium", Effort: "low", Session: "s", Dir: dir}
}

func TestAgyNativeProfile(t *testing.T) {
	p, err := LoadProfile("agy-native")
	if err != nil {
		t.Fatal(err)
	}
	if !p.Native() || p.Provider("agy-native") != "agy" || !p.Live || p.Stdin != "acp" || p.Base != "" || p.Exe != "agy" {
		t.Errorf("native %v, provider %q, live %v, stdin %q, exe %q", p.Native(), p.Provider("agy-native"), p.Live, p.Stdin, p.Exe)
	}
	if len(p.ToolsOff) != 0 || len(p.Checks) != 0 || p.Resumes() || !slices.Equal(p.Argv, []string{"{exe}", "acp"}) || !p.GitIdentity {
		t.Errorf("a native profile has no tool lock and no self-check: %+v", p)
	}
	if !slices.Equal(p.Models, []string{"gemini-helium", "gemini-4-hydrogen"}) || p.DefaultModel != "gemini-helium" || !slices.Equal(p.Efforts, []string{"low", "medium", "high", "xhigh"}) || p.Window != 1048576 {
		t.Errorf("catalog: %v %q %v %d", p.Models, p.DefaultModel, p.Efforts, p.Window)
	}
	// The person's folders are out of reach: a private home, no D-Bus session (so no keyring), the login from the keyring in a file there.
	if p.Private["HOME"] == "" || p.Env["DBUS_SESSION_BUS_ADDRESS"] != "disabled:" || len(p.Login) != 1 || len(p.Login[0].From) != 0 ||
		!slices.Equal(p.Login[0].Keyring, []string{"service", "gemini", "username", "antigravity-unified"}) || !p.inPrivate(p.Login[0].Into) {
		t.Errorf("home and login: %v %v %v", p.Private, p.Env, p.Login)
	}
	if p.ACPSession["antigravity.systemPrompt.append"] != "{system}" || p.ACPConfig["model"] != "model" || p.ACPConfig["effort"] != "thought_level" {
		t.Errorf("acp session %v, config %v", p.ACPSession, p.ACPConfig)
	}
	if rules := p.Files["home/.gemini/antigravity-cli/settings.json"]; !strings.Contains(rules, `"write_file(*)"`) || !strings.Contains(rules, `"edit_file(*)"`) {
		t.Errorf("settings the CLI starts with: %q", rules)
	}
	argv, err := p.Command("/bin/agy", "SYS", "gemini-helium", "high")
	if err != nil || strings.Join(argv, " ") != "/bin/agy acp" {
		t.Errorf("argv = %v, %v: the system text, the model and the effort go over ACP", argv, err)
	}
	if _, err := ParseProfile([]byte(strings.Replace(string(mustRead(t, "profiles/agy-native.toml")), `"username", "antigravity-unified"`, `"username"`, 1))); err == nil {
		t.Error("a keyring with an attribute and no value was accepted")
	}
}

func TestToolBookReadsARecordedAgyTurn(t *testing.T) {
	// agy 1.6.1, gemini-helium-low: a read, two writes (one outside the folder) and a shell command, each write and command asking permission first.
	calls := bookOf(t, "agy-native-edit.jsonl", "/work/repo").all()
	if len(calls) != 4 {
		t.Fatalf("calls = %+v", calls)
	}
	read, write, outside, run := calls[0], calls[1], calls[2], calls[3]
	if read.Kind != "read" || read.Tool != "read_file" || read.Status != "completed" || !strings.Contains(read.Output, "seed") || !slices.Equal(read.Paths, []string{"/work/repo/seed.txt"}) {
		t.Errorf("read = %+v", read)
	}
	if write.Kind != "edit" || write.Tool != "write_file" || write.Status != "completed" || write.Denied != "" || !slices.Equal(write.Paths, []string{"/work/repo/hello4.txt"}) ||
		!strings.Contains(write.Input, `"Content":"yo"`) || write.Output != "diff of /work/repo/hello4.txt\n" {
		t.Errorf("write = %+v", write)
	}
	if outside.Kind != "edit" || outside.Denied != "" || !slices.Equal(outside.Paths, []string{"/work/outside.txt"}) {
		t.Errorf("a write outside the folder is a plain edit, which the rule allows: %+v", outside)
	}
	if run.Kind != "execute" || run.Tool != "run_command" || run.Status != "completed" || run.Exit != 0 || !strings.Contains(run.Input, "curl") || !strings.Contains(run.Output, "Command output:") {
		t.Errorf("run = %+v", run)
	}
}

func TestToolBookReadsARejectedAgyEdit(t *testing.T) {
	// A refused edit: the call fails with no output, and the prompt ends as end_turn (not cancelled). The path is in `Path`, with a capital, and in the locations.
	calls := bookOf(t, "agy-native-deny.jsonl", "/work/repo").all()
	if len(calls) != 1 || calls[0].Tool != "edit_file" || calls[0].Kind != "edit" || calls[0].Status != "failed" || !slices.Equal(calls[0].Paths, []string{"/work/repo/seed.txt"}) {
		t.Fatalf("calls = %+v", calls)
	}
	if got := inputPaths(json.RawMessage(`{"Path":"a.txt","Target":"x"}`)); !slices.Equal(got, []string{"a.txt"}) {
		t.Errorf("inputPaths of agy's input = %v", got)
	}
}

func TestAgyNativeBrainRunsItsToolsAndAnswersEachRequest(t *testing.T) {
	b, dir, rec := newAgyNative(t, "agy-native-edit.jsonl")
	var heard []string
	req := agyReq(dir, []Message{{Role: User, Text: "do four steps"}})
	req.OnTool = func(c ToolCall) { heard = append(heard, c.Tool+" "+c.Status) }
	r := ask(t, b, req)

	// The usage is the response's (summed over the prompt's model calls), the context the last usage_update's, with no cost.
	if r.Format != FormatNative || r.TokensIn != 18286 || r.TokensOut != 559 || r.CacheRead != 28400 || r.Context != 12035 || r.Window != 1048576 || r.CostUSD != 0 ||
		!strings.HasPrefix(r.Text, "Created [hello4.txt]") || !strings.HasSuffix(r.Text, "`Example Domain`.") {
		t.Errorf("reply = %+v", r)
	}
	if r.Unfinished || len(r.Tools) != 4 || heard[0] != "read_file in_progress" {
		t.Errorf("tools %d, unfinished %v, heard %q", len(r.Tools), r.Unfinished, heard)
	}
	// Its permission requests carry string ids, and all three were allowed: the write, the write outside the folder, the command.
	answers := recorded(t, rec, "answers.jsonl")
	if len(answers) != 3 || strings.Contains(strings.Join(answers, ""), "deny") || !strings.Contains(answers[0], `"id":"1"`) || !strings.Contains(answers[2], `"id":"3"`) ||
		!strings.Contains(answers[0], `"optionId":"allow"`) {
		t.Errorf("answers = %q", answers)
	}

	// The session: nothing offered, so agy runs its own tools; the system text is `_meta.antigravity.systemPrompt.append`; the model is a family, the effort a thinking level.
	var session struct {
		Cwd  string
		Meta struct {
			Antigravity struct {
				SystemPrompt struct{ Append string } `json:"systemPrompt"`
			}
		} `json:"_meta"`
	}
	if err := json.Unmarshal([]byte(recorded(t, rec, "sessions.jsonl")[0]), &session); err != nil || session.Cwd != dir || session.Meta.Antigravity.SystemPrompt.Append != "SYS @a" {
		t.Errorf("session/new = %+v, %v", session, err)
	}
	opts := recorded(t, rec, "options.jsonl")
	if len(opts) != 2 || !strings.Contains(opts[0], `"configId":"model"`) || !strings.Contains(opts[0], `"value":"gemini-helium"`) ||
		!strings.Contains(opts[1], `"configId":"thought_level"`) || !strings.Contains(opts[1], `"value":"low"`) {
		t.Errorf("config options = %q", opts)
	}
	if prompts := recorded(t, rec, "prompts.jsonl"); len(prompts) != 1 || !strings.Contains(prompts[0], `"text":"Input:\ndo four steps"`) {
		t.Errorf("prompts = %q", prompts)
	}

	// The process: in the folder, a private home with the login from the keyring in it, no session bus, no display, the settings that make edits ask, the person's git identity.
	var start struct {
		Args            []string
		Cwd, Home       string
		Token, Settings string
		Env             []string
	}
	if err := json.Unmarshal([]byte(recorded(t, rec, "starts.jsonl")[0]), &start); err != nil {
		t.Fatal(err)
	}
	brainHome := filepath.Join(os.Getenv("XDG_STATE_HOME"), "omabrain", "homes", "agy-native-test")
	if start.Cwd != dir || start.Home != filepath.Join(brainHome, "home") || start.Token != agyToken || !strings.Contains(start.Settings, `"edit_file(*)"`) || !slices.Equal(start.Args, []string{"acp"}) {
		t.Errorf("start = %+v, want cwd %s and home %s", start, dir, brainHome)
	}
	for _, kv := range start.Env {
		if name, _, _ := strings.Cut(kv, "="); name == "DISPLAY" || name == "WAYLAND_DISPLAY" || name == "XAUTHORITY" || name == "XDG_CONFIG_HOME" {
			t.Errorf("the environment holds %s", kv)
		}
	}
	if !slices.Contains(start.Env, "DBUS_SESSION_BUS_ADDRESS=disabled:") {
		t.Errorf("the keyring is not out of reach: %v", start.Env)
	}
	if info, err := os.Stat(filepath.Join(brainHome, "home", ".gemini", "antigravity-cli", "antigravity-oauth-token")); err != nil || info.Mode().Perm() != 0o600 {
		t.Errorf("login file: %v %v", info, err)
	}
	if entries, _ := os.ReadDir(dir); len(entries) != 0 {
		t.Errorf("the working folder holds %v: the brain writes nothing there", entries)
	}
}

func TestAgyNativeRefusesATool(t *testing.T) {
	// browser_subagent is refused by name when agy asks (it was never seen to ask: a net, with a hand-written request).
	request := `{"jsonrpc":"2.0","method":"session/request_permission","params":{"sessionId":"S1","toolCall":{"sessionUpdate":"tool_call","toolCallId":"c1","name":"browser_subagent","status":"pending","kind":"other","title":"Run browser_subagent","rawInput":{}},"options":[{"optionId":"allow","name":"Allow","kind":"allow_once"},{"optionId":"deny","name":"Deny","kind":"reject_once"}]},"id":"7"}`
	b, dir, rec := newAgyNative(t, request+"\n"+`{"jsonrpc":"2.0","id":ID,"result":{"stopReason":"end_turn","usage":{"inputTokens":1,"outputTokens":1}}}`)
	r := ask(t, b, agyReq(dir, []Message{{Role: User, Text: "browse"}}))
	answers := recorded(t, rec, "answers.jsonl")
	if len(answers) != 1 || !strings.Contains(answers[0], `"optionId":"deny"`) || !strings.Contains(answers[0], `"id":"7"`) {
		t.Fatalf("answers = %q, want the refusal", answers)
	}
	if len(r.Tools) != 1 || !strings.Contains(r.Tools[0].Denied, "browser_subagent is not allowed") || !r.Unfinished {
		t.Errorf("reply = %+v: a refused call leaves the round unfinished", r)
	}
}

func TestAgyNativeLoginIsNotCopiedBackToTheKeyring(t *testing.T) {
	b, dir, _ := newAgyNative(t, `{"jsonrpc":"2.0","method":"session/update","params":{"update":{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"ok"},"messageId":"step-1"}}}`+"\n"+
		`{"jsonrpc":"2.0","id":ID,"result":{"stopReason":"end_turn","usage":{"inputTokens":1,"outputTokens":1}}}`)
	ask(t, b, agyReq(dir, []Message{{Role: User, Text: "q"}}))
	home := filepath.Join(os.Getenv("XDG_STATE_HOME"), "omabrain", "homes", "agy-native-test", "home", ".gemini", "antigravity-cli", "antigravity-oauth-token")
	if err := os.WriteFile(home, []byte(`{"token":{"refresh_token":"refreshed"}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	b.Release("s") // copying back would write a file of the person's: there is none, and the keyring is not ours to write
	if entries, _ := os.ReadDir(os.Getenv("HOME")); len(entries) != 0 {
		t.Errorf("the person's home holds %v", entries)
	}
}

func TestAgyParserCases(t *testing.T) {
	line := func(s string) string { return s + "\n" }
	chunk := func(id, text string) string {
		return line(`{"jsonrpc":"2.0","method":"session/update","params":{"update":{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"` + text + `"},"messageId":"` + id + `"}}}`)
	}
	done := func(stop string) string {
		return line(`{"jsonrpc":"2.0","id":5,"result":{"stopReason":"` + stop + `","usage":{"inputTokens":10,"outputTokens":2,"cachedReadTokens":3}}}`)
	}
	if _, err := parseAgyNative([]byte(chunk("step-1", "half"))); err != ErrNoResult {
		t.Errorf("no response: %v", err)
	}
	r, err := parseAgyNative([]byte(chunk("step-1", "first ") + chunk("step-1", "words") + chunk("step-3", "  ") + done("cancelled")))
	if err != nil || r.Text != "first words" || !r.Unfinished || r.TokensIn != 10 || r.CacheRead != 3 {
		t.Errorf("the last message with words, and a cancelled prompt is unfinished: %+v, %v", r, err)
	}
	if r, _ := parseAgyNative([]byte(chunk("step-1", "x") + done("max_tokens"))); !r.Truncated {
		t.Errorf("max_tokens: %+v", r)
	}
	if _, err := parseAgyNative([]byte(line(`{"jsonrpc":"2.0","id":5,"error":{"code":-1,"message":"boom"}}`))); err == nil || !strings.Contains(err.Error(), "boom") {
		t.Errorf("an error response: %v", err)
	}
}
