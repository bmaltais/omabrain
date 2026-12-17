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
	Text      string
	Model     string // the model that answered, when the stream names it
	TokensIn  int    // input tokens, with cache reads and writes
	TokensOut int
	CostUSD   float64 // 0 when the transport reports none
	Effort    string  // the effort the call used; EffortDropped when the server refused it; "" when none was asked or the transport does not say
	// Refused is true when the transport itself says the model refused: the
	// claude result event's stop_reason is "refusal". A refusal in the text
	// is the loop's to find (act.Refusal).
	Refused bool
	// Truncated is true when the transport says the output cap cut the answer
	// off (an openai server's finish_reason "length"). Its text is the part
	// that arrived; it is rarely valid JSON.
	Truncated bool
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
}

// ErrNoResult means the output holds no `result` event: the CLI died before it
// answered, or printed something else.
var ErrNoResult = errors.New("the stream has no result event")

// parseClaudeStream reads claude's stream-json output. The answer is the
// final `result` event; the model is the `system` event's; the tokens are the
// result's `usage`; the cost is its `total_cost_usd`. Any tool event anywhere
// in the stream is an error, whatever else it says (the tools-off check).
func parseClaudeStream(out []byte) (Reply, error) {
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
		if tool := toolEvent(ev); tool != "" {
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
		for _, k := range []string{"input_tokens", "cache_creation_input_tokens", "cache_read_input_tokens"} {
			r.TokensIn += int(num(usage[k]))
		}
		r.TokensOut = int(num(usage["output_tokens"]))
	}
	r.CostUSD = num(result["total_cost_usd"])
	return r, nil
}

// toolEvent returns a short description of the first object in ev whose type
// shows a tool (tool_use, server_tool_use), or of a non-empty tool list in
// the `system` init event; "" when there is none.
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
		if t, _ := x["type"].(string); t == "tool_use" || t == "server_tool_use" {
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
