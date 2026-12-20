package brain

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
)

// Reply is what one brain call gave back.
type Reply struct {
	Text string
	// Notice is an error the CLI printed as a notice of its own (an
	// "Error: ..." message chunk with no message id), such as a spent quota.
	// parseACP sets it on a native reply; nativeReply uses it for the "no answer" error.
	Notice   string
	Model    string // the model that answered, when the stream names it
	TokensIn int    // input tokens, with cache reads and writes
	// CacheRead and CacheWrite are the parts of TokensIn that the CLI says were
	// read from the prompt cache and written to it; the rest was new input. 0 when
	// the transport does not say.
	CacheRead, CacheWrite int
	TokensOut             int
	CostUSD               float64 // 0 when the transport reports none
	// Window is the context window in tokens that the transport says the
	// answering model has (the claude result's modelUsage contextWindow); 0
	// when it says none.
	Window int
	Effort string // the effort the call used; EffortDropped when the server refused it; "" when none was asked or the transport does not say
	// Refused is true when the transport itself says the model refused: the
	// claude result event's stop_reason is "refusal". A refusal in the text
	// is the loop's to find (act.Refusal).
	Refused bool
	// Truncated is true when the transport says the output cap cut the answer
	// off (an openai server's finish_reason "length"). Its text is the part
	// that arrived; it is rarely valid JSON.
	Truncated bool
	// Format is the answer format the call used (FormatText, FormatSchema,
	// FormatTools); "" for a brain that has no choice. It is the one the server
	// took, which is not the brain's own when the server refused it.
	Format string
	// Context is the tokens the model's context held at the end of the call, for
	// a native brain whose one call makes many model calls (TokensIn is their
	// sum, which is no size); 0 when TokensIn is the size.
	Context int
	// Tools are the tool calls a native brain ran in the call, in order of first
	// sight (docs/brains.md, "Native tools"). Empty for a brain that has none.
	Tools []ToolCall
	// Unfinished is true when a native call ended before its work did: a tool call
	// was refused and the CLI ended the prompt, or the CLI hit its own limit
	// (Truncated). The loop asks for the rest.
	Unfinished bool
	// Thinking is the switch the call sent: ThinkingOff or ThinkingOn; "" when
	// it sent none.
	Thinking string
	// Replayed is true when a live process was started in the middle of a task
	// and was sent the earlier messages as one text, because the process that
	// held them was gone (a repair, a prune, a change of model, a failure).
	Replayed bool
	// Fresh is how many of the request's last messages the transport sent.
	// 0 means all of them: a brain with no state sends the whole record, and a
	// new process is sent all of it. A live process that was reused is sent
	// only the newest message (1).
	Fresh int
}

// Parser turns the whole output of one call into a Reply. It is pure.
type Parser func(out []byte) (Reply, error)

// parsers is the registry of docs/brains.md: parser name to function. A
// profile names its parser; an unknown name fails when the profile loads.
var parsers = map[string]Parser{
	"claude-stream-json": parseClaudeStream,
	"grok-stream-json":   parseGrokStream,
	"copilot-acp":        func(out []byte) (Reply, error) { return parseCopilotACP(out, false) },
}

// streamers read the text that a CLI's stream carries before its result: a
// profile's parser name to a function that gives the piece of text one line of
// the stream holds, or "" when it holds none. A CLI with no entry cannot be
// streamed.
var streamers = map[string]func(line []byte) (TextKind, string){
	"claude-stream-json": claudeDelta,
	"copilot-acp":        acpDelta,
	"grok-acp":           acpDelta, // its thinking; a native reply is not streamed (AgentCLI.streamHook)
	"agy-acp":            acpDelta, // the same
}

// claudeDelta reads a `stream_event` line of claude's stream-json output (it
// sends them with --include-partial-messages): a text_delta is a piece of the
// reply, and a thinking_delta a piece of its thinking.
func claudeDelta(line []byte) (TextKind, string) {
	if !bytes.Contains(line, []byte(`"content_block_delta"`)) {
		return "", ""
	}
	var ev struct {
		Type  string `json:"type"`
		Event struct {
			Type  string `json:"type"`
			Delta struct {
				Type     string `json:"type"`
				Text     string `json:"text"`
				Thinking string `json:"thinking"`
			} `json:"delta"`
		} `json:"event"`
	}
	if json.Unmarshal(line, &ev) != nil || ev.Type != "stream_event" || ev.Event.Type != "content_block_delta" {
		return "", ""
	}
	switch ev.Event.Delta.Type {
	case "text_delta":
		return TextReply, ev.Event.Delta.Text
	case "thinking_delta":
		return TextThinking, ev.Event.Delta.Thinking
	}
	return "", ""
}

// ErrNoResult means the output holds no `result` event: the CLI died before it
// answered, or printed something else.
var ErrNoResult = errors.New("the stream has no result event")

// parseClaudeStream reads claude's stream-json output. The answer is the
// final `result` event; the model is the `system` event's; the tokens are the
// result's `usage`; the cost is its `total_cost_usd`. Any tool event anywhere
// in the stream is an error, whatever else it says (the tools-off check).
func parseClaudeStream(out []byte) (Reply, error) {
	return parseResultStream(out, claudeTokens, nil)
}

// claudeTokens is how claude's `usage` object counts: the input counts the cache reads and writes too.
func claudeTokens(usage map[string]any) tokenCount {
	read, write := int(num(usage["cache_read_input_tokens"])), int(num(usage["cache_creation_input_tokens"]))
	return tokenCount{in: int(num(usage["input_tokens"])) + read + write, out: int(num(usage["output_tokens"])), read: read, write: write}
}

// parseGrokStream reads grok's stream-json output. It is claude's in shape
// (a `system` init event with the model, a final `result` event with the
// text), with camelCase usage, no cost (a subscription) and its tool calls as
// events of their own (`tool_call`). A stop reason is not in the stream.
func parseGrokStream(out []byte) (Reply, error) {
	return parseResultStream(out, func(usage map[string]any) tokenCount {
		read, write := int(num(usage["cacheReadTokens"])), int(num(usage["cacheWriteTokens"]))
		return tokenCount{in: int(num(usage["inputTokens"])) + read + write, out: int(num(usage["outputTokens"])), read: read, write: write}
	}, nil)
}

// tokenCount is what a `usage` object says: in counts the cache reads and
// writes too.
type tokenCount struct{ in, out, read, write int }

// parseResultStream is the reading both stream-json CLIs share; tokens says
// how a CLI's `usage` object counts. A tool event is a failure of the lock
// (ErrToolUse), unless native is set: a native brain runs tools, and native
// hears each event of the stream.
func parseResultStream(out []byte, tokens func(usage map[string]any) tokenCount, native func(ev map[string]any)) (Reply, error) {
	var (
		result  map[string]any
		model   string
		scanner = bufio.NewScanner(bytes.NewReader(out))
	)
	scanner.Buffer(nil, 16<<20)
	for scanner.Scan() {
		line := bytes.TrimSpace(scanner.Bytes())
		if len(line) == 0 {
			continue
		}
		var ev map[string]any
		if json.Unmarshal(line, &ev) != nil {
			continue // not an event; the result event decides
		}
		if native != nil {
			native(ev)
		} else if tool := toolEvent(ev); tool != "" {
			return Reply{}, fmt.Errorf("%w: %s", ErrToolUse, tool)
		}
		switch ev["type"] {
		case "system":
			if m, ok := ev["model"].(string); ok && m != "" {
				model = m
			}
		case "result":
			result = ev
		}
	}
	if err := scanner.Err(); err != nil {
		return Reply{}, fmt.Errorf("reading the stream: %w", err)
	}
	if result == nil {
		return Reply{}, ErrNoResult
	}
	text, isStr := result["result"].(string)
	if failed, _ := result["is_error"].(bool); failed || !isStr {
		why, _ := result["result"].(string)
		if why == "" {
			why, _ = result["subtype"].(string)
		}
		return Reply{}, fmt.Errorf("the CLI reported a failure: %s", truncate(why, 200))
	}
	r := Reply{Text: text, Model: model}
	if stop, _ := result["stop_reason"].(string); stop == "refusal" {
		r.Refused = true
	}
	if usage, ok := result["usage"].(map[string]any); ok {
		n := tokens(usage)
		r.TokensIn, r.TokensOut, r.CacheRead, r.CacheWrite = n.in, n.out, n.read, n.write
	}
	r.CostUSD = num(result["total_cost_usd"])
	r.Window = modelWindow(result["modelUsage"], model)
	return r, nil
}

// modelWindow reads the context window out of a result's modelUsage, an
// object with one entry for each model that took part: the entry of the model
// that answered, or the only one. 0 when it says none.
func modelWindow(usage any, model string) int {
	byModel, _ := usage.(map[string]any)
	entry, ok := byModel[model].(map[string]any)
	if !ok && len(byModel) == 1 {
		for _, v := range byModel {
			entry, ok = v.(map[string]any)
		}
	}
	if !ok {
		return 0
	}
	return int(num(entry["contextWindow"]))
}

// toolEvent returns a short description of the first object in ev whose type
// shows a tool (tool_use, server_tool_use, and grok's tool_call), or of a
// non-empty tool list in the `system` init event; "" when there is none.
func toolEvent(ev map[string]any) string {
	if ev["type"] == "system" {
		if tools, ok := ev["tools"].([]any); ok && len(tools) > 0 {
			return fmt.Sprintf("the init event lists %d tools", len(tools))
		}
	}
	return findToolUse(ev)
}

func findToolUse(v any) string {
	switch x := v.(type) {
	case map[string]any:
		if t, _ := x["type"].(string); t == "tool_use" || t == "server_tool_use" || t == "tool_call" {
			name, _ := x["name"].(string)
			return t + " " + name
		}
		for _, child := range x {
			if s := findToolUse(child); s != "" {
				return s
			}
		}
	case []any:
		for _, child := range x {
			if s := findToolUse(child); s != "" {
				return s
			}
		}
	}
	return ""
}

func num(v any) float64 {
	f, _ := v.(float64)
	return f
}

func truncate(s string, n int) string {
	s = strings.TrimSpace(s)
	if len(s) <= n {
		return s
	}
	return s[:n] + "..."
}

// copilotCreditUSD is what one GitHub AI credit costs: one US cent (GitHub's
// billing page). The stream counts nano-credits.
const copilotCreditUSD = 0.01

// personSkill returns the name and source of the first loaded skill whose
// source is not the CLI's own ("builtin"), or "". A skill of the person means
// the CLI read the person's folders, which the call's private home is there to
// prevent; source "inherited" is one found in a parent of the call's folder
// (privateRoot).
func personSkill(data map[string]any) (name, source string) {
	skills, _ := data["skills"].([]any)
	for _, s := range skills {
		sk, _ := s.(map[string]any)
		if src, _ := sk["source"].(string); src != "builtin" {
			name, _ := sk["name"].(string)
			return name, src
		}
	}
	return "", ""
}

// activeMCPServer returns the name of the first MCP server of the loaded list
// whose status is not "disabled" (the CLI's own are disabled by
// --disable-builtin-mcps), or "".
func activeMCPServer(data map[string]any) string {
	servers, _ := data["servers"].([]any)
	for _, s := range servers {
		sv, _ := s.(map[string]any)
		if status, _ := sv["status"].(string); status != "disabled" {
			name, _ := sv["name"].(string)
			return name
		}
	}
	return ""
}
