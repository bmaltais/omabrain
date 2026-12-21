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
// requests are answered (acpAnswer). copilot speaks it with its tools off
// (docs/brains.md, "Copilot"): its own flags, and its custom agent file, apply
// as they do in a plain call.

// acpMeta is copilot's extension namespace: the client's `interactive` flag
// (false: automation) and the session events it asks for.
const acpMeta = "github.com/copilot"

// acpEvent is the notification that carries copilot's session events.
const acpEvent = acpMeta + "/sessionEvent"

// acpSession is the conversation of one live process.
type acpSession struct {
	sid    string
	next   int // the last request id used
	prompt int // the id of the prompt in flight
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

// send writes one request and returns its id.
func (p *liveProc) acpSend(method string, params any) (int, error) {
	p.acp.next++
	line, err := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": p.acp.next, "method": method, "params": params})
	if err != nil {
		return 0, err
	}
	_, err = p.stdin.Write(append(line, '\n'))
	return p.acp.next, err
}

// acpAnswer gathers native tool calls and answers the requests of the CLI: a
// permission request for a call with the policy step's verdict, any other with a
// refusal, because omabrain offers no such tools.
func (p *liveProc) acpAnswer(ctx context.Context, line []byte) {
	m, ok := decodeACP(line)
	if !ok {
		return
	}
	var events []event
	if p.native && p.book != nil {
		events = p.book.feedACP(m)
	}
	v, decided := p.acpPolicy().apply(ctx, events)
	if m.request() {
		p.acpReply(m, decided && v.Allow)
	}
}

// acpPolicy is the policy step as an ACP stream needs it.
func (p *liveProc) acpPolicy() policy {
	return policy{onTool: p.onTool, onSubagent: p.onSubagent}
}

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
		d := &decision{Call: call}
		if call.Subagent != nil {
			req := call.Subagent.Request
			d.Agent = &req
		}
		events = append(events, event{Decision: d})
	}
	return events
}

// acpReply answers a request of the CLI. A native brain's permission request is
// answered with the option that allows the call once (allow) or refuses it
// once; any other request is an error: omabrain offers nothing.
func (p *liveProc) acpReply(m acpMsg, allow bool) {
	var reply []byte
	if p.native && m.Method == "session/request_permission" {
		reply, _ = json.Marshal(map[string]any{"jsonrpc": "2.0", "id": m.ID, "result": permissionOutcome(m, allow)})
	} else {
		reply, _ = json.Marshal(map[string]any{"jsonrpc": "2.0", "id": m.ID, "error": map[string]any{"code": -32601, "message": "omabrain offers no tools"}})
	}
	go func() { _, _ = p.stdin.Write(append(reply, '\n')) }() // a full pipe must not hold the read
}

// acpRefuse answers a request that came when no prompt was waiting for it (a
// leftover of a call that ended): the CLI waits for an answer, so it gets a
// refusal, and the call it was for does not run.
func (p *liveProc) acpRefuse(line []byte) {
	if m, ok := decodeACP(line); ok && m.request() {
		p.acpReply(m, false)
	}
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

// newBook starts the book of the calls of the next prompt of a native process.
func (p *liveProc) newBook() {
	if p.native {
		p.book = newToolBook(p.cwd)
		p.book.deny = p.deny
	}
}

// acpPromptLine is the request that sends one prompt, and notes its id.
func (p *liveProc) acpPromptLine(prompt string) string {
	p.newBook()
	p.acp.next++
	p.acp.prompt = p.acp.next
	line, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": p.acp.prompt, "method": "session/prompt",
		"params": map[string]any{"sessionId": p.acp.sid, "prompt": []any{map[string]any{"type": "text", "text": prompt}}}})
	return string(line) + "\n"
}

// isDone reports whether a line closes the call in flight: claude's `result`
// event, or the response to the prompt of an ACP session.
func (p *liveProc) isDone(line []byte) bool {
	if p.acp == nil {
		return isResult(line)
	}
	m, ok := decodeACP(line)
	return ok && m.answers(p.acp.prompt)
}

// acpStartOptions is what a session is opened with besides the profile: the
// system text, and the model and the effort for a CLI whose config options set
// them (Profile.ACPConfig).
type acpStartOptions struct {
	System, Model, Effort string
}

// startJudges read the lines of a session's start for a CLI whose start shows
// what it loaded (copilot's skills and tools), by parser name. A CLI with none
// has nothing to judge: its home is omabrain's, and what its folder brings is
// shown call by call.
var startJudges = map[string]func(seen []byte, native bool) error{
	"copilot-acp": func(seen []byte, native bool) error { _, err := parseACP(seen, true, native); return err },
}

// acpStart opens the session: `initialize`, then `session/new` in the call's
// folder, then the model and the effort when the profile sets them over ACP,
// and judges the events of the start (the agent's tools, the skills and MCP
// servers loaded) before the first prompt.
func (p *liveProc) acpStart(ctx context.Context, prof Profile, opt acpStartOptions) error {
	p.acp = &acpSession{}
	caps := map[string]any{"fs": map[string]any{"readTextFile": false, "writeTextFile": false}, "terminal": false}
	if len(prof.ACPEvents) > 0 {
		caps["_meta"] = map[string]any{acpMeta: map[string]any{"interactive": false, "events": prof.ACPEvents}}
	}
	var seen bytes.Buffer
	id, err := p.acpSend("initialize", map[string]any{"protocolVersion": 1, "clientCapabilities": caps, "clientInfo": map[string]any{"name": "omabrain", "version": "1"}})
	if err == nil {
		_, err = p.acpWait(ctx, id, &seen)
	}
	if err != nil {
		return err
	}
	newSession := map[string]any{"cwd": p.cwd, "mcpServers": []any{}}
	if len(prof.ACPSession) > 0 {
		meta := map[string]any{}
		for key, text := range prof.ACPSession {
			setPath(meta, strings.Split(key, "."), strings.ReplaceAll(text, "{system}", opt.System))
		}
		newSession["_meta"] = meta
	}
	id, err = p.acpSend("session/new", newSession)
	if err != nil {
		return err
	}
	res, err := p.acpWait(ctx, id, &seen)
	if err != nil {
		return err
	}
	var made struct {
		SessionID string `json:"sessionId"`
	}
	if json.Unmarshal(res, &made) != nil || made.SessionID == "" {
		return errors.New("the CLI opened no session")
	}
	p.acp.sid = made.SessionID
	for _, o := range []struct{ key, value string }{{"model", opt.Model}, {"effort", opt.Effort}} {
		if option, set := prof.ACPConfig[o.key]; set && o.value != "" {
			id, err = p.acpSend("session/set_config_option", map[string]any{"sessionId": p.acp.sid, "configId": option, "value": o.value})
			if err == nil {
				_, err = p.acpWait(ctx, id, &seen)
			}
			if err != nil {
				return fmt.Errorf("setting %s to %q: %w", option, o.value, err)
			}
		}
	}
	if judge := startJudges[prof.Parser]; judge != nil {
		return judge(seen.Bytes(), p.native)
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

// acpWait reads lines until the response to request id, keeps them in seen, and
// returns its result. A response with an error is an error.
func (p *liveProc) acpWait(ctx context.Context, id int, seen *bytes.Buffer) (json.RawMessage, error) {
	for {
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case l, ok := <-p.lines:
			if !ok {
				return nil, errEnded
			}
			seen.Write(l)
			p.acpAnswer(ctx, l)
			if m, ok := decodeACP(l); ok && m.answers(id) {
				if m.Error != nil {
					return nil, fmt.Errorf("the CLI refused the session: %s", m.Error.Message)
				}
				return m.Result, nil
			}
		}
	}
}

// acpDelta reads the text a line of the ACP stream carries: a piece of the
// reply (a chunk of a message; the CLI's own notices have no message id) or of
// its thinking.
func acpDelta(line []byte) (TextKind, string) {
	if !bytes.Contains(line, []byte(`_message_chunk"`)) && !bytes.Contains(line, []byte(`_thought_chunk"`)) {
		return "", ""
	}
	u, ok := acpUpdate(line)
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

func acpUpdate(line []byte) (acpUpdateBody, bool) {
	m, ok := decodeACP(line)
	if !ok || m.Method != "session/update" {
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

// nativeParsers read the stream of a profile in native mode, by parser name.
var nativeParsers = map[string]Parser{"copilot-acp": parseCopilotNative, "grok-acp": parseGrokNative, "agy-acp": parseAgyNative, "claude-stream-json": parseClaudeNative}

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
	for _, line := range bytes.Split(out, []byte("\n")) {
		m, ok := decodeACP(line)
		if !ok {
			continue
		}
		switch {
		case m.request():
			if !native {
				return Reply{}, fmt.Errorf("%w: the CLI asked for %s", ErrToolUse, m.Method)
			}
		case m.response():
			if m.Error != nil {
				return Reply{}, cliFailure("the CLI failed", m.Error.Message)
			}
			var res struct {
				Stop string `json:"stopReason"`
			}
			if json.Unmarshal(m.Result, &res) == nil && res.Stop != "" {
				stop, ended = res.Stop, true
			}
		case m.Method == "session/update":
			u, _ := acpUpdate(line)
			switch u.Kind {
			case "tool_call", "tool_call_update":
				if !native {
					return Reply{}, fmt.Errorf("%w: %s", ErrToolUse, u.Kind)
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
				continue
			}
			fault := copilotFault
			if native {
				fault = nativeFault
			}
			if err := fault(ev.Type, ev.Data); err != nil && failure == nil {
				failure = err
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
	r.Refused = stop == "refusal"
	r.Truncated = stop == "max_tokens" || stop == "max_turn_requests"
	if strings.TrimSpace(r.Text) == "" && !r.Refused && !native {
		return Reply{}, noAnswerError(notice)
	}
	if native {
		r.Notice = notice
		r.Format = FormatNative
	}
	return r, nil
}
