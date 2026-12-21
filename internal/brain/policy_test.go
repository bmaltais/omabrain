package brain

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"
)

// The policy step through both dialects' encodings: recorded lines in (the call's
// announcement, then the request that waits), the bytes written back to the CLI out.

// wire is one dialect's half of a case: its lines and what must come of them.
type wire struct {
	lines      []string
	reply      string // the one line written back, "" for none
	heard      int    // times onTool heard the call
	routed     string // the agent run as a child turn, "" for none
	child      bool   // the call holds a child-turn request
	background bool   // which asks to run in the background
	denied     string // the call's Denied
	status     string // the call's status after the answer
	title      string // a part of the call's title
}

func claudeUse(tool, input string) []string {
	return []string{
		`{"type":"assistant","message":{"content":[{"type":"tool_use","id":"c1","name":"` + tool + `","input":` + input + `}]}}`,
		`{"type":"control_request","request_id":"r1","request":{"subtype":"can_use_tool","tool_name":"` + tool + `","input":` + input + `,"tool_use_id":"c1"}}`,
	}
}

// acpUse is the announcement of a call and the permission request for it. fields are the call's own.
func acpUse(fields string) []string {
	return []string{
		`{"jsonrpc":"2.0","method":"session/update","params":{"update":{"sessionUpdate":"tool_call","toolCallId":"c1",` + fields + `}}}`,
		acpAsk(`"toolCallId":"c1"`),
	}
}

// acpAsk is a permission request for the call toolCall.
func acpAsk(toolCall string) string {
	return `{"jsonrpc":"2.0","id":7,"method":"session/request_permission","params":{"toolCall":{` + toolCall + `},"options":[{"optionId":"allow-once","kind":"allow_once"},{"optionId":"reject-once","kind":"reject_once"}]}}`
}

func claudeReply(body string) string {
	return `{"response":{"request_id":"r1","response":` + body + `,"subtype":"success"},"type":"control_response"}` + "\n"
}

var (
	claudeAllows = claudeReply(`{"behavior":"allow"}`)
	acpAllows    = `{"id":7,"jsonrpc":"2.0","result":{"outcome":{"optionId":"allow-once","outcome":"selected"}}}` + "\n"
	acpRejects   = `{"id":7,"jsonrpc":"2.0","result":{"outcome":{"optionId":"reject-once","outcome":"selected"}}}` + "\n"
)

func claudeDenies(why string) string {
	return claudeReply(`{"behavior":"deny","message":"omabrain: ` + why + `"}`)
}

func TestNativePolicy(t *testing.T) {
	const (
		modeWhy  = "a change of the CLI's own permission mode is not allowed"
		ranByCLI = " [run by the CLI itself, not routed by omabrain]"
	)
	routedReply := func(agent string) string {
		return claudeDenies(`this call was run by omabrain as a child turn of the agent ` + agent + `, not by you, and the result is below. Do not run it again.\nAgent ` + agent + ` routed to local\nSummary:\ndone`)
	}
	agentCall := func(agent string) []string {
		return claudeUse("Agent", `{"description":"d","prompt":"p","subagent_type":"`+agent+`"}`)
	}
	const spawnMeta = `"_meta":{"x.ai/tool":{"name":"spawn_subagent","kind":"task"}}`
	spawnInput := func(agent string, background bool) string {
		return fmt.Sprintf(`"rawInput":{"agentName":%q,"description":"d","prompt":"p","background":%v}`, agent, background)
	}
	spawn := func(agent string) []string {
		return acpUse(`"title":"spawn_subagent",` + spawnInput(agent, false) + `,` + spawnMeta)
	}
	// A request that no update announced: it alone makes the call, with a title of its own and a kind of ACP's.
	unannounced := []string{acpAsk(`"toolCallId":"c1","title":"Create note.txt","kind":"other",` + spawnInput("reviewer", true) + `,` + spawnMeta)}

	cases := []struct {
		name        string
		deny        map[string]string
		noRouter    bool
		claude, acp wire // a wire with no lines is a case its dialect cannot say
	}{
		{
			name:   "an edit is allowed",
			claude: wire{lines: claudeUse("Edit", `{"file_path":"/work/repo/a.txt"}`), reply: claudeAllows, heard: 2, status: "in_progress"},
			acp:    wire{lines: acpUse(`"kind":"edit","status":"pending","locations":[{"path":"/work/repo/a.txt"}]`), reply: acpAllows, heard: 2, status: "pending"},
		},
		{
			name: "a tool the profile denies is refused",
			deny: map[string]string{"Write": "no writes"},
			claude: wire{lines: claudeUse("Write", `{"file_path":"/work/repo/a.txt"}`), reply: claudeDenies("the tool Write is not allowed: no writes"), heard: 2,
				denied: "the tool Write is not allowed: no writes", status: "in_progress"},
			acp: wire{lines: acpUse(`"kind":"edit","name":"Write"`), reply: acpRejects, heard: 2,
				denied: "the tool Write is not allowed: no writes", status: "pending"},
		},
		{
			name:   "a write outside the working folder is allowed: the rule does not confine edits",
			claude: wire{lines: claudeUse("Write", `{"file_path":"/work/outside.txt"}`), reply: claudeAllows, heard: 2, status: "in_progress"},
			acp:    wire{lines: acpUse(`"kind":"edit","locations":[{"path":"/work/outside.txt"}]`), reply: acpAllows, heard: 2, status: "pending"},
		},
		{
			// claude has no delete or move tool: those are its shell commands.
			name: "a delete of the working folder itself is refused",
			acp: wire{lines: acpUse(`"kind":"delete","locations":[{"path":"/work/repo"}]`), reply: acpRejects, heard: 2,
				denied: "delete of the working folder itself: /work/repo", status: "pending"},
		},
		{
			name:   "a change of the permission mode is refused",
			claude: wire{lines: claudeUse("ExitPlanMode", `{}`), reply: claudeDenies(modeWhy), heard: 2, denied: modeWhy, status: "in_progress"},
			acp:    wire{lines: acpUse(`"kind":"switch_mode"`), reply: acpRejects, heard: 2, denied: modeWhy, status: "pending"},
		},
		{
			name: "a call that names a definition is run as a routed child",
			claude: wire{lines: agentCall("runner"), reply: routedReply("runner"), heard: 3, routed: "runner", child: true,
				denied: "routed by omabrain", status: "failed"},
			acp: wire{lines: spawn("runner"), reply: acpRejects, heard: 3, routed: "runner", child: true, denied: "routed by omabrain", status: "failed"},
		},
		{
			name: "a child turn asked to run in the background keeps it through a request that does not say",
			acp: wire{lines: acpUse(`"title":"spawn_subagent",` + spawnInput("runner", true) + `,` + spawnMeta), reply: acpRejects,
				heard: 3, routed: "runner", child: true, background: true, denied: "routed by omabrain", status: "failed"},
		},
		{
			name: "a child-turn request that was never announced is routed",
			acp: wire{lines: unannounced, reply: acpRejects, heard: 2, routed: "reviewer", child: true, background: true,
				denied: "routed by omabrain", status: "failed", title: "Create note.txt"},
		},
		{
			name:     "a child-turn request that was never announced, with nothing to route it",
			noRouter: true,
			acp: wire{lines: unannounced, reply: acpRejects, heard: 2, child: true, background: true,
				denied: "routed child turns are unavailable", status: "failed", title: "Create note.txt"},
		},
		{
			// claude has agents of its own and runs those; over ACP every child-turn call is routed.
			name:   "a call that names no definition",
			claude: wire{lines: agentCall("general-purpose"), reply: claudeAllows, heard: 3, status: "in_progress", title: "d" + ranByCLI},
			acp:    wire{lines: spawn("general-purpose"), reply: acpRejects, heard: 3, routed: "general-purpose", child: true, denied: "routed by omabrain", status: "failed"},
		},
		{
			name:     "a child-turn call with nothing to route it",
			noRouter: true,
			claude:   wire{lines: agentCall("runner"), reply: claudeAllows, heard: 3, status: "in_progress", title: "d" + ranByCLI},
			acp:      wire{lines: spawn("runner"), reply: acpRejects, heard: 3, child: true, denied: "routed child turns are unavailable", status: "failed"},
		},
		{
			name: "a refused child-turn call is not routed",
			deny: map[string]string{"Agent": "no agents", "spawn_subagent": "no agents"},
			claude: wire{lines: agentCall("runner"), reply: claudeDenies("the tool Agent is not allowed: no agents"), heard: 2,
				denied: "the tool Agent is not allowed: no agents", status: "in_progress"},
			acp: wire{lines: spawn("runner"), reply: acpRejects, heard: 2, child: true, denied: "the tool spawn_subagent is not allowed: no agents", status: "pending"},
		},
		{
			name: "a permission request that names no call is refused",
			claude: wire{lines: []string{`{"type":"control_request","request_id":"r1","request":{"subtype":"can_use_tool","tool_name":"Write","input":{}}}`},
				reply: claudeDenies("the request names no tool call (no tool_use_id or tool_name), so it cannot be judged")},
			acp: wire{lines: []string{`{"jsonrpc":"2.0","id":7,"method":"session/request_permission","params":{"toolCall":{"kind":"edit"},"options":[{"optionId":"allow-once","kind":"allow_once"},{"optionId":"reject-once","kind":"reject_once"}]}}`},
				reply: acpRejects},
		},
		{
			name: "a request that is no permission request is answered with an error",
			claude: wire{lines: []string{`{"type":"control_request","request_id":"r1","request":{"subtype":"hook_callback","callback_id":"cb1"}}`},
				reply: `{"response":{"error":"omabrain does not serve hook_callback","request_id":"r1","subtype":"error"},"type":"control_response"}` + "\n"},
			acp: wire{lines: []string{`{"jsonrpc":"2.0","id":7,"method":"fs/read_text_file","params":{"path":"/work/repo/a.txt"}}`},
				reply: `{"error":{"code":-32601,"message":"omabrain offers no tools"},"id":7,"jsonrpc":"2.0"}` + "\n"},
		},
		{
			// claude's request id can still be read, so it is answered; an ACP line that is not JSON gets nothing.
			name: "a request that cannot be read",
			claude: wire{lines: []string{`{"type":"control_request","request_id":"r1","request":"garbled"}`},
				reply: claudeDenies("the request could not be read")},
			acp: wire{lines: []string{`{"jsonrpc":"2.0","id":7,"method":"session/request_permission","params":`}},
		},
	}

	for _, tc := range cases {
		for _, d := range []struct {
			dialect string
			w       wire
			answer  func(*liveProc, context.Context, []byte)
		}{{"claude", tc.claude, (*liveProc).claudeAnswer}, {"acp", tc.acp, (*liveProc).acpAnswer}} {
			if d.w.lines == nil {
				continue
			}
			t.Run(tc.name+"/"+d.dialect, func(t *testing.T) {
				in := &sink{}
				var heard []ToolCall
				var requests []SubagentRequest
				p := &liveProc{stdin: in, native: true, book: newToolBook("/work/repo"), agents: map[string]bool{"runner": true},
					onTool: func(c ToolCall) { heard = append(heard, c) },
				}
				p.book.deny = tc.deny
				if d.dialect == "acp" {
					p.acp = &acpSession{}
				}
				if !tc.noRouter {
					p.onSubagent = func(_ context.Context, req SubagentRequest) SubagentResult {
						requests = append(requests, req)
						return SubagentResult{Brain: "local", Summary: "done"}
					}
				}
				for _, line := range d.w.lines {
					d.answer(p, context.Background(), []byte(line+"\n"))
				}

				// The reply is written off the read's goroutine. Where none is due, a short wait catches a stray one.
				wait := 2 * time.Second
				if d.w.reply == "" {
					wait = 50 * time.Millisecond
				}
				for end := time.Now().Add(wait); !strings.HasSuffix(in.String(), "\n") && time.Now().Before(end); {
					time.Sleep(time.Millisecond)
				}
				if got := in.String(); got != d.w.reply {
					t.Errorf("written back %q, want %q", got, d.w.reply)
				}
				var ran []string
				for _, r := range requests {
					ran = append(ran, fmt.Sprintf("%s %s %q %q %v", r.ID, r.Agent, r.Description, r.Prompt, r.Background))
				}
				var want []string
				if d.w.routed != "" {
					want = []string{fmt.Sprintf("c1 %s %q %q %v", d.w.routed, "d", "p", d.w.background)}
				}
				if !slices.Equal(ran, want) {
					t.Errorf("routed %q, want %q", ran, want)
				}
				if len(heard) != d.w.heard {
					t.Fatalf("heard %d times, want %d: %+v", len(heard), d.w.heard, heard)
				}
				if d.w.heard == 0 {
					return
				}
				calls := p.book.all()
				if len(calls) != 1 {
					t.Fatalf("calls = %+v", calls)
				}
				c, last := calls[0], heard[len(heard)-1]
				if c.Denied != d.w.denied || c.Status != d.w.status || !strings.Contains(c.Title, d.w.title) {
					t.Errorf("call = %+v, want denied %q, status %q, title with %q", c, d.w.denied, d.w.status, d.w.title)
				}
				if (c.Subagent != nil) != d.w.child {
					t.Errorf("child-turn request = %+v, want one: %v", c.Subagent, d.w.child)
				} else if d.w.child && (c.Subagent.Request.Prompt != "p" || c.Subagent.Request.Background != d.w.background) {
					t.Errorf("child-turn request = %+v, want background %v", c.Subagent.Request, d.w.background)
				}
				if last.Denied != c.Denied || last.Status != c.Status || last.Title != c.Title {
					t.Errorf("last heard %+v, the book has %+v", last, c)
				}
				if done := last.Subagent != nil && last.Subagent.Result != nil; done != (d.w.routed != "") {
					t.Errorf("heard with a child's result: %v, routed %q", done, d.w.routed)
				}
				// Only a refusal that carries the child's report leaves the prompt going.
				if reported := d.w.routed != "" && d.dialect == "claude"; c.Reported != reported {
					t.Errorf("Reported = %v, want %v", c.Reported, reported)
				}
			})
		}
	}
}
