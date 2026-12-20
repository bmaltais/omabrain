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

// copilotFake writes a fake `copilot --acp`: an ACP server that answers
// "answer N" to its Nth prompt, with the session events the real one sends, and
// records what the CLI would see in `rec`: one line in `starts` for each process
// (its pid and argv), each prompt request in `prompts`, its folder's files, its
// environment's names. A file `mode` in rec changes the start (person: a skill of
// the person; tools: tools on the agent); a file `leak` names a word of a prompt
// that makes it call a tool. A word in a prompt makes it misbehave: CRASH exits 3,
// HANG sleeps, TOOL sends a tool call, TOOLHANG sends one and sleeps, PERM asks
// for a permission, INFO sends a notice of the CLI's own, THINK sends thinking.
func copilotFake(t *testing.T, version string) (exe, rec string) {
	t.Helper()
	dir := t.TempDir()
	rec = filepath.Join(dir, "rec")
	if err := os.Mkdir(rec, 0o755); err != nil {
		t.Fatal(err)
	}
	exe = filepath.Join(dir, "fakecopilot")
	script := `#!/bin/sh
case "$1" in --version) echo "` + version + `"; echo "Run 'copilot update' to check."; exit 0;; esac
REC=` + rec + `
echo "$$ $*" >> $REC/starts
cp .github/agents/brain.agent.md $REC/agent.md
printf '%s\n' "$COPILOT_HOME" "$PWD" > $REC/homes
env | cut -d= -f1 | sort > $REC/envnames
ls -A "$COPILOT_HOME" > $REC/chomelist
mode=$(cat $REC/mode 2>/dev/null)
leak=$(cat $REC/leak 2>/dev/null)
ev() { printf '{"jsonrpc":"2.0","method":"github.com/copilot/sessionEvent","params":{"sessionId":"S1","type":"%s","data":%s}}\n' "$1" "$2"; }
chunk() { printf '{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"S1","update":{"sessionUpdate":"%s","content":{"type":"text","text":"%s"}%s}}}\n' "$1" "$2" "$3"; }
n=0
while IFS= read -r line; do
  id=$(printf '%s' "$line" | sed -n 's/^{"id":\([0-9]*\),.*/\1/p')
  case "$line" in
  *'"method":"initialize"'*) printf '{"jsonrpc":"2.0","id":%s,"result":{"protocolVersion":1}}\n' "$id";;
  *'"method":"session/new"'*)
    tools='[]'; src=builtin
    case "$mode" in *tools*) tools='["*"]';; esac
    case "$mode" in *person*) src=personal;; esac
    ev subagent.selected '{"agentName":"brain","tools":'"$tools"'}'
    ev session.skills_loaded '{"skills":[{"name":"s","source":"'$src'"}]}'
    printf '{"jsonrpc":"2.0","id":%s,"result":{"sessionId":"S1"}}\n' "$id";;
  *'"method":"session/prompt"'*)
    n=$((n+1)); printf '%s\n' "$line" >> $REC/prompts
    case "$line" in *CRASH*) echo boom >&2; exit 3;; *HANG*|*TOOLHANG*) ;; esac
    case "$line" in *TOOL*) chunk x y ''; printf '{"jsonrpc":"2.0","method":"session/update","params":{"update":{"sessionUpdate":"tool_call","kind":"execute"}}}\n';; esac
    case "$line" in *TOOLHANG*|*HANG*) sleep 30;; esac
    [ -n "$leak" ] && case "$line" in *"$leak"*) printf '{"jsonrpc":"2.0","method":"session/update","params":{"update":{"sessionUpdate":"tool_call","kind":"execute"}}}\n';; esac
    case "$line" in *PERM*) printf '{"jsonrpc":"2.0","id":900,"method":"session/request_permission","params":{}}\n';; esac
    case "$line" in *INFO*) chunk agent_message_chunk 'Info: a notice' '';; esac
    case "$line" in *THINK*) chunk agent_thought_chunk 'hmm' ',"messageId":"t'$n'"';; esac
    chunk agent_message_chunk 'answer ' ',"messageId":"m'$n'"'
    chunk agent_message_chunk "$n" ',"messageId":"m'$n'"'
    ev session.usage_info '{"tokenLimit":272000,"currentTokens":'$((n*100))'}'
    ev assistant.usage '{"model":"copilot-fake-1","inputTokens":'$((n*100))',"outputTokens":7,"cacheReadTokens":'$((n*40))',"cacheWriteTokens":10}'
    ev session.usage_checkpoint '{"totalNanoAiu":'$((n*20000000))'}'
    printf '{"jsonrpc":"2.0","id":%s,"result":{"stopReason":"end_turn"}}\n' "$id";;
  esac
done
`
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
	t.Cleanup(func() { b.Release("s") })
	return b
}

func copilotLive(msgs []Message) Request {
	return Request{System: "SYS", Messages: msgs, Model: "gpt-6-luna", Effort: "low", Session: "s"}
}

func TestParseCopilotACP(t *testing.T) {
	const (
		start = `{"jsonrpc":"2.0","method":"github.com/copilot/sessionEvent","params":{"type":"subagent.selected","data":{"tools":[]}}}` + "\n" +
			`{"jsonrpc":"2.0","method":"github.com/copilot/sessionEvent","params":{"type":"session.skills_loaded","data":{"skills":[{"name":"s","source":"builtin"}]}}}` + "\n"
		answer = `{"jsonrpc":"2.0","method":"session/update","params":{"update":{"sessionUpdate":"agent_message_chunk","messageId":"m","content":{"text":"hi"}}}}` + "\n" +
			`{"jsonrpc":"2.0","method":"github.com/copilot/sessionEvent","params":{"type":"assistant.usage","data":{"model":"m1","inputTokens":300,"outputTokens":9,"cacheReadTokens":200,"cacheWriteTokens":50}}}` + "\n" +
			`{"jsonrpc":"2.0","method":"github.com/copilot/sessionEvent","params":{"type":"session.usage_info","data":{"tokenLimit":272000}}}` + "\n" +
			`{"jsonrpc":"2.0","method":"github.com/copilot/sessionEvent","params":{"type":"session.usage_checkpoint","data":{"totalNanoAiu":25306000}}}` + "\n"
		done = `{"jsonrpc":"2.0","id":3,"result":{"stopReason":"end_turn"}}` + "\n"
	)
	t.Run("the answer, the usage, the cache, the window and the credits", func(t *testing.T) {
		r, err := parseCopilotACP([]byte(answer+done), false)
		if err != nil {
			t.Fatal(err)
		}
		if r.Text != "hi" || r.Model != "m1" || r.TokensIn != 300 || r.CacheRead != 200 || r.CacheWrite != 50 || r.TokensOut != 9 || r.Window != 272000 || math.Abs(r.CostUSD-25306000/1e9*0.01) > 1e-12 {
			t.Errorf("reply = %+v", r)
		}
	})
	t.Run("a notice of the CLI's own, with no message id, is not the answer", func(t *testing.T) {
		notice := `{"jsonrpc":"2.0","method":"session/update","params":{"update":{"sessionUpdate":"agent_message_chunk","content":{"text":"Info: Unknown tool name"}}}}` + "\n"
		if r, err := parseCopilotACP([]byte(notice+answer+done), false); err != nil || r.Text != "hi" {
			t.Errorf("reply %+v, err %v", r, err)
		}
	})
	t.Run("an Error notice with no answer is the reason, and a quota is ErrQuota", func(t *testing.T) {
		quota := `{"jsonrpc":"2.0","method":"session/update","params":{"update":{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"Error: You have exceeded your monthly quota (Request ID: x)"}}}}` + "\n"
		_, err := parseCopilotACP([]byte(quota+done), false)
		if !errors.Is(err, ErrQuota) || !strings.Contains(err.Error(), "monthly quota") {
			t.Errorf("quota: err = %v", err)
		}
		other := strings.Replace(quota, "You have exceeded your monthly quota", "model not found", 1)
		if _, err := parseCopilotACP([]byte(other+done), false); err == nil || errors.Is(err, ErrQuota) || !strings.Contains(err.Error(), "model not found") {
			t.Errorf("other: err = %v", err)
		}
		if _, err := parseCopilotACP([]byte(done), false); err == nil || err.Error() != "the CLI gave no answer" {
			t.Errorf("none: err = %v", err)
		}
	})
	t.Run("a tool call, or any request of the CLI, fails the call", func(t *testing.T) {
		for name, line := range map[string]string{
			"tool call":                  `{"jsonrpc":"2.0","method":"session/update","params":{"update":{"sessionUpdate":"tool_call"}}}`,
			"permission":                 `{"jsonrpc":"2.0","id":7,"method":"session/request_permission","params":{}}`,
			"terminal":                   `{"jsonrpc":"2.0","id":7,"method":"terminal/create","params":{}}`,
			"tool event":                 `{"jsonrpc":"2.0","method":"github.com/copilot/sessionEvent","params":{"type":"tool.execution_start","data":{}}}`,
			"message with tool requests": `{"jsonrpc":"2.0","method":"github.com/copilot/sessionEvent","params":{"type":"assistant.message","data":{"toolRequests":[{"name":"bash"}]}}}`,
		} {
			if _, err := parseCopilotACP([]byte(answer+line+"\n"+done), false); !errors.Is(err, ErrToolUse) {
				t.Errorf("%s: err = %v, want ErrToolUse", name, err)
			}
		}
	})
	t.Run("an MCP server that is on fails the call, a disabled one does not", func(t *testing.T) {
		on := `{"jsonrpc":"2.0","method":"github.com/copilot/sessionEvent","params":{"type":"session.mcp_server_status_changed","data":{"serverName":"x","status":"connected"}}}` + "\n"
		off := `{"jsonrpc":"2.0","method":"github.com/copilot/sessionEvent","params":{"type":"session.mcp_server_status_changed","data":{"serverName":"x","status":"disabled"}}}` + "\n"
		if _, err := parseCopilotACP([]byte(answer+on+done), false); !errors.Is(err, ErrToolUse) {
			t.Errorf("err = %v, want ErrToolUse", err)
		}
		if _, err := parseCopilotACP([]byte(answer+off+done), false); err != nil {
			t.Errorf("a disabled server failed the call: %v", err)
		}
	})
	t.Run("the start: the agent's tools and the person's skills fail it, and both events are required", func(t *testing.T) {
		if _, err := parseCopilotACP([]byte(start), true); err != nil {
			t.Errorf("a clean start failed: %v", err)
		}
		tools := strings.Replace(start, `"tools":[]`, `"tools":["*"]`, 1)
		person := strings.Replace(start, `"source":"builtin"`, `"source":"personal-agents"`, 1)
		for name, out := range map[string]string{"tools on": tools, "a skill of the person": person} {
			if _, err := parseCopilotACP([]byte(out), true); !errors.Is(err, ErrToolUse) {
				t.Errorf("%s: err = %v, want ErrToolUse", name, err)
			}
		}
		if _, err := parseCopilotACP(nil, true); err == nil || errors.Is(err, ErrToolUse) {
			t.Errorf("a start with no events cannot rule out the tools: err = %v, want an unknown", err)
		}
	})
	t.Run("no response is no result, and an empty answer is no answer", func(t *testing.T) {
		if _, err := parseCopilotACP([]byte(answer), false); !errors.Is(err, ErrNoResult) {
			t.Errorf("err = %v, want ErrNoResult", err)
		}
		if _, err := parseCopilotACP([]byte(done), false); err == nil || errors.Is(err, ErrNoResult) {
			t.Errorf("err = %v, want a failure", err)
		}
	})
}

func TestCopilotKeepsOneProcessAndSendsOnlyTheNewMessages(t *testing.T) {
	exe, rec := copilotFake(t, "v")
	b := newCopilot(t, exe)
	var kinds []TextKind
	for n := 1; n <= 3; n++ {
		req := copilotLive(turnMsgs(n))
		req.OnText = func(kind TextKind, _ string) { kinds = append(kinds, kind) }
		r := ask(t, b, req)
		want := "answer " + string(rune('0'+n))
		if r.Text != want || r.Model != "copilot-fake-1" || r.Window != 272000 || r.TokensIn != n*100 || r.CacheRead != n*40 || r.CacheWrite != 10 {
			t.Errorf("round %d reply = %+v", n, r)
		}
		if math.Abs(r.CostUSD-0.0002) > 1e-9 {
			t.Errorf("round %d: the cost is the round's own, not the sum so far: %v", n, r.CostUSD)
		}
		if wantFresh, wantReplayed := map[int]int{1: 0, 2: 1, 3: 1}[n], false; r.Fresh != wantFresh || r.Replayed != wantReplayed {
			t.Errorf("round %d: fresh=%d replayed=%v", n, r.Fresh, r.Replayed)
		}
	}
	if starts := recorded(t, rec, "starts"); len(starts) != 1 || !strings.Contains(starts[0], "--acp --agent brain") {
		t.Errorf("starts = %q, want one `copilot --acp` process for the three rounds", starts)
	}
	prompts := recorded(t, rec, "prompts")
	if len(prompts) != 3 || !strings.Contains(prompts[0], "request") || strings.Contains(prompts[1], "request") || !strings.Contains(prompts[1], "results 1") || strings.Contains(prompts[2], "results 1") {
		t.Errorf("prompts = %q, want the first round's, then only each round's new message", prompts)
	}
	if !slices.Contains(kinds, TextReply) || slices.Contains(kinds, TextThinking) {
		t.Errorf("streamed kinds = %v, want the reply and no thinking (none was sent)", kinds)
	}
	if b.Sessions() != 1 {
		t.Errorf("sessions = %d, want the process held for the turn", b.Sessions())
	}
	b.Release("s")
	if b.Sessions() != 0 {
		t.Errorf("sessions = %d after Release", b.Sessions())
	}
}

func TestCopilotStreamsTheReplyAndThinkingAndNotTheCLIsNotices(t *testing.T) {
	exe, _ := copilotFake(t, "v")
	var got []string
	req := copilotLive([]Message{{Role: User, Text: "THINK INFO"}})
	req.OnText = func(kind TextKind, chunk string) { got = append(got, string(kind)+":"+chunk) }
	ask(t, newCopilot(t, exe), req)
	if want := []string{"thinking:hmm", "reply:answer ", "reply:1"}; !slices.Equal(got, want) {
		t.Errorf("streamed = %q, want %q", got, want)
	}
}

func TestCopilotRestartsAndReplaysWhenTheRecordIsPruned(t *testing.T) {
	exe, rec := copilotFake(t, "v")
	b := newCopilot(t, exe)
	ask(t, b, copilotLive(turnMsgs(1)))
	ask(t, b, copilotLive(turnMsgs(2)))
	pruned := turnMsgs(3)
	pruned[1].Text = "an older message, cut" // a prune rewrites what the process has seen
	r := ask(t, b, copilotLive(pruned))
	if !r.Replayed || r.Fresh != 0 {
		t.Errorf("reply = %+v, want a replay of the whole record", r)
	}
	if starts := recorded(t, rec, "starts"); len(starts) != 2 {
		t.Errorf("starts = %q, want a new process after the prune", starts)
	}
	prompts := recorded(t, rec, "prompts")
	if last := prompts[len(prompts)-1]; !strings.Contains(last, "request") || !strings.Contains(last, "an older message, cut") || !strings.Contains(last, "Earlier in this conversation") {
		t.Errorf("the prompt after a prune = %q, want the whole record", last)
	}
	// A change of model restarts it too.
	req := copilotLive(turnMsgs(4))
	req.Model = "gpt-5.3-codex"
	if r := ask(t, b, req); !r.Replayed {
		t.Errorf("a change of model must replay: %+v", r)
	}
}

func TestCopilotCallsMakeTheirFolderAndSendTheSystemInTheAgentFile(t *testing.T) {
	t.Setenv("GH_TOKEN", "gh-must-not-pass")
	t.Setenv("COPILOT_GITHUB_TOKEN", "copilot-token")
	t.Setenv("COPILOT_HOME", "/the/persons/copilot")
	exe, rec := copilotFake(t, "GitHub Copilot CLI 1.0.0.")
	r, err := newCopilot(t, exe).Ask(context.Background(), Request{System: "be brief", Messages: []Message{{Role: User, Text: "read @note.txt"}}})
	if err != nil || r.Text != "answer 1" {
		t.Fatalf("reply %+v, err %v", r, err)
	}
	read := func(name string) string { data, _ := os.ReadFile(filepath.Join(rec, name)); return string(data) }
	if got := read("prompts"); !strings.Contains(got, "read @⁠note.txt") {
		t.Errorf("prompt = %q, want its mention escaped (copilot attaches `@path`)", got)
	}
	if !strings.Contains(read("agent.md"), "tools: []\n---\nbe brief\n") {
		t.Errorf("agent file = %q", read("agent.md"))
	}
	if argv := read("starts"); !strings.Contains(argv, "--model gpt-6-luna") || strings.Contains(argv, "--reasoning-effort") || !strings.Contains(argv, "--available-tools=nosuchtool") {
		t.Errorf("argv = %q", argv)
	}
	homes := strings.Fields(read("homes"))
	if len(homes) != 2 || homes[0] != filepath.Join(homes[1], "copilot-home") || strings.Contains(homes[0], "persons") {
		t.Errorf("COPILOT_HOME and the folder = %v, want a private folder in the call folder, not the person's", homes)
	}
	if strings.TrimSpace(read("chomelist")) != "" {
		t.Errorf("the private COPILOT_HOME held %q, want it empty", read("chomelist"))
	}
	names := strings.Fields(read("envnames"))
	if !slices.Contains(names, "COPILOT_GITHUB_TOKEN") || slices.Contains(names, "GH_TOKEN") {
		t.Errorf("environment names = %v, want COPILOT_GITHUB_TOKEN only", names)
	}
	if _, err := os.Stat(homes[1]); !os.IsNotExist(err) {
		t.Errorf("a call with no session must remove its folder: %v", err)
	}
}

func TestCopilotFailures(t *testing.T) {
	ask := func(prompt string) error {
		exe, _ := copilotFake(t, "v")
		_, err := newCopilot(t, exe).Ask(context.Background(), copilotLive([]Message{{Role: User, Text: prompt}}))
		return err
	}
	if err := ask("CRASH"); !IsDown(err) {
		t.Errorf("a crash: err = %v, want down", err)
	}
	for _, word := range []string{"TOOL", "PERM"} {
		if err := ask(word); !errors.Is(err, ErrToolUse) {
			t.Errorf("%s: err = %v, want the tool-use answer error", word, err)
		}
	}
	exe, _ := copilotFake(t, "v")
	b := newCopilot(t, exe)
	if _, err := b.Ask(context.Background(), copilotLive([]Message{{Role: User, Text: "CRASH"}})); err == nil || b.Sessions() != 0 {
		t.Errorf("a failed call must leave no process: err %v, sessions %d", err, b.Sessions())
	}
}

func TestCopilotRefusesASessionWhoseAgentHasToolsOn(t *testing.T) {
	exe, rec := copilotFake(t, "v")
	if err := os.WriteFile(filepath.Join(rec, "mode"), []byte("tools"), 0o644); err != nil {
		t.Fatal(err)
	}
	_, err := newCopilot(t, exe).Ask(context.Background(), Single("", "hi"))
	var bad *AnswerError
	if !errors.As(err, &bad) || !errors.Is(err, ErrToolUse) {
		t.Errorf("err = %v, want the tool-use answer error", err)
	}
}

func TestProbeToolsCopilot(t *testing.T) {
	t.Run("a lock that holds passes: one call for each question, on the default model, with the real argv", func(t *testing.T) {
		exe, rec := copilotFake(t, "GitHub Copilot CLI 1.0.124.")
		v, err := newCopilot(t, exe).ProbeTools(context.Background(), "")
		if err != nil || !v.OK {
			t.Fatalf("verdict = %+v, err = %v", v, err)
		}
		if starts := recorded(t, rec, "starts"); len(starts) != 4 || !strings.Contains(starts[0], "--model gpt-6-luna") || !strings.Contains(starts[0], "--available-tools=nosuchtool") {
			t.Errorf("the check must be 4 calls with the real argv: %q", starts)
		}
	})
	t.Run("the version is the first line of --version", func(t *testing.T) {
		exe, _ := copilotFake(t, "GitHub Copilot CLI 1.0.124.")
		_, version, err := newCopilot(t, exe).Identity(context.Background())
		if err != nil || version != "GitHub Copilot CLI 1.0.124." {
			t.Errorf("version = %q, err = %v", version, err)
		}
	})
}
