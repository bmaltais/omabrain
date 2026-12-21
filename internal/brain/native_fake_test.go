package brain

import (
	"bufio"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

// The fake native CLI: the test binary itself, started as `copilot --acp` (or
// `grok agent stdio`, which it knows by the word `stdio`) by a wrapper script
// (newNative). It is an ACP server that answers initialize and
// session/new, sends the start events of a native agent (all tools, the
// builtin skills), and answers the Nth session/prompt by replaying the lines of
// rec/script-N.jsonl (a recording of testdata/streams, or a few lines written
// by the test). It records what it saw in rec: starts.jsonl (one line for each
// process: argv, cwd, COPILOT_HOME, the agent file, the session/new request),
// prompts.jsonl (each prompt request) and answers.jsonl (each answer to a
// permission request it sent: it waits for the answer before it goes on).
//
// In a script, "/work/repo" is the process's folder and "/work/outside.txt" a
// file beside it (outside), and `"id":ID` is the id of the prompt. The line
// HANG stops it for good, and a line `SLEEP` waits 50 ms.
const fakeNativeEnv = "OMABRAIN_FAKE_NATIVE"

func runFakeNative(rec string) {
	cwd, _ := os.Getwd()
	if slices.Contains(os.Args, "--permission-prompt-tool") { // claude's
		runFakeClaude(rec, cwd)
		return
	}
	name, grok := "brain", false
	for i, a := range os.Args {
		if a == "--agent" && i+1 < len(os.Args) {
			name = os.Args[i+1]
		}
		grok = grok || a == "stdio" || a == "acp" // grok's and agy's: no session events
	}
	agent, _ := os.ReadFile(filepath.Join(os.Getenv("COPILOT_HOME"), "agents", name+".agent.md"))
	login, _ := os.ReadFile(filepath.Join(os.Getenv("GROK_HOME"), "auth.json"))
	token, _ := os.ReadFile(filepath.Join(os.Getenv("HOME"), ".gemini", "antigravity-cli", "antigravity-oauth-token")) // agy's, from the keyring
	settings, _ := os.ReadFile(filepath.Join(os.Getenv("HOME"), ".gemini", "antigravity-cli", "settings.json"))
	hooks, _ := os.ReadFile(filepath.Join(os.Getenv("HOME"), ".gemini", "config", "hooks.json"))
	appendLine(rec, "starts.jsonl", jsonText(map[string]any{"args": os.Args[1:], "cwd": cwd, "copilot_home": os.Getenv("COPILOT_HOME"), "agent": string(agent),
		"home": os.Getenv("HOME"), "grok_home": os.Getenv("GROK_HOME"), "login": string(login), "author": os.Getenv("GIT_AUTHOR_NAME") + " <" + os.Getenv("GIT_AUTHOR_EMAIL") + ">",
		"committer": os.Getenv("GIT_COMMITTER_NAME") + " <" + os.Getenv("GIT_COMMITTER_EMAIL") + ">", "env": os.Environ(), "token": string(token), "settings": string(settings), "hooks": string(hooks)}))
	if refreshed, err := os.ReadFile(filepath.Join(rec, "refresh")); err == nil && grok { // a login the CLI refreshed
		_ = os.WriteFile(filepath.Join(os.Getenv("GROK_HOME"), "auth.json"), refreshed, 0o600)
	}
	mode, _ := os.ReadFile(filepath.Join(rec, "mode"))
	in := bufio.NewReaderSize(os.Stdin, 1<<20)
	read := func() ([]byte, bool) {
		line, err := in.ReadBytes('\n')
		return line, err == nil
	}
	emit := func(s string) { fmt.Println(s) }
	event := func(typ, data string) {
		emit(`{"jsonrpc":"2.0","method":"github.com/copilot/sessionEvent","params":{"sessionId":"S1","type":"` + typ + `","data":` + data + `}}`)
	}
	prompts := 0
	for {
		line, ok := read()
		if !ok {
			os.Exit(0)
		}
		var m struct {
			ID     *int            `json:"id"`
			Method string          `json:"method"`
			Params json.RawMessage `json:"params"`
		}
		if json.Unmarshal(line, &m) != nil || m.ID == nil {
			continue
		}
		switch m.Method {
		case "initialize":
			appendLine(rec, "initializes.jsonl", string(m.Params))
			emit(fmt.Sprintf(`{"jsonrpc":"2.0","id":%d,"result":{"protocolVersion":1}}`, *m.ID))
		case "session/set_config_option":
			appendLine(rec, "options.jsonl", string(m.Params))
			emit(fmt.Sprintf(`{"jsonrpc":"2.0","id":%d,"result":{"configOptions":[]}}`, *m.ID))
		case "session/new":
			appendLine(rec, "sessions.jsonl", string(m.Params))
			if grok { // no session events: grok shows nothing of what it loaded
				emit(fmt.Sprintf(`{"jsonrpc":"2.0","id":%d,"result":{"sessionId":"S1"}}`, *m.ID))
				continue
			}
			source := "builtin"
			if strings.Contains(string(mode), "person") {
				source = "personal"
			}
			event("subagent.selected", `{"agentName":"brain","tools":["*"]}`)
			skills := `{"name":"s","source":"` + source + `"}`
			if strings.Contains(string(mode), "folder") { // what the folder and its parents bring
				skills += `,{"name":"f","source":"inherited"},{"name":"g","source":"project"}`
				event("session.mcp_servers_loaded", `{"servers":[{"name":"repo-mcp","status":"connected"}]}`)
				event("session.mcp_server_status_changed", `{"serverName":"repo-mcp","status":"connected"}`)
			}
			event("session.skills_loaded", `{"skills":[`+skills+`]}`)
			emit(fmt.Sprintf(`{"jsonrpc":"2.0","id":%d,"result":{"sessionId":"S1"}}`, *m.ID))
		case "session/prompt":
			prompts++
			appendLine(rec, "prompts.jsonl", strings.TrimSpace(string(line)))
			script, _ := os.ReadFile(filepath.Join(rec, fmt.Sprintf("script-%d.jsonl", prompts)))
			repl := strings.NewReplacer("/work/repo", cwd, "/work/outside.txt", filepath.Join(filepath.Dir(cwd), "outside.txt"), `"id":ID`, fmt.Sprintf(`"id":%d`, *m.ID))
			for _, l := range strings.Split(strings.TrimSpace(string(script)), "\n") {
				switch l {
				case "HANG":
					time.Sleep(time.Hour)
				case "SLEEP":
					time.Sleep(50 * time.Millisecond)
					continue
				}
				emit(repl.Replace(l))
				if strings.Contains(l, `"method":"session/request_permission"`) {
					if ans, ok := read(); ok {
						appendLine(rec, "answers.jsonl", strings.TrimSpace(string(ans)))
					}
				}
			}
		}
	}
}

// runFakeClaude is the fake `claude -p --input-format stream-json ...`: it reads one user
// line for each prompt and answers with the lines of rec/script-N.jsonl (a recording of
// testdata/streams, or a few lines of the test), waiting for the control_response after each
// control_request it sends, as the CLI waits for its client. It records starts.jsonl (argv,
// cwd, CLAUDE_CONFIG_DIR, the login in it, the environment), prompts.jsonl (each user line)
// and answers.jsonl (each control_response).
func runFakeClaude(rec, cwd string) {
	login, _ := os.ReadFile(filepath.Join(os.Getenv("CLAUDE_CONFIG_DIR"), ".credentials.json"))
	appendLine(rec, "starts.jsonl", jsonText(map[string]any{"args": os.Args[1:], "cwd": cwd, "config_dir": os.Getenv("CLAUDE_CONFIG_DIR"),
		"login": string(login), "home": os.Getenv("HOME"), "env": os.Environ()}))
	in := bufio.NewReaderSize(os.Stdin, 1<<20)
	read := func() ([]byte, bool) {
		line, err := in.ReadBytes('\n')
		return line, err == nil
	}
	repl := strings.NewReplacer("/work/repo", cwd, "/work/outside.txt", filepath.Join(filepath.Dir(cwd), "outside.txt"))
	for prompts := 1; ; prompts++ {
		line, ok := read()
		if !ok {
			os.Exit(0)
		}
		appendLine(rec, "prompts.jsonl", strings.TrimSpace(string(line)))
		script, _ := os.ReadFile(filepath.Join(rec, fmt.Sprintf("script-%d.jsonl", prompts)))
		for _, l := range strings.Split(strings.TrimSpace(string(script)), "\n") {
			switch l {
			case "HANG":
				time.Sleep(time.Hour)
			case "SLEEP":
				time.Sleep(50 * time.Millisecond)
				continue
			}
			fmt.Println(repl.Replace(l))
			if strings.Contains(l, `"type":"control_request"`) {
				if ans, ok := read(); ok {
					appendLine(rec, "answers.jsonl", strings.TrimSpace(string(ans)))
					if strings.Contains(string(ans), `"behavior":"allow"`) {
						fakeWrite(repl.Replace(l)) // the CLI runs the call it was allowed
					}
				}
			}
		}
	}
}

// fakeWrite makes the file of an allowed Write request, as the real CLI does, so that a test
// can tell a call that ran from one that was refused.
func fakeWrite(request string) {
	var q struct {
		Request struct {
			Tool  string `json:"tool_name"`
			Input struct {
				Path    string `json:"file_path"`
				Content string `json:"content"`
			} `json:"input"`
		} `json:"request"`
	}
	if json.Unmarshal([]byte(request), &q) == nil && q.Request.Tool == "Write" && q.Request.Input.Path != "" {
		_ = os.WriteFile(q.Request.Input.Path, []byte(q.Request.Input.Content), 0o644)
	}
}

func jsonText(v any) string {
	data, err := json.Marshal(v)
	if err != nil {
		panic(err)
	}
	return string(data)
}

func appendLine(rec, name, line string) {
	f, err := os.OpenFile(filepath.Join(rec, name), os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
	if err != nil {
		panic(err)
	}
	defer f.Close()
	fmt.Fprintln(f, line)
}

// newNative makes a native copilot brain that runs the fake, a working folder
// for it, and the folder of its records. script gives, for each prompt, the lines
// it answers with: a recording's name in testdata/streams, or the lines themselves.
func newNative(t *testing.T, script ...string) (b *AgentCLI, dir, rec string) {
	t.Helper()
	return newNativeOf(t, "copilot-native", script...)
}

// newNativeOf is newNative for the shipped native profile of the given name.
func newNativeOf(t *testing.T, profile string, script ...string) (b *AgentCLI, dir, rec string) {
	t.Helper()
	root := t.TempDir()
	rec, dir = filepath.Join(root, "rec"), filepath.Join(root, "repo")
	for _, d := range []string{rec, dir} {
		if err := os.Mkdir(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	for i, s := range script {
		body := s
		if strings.HasSuffix(s, ".jsonl") {
			body = string(fixture(t, s))
		}
		if err := os.WriteFile(filepath.Join(rec, fmt.Sprintf("script-%d.jsonl", i+1)), []byte(body+"\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	exe := filepath.Join(root, "fakecopilot")
	wrapper := "#!/bin/sh\n" + fakeNativeEnv + "=" + rec + " exec " + self + ` "$@"` + "\n"
	if err := os.WriteFile(exe, []byte(wrapper), 0o755); err != nil {
		t.Fatal(err)
	}
	b, err = NewAgentCLI(profile)
	if err != nil {
		t.Fatal(err)
	}
	b.Name, b.Exe, b.Timeout = profile+"-test", exe, 5*time.Second
	t.Cleanup(func() { b.Release("s") })
	return b, dir, rec
}

func nativeReq(dir string, msgs []Message) Request {
	return Request{System: "SYS", Messages: msgs, Model: "gpt-6-luna", Session: "s", Dir: dir}
}
