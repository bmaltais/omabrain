package brain

import (
	"encoding/json"
	"fmt"
	"strings"
)

// The answer formats of an openai brain (docs/brains.md, "Answer format"). The
// loop always reads one JSON text answer; the format says how a server is asked
// to produce it.
const (
	FormatText   = "text"   // the system text teaches the JSON object, and the brain writes it
	FormatSchema = "schema" // the same, and the server holds the answer to a JSON schema (response_format)
	FormatTools  = "tools"  // each action kind is a function; the brain turns the calls into the JSON text
)

// DefaultLocalFormat is the format of a local or paired openai brain that sets
// none. Hosted brains keep FormatText. See docs/decisions.md (2026-12-17) for
// the measurement behind it.
const DefaultLocalFormat = FormatTools

// DefaultLocalThinking is the thinking switch of a local or paired openai brain
// that sets none ("" leaves it to the server).
const DefaultLocalThinking = ThinkingOff

// The thinking switch of a brain. "" sends nothing and leaves it to the server.
const (
	ThinkingOn  = "on"
	ThinkingOff = "off"
)

// Protocol is the answer format as data: the JSON schema of the answer object,
// and each action kind as a function. The loop builds it from its kind table
// (act.Protocol) and sends it with each request; a brain whose server can
// enforce a format uses it, and every other brain ignores it.
type Protocol struct {
	Schema any // marshals to the JSON schema; the key order is the order the model writes its fields in
	Tools  []Tool
	// JSONSystem is the system text that teaches the JSON object, and
	// ToolsSystem its twin for functions. A system text that starts with
	// JSONSystem gets it swapped for ToolsSystem when the brain sends functions.
	JSONSystem, ToolsSystem string
}

// toolsSystem is the system text of a call that sends functions. The text that
// teaches the JSON object would have the model write it as text beside the
// calls (measured, docs/decisions.md), so it is swapped for the one that does
// not. A system text of another base gets a note that says the same.
func (p *Protocol) toolsSystem(system string) string {
	if p.JSONSystem != "" && p.ToolsSystem != "" && strings.HasPrefix(system, p.JSONSystem) {
		return p.ToolsSystem + strings.TrimPrefix(system, p.JSONSystem)
	}
	return system + toolsNote
}

// Tool is one action kind as a function.
type Tool struct {
	Name        string
	Description string
	Parameters  any // marshals to a JSON schema of the arguments
}

// toolsNote is added to a system text that does not start with JSONSystem: the text
// teaches the JSON object, and the server takes the same actions as functions.
const toolsNote = "\n\n# How this server takes your answer\n" +
	"The functions listed with this request are the actions above. Do not write the JSON object. " +
	"Call one function for each action, in order; omabrain runs them and sends you the results. " +
	"Write `say` as plain text beside the calls. When the work is done, or the request needs no action, answer with plain text and no call.\n"

// canonAnswer is the JSON text answer of docs/tool-loop.md, as a brain reads it back.
type canonAnswer struct {
	Say     string            `json:"say"`
	Actions []json.RawMessage `json:"actions"`
	More    bool              `json:"more"`
}

// answerText writes the answer of a tools reply as the JSON text the loop
// reads: the content is `say`, each call an action of its name's kind, and a
// reply with calls asks for the next round. Arguments that are not one JSON
// object are kept as the field "arguments", so the parse names the problem and
// the loop asks for a repair.
func answerText(content string, calls []toolCall) string {
	ans := canonAnswer{Say: strings.TrimSpace(content), Actions: []json.RawMessage{}, More: len(calls) > 0}
	for _, c := range calls {
		fields := map[string]json.RawMessage{}
		if err := json.Unmarshal([]byte(c.Function.Arguments), &fields); err != nil || fields == nil {
			fields = map[string]json.RawMessage{"arguments": mustJSON(c.Function.Arguments)}
		}
		fields["kind"] = mustJSON(c.Function.Name)
		ans.Actions = append(ans.Actions, mustJSON(fields))
	}
	return string(mustJSON(ans))
}

// isAnswerText reports whether text is already the JSON object of the answer
// protocol: a model that was offered functions and wrote it as text.
func isAnswerText(text string) bool {
	var fields map[string]json.RawMessage
	if json.Unmarshal([]byte(strings.TrimSpace(text)), &fields) != nil {
		return false
	}
	_, say := fields["say"]
	_, actions := fields["actions"]
	return say || actions
}

func mustJSON(v any) json.RawMessage {
	data, _ := json.Marshal(v)
	return data
}

type toolCall struct {
	ID       string `json:"id"`
	Type     string `json:"type"`
	Function struct {
		Name      string `json:"name"`
		Arguments string `json:"arguments"`
	} `json:"function"`
}

// toolMessages is the conversation in the form a tools server was trained on:
// an answer of the loop (the JSON text) becomes the brain's text and its calls,
// and the results message after it becomes one tool message for each call.
// Anything else (the request, a repair, a refused answer) goes as plain text.
func toolMessages(system string, msgs []Message) []map[string]any {
	out := make([]map[string]any, 0, len(msgs)+1)
	if system != "" {
		out = append(out, map[string]any{"role": "system", "content": system})
	}
	var ids []string // the calls of the answer just before the message
	for i, m := range msgs {
		if m.Role == Assistant {
			ids = nil
			var ans canonAnswer
			if json.Unmarshal([]byte(m.Text), &ans) == nil && (len(ans.Actions) > 0 || ans.Say != "") {
				msg := map[string]any{"role": "assistant", "content": ans.Say}
				var list []toolCall
				for j, raw := range ans.Actions {
					fields := map[string]json.RawMessage{}
					_ = json.Unmarshal(raw, &fields)
					var name string
					_ = json.Unmarshal(fields["kind"], &name)
					delete(fields, "kind")
					c := toolCall{ID: fmt.Sprintf("call_%d_%d", i, j), Type: "function"}
					c.Function.Name, c.Function.Arguments = name, string(mustJSON(fields))
					list = append(list, c)
					ids = append(ids, c.ID)
				}
				if len(list) > 0 {
					msg["tool_calls"] = list
				}
				out = append(out, msg)
				continue
			}
		}
		if m.Role == User && len(ids) > 0 {
			for j, part := range splitResults(m.Text, len(ids)) {
				out = append(out, map[string]any{"role": "tool", "tool_call_id": ids[j], "content": part})
			}
			ids = nil
			continue
		}
		ids = nil
		out = append(out, map[string]any{"role": string(m.Role), "content": m.Text})
	}
	return out
}

// splitResults cuts a results message ("Results:\n1. ...\n2. ...") into n parts,
// one for each call. Words before the first result go with it, and words after
// the last go with it. When the numbers are not found in order, the whole text
// is the first part and the others point to it: a presentation fault, never a
// lost result.
func splitResults(text string, n int) []string {
	starts := make([]int, 0, n)
	from := 0
	for k := 1; k <= n; k++ {
		marker := fmt.Sprintf("%d. ", k)
		i := -1
		if k == 1 && strings.HasPrefix(text, marker) {
			i = 0
		} else if j := strings.Index(text[from:], "\n"+marker); j >= 0 {
			i = from + j + 1
		}
		if i < 0 {
			parts := []string{text}
			for len(parts) < n {
				parts = append(parts, "(the results are in the first one)")
			}
			return parts
		}
		starts = append(starts, i)
		from = i + 1
	}
	starts[0] = 0
	parts := make([]string, n)
	for k := range starts {
		end := len(text)
		if k+1 < n {
			end = starts[k+1]
		}
		parts[k] = strings.TrimSpace(text[starts[k]:end])
	}
	return parts
}
