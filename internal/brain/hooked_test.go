package brain

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/bmaltais/omabrain/internal/hook"
)

// The person's hooks and a native brain's calls, with fake checks: no command runs.

// longReason is longer than the line a person is shown, and ends in a way to tell.
var longReason = "blocked by a PreToolUse hook: " + strings.Repeat("do it another way, ", 20) + "THE END"

func TestAHookBlocksANativeCall(t *testing.T) {
	for _, tc := range []struct {
		dialect, profile, line string
		reply                  string // a part of what is written back
		reported               bool
	}{
		{"claude", "claude-native", `{"type":"control_request","request_id":"r1","request":{"subtype":"can_use_tool","tool_name":"Bash","input":{"command":"make release"},"tool_use_id":"c1"}}`,
			`"behavior":"deny","message":"omabrain: ` + longReason + `"`, true},
		{"acp", "grok-native", `{"jsonrpc":"2.0","id":7,"method":"session/request_permission","params":{"toolCall":{"toolCallId":"c1","kind":"execute","title":"t","rawInput":{"command":"make release"}},"options":[{"optionId":"no","kind":"reject_once"},{"optionId":"yes","kind":"allow_once"}]}}`,
			`"optionId":"no"`, false},
	} {
		var asked []hook.Call
		h := hooks{preTool: func(_ context.Context, c hook.Call) string {
			asked = append(asked, c)
			return longReason
		}}
		tr := play(t, dialectOf(t, tc.profile, nil), h, tc.line)
		if got := strings.Join(tr.written[1:], ""); !strings.Contains(got, tc.reply) {
			t.Errorf("%s: written back %q, want %q", tc.dialect, got, tc.reply)
		}
		if len(asked) != 1 || asked[0].Tool != "Bash" || string(asked[0].Input) != `{"command":"make release"}` || asked[0].ID != "c1" {
			t.Fatalf("%s: asked %+v", tc.dialect, asked)
		}
		calls, last := tr.d.tools(), tr.heard[len(tr.heard)-1]
		for _, c := range []ToolCall{calls[0], last} {
			if c.Denied != longReason || c.Status != "failed" || c.Reported != tc.reported {
				t.Errorf("%s: call = %+v", tc.dialect, c)
			}
		}
	}
}

func TestWhichCallsAHookIsAskedAbout(t *testing.T) {
	agent := func(kind string) string {
		return `{"type":"control_request","request_id":"r1","request":{"subtype":"can_use_tool","tool_name":"Agent","input":{"subagent_type":"` + kind + `","prompt":"p"},"tool_use_id":"c1"}}`
	}
	acpTask := `{"jsonrpc":"2.0","id":7,"method":"session/request_permission","params":{"toolCall":{"toolCallId":"c1","name":"spawn_subagent","rawInput":{"agent":"runner","prompt":"p"}},"options":[]}}`
	for _, tc := range []struct {
		name, profile, line string
		asked               []string
	}{
		{"a routed child of claude", "claude-native", agent("runner"), nil},
		{"claude's own agent", "claude-native", agent("general-purpose"), []string{"Agent"}},
		{"an ACP child turn, always routed", "grok-native", acpTask, nil},
		{"a call Approve refuses", "claude-native", `{"type":"control_request","request_id":"r1","request":{"subtype":"can_use_tool","tool_name":"ExitPlanMode","input":{},"tool_use_id":"c1"}}`, nil},
	} {
		var asked []string
		h := hooks{agents: map[string]bool{"runner": true},
			preTool:    func(_ context.Context, c hook.Call) string { asked = append(asked, c.Tool); return "" },
			onSubagent: func(context.Context, SubagentRequest) SubagentResult { return SubagentResult{Summary: "done"} },
		}
		play(t, dialectOf(t, tc.profile, nil), h, tc.line)
		if !slices.Equal(asked, tc.asked) {
			t.Errorf("%s: asked about %q, want %q", tc.name, asked, tc.asked)
		}
	}
}

func TestClaudesSubAgentCallNamesItsAgent(t *testing.T) {
	var asked []hook.Call
	h := hooks{preTool: func(_ context.Context, c hook.Call) string { asked = append(asked, c); return "" }}
	play(t, dialectOf(t, "claude-native", nil), h,
		`{"type":"assistant","message":{"content":[{"type":"tool_use","id":"a1","name":"Agent","input":{"subagent_type":"Explore","prompt":"p"}}]}}`,
		`{"type":"assistant","parent_tool_use_id":"a1","message":{"content":[{"type":"tool_use","id":"c1","name":"Write","input":{"file_path":"/work/repo/f"}}]}}`,
		`{"type":"control_request","request_id":"r1","request":{"subtype":"can_use_tool","tool_name":"Write","input":{"file_path":"/work/repo/f"},"tool_use_id":"c1","agent_id":"ag1"}}`,
	)
	if len(asked) != 1 || asked[0].AgentID != "ag1" || asked[0].AgentType != "Explore" {
		t.Errorf("asked %+v", asked)
	}
}

// The calls of an ACP CLI are put in Claude Code's words. The inputs are the
// shapes of the recorded streams of grok, agy and copilot.
func TestACPCallsAsTheHooksAreToldOfThem(t *testing.T) {
	long := "echo " + strings.Repeat("x", 4000) + " && make release"
	patch := `*** Begin Patch\n*** Add File: a\n*** Delete File: .env\n*** End Patch`
	for _, tc := range []struct {
		name, call string
		want       []string // tool and input
		cwd        string
	}{
		{"grok shell", `"kind":"execute","rawInput":{"variant":"Bash","command":"git config user.name","description":"d"}`,
			[]string{`Bash {"command":"git config user.name"}`}, ""},
		{"agy shell", `"kind":"execute","rawInput":{"CommandLine":"a | b","Cwd":"/tmp/x"}`, []string{`Bash {"command":"a | b"}`}, "/tmp/x"},
		{"a long command is whole", `"kind":"execute","rawInput":{"command":"` + long + `"}`, []string{`Bash {"command":"` + long + `"}`}, ""},
		{"a command only in the title", `"kind":"execute","title":"ls"`, []string{`Bash {"command":"ls"}`}, ""},
		{"copilot read", `"kind":"read","rawInput":{"path":"/etc/hostname"}`, []string{`Read {"file_path":"/etc/hostname"}`}, ""},
		{"a search", `"kind":"search","rawInput":{"pattern":"foo","path":"sub"}`, []string{`Grep {"path":"/work/repo/sub","pattern":"foo"}`}, ""},
		{"grok edit", `"kind":"edit","rawInput":{"variant":"SearchReplace","file_path":"/work/repo/a","old_string":"o","new_string":"n"}`,
			[]string{`Edit {"file_path":"/work/repo/a","new_string":"n","old_string":"o"}`}, ""},
		{"agy edit", `"kind":"edit","rawInput":{"Path":"/work/repo/a","Target":"o","Replacement":"n"}`,
			[]string{`Edit {"file_path":"/work/repo/a","new_string":"n","old_string":"o"}`}, ""},
		{"agy write", `"kind":"edit","rawInput":{"Path":"/work/repo/a","Content":"all"}`, []string{`Write {"content":"all","file_path":"/work/repo/a"}`}, ""},
		{"copilot diff", `"kind":"edit","rawInput":{"fileName":"/work/repo/a","diff":"+x"}`, []string{`Edit {"file_path":"/work/repo/a","new_string":"+x"}`}, ""},
		{"a patch of two files", `"kind":"edit","rawInput":"` + patch + `"`, []string{
			`Edit {"file_path":"/work/repo/a","new_string":"` + patch + `"}`,
			`Edit {"file_path":"/work/repo/.env","new_string":"` + patch + `"}`}, ""},
		{"a delete", `"kind":"delete","rawInput":{"path":"a"}`, []string{`Edit {"file_path":"/work/repo/a"}`}, ""},
		{"a fetch", `"kind":"fetch","rawInput":{"url":"https://example.com"}`, []string{`WebFetch {"url":"https://example.com"}`}, ""},
		{"a tool of the CLI's own", `"kind":"other","name":"probe_tool","rawInput":{"tool_name":"x__y"}`, []string{`probe_tool {"tool_name":"x__y"}`}, ""},
	} {
		var asked []hook.Call
		h := hooks{preTool: func(_ context.Context, c hook.Call) string { asked = append(asked, c); return "" }}
		play(t, dialectOf(t, "grok-native", nil), h,
			`{"jsonrpc":"2.0","id":7,"method":"session/request_permission","params":{"toolCall":{"toolCallId":"c1",`+tc.call+`},"options":[]}}`)
		var got []string
		cwd := ""
		for _, c := range asked {
			if !json.Valid(c.Input) {
				t.Fatalf("%s: input %s", tc.name, c.Input)
			}
			got = append(got, fmt.Sprintf("%s %s", c.Tool, c.Input))
			cwd = c.Cwd
		}
		if !slices.Equal(got, tc.want) || cwd != tc.cwd {
			t.Errorf("%s: asked %q in %q, want %q in %q", tc.name, got, cwd, tc.want, tc.cwd)
		}
	}
}
