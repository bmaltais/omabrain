package brain

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"regexp"
	"strings"
)

// claude as a native brain (`claude-native`, docs/brains.md, "Claude native"):
// the CLI runs its own tools in a kept-open stream-json process, and asks for
// permission over the same pipe (`--permission-prompt-tool stdio`). A call is in
// the stream whether it asks or not: an `assistant` line holds its `tool_use`, a
// `user` line its `tool_result`; a call that asks is also a `control_request`
// (`can_use_tool`) that the CLI holds until a `control_response` comes back.
// The tool book reads all three; the answer is Approve's.

// claudeKinds maps claude's tool names to the kinds ACP gives a call. Claude has
// no delete or move tool (those are shell commands), and a tool this table does
// not know is "other".
var claudeKinds = map[string]string{
	"Read": "read", "ReadMcpResource": "read",
	"Write": "edit", "Edit": "edit", "MultiEdit": "edit", "NotebookEdit": "edit",
	"Glob": "search", "Grep": "search", "WebSearch": "search",
	"WebFetch": "fetch",
	"Bash":     "execute", "PowerShell": "execute", "Monitor": "execute",
	"TodoWrite": "think", "TaskCreate": "think", "TaskGet": "think", "TaskList": "think", "TaskUpdate": "think",
	"EnterPlanMode": "switch_mode", "ExitPlanMode": "switch_mode",
}

func claudeKind(tool string) string { return cmp.Or(claudeKinds[tool], "other") }

// claudeAgentTool is the CLI's tool that starts a sub-agent (the init event lists it as
// "Task"; the stream and its permission requests name it "Agent").
const claudeAgentTool = "Agent"

// agentNames is the set of names of the definitions.
func agentNames(defs []AgentDef) map[string]bool {
	names := make(map[string]bool, len(defs))
	for _, d := range defs {
		names[d.Name] = true
	}
	return names
}

// claudeAsk is a request of the CLI on stdout that waits for an answer.
type claudeAsk struct {
	id      string           // the request_id the answer names
	subtype string           // can_use_tool, or another request omabrain does not serve
	denied  string           // for can_use_tool: why omabrain refuses the call ("" to allow it)
	call    *ToolCall        // for can_use_tool: the call in the book, which the answer may change
	agent   *SubagentRequest // for an Agent call that omabrain allows: what it asks (the CLI's Agent tool names the type `subagent_type`)
}

// claudeLine is the part of a stream-json line that omabrain reads.
type claudeLine struct {
	Type      string `json:"type"`
	RequestID string `json:"request_id"`
	Message   struct {
		Content json.RawMessage `json:"content"`
	} `json:"message"`
	Request struct {
		Subtype   string          `json:"subtype"`
		ToolName  string          `json:"tool_name"`
		Input     json.RawMessage `json:"input"`
		ToolUseID string          `json:"tool_use_id"`
	} `json:"request"`
}

// claudeBlock is one content block of an `assistant` or `user` line.
type claudeBlock struct {
	Type      string          `json:"type"`
	ID        string          `json:"id"`
	Name      string          `json:"name"`
	Input     json.RawMessage `json:"input"`
	ToolUseID string          `json:"tool_use_id"`
	Content   json.RawMessage `json:"content"`
	IsError   bool            `json:"is_error"`
}

// decodeClaude reads a line of the stream that can hold a call or a request.
// The partial messages (`stream_event`) are most of the stream and hold neither.
func decodeClaude(line []byte) (claudeLine, bool) {
	head := line[:min(len(line), 48)]
	if bytes.Contains(head, []byte("stream_event")) {
		return claudeLine{}, false
	}
	var ev claudeLine
	return ev, json.Unmarshal(bytes.TrimSpace(line), &ev) == nil
}

func (ev claudeLine) blocks() []claudeBlock {
	var out []claudeBlock
	_ = json.Unmarshal(ev.Message.Content, &out) // a user's own message holds a string
	return out
}

// feedClaude reads one line of the stream. Each call it concerns that appears,
// ends or is judged is passed to heard (a copy: the book keeps its own). It
// returns the request the CLI waits on, or nil. A request for a call is judged
// here (ToolCall.Denied): by then the call has been announced, so heard has it
// before the CLI is answered, and before it changes a file.
func (b *toolBook) feedClaude(line []byte, heard func(ToolCall)) *claudeAsk {
	ev, ok := decodeClaude(line)
	if !ok {
		return nil
	}
	note := func(c *ToolCall, notable bool) {
		if c != nil && notable && heard != nil {
			heard(*c)
		}
	}
	switch ev.Type {
	case "assistant":
		for _, blk := range ev.blocks() {
			if blk.Type == "tool_use" && blk.ID != "" {
				note(b.mergeClaude(blk.ID, blk.Name, blk.Input, "tool_call"))
			}
		}
	case "user":
		for _, blk := range ev.blocks() {
			if blk.Type != "tool_result" || b.calls[blk.ToolUseID] == nil {
				continue
			}
			note(b.endClaude(blk))
		}
	case "control_request":
		req := ev.Request
		ask := &claudeAsk{id: ev.RequestID, subtype: req.Subtype}
		if req.Subtype != "can_use_tool" {
			return ask
		}
		if req.ToolUseID == "" || req.ToolName == "" {
			// Nothing to judge: a request that names no call is refused, never allowed unseen.
			ask.denied = "the request names no tool call (no tool_use_id or tool_name), so it cannot be judged"
			return ask
		}
		c, _ := b.mergeClaude(req.ToolUseID, req.ToolName, req.Input, "tool_call_update")
		b.judge(c)
		ask.denied = c.Denied
		ask.call = c
		if req.ToolName == claudeAgentTool && c.Denied == "" {
			sub := subagentInput(req.Input, req.ToolUseID)
			ask.agent = &sub
		}
		note(c, true) // allowed or not: the loop hears the call before the CLI is answered
		return ask
	}
	return nil
}

// mergeClaude takes a call of the CLI into the book.
func (b *toolBook) mergeClaude(id, tool string, input json.RawMessage, update string) (*ToolCall, bool) {
	title := tool
	var in struct {
		Description string `json:"description"`
	}
	if json.Unmarshal(input, &in) == nil && in.Description != "" {
		title = in.Description
	}
	status := "in_progress"
	if have := b.calls[id]; have != nil && have.Ended() {
		status = "" // a line that comes late does not reopen a call
	}
	c, notable := b.merge(acpTool{Update: update, ID: id, Name: tool, Kind: claudeKind(tool), Title: title, Status: status, RawInput: input})
	c.Subagent = nil // a sub-agent of claude runs inside the CLI: its calls are in the stream, and none is routed
	return c, notable
}

// claudeExit is the first line of a failed command's output.
var claudeExit = regexp.MustCompile(`^Exit code (-?\d+)\n?`)

// endClaude ends a call with its tool_result: failed when the CLI says it is an
// error (a refused call, a command that exited non-zero), else completed. The
// exit code of a command is the first line of its output.
func (b *toolBook) endClaude(blk claudeBlock) (*ToolCall, bool) {
	text := claudeResultText(blk.Content)
	out := map[string]any{}
	if b.calls[blk.ToolUseID].Kind == "execute" {
		if m := claudeExit.FindStringSubmatch(text); m != nil {
			var code int
			fmt.Sscan(m[1], &code)
			out["exit_code"], text = code, text[len(m[0]):]
		}
	}
	out["content"] = text
	raw, _ := json.Marshal(out)
	status := "completed"
	if blk.IsError {
		status = "failed"
	}
	c, notable := b.merge(acpTool{Update: "tool_call_update", ID: blk.ToolUseID, Status: status, RawOutput: raw})
	return c, notable
}

// claudeResultText is the text of a tool_result's content: a string, or the text
// parts of a list.
func claudeResultText(raw json.RawMessage) string {
	var s string
	if json.Unmarshal(raw, &s) == nil {
		return s
	}
	var parts []struct {
		Type string `json:"type"`
		Text string `json:"text"`
	}
	var b strings.Builder
	if json.Unmarshal(raw, &parts) == nil {
		for _, p := range parts {
			if p.Type == "text" {
				b.WriteString(p.Text)
			}
		}
	}
	return b.String()
}

// claudeAnswer gathers the native calls of a line of the stream and answers the
// request the CLI waits on, if any, by the call's verdict (ToolCall.Denied).
func (p *liveProc) claudeAnswer(ctx context.Context, line []byte) {
	if p.book == nil {
		p.claudeRefuse(line)
		return
	}
	ask := p.book.feedClaude(line, func(c ToolCall) {
		if p.onTool != nil {
			p.onTool(c)
		}
	})
	if ask == nil {
		// A request that cannot be decoded still waits for an answer: it gets a refusal, not silence.
		if id := undecodedRequest(line); id != "" {
			p.claudeAllow(id, false, "the request could not be read")
		}
		return
	}
	if ask.subtype != "can_use_tool" {
		p.claudeUnserved(ask.id, ask.subtype)
		return
	}
	if ask.agent != nil {
		if p.agents[ask.agent.Agent] && p.onSubagent != nil {
			p.claudeRoute(ctx, ask)
			return
		}
		// The CLI runs this one itself, as it always has (an agent of its own: general-purpose,
		// Explore, or a type nobody defined): its calls are in the stream, none is routed. Say so.
		if ask.call != nil {
			ask.call.Title += " [run by the CLI itself, not routed by omabrain]"
			if p.onTool != nil {
				p.onTool(*ask.call)
			}
		}
	}
	p.claudeAllow(ask.id, ask.denied == "", ask.denied)
}

// claudeRoute runs an Agent call that names one of omabrain's definitions as a routed child
// turn (the same one a `subagent` action starts: the definition's pin, model, effort, prompt
// and round limit), and refuses the CLI's own: the reason the model is shown is the child's
// report, which it takes as the tool's result (probed: a refusal comes back as a tool error and
// the model carries on from it).
func (p *liveProc) claudeRoute(ctx context.Context, ask *claudeAsk) {
	call := ask.call
	call.Subagent = &RoutedSubagent{Request: *ask.agent}
	call.Denied, call.Status = "routed by omabrain", "failed"
	result := p.onSubagent(ctx, *ask.agent)
	call.Subagent.Result = &result
	call.Reported = true
	if p.onTool != nil {
		p.onTool(*call)
	}
	p.claudeAllow(ask.id, false, "this call was run by omabrain as a child turn of the agent "+ask.agent.Agent+", not by you, and the result is below. Do not run it again.\n"+result.Report("Agent "+ask.agent.Agent))
}

// undecodedRequest is the request_id of a control_request that decodeClaude could not
// read (its other fields are malformed), or "" for any other line.
func undecodedRequest(line []byte) string {
	if !bytes.Contains(line, []byte(`"control_request"`)) {
		return ""
	}
	var ev struct {
		Type      string `json:"type"`
		RequestID string `json:"request_id"`
	}
	if json.Unmarshal(bytes.TrimSpace(line), &ev) != nil || ev.Type != "control_request" {
		return ""
	}
	return ev.RequestID
}

// claudeRefuse answers a request that came when no prompt was waiting for it (a
// leftover of a call that ended, such as a background sub-agent's): the CLI waits
// for an answer, so it gets a refusal, and the call it was for does not run.
func (p *liveProc) claudeRefuse(line []byte) {
	if ev, ok := decodeClaude(line); ok && ev.Type == "control_request" {
		if ev.Request.Subtype == "can_use_tool" {
			p.claudeAllow(ev.RequestID, false, "no prompt is waiting for it")
		} else {
			p.claudeUnserved(ev.RequestID, ev.Request.Subtype)
		}
	}
}

// claudeAllow answers a permission request: allow the call, or refuse it with
// the reason the model is shown (it carries on: probed, the call comes back as a
// tool error).
func (p *liveProc) claudeAllow(id string, allow bool, why string) {
	body := map[string]any{"behavior": "allow"}
	if !allow {
		body = map[string]any{"behavior": "deny", "message": "omabrain: " + why}
	}
	p.claudeReply(map[string]any{"subtype": "success", "request_id": id, "response": body})
}

// claudeUnserved answers a request that is no permission request: omabrain offers
// no hook callback, no elicitation, nothing the CLI could ask of its client.
func (p *liveProc) claudeUnserved(id, subtype string) {
	p.claudeReply(map[string]any{"subtype": "error", "request_id": id, "error": "omabrain does not serve " + subtype})
}

func (p *liveProc) claudeReply(response map[string]any) {
	line, _ := json.Marshal(map[string]any{"type": "control_response", "response": response})
	go func() { _, _ = p.stdin.Write(append(line, '\n')) }() // a full pipe must not hold the read
}

// parseClaudeNative is parseClaudeStream for a brain that runs its own tools: a
// tool event is no fault (the tool book has the calls), the context is the size
// of the last model call of the main agent (the usage of its `assistant` line:
// TokensIn is a sum over the turn's model calls), and the stop reason "max_tokens"
// cuts the turn.
func parseClaudeNative(out []byte) (Reply, error) {
	var context int
	var stop string
	r, err := parseResultStream(out, claudeTokens, func(ev map[string]any) {
		switch ev["type"] {
		case "assistant":
			if ev["parent_tool_use_id"] != nil {
				return // a sub-agent's context is its own
			}
			msg, _ := ev["message"].(map[string]any)
			if usage, ok := msg["usage"].(map[string]any); ok {
				context = claudeTokens(usage).in
			}
		case "result":
			stop, _ = ev["stop_reason"].(string)
		}
	})
	if err != nil {
		return Reply{}, err
	}
	r.Context, r.Truncated, r.Format = context, stop == "max_tokens", FormatNative
	return r, nil
}
