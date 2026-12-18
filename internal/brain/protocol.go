package brain

import (
	"cmp"
	"encoding/json"
	"fmt"
	"regexp"
	"strings"
)

// The answer formats of an openai brain (docs/brains.md, "Answer format"). The
// loop always reads one JSON text answer; the format says how a server is asked
// to produce it.
const (
	FormatText   = "text"   // the system text teaches the JSON object, and the brain writes it
	FormatSchema = "schema" // the same, and the server holds the answer to a JSON schema (response_format)
	FormatTools  = "tools"  // each action kind is a function; the brain turns the calls into the JSON text
	FormatNative = "native" // no JSON object: the CLI runs its own tools, and the reply is its words and its calls (Reply.Tools)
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

// maxAnswerStarts is how many places in a text AnswerJSON tries as the start of
// the answer object, counted from the end: reading time stays linear in the
// text's length however many braces it holds.
const maxAnswerStarts = 64

// answerKeys are the keys an answer object may open with: the one a text that
// holds an answer starts its object with is one of them.
var answerKeys = []string{`"say"`, `"actions"`, `"more"`}

// AnswerJSON returns the answer object a text holds: the object that closes the
// text, whole, inside a fence, or after some words. Nothing but space and a
// closing fence may follow it, so an object that words go on after (an example
// the brain quotes, a file it shows) is never an answer, and its actions never
// run. A file block at the very end of a reply cannot be told from an answer.
// It is the one reader of every brain's text, so that a brain is repaired for
// the same faults (docs/tool-loop.md, "Reading the answer"). Words that hold a
// tag of Claude's tool-call markup make the object filler, not the answer,
// unless it carries work (actions, or more: true). ok is false when
// the text ends in no object with a say or actions field.
func AnswerJSON(text string) (obj string, ok bool) {
	text = strings.TrimSpace(dropEmptyToolBlocks(text))
	if strings.HasSuffix(text, "```") {
		text = strings.TrimSpace(strings.TrimSuffix(text, "```"))
	}
	if !strings.HasSuffix(text, "}") {
		return "", false
	}
	tried := 0
	for i := len(text) - 1; i >= 0 && tried < maxAnswerStarts; i-- {
		if text[i] != '{' || !opensAnAnswer(text[i+1:]) {
			continue
		}
		tried++
		dec := json.NewDecoder(strings.NewReader(text[i:]))
		var fields map[string]json.RawMessage
		if dec.Decode(&fields) != nil || i+int(dec.InputOffset()) != len(text) {
			continue // words with a brace in them, an object that is cut off, or one the text goes on after
		}
		_, say := fields["say"]
		_, actions := fields["actions"]
		if !say && !actions {
			continue
		}
		before := strings.TrimSpace(text[:i])
		// Two objects in a row: which one is the answer? A tool call before it: the
		// object is filler, unless it carries work.
		if !strings.HasSuffix(before, "}") && (!hasToolMarkup(before) || carriesWork(fields)) {
			return text[i:], true
		}
	}
	return "", false
}

// emptyToolBlock is an <invoke> of Claude's tool-call format with nothing in it
// but space: the block a brain writes before its answer, which omabrain does
// not run. A block with a <parameter> in it is a call and is not matched.
var emptyToolBlock = regexp.MustCompile(`<invoke\b[^>]*>\s*</invoke>`)

// emptyToolWrapper is the <function_calls> wrapper around nothing.
var emptyToolWrapper = regexp.MustCompile(`<function_calls>\s*</function_calls>`)

// dropEmptyToolBlocks removes the empty blocks and their wrappers, so the answer
// after them reads as a plain answer (docs/brains.md, "Answer format").
func dropEmptyToolBlocks(text string) string {
	for {
		next := emptyToolWrapper.ReplaceAllString(emptyToolBlock.ReplaceAllString(text, ""), "")
		if next == text {
			return text
		}
		text = next
	}
}

// HasEmptyToolBlock reports whether text holds an empty block or wrapper of
// Claude's tool-call format.
func HasEmptyToolBlock(text string) bool {
	return emptyToolBlock.MatchString(text) || emptyToolWrapper.MatchString(text)
}

// toolMarkup are the tags of Claude's own tool-call format. Words before an
// answer object that hold one are a tool call that omabrain does not read, so
// the object after it is filler, not the answer.
var toolMarkup = []string{"<invoke", "</invoke", "<parameter", "</parameter", "<function_calls", "</function_calls"}

// carriesWork reports whether an answer object would not end the turn: it has
// actions to run, or asks for the next round with "more": true. Markup before
// such an object is an empty preface (claude often writes one before a correct
// answer); before an object with neither it is the filler that ended a turn
// "done" with its work unfinished (docs/decisions.md, 2026-12-17).
func carriesWork(fields map[string]json.RawMessage) bool {
	var more bool
	if json.Unmarshal(fields["more"], &more) == nil && more {
		return true
	}
	var actions []json.RawMessage
	return json.Unmarshal(fields["actions"], &actions) == nil && len(actions) > 0
}

// hasToolMarkup reports whether text holds a tag of Claude's tool-call format.
func hasToolMarkup(text string) bool {
	for _, m := range toolMarkup {
		if strings.Contains(text, m) {
			return true
		}
	}
	return false
}

// opensAnAnswer reports whether the text after a brace starts with an answer key.
func opensAnAnswer(rest string) bool {
	rest = strings.TrimLeft(rest, " \t\r\n")
	for _, k := range answerKeys {
		if strings.HasPrefix(rest, k) {
			return true
		}
	}
	return false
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

// notRun is the result a call gets when the message after its answer is not
// the results: a repair or a nudge, the answer having been refused.
const notRun = "(this call did not run: the answer was not accepted)"

// toolMessages is the conversation in the form a tools server was trained on:
// an answer of the loop (the JSON text) becomes the brain's text and its calls,
// and the results message after it becomes one tool message for each call, then
// a user message for the words that follow them. A message after the calls that
// holds no results (a repair, a nudge) gets a tool message for each call first,
// as the chat format needs, and is then a user message. Anything else (the
// request, a refused answer with no call) goes as plain text.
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
			obj, found := AnswerJSON(m.Text)
			if found && json.Unmarshal([]byte(obj), &ans) == nil && (len(ans.Actions) > 0 || ans.Say != "") {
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
		text := cmp.Or(m.Next, m.Text)
		if len(ids) == 0 && len(m.Parts) > 0 {
			text = m.Text // results with no calls to pair them with: send them whole, not the next-step line
		}
		if m.Role == User && len(ids) > 0 {
			paired := len(m.Parts) == len(ids)
			for j, id := range ids {
				part := notRun
				if paired {
					part = m.Parts[j]
				}
				out = append(out, map[string]any{"role": "tool", "tool_call_id": id, "content": part})
			}
			ids = nil
			if paired && m.Next == "" {
				continue // an old result cut to its lines has no words after it
			}
			out = append(out, map[string]any{"role": "user", "content": text})
			continue
		}
		ids = nil
		out = append(out, map[string]any{"role": string(m.Role), "content": text})
	}
	return out
}

// StripFence removes one ``` fence around the whole text, and the language word
// after its opening.
func StripFence(text string) string {
	text = strings.TrimSpace(text)
	if !strings.HasPrefix(text, "```") || !strings.HasSuffix(text, "```") || len(text) < 6 {
		return text
	}
	inner := text[3 : len(text)-3]
	if nl := strings.IndexByte(inner, '\n'); nl >= 0 && !strings.ContainsAny(inner[:nl], "{[ ") {
		inner = inner[nl+1:] // the language word, such as json
	}
	return strings.TrimSpace(inner)
}
