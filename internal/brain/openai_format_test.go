package brain

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"strings"
	"testing"
	"time"
)

// testProtocol is a small answer protocol: one kind, as a schema and as a function.
func testProtocol() *Protocol {
	return &Protocol{
		Schema: map[string]any{"type": "object", "title": "answer-schema"},
		Tools: []Tool{{Name: "read", Description: "Return a file.",
			Parameters: map[string]any{"type": "object", "properties": map[string]any{"path": map[string]any{"type": "string"}}}}},
	}
}

func askWith(t *testing.T, b Brain, req Request) (Reply, error) {
	t.Helper()
	if req.Messages == nil {
		req.Messages = []Message{{Role: User, Text: "go"}}
	}
	req.Protocol = testProtocol()
	return b.Ask(context.Background(), req)
}

const toolCallBody = `{"choices":[{"message":{"content":"Reading it.","tool_calls":[` +
	`{"id":"x1","type":"function","function":{"name":"read","arguments":"{\"path\":\"a.go\"}"}},` +
	`{"id":"x2","type":"function","function":{"name":"run","arguments":"{\"cmd\":\"echo \\\"hi\\\"\\tthere\"}"}}]},"finish_reason":"tool_calls"}],"usage":{"prompt_tokens":5,"completion_tokens":7}}`

func TestOpenAISchemaFormatSendsResponseFormat(t *testing.T) {
	cs := newChatServer(t, func(int, map[string]any) (int, string) { return 200, okBody })
	b := openaiBrain(t, cs, func(s *Spec) { s.Format = FormatSchema })
	r, err := askWith(t, b, Request{System: "sys"})
	if err != nil {
		t.Fatal(err)
	}
	body := cs.bodies[0]
	rf, _ := body["response_format"].(map[string]any)
	js, _ := rf["json_schema"].(map[string]any)
	if rf["type"] != "json_schema" || js["strict"] != true || js["name"] != "answer" {
		t.Errorf("response_format = %v", rf)
	}
	if sc, _ := js["schema"].(map[string]any); sc["title"] != "answer-schema" {
		t.Errorf("schema = %v", js["schema"])
	}
	if _, ok := body["tools"]; ok {
		t.Error("a schema call sent tools")
	}
	if msgs := body["messages"].([]any); msgs[0].(map[string]any)["content"] != "sys" {
		t.Errorf("the system text changed: %v", msgs[0])
	}
	if r.Format != FormatSchema || r.Text != "hello" {
		t.Errorf("reply = %+v", r)
	}
}

func TestOpenAIToolsFormatSendsToolsAndReadsCalls(t *testing.T) {
	cs := newChatServer(t, func(int, map[string]any) (int, string) { return 200, toolCallBody })
	b := openaiBrain(t, cs, func(s *Spec) { s.Format = FormatTools })
	r, err := askWith(t, b, Request{System: "sys"})
	if err != nil {
		t.Fatal(err)
	}
	body := cs.bodies[0]
	tools, _ := body["tools"].([]any)
	fn := tools[0].(map[string]any)["function"].(map[string]any)
	if len(tools) != 1 || tools[0].(map[string]any)["type"] != "function" || fn["name"] != "read" || fn["description"] != "Return a file." {
		t.Errorf("tools = %v", tools)
	}
	if _, ok := body["response_format"]; ok {
		t.Error("a tools call sent response_format")
	}
	if sys := body["messages"].([]any)[0].(map[string]any)["content"].(string); !strings.HasPrefix(sys, "sys") || !strings.Contains(sys, "Do not write the JSON object") {
		t.Errorf("system text = %q", sys)
	}
	var ans canonAnswer
	if err := json.Unmarshal([]byte(r.Text), &ans); err != nil {
		t.Fatalf("the reply text is not JSON: %v\n%s", err, r.Text)
	}
	if ans.Say != "Reading it." || !ans.More || len(ans.Actions) != 2 || r.Format != FormatTools || r.TokensOut != 7 {
		t.Errorf("answer = %+v, reply = %+v", ans, r)
	}
	var second map[string]string
	_ = json.Unmarshal(ans.Actions[1], &second)
	if second["kind"] != "run" || second["cmd"] != "echo \"hi\"\tthere" {
		t.Errorf("a call with quotes and a tab came back as %v", second)
	}
}

func TestOpenAIToolsReplyWithoutCallsEndsTheTurn(t *testing.T) {
	cs := newChatServer(t, func(int, map[string]any) (int, string) {
		return 200, `{"choices":[{"message":{"content":"All done."},"finish_reason":"stop"}]}`
	})
	b := openaiBrain(t, cs, func(s *Spec) { s.Format = FormatTools })
	r, err := askWith(t, b, Request{})
	if err != nil {
		t.Fatal(err)
	}
	var ans canonAnswer
	_ = json.Unmarshal([]byte(r.Text), &ans)
	if ans.Say != "All done." || ans.More || len(ans.Actions) != 0 {
		t.Errorf("answer = %+v", ans)
	}
}

func TestOpenAIToolArgumentsThatAreNotAnObjectStayVisible(t *testing.T) {
	text := answerText("", []toolCall{{Function: struct {
		Name      string `json:"name"`
		Arguments string `json:"arguments"`
	}{"write", `{"path": "a", "text": "unterminated`}}})
	if !strings.Contains(text, `"kind":"write"`) || !strings.Contains(text, `"arguments"`) {
		t.Errorf("text = %s", text)
	}
}

func TestOpenAIToolsHistoryBecomesCallsAndToolMessages(t *testing.T) {
	cs := newChatServer(t, func(int, map[string]any) (int, string) { return 200, okBody })
	b := openaiBrain(t, cs, func(s *Spec) { s.Format = FormatTools })
	answer := `{"say":"Looking.","actions":[{"kind":"read","path":"a.go"},{"kind":"run","cmd":"ls"}],"more":true}`
	// The first result holds lines that look like the numbers of the whole text.
	parts := []string{"read a.go:\n1\n2\n2. not a marker\n", "run ls:\nexit 0"}
	results := Message{Role: User, Text: "Results:\n1. " + parts[0] + "2. " + parts[1] + "\nanswer in JSON", Parts: parts, Next: "Continue: go on.\n"}
	_, err := askWith(t, b, Request{Messages: []Message{{Role: User, Text: "do it"}, {Role: Assistant, Text: answer}, results}})
	if err != nil {
		t.Fatal(err)
	}
	msgs := cs.bodies[0]["messages"].([]any)
	roles := make([]string, len(msgs))
	for i, m := range msgs {
		roles[i], _ = m.(map[string]any)["role"].(string)
	}
	if strings.Join(roles, ",") != "system,user,assistant,tool,tool,user" {
		t.Fatalf("roles = %v", roles)
	}
	asst := msgs[2].(map[string]any)
	calls := asst["tool_calls"].([]any)
	first := calls[0].(map[string]any)
	if asst["content"] != "Looking." || len(calls) != 2 || first["function"].(map[string]any)["name"] != "read" ||
		first["function"].(map[string]any)["arguments"] != `{"path":"a.go"}` {
		t.Errorf("assistant = %v", asst)
	}
	t1, t2, u := msgs[3].(map[string]any), msgs[4].(map[string]any), msgs[5].(map[string]any)
	if t1["tool_call_id"] != first["id"] || t2["tool_call_id"] != calls[1].(map[string]any)["id"] || t1["tool_call_id"] == t2["tool_call_id"] {
		t.Errorf("tool ids = %v %v, calls = %v", t1["tool_call_id"], t2["tool_call_id"], calls)
	}
	if t1["content"] != parts[0] || t2["content"] != parts[1] || u["content"] != "Continue: go on.\n" {
		t.Errorf("tool messages = %q, %q, user = %q", t1["content"], t2["content"], u["content"])
	}
}

// A brain of another format is sent the text of the same message.
func TestOpenAITextFormatSendsTheTextOfAResultsMessage(t *testing.T) {
	cs := newChatServer(t, func(int, map[string]any) (int, string) { return 200, okBody })
	b := openaiBrain(t, cs, nil)
	results := Message{Role: User, Text: "Results:\n1. x\nanswer in JSON", Parts: []string{"x"}, Next: "call functions"}
	if _, err := askWith(t, b, Request{Messages: []Message{{Role: User, Text: "do it"}, {Role: Assistant, Text: `{"say":"a","actions":[],"more":true}`}, results}}); err != nil {
		t.Fatal(err)
	}
	msgs := cs.bodies[0]["messages"].([]any)
	if last := msgs[len(msgs)-1].(map[string]any); last["role"] != "user" || last["content"] != results.Text {
		t.Errorf("last = %v", last)
	}
}

func TestOpenAIFormatNeedsAProtocolAndFallsBackToText(t *testing.T) {
	cs := newChatServer(t, func(int, map[string]any) (int, string) { return 200, okBody })
	b := openaiBrain(t, cs, func(s *Spec) { s.Format = FormatSchema })
	if _, err := b.Ask(context.Background(), Request{Messages: []Message{{Role: User, Text: "hi"}}}); err != nil {
		t.Fatal(err)
	}
	if _, ok := cs.bodies[0]["response_format"]; ok {
		t.Error("a request with no protocol sent response_format")
	}
}

func TestOpenAIServerThatRefusesTheFormatIsAskedInTextOnce(t *testing.T) {
	for _, format := range []string{FormatSchema, FormatTools} {
		t.Run(format, func(t *testing.T) {
			cs := newChatServer(t, func(_ int, body map[string]any) (int, string) {
				if body["response_format"] != nil || body["tools"] != nil {
					return 400, `{"error":"unsupported parameter: response_format / tools"}`
				}
				return 200, okBody
			})
			b := openaiBrain(t, cs, func(s *Spec) { s.Format = format })
			r, err := askWith(t, b, Request{})
			if err != nil || r.Format != FormatText || r.Text != "hello" {
				t.Fatalf("reply = %+v, err = %v", r, err)
			}
			if _, err := askWith(t, b, Request{}); err != nil {
				t.Fatal(err)
			}
			if len(cs.bodies) != 3 {
				t.Errorf("%d requests, want 3 (refused, text, text again with no new refusal)", len(cs.bodies))
			}
		})
	}
}

func TestOpenAIThinkingOffSendsTheSwitchAndNoEffort(t *testing.T) {
	cs := newChatServer(t, func(int, map[string]any) (int, string) { return 200, okBody })
	b := openaiBrain(t, cs, func(s *Spec) { s.Thinking = ThinkingOff })
	r, err := b.Ask(context.Background(), Request{Messages: []Message{{Role: User, Text: "hi"}}, Effort: "low"})
	if err != nil {
		t.Fatal(err)
	}
	kw, _ := cs.bodies[0]["chat_template_kwargs"].(map[string]any)
	if kw["enable_thinking"] != false {
		t.Errorf("chat_template_kwargs = %v", cs.bodies[0]["chat_template_kwargs"])
	}
	if _, ok := cs.bodies[0]["reasoning_effort"]; ok {
		t.Error("thinking off still sent an effort")
	}
	if r.Thinking != ThinkingOff || r.Effort != EffortDropped {
		t.Errorf("reply = %+v", r)
	}
}

func TestOpenAIThinkingOnSendsTheSwitchAndUnsetSendsNone(t *testing.T) {
	cs := newChatServer(t, func(int, map[string]any) (int, string) { return 200, okBody })
	on := openaiBrain(t, cs, func(s *Spec) { s.Thinking = ThinkingOn })
	unset := openaiBrain(t, cs, nil)
	for _, b := range []Brain{on, unset} {
		if _, err := b.Ask(context.Background(), Request{Messages: []Message{{Role: User, Text: "hi"}}, Effort: "low"}); err != nil {
			t.Fatal(err)
		}
	}
	if kw, _ := cs.bodies[0]["chat_template_kwargs"].(map[string]any); kw["enable_thinking"] != true || cs.bodies[0]["reasoning_effort"] != "low" {
		t.Errorf("on: %v", cs.bodies[0])
	}
	if _, ok := cs.bodies[1]["chat_template_kwargs"]; ok {
		t.Error("an unset brain sent the thinking switch")
	}
}

func TestOpenAIServerThatRefusesTheThinkingSwitchIsNotAskedAgain(t *testing.T) {
	cs := newChatServer(t, func(_ int, body map[string]any) (int, string) {
		if body["chat_template_kwargs"] != nil {
			return 400, `{"error":"Unrecognized request argument supplied: chat_template_kwargs"}`
		}
		return 200, okBody
	})
	b := openaiBrain(t, cs, func(s *Spec) { s.Thinking = ThinkingOff })
	for range 2 {
		if _, err := b.Ask(context.Background(), Request{Messages: []Message{{Role: User, Text: "hi"}}}); err != nil {
			t.Fatal(err)
		}
	}
	if len(cs.bodies) != 3 {
		t.Errorf("%d requests, want 3", len(cs.bodies))
	}
}

const cutEmpty = `{"choices":[{"message":{"content":""},"finish_reason":"length"}],"usage":{"prompt_tokens":10,"completion_tokens":16384}}`

func thinkingOf(body map[string]any) any {
	kw, _ := body["chat_template_kwargs"].(map[string]any)
	return kw["enable_thinking"]
}

func TestOpenAIEmptyAnswerAtTheCapIsAskedAgainWithThinkingOff(t *testing.T) {
	cs := newChatServer(t, func(n int, _ map[string]any) (int, string) {
		if n == 1 {
			return 200, cutEmpty
		}
		return 200, okBody
	})
	b := openaiBrain(t, cs, func(s *Spec) { s.Thinking = ThinkingOn })
	r, err := b.Ask(context.Background(), Request{Messages: []Message{{Role: User, Text: "hi"}}, Effort: "low"})
	if err != nil {
		t.Fatal(err)
	}
	if len(cs.bodies) != 2 || thinkingOf(cs.bodies[0]) != true || thinkingOf(cs.bodies[1]) != false {
		t.Fatalf("requests = %v", cs.bodies)
	}
	if _, ok := cs.bodies[1]["reasoning_effort"]; ok {
		t.Error("the second request kept the effort")
	}
	if r.Text != "hello" || r.Thinking != ThinkingOff || r.TokensOut != 16384+3 || r.TokensIn != 10+12 {
		t.Errorf("reply = %+v", r)
	}
}

func TestOpenAIEmptyAtTheCapTwiceFailsClearly(t *testing.T) {
	cs := newChatServer(t, func(int, map[string]any) (int, string) { return 200, cutEmpty })
	b := openaiBrain(t, cs, func(s *Spec) { s.Thinking = ThinkingOn })
	_, err := b.Ask(context.Background(), Request{Messages: []Message{{Role: User, Text: "hi"}}})
	var ae *AnswerError
	if !asAnswerError(err, &ae) || !strings.Contains(err.Error(), "also with thinking off") || !strings.Contains(err.Error(), "32768 tokens out") {
		t.Errorf("err = %v", err)
	}
	if len(cs.bodies) != 2 {
		t.Errorf("%d requests, want 2 (one retry only)", len(cs.bodies))
	}
}

func TestOpenAIEmptyAtTheCapWithThinkingAlreadyOffIsNotRetried(t *testing.T) {
	cs := newChatServer(t, func(int, map[string]any) (int, string) { return 200, cutEmpty })
	b := openaiBrain(t, cs, func(s *Spec) { s.Thinking = ThinkingOff })
	if _, err := b.Ask(context.Background(), Request{Messages: []Message{{Role: User, Text: "hi"}}}); err == nil || !strings.Contains(err.Error(), "also with thinking off") {
		t.Errorf("err = %v", err)
	}
	if len(cs.bodies) != 1 {
		t.Errorf("%d requests, want 1", len(cs.bodies))
	}
}

func TestOpenAIAnswerOfOnlyToolCallsCutByTheCapIsNotEmpty(t *testing.T) {
	cs := newChatServer(t, func(int, map[string]any) (int, string) {
		return 200, `{"choices":[{"message":{"content":"","tool_calls":[{"id":"1","function":{"name":"read","arguments":"{\"path\":\"a\"}"}}]},"finish_reason":"length"}]}`
	})
	b := openaiBrain(t, cs, func(s *Spec) { s.Format = FormatTools })
	r, err := askWith(t, b, Request{})
	if err != nil || len(cs.bodies) != 1 || !r.Truncated {
		t.Errorf("reply = %+v, err = %v, %d requests", r, err, len(cs.bodies))
	}
}

func TestSpecFormatAndThinkingDefaults(t *testing.T) {
	tests := []struct {
		name             string
		spec             Spec
		format, thinking string
	}{
		{"hosted", Spec{Kind: "openai"}, FormatText, ""},
		{"local", Spec{Kind: "openai", Local: true}, DefaultLocalFormat, DefaultLocalThinking},
		{"local, own choice", Spec{Kind: "openai", Local: true, Format: FormatText, Thinking: ThinkingOn}, FormatText, ThinkingOn},
		{"hosted, own choice", Spec{Kind: "openai", Format: FormatSchema, Thinking: ThinkingOff}, FormatSchema, ThinkingOff},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := tc.spec.AnswerFormat(); got != tc.format {
				t.Errorf("format = %q, want %q", got, tc.format)
			}
			if got := tc.spec.ThinkingMode(); got != tc.thinking {
				t.Errorf("thinking = %q, want %q", got, tc.thinking)
			}
		})
	}
}

func TestBrainsTomlTakesFormatAndThinking(t *testing.T) {
	good := "[[brain]]\nname = \"a\"\nkind = \"openai\"\nurl = \"http://x/v1\"\nmodel = \"m\"\nformat = \"tools\"\nthinking = \"off\"\n"
	specs, err := ParseDeclared([]byte(good))
	if err != nil || specs[0].Format != FormatTools || specs[0].Thinking != ThinkingOff {
		t.Fatalf("specs = %+v, err = %v", specs, err)
	}
	for name, doc := range map[string]string{
		"bad format":      strings.Replace(good, `"tools"`, `"xml"`, 1),
		"bad thinking":    strings.Replace(good, `"off"`, `"deep"`, 1),
		"on a command":    "[[brain]]\nname = \"c\"\nkind = \"command\"\ncommand = [\"x\"]\nformat = \"tools\"\n",
		"thinking on cli": "[[brain]]\nname = \"c\"\nkind = \"agent-cli\"\nprofile = \"claude\"\nthinking = \"off\"\n",
	} {
		if _, err := ParseDeclared([]byte(doc)); err == nil {
			t.Errorf("%s: no error", name)
		}
	}
}

func TestOpenAIToolsPlainTextAnswerIsSay(t *testing.T) {
	cs := newChatServer(t, func(int, map[string]any) (int, string) {
		return 200, `{"choices":[{"message":{"content":"Done: it said \"hi\"."},"finish_reason":"stop"}]}`
	})
	b := openaiBrain(t, cs, func(s *Spec) { s.Format = FormatTools })
	r, err := askWith(t, b, Request{})
	if err != nil {
		t.Fatal(err)
	}
	var ans canonAnswer
	if err := json.Unmarshal([]byte(r.Text), &ans); err != nil || ans.Say != `Done: it said "hi".` || ans.More || len(ans.Actions) != 0 {
		t.Errorf("text = %s, err = %v", r.Text, err)
	}
}

func TestOpenAIToolsAnswerWrittenAsTheJSONObjectIsKept(t *testing.T) {
	obj := `{"say":"hi","actions":[],"more":false}`
	cs := newChatServer(t, func(int, map[string]any) (int, string) {
		return 200, `{"choices":[{"message":{"content":` + string(mustJSON(obj)) + `},"finish_reason":"stop"}]}`
	})
	b := openaiBrain(t, cs, func(s *Spec) { s.Format = FormatTools })
	if r, err := askWith(t, b, Request{}); err != nil || r.Text != obj {
		t.Errorf("text = %q, err = %v", r.Text, err)
	}
}

func TestOpenAIToolsEmptyReplyIsStillAnError(t *testing.T) {
	cs := newChatServer(t, func(int, map[string]any) (int, string) {
		return 200, `{"choices":[{"message":{"content":""},"finish_reason":"stop"}]}`
	})
	b := openaiBrain(t, cs, func(s *Spec) { s.Format = FormatTools })
	if _, err := askWith(t, b, Request{}); err == nil || !strings.Contains(err.Error(), "empty answer") {
		t.Errorf("err = %v", err)
	}
}

func asAnswerError(err error, target **AnswerError) bool { return errors.As(err, target) }

func TestOpenAIToolsFormatSwapsTheJSONSystemTextForTheFunctionsOne(t *testing.T) {
	cs := newChatServer(t, func(int, map[string]any) (int, string) { return 200, okBody })
	b := openaiBrain(t, cs, func(s *Spec) { s.Format = FormatTools })
	p := testProtocol()
	p.JSONSystem, p.ToolsSystem = "JSON TEXT", "FUNCTION TEXT"
	for _, system := range []string{"JSON TEXT\n\n# Instructions\nbe kind", "other base"} {
		if _, err := b.Ask(context.Background(), Request{System: system, Messages: []Message{{Role: User, Text: "go"}}, Protocol: p}); err != nil {
			t.Fatal(err)
		}
	}
	first := cs.bodies[0]["messages"].([]any)[0].(map[string]any)["content"]
	if first != "FUNCTION TEXT\n\n# Instructions\nbe kind" {
		t.Errorf("system text = %q", first)
	}
	second := cs.bodies[1]["messages"].([]any)[0].(map[string]any)["content"].(string)
	if !strings.HasPrefix(second, "other base") || !strings.Contains(second, "Do not write the JSON object") {
		t.Errorf("a system text of another base = %q", second)
	}
}

// A hosted brain has no thinking switch: an empty answer at the cap is not
// asked again, as that could cost up to three paid calls of the full cap.
func TestOpenAIHostedBrainEmptyAtTheCapIsNotRetried(t *testing.T) {
	cs := newChatServer(t, func(int, map[string]any) (int, string) { return 200, cutEmpty })
	b := openaiBrain(t, cs, func(s *Spec) { s.Cost = Cost{Default: 3} })
	_, err := b.Ask(context.Background(), Request{Messages: []Message{{Role: User, Text: "hi"}}, Effort: "low"})
	if err == nil || !strings.Contains(err.Error(), "empty answer") {
		t.Errorf("err = %v", err)
	}
	if len(cs.bodies) != 1 {
		t.Errorf("%d requests, want 1", len(cs.bodies))
	}
	if _, ok := cs.bodies[0]["chat_template_kwargs"]; ok {
		t.Error("a hosted brain was sent chat_template_kwargs")
	}
}

// A tools answer that the cap cut off is cut, not final: the text goes back
// as it is, so the loop repairs it instead of ending the turn "done".
func TestOpenAIToolsReplyCutByTheCapWithoutCallsIsNotWrappedAsDone(t *testing.T) {
	cut := "I will read the file and then wri"
	cs := newChatServer(t, func(int, map[string]any) (int, string) {
		return 200, `{"choices":[{"message":{"content":"` + cut + `"},"finish_reason":"length"}],"usage":{"completion_tokens":9}}`
	})
	b := openaiBrain(t, cs, func(s *Spec) { s.Format = FormatTools })
	r, err := askWith(t, b, Request{})
	if err != nil || !r.Truncated || r.Text != cut {
		t.Errorf("reply = %+v, err = %v", r, err)
	}
}

// A model that wrote the answer object in a ```json fence wrote the answer;
// the fence does not make it `say`.
func TestOpenAIToolsAnswerInAJSONFenceIsTheAnswer(t *testing.T) {
	fenced := "```json\n{\"say\":\"reading\",\"actions\":[{\"kind\":\"read\",\"path\":\"a\"}],\"more\":true}\n```"
	cs := newChatServer(t, func(int, map[string]any) (int, string) {
		return 200, `{"choices":[{"message":{"content":` + string(mustJSON(fenced)) + `},"finish_reason":"stop"}]}`
	})
	b := openaiBrain(t, cs, func(s *Spec) { s.Format = FormatTools })
	r, err := askWith(t, b, Request{})
	if err != nil {
		t.Fatal(err)
	}
	var ans canonAnswer
	if err := json.Unmarshal([]byte(StripFence(r.Text)), &ans); err != nil || ans.Say != "reading" || len(ans.Actions) != 1 || !ans.More {
		t.Errorf("text = %q, err = %v", r.Text, err)
	}
}

// A 400 that is about the message history, even one that says "tool" or
// "function", does not turn the brain to text for good.
func TestOpenAIServerErrorAboutTheHistoryDoesNotSwitchTheBrainToText(t *testing.T) {
	cs := newChatServer(t, func(n int, _ map[string]any) (int, string) {
		if n == 1 {
			return 400, `{"error":"Invalid message: a tool message must follow an assistant message with tool_calls (function call ids do not match)"}`
		}
		return 200, okBody
	})
	b := openaiBrain(t, cs, func(s *Spec) { s.Format = FormatTools })
	if _, err := askWith(t, b, Request{}); err == nil {
		t.Fatal("the history error was swallowed")
	}
	r, err := askWith(t, b, Request{})
	if err != nil || r.Format != FormatTools || cs.bodies[1]["tools"] == nil {
		t.Errorf("reply = %+v, err = %v: the brain left the tools format", r, err)
	}
}

// A 400 that names the tools parameter as unsupported is the refusal that
// takes the format out.
func TestOpenAIServerThatNamesToolsAsUnsupportedIsAskedInText(t *testing.T) {
	for _, body := range []string{
		`{"error":{"message":"Unrecognized request argument supplied: tools"}}`,
		`{"error":"unsupported parameter: tool_choice"}`,
		`{"error":{"message":"'tools' is not supported with this model","param":"tools"}}`,
		`{"error":{"message":"extra inputs are not permitted","param":"response_format"}}`,
	} {
		cs := newChatServer(t, func(_ int, b map[string]any) (int, string) {
			if b["tools"] != nil || b["response_format"] != nil {
				return 400, body
			}
			return 200, okBody
		})
		b := openaiBrain(t, cs, func(s *Spec) { s.Format = FormatTools })
		r, err := askWith(t, b, Request{})
		if err != nil || r.Format != FormatText {
			t.Errorf("%s: reply = %+v, err = %v", body, r, err)
		}
	}
}

// The tools and the functions system text take room in the prompt, so the cap
// is cut to what is left after them.
func TestOpenAICapCountsTheToolsAndTheirSystemText(t *testing.T) {
	cs := newChatServer(t, func(int, map[string]any) (int, string) { return 200, okBody })
	b := openaiBrain(t, cs, func(s *Spec) { s.Format = FormatTools; s.Context = 8192 })
	p := testProtocol()
	p.Tools[0].Description = strings.Repeat("abcd", 2000)
	p.JSONSystem, p.ToolsSystem = "JSON", strings.Repeat("wxyz", 1000)
	if _, err := b.Ask(context.Background(), Request{System: "JSON", Messages: []Message{{Role: User, Text: "go"}}, Protocol: p}); err != nil {
		t.Fatal(err)
	}
	if got, _ := cs.bodies[0]["max_tokens"].(float64); got > 8192-3000 {
		t.Errorf("max_tokens = %v, but the tools and their system text take about 3000 of 8192", got)
	}
}

// A fenced answer in the history still carries its calls, so the next call
// sends its results as tool messages, not a bare next-step line.
func TestAFencedAnswerKeepsItsResultsInTheToolsHistory(t *testing.T) {
	fenced := "```json\n{\"say\":\"reading\",\"actions\":[{\"kind\":\"read\",\"path\":\"a\"}],\"more\":true}\n```"
	out := toolMessages("", []Message{
		{Role: User, Text: "read a"},
		{Role: Assistant, Text: fenced},
		{Role: User, Text: "Results:\n1. a: 2 lines", Parts: []string{"a: 2 lines"}, Next: "Continue"},
	})
	var tool map[string]any
	for _, m := range out {
		if m["role"] == "tool" {
			tool = m
		}
	}
	if tool == nil || tool["content"] != "a: 2 lines" || tool["tool_call_id"] != "call_1_0" {
		t.Errorf("history = %v", out)
	}
	// With no calls to pair with, the results go whole, not as the next-step line.
	plain := toolMessages("", []Message{
		{Role: Assistant, Text: "just words"},
		{Role: User, Text: "Results:\n1. a: 2 lines", Parts: []string{"a: 2 lines"}, Next: "Continue"},
	})
	if last := plain[len(plain)-1]; last["content"] != "Results:\n1. a: 2 lines" {
		t.Errorf("unpaired results = %v", last)
	}
}

// An answer object after a few words is still the answer: its actions run.
func TestOpenAIToolsAnswerObjectAfterWordsIsTheAnswer(t *testing.T) {
	text := "Sure, here it is: {\"say\":\"reading\",\"actions\":[{\"kind\":\"read\",\"path\":\"a\"}],\"more\":true}"
	cs := newChatServer(t, func(int, map[string]any) (int, string) {
		return 200, `{"choices":[{"message":{"content":` + string(mustJSON(text)) + `},"finish_reason":"stop"}]}`
	})
	b := openaiBrain(t, cs, func(s *Spec) { s.Format = FormatTools })
	r, err := askWith(t, b, Request{})
	var ans canonAnswer
	if err != nil || json.Unmarshal([]byte(r.Text), &ans) != nil || len(ans.Actions) != 1 || !ans.More {
		t.Errorf("text = %q, err = %v", r.Text, err)
	}
}

func TestAnswerJSONOnOddTexts(t *testing.T) {
	for _, s := range []string{"", "} then {", "no braces", "{not json}", "a } b { c"} {
		if _, ok := AnswerJSON(s); ok {
			t.Errorf("AnswerJSON(%q) found an answer", s)
		}
	}
}

func TestAnswerJSONFindsTheObjectThatClosesTheText(t *testing.T) {
	obj := `{"say":"a","actions":[{"kind":"run","cmd":"echo '{\"say\":\"in a string\"}'"}]}`
	for name, text := range map[string]string{
		"bare":             obj,
		"fenced":           "```json\n" + obj + "\n```",
		"words before":     "Sure, here it is:\n\n" + obj,
		"closing fence":    obj + "\n```",
		"words, a fence":   "Sure:\n```json\n" + obj + "\n```\n",
		"a brace in words": "Use {x} and then: " + obj,
	} {
		if got, ok := AnswerJSON(text); !ok || got != obj {
			t.Errorf("%s: AnswerJSON = %q, %v", name, got, ok)
		}
	}
	// Words after the object, or an object that is only quoted, are not an answer:
	// an example in prose must never run.
	for name, text := range map[string]string{
		"two answers":          `{"say":"a"}{"say":"b"}`,
		"cut off":              `words {"say":"a","actions":[{"kind":"run"`,
		"starts inside":        `words","actions":[{"kind":"run","cmd":"ls"}],"more":true}`,
		"no answer keys":       `{"more":true}`,
		"words after":          obj + "\nthanks",
		"an example in prose":  `The protocol wants e.g. {"say":"x","actions":[{"kind":"run","cmd":"rm -rf build"}],"more":true}. First I'll read the Makefile.`,
		"a fixture then words": "Here is the fixture:\n```json\n{\"say\":\"hello\"}\n```\nNext I'll add it.",
	} {
		if got, ok := AnswerJSON(text); ok {
			t.Errorf("%s: found %q", name, got)
		}
	}
}

// Claude's tool-call markup before the object is not words: the brain meant to
// call a tool, and the object after it is filler. The real text of round 9 of
// transcript 20261217-215418-1111133558 (eleven empty <invoke> blocks, then
// {"say": "x", "actions": []}) ended a turn "done" with five files uncommitted.
func TestAnswerJSONRefusesToolMarkupBeforeTheObject(t *testing.T) {
	obj := `{"say":"a","actions":[]}`
	texts := map[string]string{}
	for _, m := range []string{`<invoke name="run">`, `<parameter name="cmd">ls</parameter>`, `<function_calls>`, `</invoke>`, `</parameter>`, `</function_calls>`} {
		texts[m] = "I'll start.\n" + m + "\n" + obj
	}
	for name, text := range texts {
		if got, ok := AnswerJSON(text); ok {
			t.Errorf("%s: found %q", name, got)
		}
	}
	// Empty blocks before a say are dropped: TestAnswerJSONReadsAnAnswerAfterEmptyToolBlocks.
	// Plain words, and angle brackets that are not tool markup, stay accepted.
	for name, text := range map[string]string{
		"prose":  "First I will read it.\n" + obj,
		"a type": "Use Map<string, int> and <br> here:\n" + obj,
		"bare":   obj,
	} {
		if got, ok := AnswerJSON(text); !ok || got != obj {
			t.Errorf("%s: AnswerJSON = %q, %v", name, got, ok)
		}
	}
}

// Claude often writes an empty <invoke> </invoke> before a correct answer
// (20 of 170 calls measured, 2026-12-17). An object that carries work is the
// answer: its actions run, or it asks for the next round.
func TestAnswerJSONAcceptsAnObjectWithWorkAfterToolMarkup(t *testing.T) {
	for name, obj := range map[string]string{
		"actions":         `{"say":"..","actions":[{"kind":"read","path":"a"}],"more":true}`,
		"actions no more": `{"say":"..","actions":[{"kind":"read","path":"a"}]}`,
		"more only":       `{"say":"..","actions":[],"more":true}`,
	} {
		for _, pre := range []string{"<invoke> </invoke>\n", "<invoke name=\"x\">\n</invoke>\n\n", "I'll look.\n<function_calls>\n"} {
			if got, ok := AnswerJSON(pre + obj); !ok || got != obj {
				t.Errorf("%s after %q: AnswerJSON = %q, %v", name, pre, got, ok)
			}
		}
	}
}

// Claude writes an empty tool-call block (an <invoke> with nothing in it, or its
// <function_calls> wrapper) before a plain answer. The block is dropped and the
// answer is read as it is (docs/brains.md, "Answer format").
func TestAnswerJSONReadsAnAnswerAfterEmptyToolBlocks(t *testing.T) {
	obj := `{"say":"done"}`
	for name, text := range map[string]string{
		"invoke, a line break": "<invoke name=\"x\">\n</invoke>\n" + obj,
		"invoke, a space":      "<invoke> </invoke>\n" + obj,
		"wrapped":              "<function_calls>\n<invoke name=\"x\">\n</invoke>\n</function_calls>\n" + obj,
		"two after words":      "I'll look.\n<invoke name=\"x\">\n</invoke>\n<invoke name=\"y\">\n</invoke>\n" + obj,
	} {
		if got, ok := AnswerJSON(text); !ok || got != obj {
			t.Errorf("%s: AnswerJSON = %q, %v", name, got, ok)
		}
	}
	real, err := os.ReadFile("testdata/round9-invoke-then-say.txt")
	if err != nil {
		t.Fatal(err)
	}
	if got, ok := AnswerJSON(string(real)); !ok || !strings.Contains(got, `"actions"`) {
		t.Errorf("round 9: AnswerJSON = %q, %v", got, ok)
	}
}

// An <invoke> with a parameter is a call the brain meant to make: it is not
// dropped, so the answer after it is filler, as before.
func TestAnswerJSONKeepsAnInvokeWithParameters(t *testing.T) {
	obj := `{"say":"done"}`
	for name, text := range map[string]string{
		"parameter": `<invoke name="run"><parameter name="cmd">ls</parameter></invoke>` + "\n" + obj,
		"wrapper":   "<function_calls>\n<invoke name=\"run\"><parameter name=\"cmd\">ls</parameter></invoke>\n</function_calls>\n" + obj,
	} {
		if got, ok := AnswerJSON(text); ok {
			t.Errorf("%s: found %q", name, got)
		}
	}
}

// HasEmptyToolBlock is true for an empty block and for the wrapper of nothing,
// and false for a call with a parameter and for a plain answer.
func TestHasEmptyToolBlock(t *testing.T) {
	if !HasEmptyToolBlock("I'll look.\n<invoke name=\"x\">\n</invoke>") || !HasEmptyToolBlock("<function_calls>\n</function_calls>") {
		t.Error("an empty block is not seen")
	}
	if HasEmptyToolBlock(`{"say":"done"}`) || HasEmptyToolBlock(`<invoke name="run"><parameter name="cmd">ls</parameter></invoke>`) {
		t.Error("a call or a plain answer is seen as an empty block")
	}
}

// A long text full of braces is read in a time that does not grow with its
// square: 200 KB of nested answers that never close, and of bare braces.
func TestAnswerJSONIsFastOnLongBraceTexts(t *testing.T) {
	for name, text := range map[string]string{
		"nested answers": strings.Repeat(`{"say":`, 30000) + "}",
		"bare braces":    strings.Repeat("{", 200000) + "}",
		"keyed braces":   strings.Repeat(`{"actions":[`, 16000) + "}",
	} {
		start := time.Now()
		if _, ok := AnswerJSON(text); ok {
			t.Errorf("%s: found an answer", name)
		}
		// Wide: the quadratic case took 14-26 s, and the machine is shared.
		if d := time.Since(start); d > 2*time.Second {
			t.Errorf("%s: took %v", name, d)
		}
	}
}

// An answer in words and then the object keeps its calls in the history of a
// tools server, as a bare object does.
func TestAnAnswerInWordsKeepsItsResultsInTheToolsHistory(t *testing.T) {
	words := "I'll read it.\n\n{\"say\":\"reading\",\"actions\":[{\"kind\":\"read\",\"path\":\"a\"}],\"more\":true}"
	out := toolMessages("", []Message{
		{Role: User, Text: "read a"},
		{Role: Assistant, Text: words},
		{Role: User, Text: "Results:\n1. a: 2 lines", Parts: []string{"a: 2 lines"}, Next: "Continue"},
	})
	var tool map[string]any
	for _, m := range out {
		if m["role"] == "tool" {
			tool = m
		}
	}
	if tool == nil || tool["content"] != "a: 2 lines" || tool["tool_call_id"] != "call_1_0" {
		t.Errorf("history = %v", out)
	}
}
