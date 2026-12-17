package brain

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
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
		req.Messages = []Message{{User, "go"}}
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
	results := "Results:\n1. read a.go: 2 lines\n1\n2\n2. run ls: exit 0\n2. not a marker\n\nContinue: go on.\n"
	_, err := askWith(t, b, Request{Messages: []Message{{User, "do it"}, {Assistant, answer}, {User, results}}})
	if err != nil {
		t.Fatal(err)
	}
	msgs := cs.bodies[0]["messages"].([]any)
	roles := make([]string, len(msgs))
	for i, m := range msgs {
		roles[i], _ = m.(map[string]any)["role"].(string)
	}
	if strings.Join(roles, ",") != "system,user,assistant,tool,tool" {
		t.Fatalf("roles = %v", roles)
	}
	asst := msgs[2].(map[string]any)
	calls := asst["tool_calls"].([]any)
	first := calls[0].(map[string]any)
	if asst["content"] != "Looking." || len(calls) != 2 || first["function"].(map[string]any)["name"] != "read" ||
		first["function"].(map[string]any)["arguments"] != `{"path":"a.go"}` {
		t.Errorf("assistant = %v", asst)
	}
	t1, t2 := msgs[3].(map[string]any), msgs[4].(map[string]any)
	if t1["tool_call_id"] != first["id"] || t2["tool_call_id"] != calls[1].(map[string]any)["id"] || t1["tool_call_id"] == t2["tool_call_id"] {
		t.Errorf("tool ids = %v %v, calls = %v", t1["tool_call_id"], t2["tool_call_id"], calls)
	}
	if !strings.HasPrefix(t1["content"].(string), "Results:\n1. read a.go") || !strings.Contains(t1["content"].(string), "1\n2") ||
		!strings.HasPrefix(t2["content"].(string), "2. run ls") || !strings.Contains(t2["content"].(string), "Continue: go on.") {
		t.Errorf("tool messages = %q, %q", t1["content"], t2["content"])
	}
}

func TestSplitResultsFallsBackToTheWholeText(t *testing.T) {
	parts := splitResults("Results:\nonly prose\n", 2)
	if len(parts) != 2 || parts[0] != "Results:\nonly prose\n" || !strings.Contains(parts[1], "first") {
		t.Errorf("parts = %q", parts)
	}
}

func TestOpenAIFormatNeedsAProtocolAndFallsBackToText(t *testing.T) {
	cs := newChatServer(t, func(int, map[string]any) (int, string) { return 200, okBody })
	b := openaiBrain(t, cs, func(s *Spec) { s.Format = FormatSchema })
	if _, err := b.Ask(context.Background(), Request{Messages: []Message{{User, "hi"}}}); err != nil {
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
	r, err := b.Ask(context.Background(), Request{Messages: []Message{{User, "hi"}}, Effort: "low"})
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
		if _, err := b.Ask(context.Background(), Request{Messages: []Message{{User, "hi"}}, Effort: "low"}); err != nil {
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
		if _, err := b.Ask(context.Background(), Request{Messages: []Message{{User, "hi"}}}); err != nil {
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
	r, err := b.Ask(context.Background(), Request{Messages: []Message{{User, "hi"}}, Effort: "low"})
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
	b := openaiBrain(t, cs, nil)
	_, err := b.Ask(context.Background(), Request{Messages: []Message{{User, "hi"}}})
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
	if _, err := b.Ask(context.Background(), Request{Messages: []Message{{User, "hi"}}}); err == nil || !strings.Contains(err.Error(), "also with thinking off") {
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
		if _, err := b.Ask(context.Background(), Request{System: system, Messages: []Message{{User, "go"}}, Protocol: p}); err != nil {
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
