package brain

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
)

// The Agent Client Protocol (ACP) is JSON-RPC over the CLI's stdin and stdout:
// the client sends `initialize`, `session/new` and one `session/prompt` for
// each user message, and the CLI streams `session/update` notifications and
// answers each prompt with a response. omabrain is a client that offers no
// capability (no fs, no terminal) and answers every request the CLI makes of
// it with an error, so a tool that asks is a tool that ran into the lock; a
// native brain (copilot, grok) runs its own tools, and only its permission
// requests are answered (acpDialect.answer). copilot speaks it with its tools off
// (docs/brains.md, "Copilot"): its own flags, and its custom agent file, apply
// as they do in a plain call.

// acpMeta is copilot's extension namespace: the client's `interactive` flag
// (false: automation) and the session events it asks for.
const acpMeta = "github.com/copilot"

// acpEvent is the notification that carries copilot's session events.
const acpEvent = acpMeta + "/sessionEvent"

// acpDialect is the ACP conversation of one process. Its CLIs (copilot, grok,
// agy) differ in the parser, the profile's session words and, for copilot, what
// the start of a session is judged by.
type acpDialect struct {
	wireState
	events  []string                             // Profile.ACPEvents
	session map[string]string                    // Profile.ACPSession
	config  map[string]string                    // Profile.ACPConfig
	judge   func(seen []byte, native bool) error // of the session's start; nil for none (readers.judge)
	// contained is a CLI that cannot turn its tools off (Profile.ResidualRisk):
	// the first tool event or request ends the exchange, so the process dies
	// before it does more, and a permission request is denied.
	contained bool

	sid      string
	next     int    // the last request id used
	waiting  int    // the id of the request the exchange in flight waits on: a step of the start, or the prompt
	answered acpMsg // the response that ended it
}

// acpMsg is one JSON-RPC message, in any of its three shapes.
type acpMsg struct {
	ID     json.RawMessage `json:"id"` // a number (omabrain's own requests) or a string (agy's permission requests)
	Method string          `json:"method"`
	Params json.RawMessage `json:"params"`
	Result json.RawMessage `json:"result"`
	Error  *struct {
		Message string `json:"message"`
	} `json:"error"`
}

func (m acpMsg) hasID() bool    { return len(m.ID) > 0 && string(m.ID) != "null" }
func (m acpMsg) request() bool  { return m.hasID() && m.Method != "" }
func (m acpMsg) response() bool { return m.hasID() && m.Method == "" }

// answers reports whether the message is the response to the request of omabrain's with number id.
func (m acpMsg) answers(id int) bool { return m.response() && string(m.ID) == strconv.Itoa(id) }

func decodeACP(line []byte) (acpMsg, bool) {
	var m acpMsg
	return m, json.Unmarshal(bytes.TrimSpace(line), &m) == nil
}

// request is the next request of omabrain's: the one the exchange in flight waits on.
func (d *acpDialect) request(method string, params any) (string, error) {
	d.next++
	d.waiting = d.next
	line, err := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": d.next, "method": method, "params": params})
	if err != nil {
		return "", err
	}
	return string(line) + "\n", nil
}

func (d *acpDialect) begin(prompt string, h hooks) (string, error) {
	d.start(h)
	return d.request("session/prompt", map[string]any{"sessionId": d.sid, "prompt": []any{map[string]any{"type": "text", "text": prompt}}})
}

// line gathers native tool calls and answers the requests of the CLI: a
// permission request for a call with the policy step's verdict, any other with a
// refusal, because omabrain offers no such tools. The response to the request in
// flight ends the exchange.
func (d *acpDialect) line(ctx context.Context, line []byte) (back []byte, done bool) {
	m, ok := decodeACP(line)
	if !ok {
		return nil, false
	}
	var events []event
	if d.book != nil {
		events = d.book.feedACP(m)
	}
	v, decided := policy{onTool: d.hooks.onTool, preTool: d.hooks.preTool, onSubagent: d.hooks.onSubagent}.apply(ctx, events)
	if m.request() {
		back = d.answer(m, decided && v.Allow)
	}
	d.emit(line)
	if d.contained && isToolMessage(m) {
		done = true // parseAgyText fails the call
	}
	if m.answers(d.waiting) {
		d.answered, done = m, true
	}
	return back, done
}

// isToolMessage reports whether a message shows a tool: a request of the CLI, or
// an update of a tool call.
func isToolMessage(m acpMsg) bool {
	if m.request() {
		return true
	}
	u, ok := acpUpdateOf(m)
	return ok && (u.Kind == "tool_call" || u.Kind == "tool_call_update")
}

func (d *acpDialect) stray(line []byte) (back []byte, ends bool) {
	m, ok := decodeACP(line)
	switch {
	case ok && m.answers(d.waiting):
		return nil, true
	case ok && m.request():
		return d.answer(m, false), false
	}
	return nil, false
}

func (d *acpDialect) leaves() bool { return false }

// feedACP reads one message of the stream into events (feed), with the decision
// a permission request for a call waits for.
func (b *toolBook) feedACP(m acpMsg) (events []event) {
	call, notable := b.feed(m)
	if call == nil {
		return nil
	}
	if notable {
		heard := *call // the book keeps its own
		events = append(events, event{Update: &heard})
	}
	if m.request() && m.Method == "session/request_permission" {
		d := &decision{Call: call, Uses: b.hookCalls(call)}
		if call.Subagent != nil {
			req := call.Subagent.Request
			d.Agent = &req
		}
		events = append(events, event{Decision: d})
	}
	return events
}

// answer is the answer to a request of the CLI. A native brain's permission
// request is answered with the option that allows the call once (allow) or
// refuses it once; any other request is an error: omabrain offers nothing.
func (d *acpDialect) answer(m acpMsg, allow bool) []byte {
	var reply []byte
	if (d.native || d.contained) && m.Method == "session/request_permission" {
		reply, _ = json.Marshal(map[string]any{"jsonrpc": "2.0", "id": m.ID, "result": permissionOutcome(m, allow)})
	} else {
		reply, _ = json.Marshal(map[string]any{"jsonrpc": "2.0", "id": m.ID, "error": map[string]any{"code": -32601, "message": "omabrain offers no tools"}})
	}
	return append(reply, '\n')
}

// permissionOutcome is the answer to a permission request: the option that
// allows the call once, or the one that refuses it once. A request with no such
// option is cancelled.
func permissionOutcome(m acpMsg, allow bool) map[string]any {
	var p struct {
		Options []struct {
			ID   string `json:"optionId"`
			Kind string `json:"kind"`
		} `json:"options"`
	}
	want := "reject_once"
	if allow {
		want = "allow_once"
	}
	if json.Unmarshal(m.Params, &p) == nil {
		for _, o := range p.Options {
			if o.Kind == want {
				return map[string]any{"outcome": map[string]any{"outcome": "selected", "optionId": o.ID}}
			}
		}
	}
	return map[string]any{"outcome": map[string]any{"outcome": "cancelled"}}
}

// judgeCopilotStart reads the lines of a session's start for copilot, whose
// start shows what it loaded (its skills and tools). grok and agy have nothing
// to judge: their home is omabrain's, and what their folder brings is shown call
// by call.
func judgeCopilotStart(seen []byte, native bool) error {
	_, err := parseACP(seen, true, native)
	return err
}

// open opens the session: `initialize`, then `session/new` in the call's
// folder, then the model and the effort when the profile sets them over ACP,
// and judges the events of the start (the agent's tools, the skills and MCP
// servers loaded) before the first prompt.
func (d *acpDialect) open(ctx context.Context, opt openOptions, ask exchange) error {
	var seen bytes.Buffer
	call := func(method string, params any) (json.RawMessage, error) {
		line, err := d.request(method, params)
		if err != nil {
			return nil, err
		}
		out, err := ask(ctx, line)
		seen.Write(out)
		if err != nil {
			return nil, err
		}
		if d.answered.Error != nil {
			return nil, fmt.Errorf("the CLI refused the session: %s", d.answered.Error.Message)
		}
		return d.answered.Result, nil
	}
	caps := map[string]any{"fs": map[string]any{"readTextFile": false, "writeTextFile": false}, "terminal": false}
	if len(d.events) > 0 {
		caps["_meta"] = map[string]any{acpMeta: map[string]any{"interactive": false, "events": d.events}}
	}
	if _, err := call("initialize", map[string]any{"protocolVersion": 1, "clientCapabilities": caps, "clientInfo": map[string]any{"name": "omabrain", "version": "1"}}); err != nil {
		return err
	}
	newSession := map[string]any{"cwd": d.cwd, "mcpServers": []any{}}
	if len(d.session) > 0 {
		meta := map[string]any{}
		for key, text := range d.session {
			setPath(meta, strings.Split(key, "."), strings.ReplaceAll(text, "{system}", opt.system))
		}
		newSession["_meta"] = meta
	}
	res, err := call("session/new", newSession)
	if err != nil {
		return err
	}
	var made struct {
		SessionID string `json:"sessionId"`
	}
	if json.Unmarshal(res, &made) != nil || made.SessionID == "" {
		return errors.New("the CLI opened no session")
	}
	d.sid = made.SessionID
	for _, o := range []struct{ key, value string }{{"model", opt.model}, {"effort", opt.effort}} {
		if option, set := d.config[o.key]; set && o.value != "" {
			if _, err := call("session/set_config_option", map[string]any{"sessionId": d.sid, "configId": option, "value": o.value}); err != nil {
				return fmt.Errorf("setting %s to %q: %w", option, o.value, err)
			}
		}
	}
	if d.judge != nil {
		return d.judge(seen.Bytes(), d.native)
	}
	return nil
}

// setPath puts value into tree at the keys of path, making the objects between
// (agy's system text is `_meta.antigravity.systemPrompt.append`).
func setPath(tree map[string]any, path []string, value string) {
	for _, key := range path[:len(path)-1] {
		next, _ := tree[key].(map[string]any)
		if next == nil {
			next = map[string]any{}
			tree[key] = next
		}
		tree = next
	}
	tree[path[len(path)-1]] = value
}

// acpDelta reads the text a line of the ACP stream carries: a piece of the
// reply (a chunk of a message; the CLI's own notices have no message id) or of
// its thinking.
func acpDelta(line []byte) (TextKind, string) {
	if !bytes.Contains(line, []byte(`_message_chunk"`)) && !bytes.Contains(line, []byte(`_thought_chunk"`)) {
		return "", ""
	}
	m, ok := decodeACP(line)
	if !ok {
		return "", ""
	}
	u, ok := acpUpdateOf(m)
	if !ok || u.Content.Text == "" {
		return "", ""
	}
	switch u.Kind {
	case "agent_message_chunk":
		if u.MessageID != "" {
			return TextReply, u.Content.Text
		}
	case "agent_thought_chunk":
		return TextThinking, u.Content.Text
	}
	return "", ""
}

type acpUpdateBody struct {
	Kind      string `json:"sessionUpdate"`
	MessageID string `json:"messageId"`
	Content   struct {
		Text string `json:"text"`
	} `json:"content"`
}

// acpUpdateOf is the body of a session/update notification.
func acpUpdateOf(m acpMsg) (acpUpdateBody, bool) {
	if m.Method != "session/update" {
		return acpUpdateBody{}, false
	}
	var p struct {
		Update acpUpdateBody `json:"update"`
	}
	return p.Update, json.Unmarshal(m.Params, &p) == nil
}

// copilotFault is the failure a copilot session event shows, or nil: a tool of
// the agent, a skill of the person, or an MCP server that is on (the same
// signals the lock is judged by, in every stream).
func copilotFault(typ string, data map[string]any) error {
	switch {
	case strings.HasPrefix(typ, "tool."):
		return fmt.Errorf("%w: %s", ErrToolUse, typ)
	case typ == "subagent.selected":
		if tools, _ := data["tools"].([]any); len(tools) > 0 {
			return fmt.Errorf("%w: the agent has %d tools on", ErrToolUse, len(tools))
		}
	case typ == "session.skills_loaded":
		if name, source := personSkill(data); name != "" {
			return fmt.Errorf("%w: the skill %q of the person loaded (source %s)", ErrToolUse, name, source)
		}
	case typ == "session.mcp_server_status_changed":
		if status, _ := data["status"].(string); status != "disabled" {
			return fmt.Errorf("%w: an MCP server started (%v)", ErrToolUse, data["serverName"])
		}
	case typ == "session.mcp_servers_loaded":
		if name := activeMCPServer(data); name != "" {
			return fmt.Errorf("%w: the MCP server %q is not disabled", ErrToolUse, name)
		}
	case typ == "assistant.message":
		if reqs, _ := data["toolRequests"].([]any); len(reqs) > 0 {
			return fmt.Errorf("%w: assistant.message with %d tool requests", ErrToolUse, len(reqs))
		}
	}
	return nil
}

// nativeFault is copilotFault for a brain that runs its own tools. A tool is no
// fault, and nor are the skills and MCP servers the CLI loads from the working
// folder and its parents (`.agents/skills`, `.claude/skills`, `.github/skills`,
// `.mcp.json`): the lock is gone, every call is approved, recorded and shown, and
// omabrain's system text lists the skills itself (copilot has no flag that stops
// the folder's skills: probed 2026-12-18 on 1.0.124). The one fault is what comes
// from the CLI's own home, which is omabrain's and holds nothing but what omabrain
// put there: a skill of source "personal" would mean the person's own copilot home
// was read.
func nativeFault(typ string, data map[string]any) error {
	switch typ {
	case "session.skills_loaded":
		skills, _ := data["skills"].([]any)
		for _, s := range skills {
			sk, _ := s.(map[string]any)
			if src, _ := sk["source"].(string); src == "personal" {
				name, _ := sk["name"].(string)
				return fmt.Errorf("%w: the skill %q of the CLI's home loaded (source %s)", ErrToolUse, name, src)
			}
		}
	}
	return nil
}

// parseCopilotACP reads the lines of one prompt of `copilot --acp` (or, with
// start, the lines of the session's start): the answer is the text of the last
// message, the tokens, the model and the cache are the usage events' (summed
// over the model calls of the prompt), the cost is the session's nano-credits so
// far at a cent a credit (a sum since the start, like claude's), and the window is
// the usage_info's token limit. A tool call, a permission or file or terminal
// request of the CLI, or any fault of copilotFault fails the call whatever else
// it holds. The start must show the agent selected and the skills loaded: a CLI
// that stopped sending them would hide the person's.
func parseCopilotACP(out []byte, start bool) (Reply, error) { return parseACP(out, start, false) }

// parseCopilotNative is parseCopilotACP for a brain that runs its own tools
// (Profile.Native): its tool calls, permission requests and tool events are no
// fault (the tool calls are the toolBook's), the person's skills and MCP servers
// still are, and the reply holds the context size. A reply with no text is not
// an error here: a round of calls may end with none (the loop judges it).
func parseCopilotNative(out []byte) (Reply, error) { return parseACP(out, false, true) }

func parseACP(out []byte, start, native bool) (Reply, error) {
	var (
		r             Reply
		order         []string // message ids, in order of arrival
		texts         = map[string]*strings.Builder{}
		stop          string
		ended         bool
		agent, skills bool
		failure       error
		notice        string // the CLI's last "Error:" notice, which has no message id
	)
	err := readACP(out, func(result json.RawMessage) {
		var res struct {
			Stop string `json:"stopReason"`
		}
		if json.Unmarshal(result, &res) == nil && res.Stop != "" {
			stop, ended = res.Stop, true
		}
	}, func(m acpMsg) error {
		switch {
		case m.request():
			if !native {
				return fmt.Errorf("%w: the CLI asked for %s", ErrToolUse, m.Method)
			}
		case m.Method == "session/update":
			u, _ := acpUpdateOf(m)
			switch u.Kind {
			case "tool_call", "tool_call_update":
				if !native {
					return fmt.Errorf("%w: %s", ErrToolUse, u.Kind)
				}
			case "agent_message_chunk":
				if u.MessageID != "" { // the CLI's own notices have none
					b := texts[u.MessageID]
					if b == nil {
						b = &strings.Builder{}
						texts[u.MessageID], order = b, append(order, u.MessageID)
					}
					b.WriteString(u.Content.Text)
				} else if strings.HasPrefix(u.Content.Text, "Error:") {
					notice = u.Content.Text
				}
			}
		case m.Method == acpEvent:
			var ev struct {
				Type string         `json:"type"`
				Data map[string]any `json:"data"`
			}
			if json.Unmarshal(m.Params, &ev) != nil {
				return nil
			}
			fault := copilotFault
			if native {
				fault = nativeFault
			}
			if err := fault(ev.Type, ev.Data); err != nil && failure == nil {
				failure = err // the first one, told once the stream is read
			}
			switch ev.Type {
			case "subagent.selected":
				agent = true
			case "session.skills_loaded":
				skills = true
			case "assistant.usage":
				read, write := int(num(ev.Data["cacheReadTokens"])), int(num(ev.Data["cacheWriteTokens"]))
				r.TokensIn += int(num(ev.Data["inputTokens"]))
				r.CacheRead += read
				r.CacheWrite += write
				r.TokensOut += int(num(ev.Data["outputTokens"]))
				if model, _ := ev.Data["responseModel"].(string); model != "" {
					r.Model = model
				} else if model, _ := ev.Data["model"].(string); model != "" {
					r.Model = model
				}
			case "session.usage_info":
				r.Window = int(num(ev.Data["tokenLimit"]))
				if native {
					r.Context = int(num(ev.Data["currentTokens"]))
				}
			case "session.usage_checkpoint":
				r.CostUSD = num(ev.Data["totalNanoAiu"]) / 1e9 * copilotCreditUSD
			}
		}
		return nil
	})
	if err != nil {
		return Reply{}, err
	}
	switch {
	case failure != nil:
		return Reply{}, failure
	case start && !(agent && skills):
		return Reply{}, errors.New("the start of the session has no subagent.selected or session.skills_loaded event, so the tools and the person's skills cannot be ruled out")
	case start:
		return Reply{}, nil
	case !ended:
		return Reply{}, ErrNoResult
	}
	if len(order) > 0 {
		r.Text = texts[order[len(order)-1]].String()
	}
	stopped(&r, stop)
	if strings.TrimSpace(r.Text) == "" && !r.Refused && !native {
		return Reply{}, noAnswerError(notice)
	}
	if native {
		r.Notice = notice
		r.Format = FormatNative
	}
	return r, nil
}

// readACP reads the messages of the lines of an ACP prompt in order, for the
// three parsers: the result of each response goes to result, and each request
// and notification to message. An error response, or an error of message, ends
// the read with that error.
func readACP(out []byte, result func(json.RawMessage), message func(acpMsg) error) error {
	for _, line := range bytes.Split(out, []byte("\n")) {
		m, ok := decodeACP(line)
		switch {
		case !ok:
		case !m.response():
			if err := message(m); err != nil {
				return err
			}
		case m.Error != nil:
			return cliFailure("the CLI failed", m.Error.Message)
		default:
			result(m.Result)
		}
	}
	return nil
}

// stopped reads the stop reason of the response to a prompt into the reply.
func stopped(r *Reply, stop string) {
	r.Refused = stop == "refusal"
	r.Truncated = stop == "max_tokens" || stop == "max_turn_requests"
}
