package brain

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"slices"
	"strings"
	"testing"
)

// Transcript tests of the dialects, with no process: recorded lines in; what is
// written to the CLI, the events, the deltas and the Reply out.

// transcript is one prompt of a dialect: what came of its lines.
type transcript struct {
	d       dialect
	written []string // to the CLI, in order: the prompt's line, then each answer
	heard   []ToolCall
	deltas  []string // kind:text
	out     []byte   // the lines read
	done    []int    // the indexes of the lines that ended the exchange
}

func (tr transcript) reply() (Reply, error) { return tr.d.reply(tr.out) }

// dialectOf is the dialect of a shipped profile (or of a test profile of
// streamfake_test.go) that works in /work/repo; deny adds to its refused tools.
func dialectOf(t *testing.T, profile string, deny map[string]string) dialect {
	t.Helper()
	p, err := LoadProfile(profile)
	if err != nil {
		p = streamProfile(t, profile)
	}
	if deny != nil {
		p.DenyTools = deny
	}
	return newDialect(p, "/work/repo")
}

// play begins the prompt "PROMPT" and gives the dialect the lines. `"id":ID` in
// a line is the id of the prompt, as in the fake CLI.
func play(t *testing.T, d dialect, h hooks, lines ...string) transcript {
	t.Helper()
	tr := transcript{d: d}
	onTool, onText := h.onTool, h.onText
	h.onTool = func(c ToolCall) {
		tr.heard = append(tr.heard, c)
		if onTool != nil {
			onTool(c)
		}
	}
	h.onText = func(kind TextKind, chunk string) {
		tr.deltas = append(tr.deltas, string(kind)+":"+chunk)
		if onText != nil {
			onText(kind, chunk)
		}
	}
	prompt, err := d.begin("PROMPT", h)
	if err != nil {
		t.Fatal(err)
	}
	tr.written = []string{prompt}
	var sent struct {
		ID *int `json:"id"`
	}
	_ = json.Unmarshal([]byte(prompt), &sent)
	for i, line := range lines {
		if sent.ID != nil {
			line = strings.ReplaceAll(line, `"id":ID`, fmt.Sprintf(`"id":%d`, *sent.ID))
		}
		tr.out = append(tr.out, line+"\n"...)
		back, done := d.line(context.Background(), []byte(line+"\n"))
		if back != nil {
			tr.written = append(tr.written, string(back))
		}
		if done {
			tr.done = append(tr.done, i)
		}
	}
	return tr
}

// recording is the lines of a recorded stream.
func recording(t *testing.T, name string) []string {
	t.Helper()
	return strings.Split(strings.TrimSpace(string(fixture(t, name))), "\n")
}

// opened runs the start of an ACP session against a scripted CLI: answer gives
// the lines it writes back for a request of the method, `"id":ID` the request's.
func opened(d dialect, opt openOptions, answer func(method string) []string) (written []string, err error) {
	err = d.open(context.Background(), opt, func(ctx context.Context, line string) ([]byte, error) {
		written = append(written, line)
		var m struct {
			ID     int    `json:"id"`
			Method string `json:"method"`
		}
		if err := json.Unmarshal([]byte(line), &m); err != nil {
			return nil, err
		}
		var out []byte
		for _, l := range answer(m.Method) {
			l = strings.ReplaceAll(l, `"id":ID`, fmt.Sprintf(`"id":%d`, m.ID)) + "\n"
			out = append(out, l...)
			back, done := d.line(ctx, []byte(l))
			if back != nil {
				written = append(written, string(back))
			}
			if done {
				return out, nil
			}
		}
		return out, errEnded
	})
	return written, err
}

// onlyLastDone fails unless the last line, and no other, ended the prompt.
func onlyLastDone(t *testing.T, tr transcript, lines []string) {
	t.Helper()
	if len(tr.done) != 1 || tr.done[0] != len(lines)-1 {
		t.Errorf("the lines that ended the prompt = %v, want only the last (%d)", tr.done, len(lines)-1)
	}
}

func TestClaudeTranscriptOfARecordedEdit(t *testing.T) {
	// claude 2.1.353, haiku: two reads (no permission asked), an edit, a write and a shell command that writes (each asked).
	lines := recording(t, "claude-native-edit.jsonl")
	tr := play(t, dialectOf(t, "claude-native", nil), hooks{}, lines...)
	onlyLastDone(t, tr, lines)

	want := []string{`{"message":{"content":[{"text":"PROMPT","type":"text"}],"role":"user"},"type":"user"}` + "\n"}
	for _, id := range []string{"req-1", "req-2", "req-3"} {
		want = append(want, `{"response":{"request_id":"`+id+`","response":{"behavior":"allow"},"subtype":"success"},"type":"control_response"}`+"\n")
	}
	if strings.Join(tr.written, "") != strings.Join(want, "") {
		t.Errorf("written = %q, want %q", tr.written, want)
	}

	calls := tr.d.tools()
	if len(calls) != 5 {
		t.Fatalf("calls = %+v", calls)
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
	for _, c := range tr.heard {
		if c.Tool == "Edit" {
			editHeard = append(editHeard, c.Status)
		}
	}
	if strings.Join(editHeard, " ") != "in_progress in_progress completed" {
		t.Errorf("the edit was heard as %v", editHeard)
	}

	// The usage is the result's, summed over the turn's model calls; the context is the last model call's.
	r, err := tr.reply()
	if err != nil || r.Format != FormatNative || r.TokensIn != 8+13904+40001 || r.TokensOut != 763 || r.CacheRead != 40001 || r.CacheWrite != 13904 || r.Context != 2+171+13733 ||
		r.Window != 1000000 || r.CostUSD != 0.0035631100000000004 || r.Model != "claude-haiku-5-5" || !strings.HasSuffix(r.Text, "PINEAPPLE") || r.Unfinished || len(r.Tools) != 5 {
		t.Errorf("reply = %+v, %v", r, err)
	}
	// The cost is a sum since the process started: the same total again adds nothing.
	if r, err := tr.reply(); err != nil || r.CostUSD != 0 {
		t.Errorf("second reply cost = %v, %v", r.CostUSD, err)
	}
}

func TestClaudeTranscriptOfARecordedDenyAndFailure(t *testing.T) {
	// A write the client refused (the model sees a tool error with the reason), and a command that exits 2 (read-only: it asked nothing).
	tr := play(t, dialectOf(t, "claude-native", map[string]string{"Write": "the probe says no"}), hooks{}, recording(t, "claude-native-deny.jsonl")...)
	calls := tr.d.tools()
	if len(calls) != 2 || len(tr.written) != 2 {
		t.Fatalf("calls = %+v, written = %q", calls, tr.written)
	}
	write, run := calls[0], calls[1]
	if write.Tool != "Write" || write.Status != "failed" || !strings.Contains(write.Denied, "the tool Write is not allowed: the probe says no") {
		t.Errorf("write = %+v", write)
	}
	if want := `{"response":{"request_id":"req-1","response":{"behavior":"deny","message":"omabrain: ` + write.Denied + `"},"subtype":"success"},"type":"control_response"}` + "\n"; tr.written[1] != want {
		t.Errorf("answer = %q, want %q", tr.written[1], want)
	}
	if run.Kind != "execute" || run.Status != "failed" || run.Exit != 2 || run.Denied != "" || run.Output != "ls: cannot access 'nosuchfile': No such file or directory" {
		t.Errorf("a command that fails = %+v", run)
	}
}

func TestClaudeTranscriptOfARecordedSubagentAndAnEditOutsideTheFolder(t *testing.T) {
	// A shell command that asks (the ask rule), a write outside the folder (allowed, like the other native brains), and a sub-agent whose own calls ask too.
	tr := play(t, dialectOf(t, "claude-native", nil), hooks{}, recording(t, "claude-native-subagent.jsonl")...)
	calls := tr.d.tools()
	if len(calls) != 5 || len(tr.written) != 1+4 || strings.Contains(strings.Join(tr.written, ""), "deny") {
		t.Fatalf("calls = %+v, written = %q", calls, tr.written)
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

func TestClaudeTranscriptStreamsOnlyTheThinkingOfANativeReply(t *testing.T) {
	lines := recording(t, "claude-thinking.jsonl")
	thinking := "thinking:Let me think. |thinking:The user wants a greeting."
	if got := strings.Join(play(t, dialectOf(t, "claude-native", nil), hooks{}, lines...).deltas, "|"); got != thinking {
		t.Errorf("native deltas = %q, want %q", got, thinking)
	}
	// A CLI that runs no tools streams its reply too.
	want := thinking + `|reply:{"say":"hel|reply:lo\nworld","actions":[],"more":false}`
	if got := strings.Join(play(t, dialectOf(t, "claude", nil), hooks{}, lines...).deltas, "|"); got != want {
		t.Errorf("deltas = %q, want %q", got, want)
	}
}

func TestClaudeStrayLines(t *testing.T) {
	const (
		ask    = `{"type":"control_request","request_id":"r9","request":{"subtype":"can_use_tool","tool_name":"Write","input":{},"tool_use_id":"c9"}}`
		hook   = `{"type":"control_request","request_id":"r9","request":{"subtype":"hook_callback"}}`
		status = `{"type":"system","subtype":"status"}`
		result = `{"type":"result","subtype":"success"}`
	)
	for _, tc := range []struct {
		profile, line, back string
		ends                bool
	}{
		{"claude-native", ask, `{"response":{"request_id":"r9","response":{"behavior":"deny","message":"omabrain: no prompt is waiting for it"},"subtype":"success"},"type":"control_response"}` + "\n", false},
		{"claude-native", hook, `{"response":{"error":"omabrain does not serve hook_callback","request_id":"r9","subtype":"error"},"type":"control_response"}` + "\n", false},
		{"claude-native", status, "", false},
		{"claude-native", result, "", true},
		{"claude", ask, "", false}, // a CLI that runs no tools is owed no answer
		{"claude", result, "", true},
	} {
		back, ends := dialectOf(t, tc.profile, nil).stray([]byte(tc.line + "\n"))
		if string(back) != tc.back || ends != tc.ends {
			t.Errorf("%s, stray %q: %q %v, want %q %v", tc.profile, tc.line, back, ends, tc.back, tc.ends)
		}
	}
}

// acpAllowsID is the answer that allows the call of the request with the id once.
func acpAllowsID(id, option string) string {
	return `{"id":` + id + `,"jsonrpc":"2.0","result":{"outcome":{"optionId":"` + option + `","outcome":"selected"}}}` + "\n"
}

func TestACPTranscriptsOfTheRecordedEdits(t *testing.T) {
	for _, tc := range []struct {
		profile string
		ids     []string // of its permission requests
		calls   int
		check   func(Reply) bool
	}{
		{"copilot-native", []string{"0"}, 3, func(r Reply) bool { return r.Text != "" }},
		{"grok-native", []string{"0", "1", "2"}, 4, func(r Reply) bool {
			// What the prompt cost, in its own response, and the last message of the main session.
			return r.Model == "grok-4.7" && r.TokensIn == 77355 && r.CacheRead == 61824 && r.TokensOut == 481 && r.Context == 17764 &&
				r.CostUSD > 0.0220 && r.CostUSD < 0.0221 && strings.HasPrefix(r.Text, "Done.")
		}},
		{"agy-native", []string{`"1"`, `"2"`, `"3"`}, 4, func(r Reply) bool {
			return r.TokensIn == 18286 && r.TokensOut == 559 && r.CacheRead == 28400 && r.Context == 12035 && r.Window == 1048576 && r.CostUSD == 0 &&
				strings.HasPrefix(r.Text, "Created [hello4.txt]") && strings.HasSuffix(r.Text, "`Example Domain`.")
		}},
	} {
		t.Run(tc.profile, func(t *testing.T) {
			lines := recording(t, strings.TrimSuffix(tc.profile, "-native")+"-native-edit.jsonl")
			tr := play(t, dialectOf(t, tc.profile, nil), hooks{}, lines...)
			onlyLastDone(t, tr, lines)
			if want := `{"id":1,"jsonrpc":"2.0","method":"session/prompt","params":{"prompt":[{"text":"PROMPT","type":"text"}],"sessionId":""}}` + "\n"; tr.written[0] != want {
				t.Errorf("prompt = %q, want %q", tr.written[0], want)
			}
			var want []string
			for _, id := range tc.ids {
				want = append(want, acpAllowsID(id, optionOf(t, lines, "allow_once")))
			}
			if strings.Join(tr.written[1:], "") != strings.Join(want, "") {
				t.Errorf("answers = %q, want %q", tr.written[1:], want)
			}
			for _, d := range tr.deltas {
				if !strings.HasPrefix(d, "thinking:") {
					t.Errorf("a native reply streams only its thinking: %q", d)
				}
			}
			r, err := tr.reply()
			if err != nil || r.Format != FormatNative || r.Unfinished || len(r.Tools) != tc.calls || !tc.check(r) {
				t.Errorf("reply = %+v, %v", r, err)
			}
			if len(tr.heard) < tc.calls {
				t.Errorf("heard %+v", tr.heard)
			}
		})
	}
}

// optionOf is the id of the option of a kind in the recording's permission request.
func optionOf(t *testing.T, lines []string, kind string) string {
	t.Helper()
	for _, l := range lines {
		var m struct {
			Params struct {
				Options []struct {
					ID   string `json:"optionId"`
					Kind string `json:"kind"`
				} `json:"options"`
			} `json:"params"`
		}
		if json.Unmarshal([]byte(l), &m) != nil {
			continue
		}
		for _, o := range m.Params.Options {
			if o.Kind == kind {
				return o.ID
			}
		}
	}
	t.Fatalf("no option of kind %s", kind)
	return ""
}

func TestTranscriptsOfTwoPromptsCostTheirOwn(t *testing.T) {
	const chunk = `{"jsonrpc":"2.0","method":"session/update","params":{"update":{"sessionUpdate":"agent_message_chunk","messageId":"m","content":{"text":"hi"}}}}`
	claude := func(total string) []string {
		return []string{`{"type":"result","subtype":"success","result":"hi","total_cost_usd":` + total + `}`}
	}
	grok := func(ticks string) []string {
		return []string{chunk, `{"jsonrpc":"2.0","id":ID,"result":{"stopReason":"end_turn","_meta":{"usage":{"costUsdTicks":` + ticks + `}}}}`}
	}
	copilot := func(nano string) []string {
		lines := []string{chunk, `{"jsonrpc":"2.0","id":ID,"result":{"stopReason":"end_turn"}}`}
		if nano != "" {
			lines = append([]string{`{"jsonrpc":"2.0","method":"github.com/copilot/sessionEvent","params":{"type":"session.usage_checkpoint","data":{"totalNanoAiu":` + nano + `}}}`}, lines...)
		}
		return lines
	}
	for _, tc := range []struct {
		profile string
		prompts [][]string
		want    []float64
	}{
		// A running sum: each prompt costs what it added.
		{"claude-native", [][]string{claude("0.03"), claude("0.04")}, []float64{0.03, 0.01}},
		// Each prompt's own, the second smaller (the ticks of two recorded prompts of one session).
		{"grok-native", [][]string{grok("244895200"), grok("32313600")}, []float64{0.02448952, 0.00323136}},
		// A prompt with no checkpoint costs nothing and does not reset the sum.
		{"copilot", [][]string{copilot("20000000"), copilot(""), copilot("50000000")}, []float64{0.0002, 0, 0.0003}},
	} {
		d := dialectOf(t, tc.profile, nil)
		for i, lines := range tc.prompts {
			r, err := play(t, d, hooks{}, lines...).reply()
			if err != nil || math.Abs(r.CostUSD-tc.want[i]) > 1e-12 {
				t.Errorf("%s, prompt %d: cost = %v, %v, want %v", tc.profile, i+1, r.CostUSD, err, tc.want[i])
			}
		}
	}
}

func TestCopilotTranscript(t *testing.T) {
	const (
		start = `{"jsonrpc":"2.0","method":"github.com/copilot/sessionEvent","params":{"type":"subagent.selected","data":{"tools":[]}}}` + "\n" +
			`{"jsonrpc":"2.0","method":"github.com/copilot/sessionEvent","params":{"type":"session.skills_loaded","data":{"skills":[{"name":"s","source":"builtin"}]}}}`
		answer = `{"jsonrpc":"2.0","method":"session/update","params":{"update":{"sessionUpdate":"agent_message_chunk","messageId":"m","content":{"text":"hi"}}}}` + "\n" +
			`{"jsonrpc":"2.0","method":"github.com/copilot/sessionEvent","params":{"type":"assistant.usage","data":{"model":"m1","inputTokens":300,"outputTokens":9,"cacheReadTokens":200,"cacheWriteTokens":50}}}` + "\n" +
			`{"jsonrpc":"2.0","method":"github.com/copilot/sessionEvent","params":{"type":"session.usage_info","data":{"tokenLimit":272000}}}` + "\n" +
			`{"jsonrpc":"2.0","method":"github.com/copilot/sessionEvent","params":{"type":"session.usage_checkpoint","data":{"totalNanoAiu":25306000}}}`
		done = `{"jsonrpc":"2.0","id":ID,"result":{"stopReason":"end_turn"}}`
	)
	said := func(t *testing.T, lines ...string) (Reply, error) {
		return play(t, dialectOf(t, "copilot", nil), hooks{}, lines...).reply()
	}
	t.Run("the answer, the usage, the cache, the window and the credits", func(t *testing.T) {
		tr := play(t, dialectOf(t, "copilot", nil), hooks{}, answer, done)
		r, err := tr.reply()
		if err != nil {
			t.Fatal(err)
		}
		if r.Text != "hi" || r.Model != "m1" || r.TokensIn != 300 || r.CacheRead != 200 || r.CacheWrite != 50 || r.TokensOut != 9 || r.Window != 272000 || math.Abs(r.CostUSD-25306000/1e9*0.01) > 1e-12 || r.Format != "" {
			t.Errorf("reply = %+v", r)
		}
	})
	t.Run("a notice of the CLI's own, with no message id, is not the answer nor a delta", func(t *testing.T) {
		notice := `{"jsonrpc":"2.0","method":"session/update","params":{"update":{"sessionUpdate":"agent_message_chunk","content":{"text":"Info: Unknown tool name"}}}}`
		thought := `{"jsonrpc":"2.0","method":"session/update","params":{"update":{"sessionUpdate":"agent_thought_chunk","content":{"text":"hmm"}}}}`
		tr := play(t, dialectOf(t, "copilot", nil), hooks{}, notice, thought, strings.Split(answer, "\n")[0], done)
		if r, err := tr.reply(); err != nil || r.Text != "hi" {
			t.Errorf("reply %+v, err %v", r, err)
		}
		if got := strings.Join(tr.deltas, "|"); got != "thinking:hmm|reply:hi" {
			t.Errorf("deltas = %q", got)
		}
	})
	t.Run("an Error notice with no answer is the reason, and a quota is ErrQuota", func(t *testing.T) {
		quota := `{"jsonrpc":"2.0","method":"session/update","params":{"update":{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"Error: You have exceeded your monthly quota (Request ID: x)"}}}}`
		if _, err := said(t, quota, done); !errors.Is(err, ErrQuota) || !strings.Contains(err.Error(), "monthly quota") {
			t.Errorf("quota: err = %v", err)
		}
		other := strings.Replace(quota, "You have exceeded your monthly quota", "model not found", 1)
		if _, err := said(t, other, done); err == nil || errors.Is(err, ErrQuota) || !strings.Contains(err.Error(), "model not found") {
			t.Errorf("other: err = %v", err)
		}
		if _, err := said(t, done); err == nil || err.Error() != "the CLI gave no answer" {
			t.Errorf("none: err = %v", err)
		}
	})
	t.Run("a tool call, or any request of the CLI, fails the call, and a request is answered with an error", func(t *testing.T) {
		const refused = `{"error":{"code":-32601,"message":"omabrain offers no tools"},"id":7,"jsonrpc":"2.0"}` + "\n"
		for name, tc := range map[string]struct{ line, back string }{
			"tool call":                  {line: `{"jsonrpc":"2.0","method":"session/update","params":{"update":{"sessionUpdate":"tool_call"}}}`},
			"permission":                 {`{"jsonrpc":"2.0","id":7,"method":"session/request_permission","params":{}}`, refused},
			"terminal":                   {`{"jsonrpc":"2.0","id":7,"method":"terminal/create","params":{}}`, refused},
			"tool event":                 {line: `{"jsonrpc":"2.0","method":"github.com/copilot/sessionEvent","params":{"type":"tool.execution_start","data":{}}}`},
			"message with tool requests": {line: `{"jsonrpc":"2.0","method":"github.com/copilot/sessionEvent","params":{"type":"assistant.message","data":{"toolRequests":[{"name":"bash"}]}}}`},
		} {
			tr := play(t, dialectOf(t, "copilot", nil), hooks{}, answer, tc.line, done)
			if _, err := tr.reply(); !errors.Is(err, ErrToolUse) {
				t.Errorf("%s: err = %v, want ErrToolUse", name, err)
			}
			if got := strings.Join(tr.written[1:], ""); got != tc.back {
				t.Errorf("%s: written back %q, want %q", name, got, tc.back)
			}
			if tr.d.tools() != nil || len(tr.heard) != 0 {
				t.Errorf("%s: a CLI that runs no tools has no book: %+v", name, tr.d.tools())
			}
		}
	})
	t.Run("an MCP server that is on fails the call, a disabled one does not", func(t *testing.T) {
		on := `{"jsonrpc":"2.0","method":"github.com/copilot/sessionEvent","params":{"type":"session.mcp_server_status_changed","data":{"serverName":"x","status":"connected"}}}`
		off := strings.Replace(on, "connected", "disabled", 1)
		if _, err := said(t, answer, on, done); !errors.Is(err, ErrToolUse) {
			t.Errorf("err = %v, want ErrToolUse", err)
		}
		if _, err := said(t, answer, off, done); err != nil {
			t.Errorf("a disabled server failed the call: %v", err)
		}
	})
	t.Run("the start: the agent's tools and the person's skills fail it, and both events are required", func(t *testing.T) {
		starting := func(profile, events string) ([]string, error) {
			return opened(dialectOf(t, profile, nil), openOptions{system: "SYS"}, func(method string) []string {
				switch method {
				case "session/new":
					return append(strings.Split(events, "\n"), `{"jsonrpc":"2.0","id":ID,"result":{"sessionId":"S1"}}`)
				}
				return []string{`{"jsonrpc":"2.0","id":ID,"result":{}}`}
			})
		}
		written, err := starting("copilot", start)
		if err != nil {
			t.Errorf("a clean start failed: %v", err)
		}
		if len(written) != 2 || !strings.Contains(written[0], `"method":"initialize"`) || !strings.Contains(written[0], `"interactive":false`) ||
			!strings.Contains(written[1], `"id":2,"jsonrpc":"2.0","method":"session/new","params":{"cwd":"/work/repo","mcpServers":[]}`) {
			t.Errorf("written = %q", written)
		}
		tools := strings.Replace(start, `"tools":[]`, `"tools":["*"]`, 1)
		person := strings.Replace(start, `"source":"builtin"`, `"source":"personal-agents"`, 1)
		for name, events := range map[string]string{"tools on": tools, "a skill of the person": person} {
			if _, err := starting("copilot", events); !errors.Is(err, ErrToolUse) {
				t.Errorf("%s: err = %v, want ErrToolUse", name, err)
			}
		}
		if _, err := starting("copilot", ""); err == nil || errors.Is(err, ErrToolUse) {
			t.Errorf("a start with no events cannot rule out the tools: err = %v, want an unknown", err)
		}
		// A native brain's tools are on by design; only a skill of its own home's "personal" source fails it.
		if _, err := starting("copilot-native", tools); err != nil {
			t.Errorf("native, tools on: %v", err)
		}
		if _, err := starting("copilot-native", strings.Replace(start, `"source":"builtin"`, `"source":"personal"`, 1)); !errors.Is(err, ErrToolUse) {
			t.Errorf("native, a personal skill: err = %v, want ErrToolUse", err)
		}
	})
	t.Run("no response is no result, and an empty answer is no answer", func(t *testing.T) {
		if _, err := said(t, answer); !errors.Is(err, ErrNoResult) {
			t.Errorf("err = %v, want ErrNoResult", err)
		}
		if _, err := said(t, done); err == nil || errors.Is(err, ErrNoResult) {
			t.Errorf("err = %v, want a failure", err)
		}
	})
}

func TestACPSessionSetsTheModelAndTheEffort(t *testing.T) {
	d := dialectOf(t, "grok-native", nil)
	answers := func(method string) []string {
		return []string{`{"jsonrpc":"2.0","id":ID,"result":{"sessionId":"S1"}}`}
	}
	written, err := opened(d, openOptions{system: "SYS", model: "grok-4.7", effort: "low"}, answers)
	if err != nil {
		t.Fatal(err)
	}
	if len(written) != 4 || !strings.Contains(written[1], `"_meta":{"rules":"SYS"}`) ||
		!strings.Contains(written[2], `"params":{"configId":"model","sessionId":"S1","value":"grok-4.7"}`) ||
		!strings.Contains(written[3], `"params":{"configId":"reasoning_effort","sessionId":"S1","value":"low"}`) {
		t.Errorf("written = %q", written)
	}
	// The prompt goes to the session just opened, with the next id.
	line, err := d.begin("x", hooks{})
	if err != nil || !strings.Contains(line, `"id":5,`) || !strings.Contains(line, `"sessionId":"S1"`) {
		t.Errorf("prompt = %q, %v", line, err)
	}
	// A CLI that refuses a step of the start.
	for method, want := range map[string]string{
		"session/new":               "the CLI refused the session: nope",
		"session/set_config_option": `setting model to "grok-4.7": the CLI refused the session: nope`,
	} {
		_, err := opened(dialectOf(t, "grok-native", nil), openOptions{model: "grok-4.7"}, func(m string) []string {
			if m == method {
				return []string{`{"jsonrpc":"2.0","id":ID,"error":{"code":-1,"message":"nope"}}`}
			}
			return answers(m)
		})
		if err == nil || err.Error() != want {
			t.Errorf("%s refused: err = %v, want %q", method, err, want)
		}
	}
}

func TestACPStrayLines(t *testing.T) {
	const ask = `{"jsonrpc":"2.0","id":7,"method":"session/request_permission","params":{"toolCall":{"toolCallId":"c","kind":"edit"},"options":[{"optionId":"a","kind":"allow_once"},{"optionId":"r","kind":"reject_once"}]}}`
	for _, tc := range []struct {
		profile, line, back string
		ends                bool
	}{
		{"grok-native", ask, acpAllowsID("7", "r"), false},
		{"copilot", ask, `{"error":{"code":-32601,"message":"omabrain offers no tools"},"id":7,"jsonrpc":"2.0"}` + "\n", false},
		{"grok-native", `{"jsonrpc":"2.0","method":"session/update","params":{"update":{"sessionUpdate":"agent_thought_chunk"}}}`, "", false},
		{"grok-native", `{"jsonrpc":"2.0","id":1,"result":{}}`, "", true}, // a second answer to the prompt
		{"grok-native", `{"jsonrpc":"2.0","id":2,"result":{}}`, "", false},
	} {
		d := dialectOf(t, tc.profile, nil)
		if _, err := d.begin("x", hooks{}); err != nil {
			t.Fatal(err)
		}
		back, ends := d.stray([]byte(tc.line + "\n"))
		if string(back) != tc.back || ends != tc.ends {
			t.Errorf("%s, stray %q: %q %v, want %q %v", tc.profile, tc.line, back, ends, tc.back, tc.ends)
		}
	}
}

func TestAgyTranscriptCases(t *testing.T) {
	chunk := func(id, text string) string {
		return `{"jsonrpc":"2.0","method":"session/update","params":{"update":{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"` + text + `"},"messageId":"` + id + `"}}}`
	}
	done := func(stop string) string {
		return `{"jsonrpc":"2.0","id":ID,"result":{"stopReason":"` + stop + `","usage":{"inputTokens":10,"outputTokens":2,"cachedReadTokens":3}}}`
	}
	said := func(lines ...string) (Reply, error) {
		return play(t, dialectOf(t, "agy-native", nil), hooks{}, lines...).reply()
	}
	if _, err := said(chunk("step-1", "half")); err != ErrNoResult {
		t.Errorf("no response: %v", err)
	}
	r, err := said(chunk("step-1", "first "), chunk("step-1", "words"), chunk("step-3", "  "), done("cancelled"))
	if err != nil || r.Text != "first words" || !r.Unfinished || r.TokensIn != 10 || r.CacheRead != 3 {
		t.Errorf("the last message with words, and a cancelled prompt is unfinished: %+v, %v", r, err)
	}
	if r, _ := said(chunk("step-1", "x"), done("max_tokens")); !r.Truncated {
		t.Errorf("max_tokens: %+v", r)
	}
	if _, err := said(`{"jsonrpc":"2.0","id":ID,"error":{"code":-1,"message":"boom"}}`); err == nil || !strings.Contains(err.Error(), "boom") {
		t.Errorf("an error response: %v", err)
	}
}
