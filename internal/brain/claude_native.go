package brain

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"regexp"
	"strings"

	"github.com/bmaltais/omabrain/internal/hook"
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

// claudeRequest is a request of the CLI on stdout that waits for an answer.
type claudeRequest struct {
	id      string // the request_id the answer names
	subtype string // can_use_tool, or another request omabrain does not serve
}

// claudeLine is the part of a stream-json line that omabrain reads.
type claudeLine struct {
	Type      string `json:"type"`
	RequestID string `json:"request_id"`
	Parent    string `json:"parent_tool_use_id"` // the Agent call a sub-agent's line belongs to
	Message   struct {
		Content json.RawMessage `json:"content"`
	} `json:"message"`
	Request struct {
		Subtype   string          `json:"subtype"`
		ToolName  string          `json:"tool_name"`
		Input     json.RawMessage `json:"input"`
		ToolUseID string          `json:"tool_use_id"`
		AgentID   string          `json:"agent_id"` // set for a call of a sub-agent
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

// feedClaude reads one line of the stream into events: each call it concerns
// that appears, ends or is judged, and the decision a can_use_tool request waits
// for. A request for a call is judged here (ToolCall.Denied): by then the call
// has been announced, so it is told of before the CLI is answered, and before it
// changes a file. req is the request the CLI waits on, or nil.
func (b *toolBook) feedClaude(line []byte) (events []event, req *claudeRequest) {
	ev, ok := decodeClaude(line)
	if !ok {
		return nil, nil
	}
	note := func(c *ToolCall, notable bool) {
		if c != nil && notable {
			heard := *c // the book keeps its own
			events = append(events, event{Update: &heard})
		}
	}
	switch ev.Type {
	case "assistant":
		for _, blk := range ev.blocks() {
			if blk.Type == "tool_use" && blk.ID != "" {
				note(b.mergeClaude(blk.ID, blk.Name, blk.Input, "tool_call"))
				if ev.Parent != "" {
					b.parent[blk.ID] = ev.Parent
				}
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
		r := ev.Request
		req = &claudeRequest{id: ev.RequestID, subtype: r.Subtype}
		if r.Subtype != "can_use_tool" {
			break
		}
		if r.ToolUseID == "" || r.ToolName == "" {
			// Nothing to judge: a request that names no call is refused, never allowed unseen.
			return append(events, event{Decision: &decision{Refused: "the request names no tool call (no tool_use_id or tool_name), so it cannot be judged"}}), req
		}
		c, _ := b.mergeClaude(r.ToolUseID, r.ToolName, r.Input, "tool_call_update")
		b.judge(c)
		use := hook.Call{Tool: r.ToolName, Input: r.Input, ID: r.ToolUseID, AgentID: r.AgentID}
		if r.AgentID != "" {
			use.AgentType = b.agentType(r.ToolUseID)
		}
		d := &decision{Call: c, Uses: []hook.Call{use}}
		if r.ToolName == claudeAgentTool { // the CLI's Agent tool names the type `subagent_type`
			sub := subagentInput(r.Input, r.ToolUseID)
			d.Agent = &sub
		}
		note(c, true) // allowed or not: the loop hears the call before the CLI is answered
		events = append(events, event{Decision: d})
	}
	return events, req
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

// claudeDialect is claude's stream-json: one user line for each prompt, and a
// `result` event that ends it. A CLI that runs no tools asks for nothing.
type claudeDialect struct {
	wireState
	encode func(prompt string) (string, error) // Profile.StdinText
}

func (d *claudeDialect) open(context.Context, openOptions, exchange) error { return nil }

func (d *claudeDialect) begin(prompt string, h hooks) (string, error) {
	d.start(h)
	return d.encode(prompt)
}

func (d *claudeDialect) line(ctx context.Context, line []byte) (back []byte, done bool) {
	if d.native {
		back = d.answer(ctx, line)
	}
	d.emit(line)
	return back, isResult(line)
}

func (d *claudeDialect) leaves() bool { return true }

// answer gathers the native calls of a line of the stream and answers the
// request the CLI waits on, if any, with the policy step's verdict.
func (d *claudeDialect) answer(ctx context.Context, line []byte) []byte {
	if d.book == nil {
		return claudeRefusal(line)
	}
	events, req := d.book.feedClaude(line)
	p := policy{onTool: d.hooks.onTool, preTool: d.hooks.preTool, onSubagent: d.hooks.onSubagent, agents: d.hooks.agents, ownAgents: true, reports: true}
	v, _ := p.apply(ctx, events)
	switch {
	case req == nil:
		// A request that cannot be decoded still waits for an answer: it gets a refusal, not silence.
		if id := undecodedRequest(line); id != "" {
			return claudeAllow(id, false, "the request could not be read")
		}
		return nil
	case req.subtype != "can_use_tool":
		return claudeUnserved(req.id, req.subtype)
	}
	return claudeAllow(req.id, v.Allow, v.Why)
}

func (d *claudeDialect) stray(line []byte) (back []byte, ends bool) {
	if isResult(line) {
		return nil, true
	}
	if d.native {
		back = claudeRefusal(line)
	}
	return back, false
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

// claudeRefusal answers a request that came when no prompt was waiting for it (a
// leftover of a call that ended, such as a background sub-agent's): the CLI waits
// for an answer, so it gets a refusal, and the call it was for does not run. nil
// for a line that is no request.
func claudeRefusal(line []byte) []byte {
	ev, ok := decodeClaude(line)
	switch {
	case !ok || ev.Type != "control_request":
		return nil
	case ev.Request.Subtype == "can_use_tool":
		return claudeAllow(ev.RequestID, false, "no prompt is waiting for it")
	}
	return claudeUnserved(ev.RequestID, ev.Request.Subtype)
}

// claudeAllow answers a permission request: allow the call, or refuse it with
// the reason the model is shown (it carries on: probed, the call comes back as a
// tool error).
func claudeAllow(id string, allow bool, why string) []byte {
	body := map[string]any{"behavior": "allow"}
	if !allow {
		body = map[string]any{"behavior": "deny", "message": "omabrain: " + why}
	}
	return claudeResponse(map[string]any{"subtype": "success", "request_id": id, "response": body})
}

// claudeUnserved answers a request that is no permission request: omabrain offers
// no hook callback, no elicitation, nothing the CLI could ask of its client.
func claudeUnserved(id, subtype string) []byte {
	return claudeResponse(map[string]any{"subtype": "error", "request_id": id, "error": "omabrain does not serve " + subtype})
}

func claudeResponse(response map[string]any) []byte {
	line, _ := json.Marshal(map[string]any{"type": "control_response", "response": response})
	return append(line, '\n')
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
