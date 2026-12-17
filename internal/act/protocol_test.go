package act

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/bmaltais/omabrain/internal/brain"
)

func TestEveryKindIsAFunctionAndAVariantOfTheSchema(t *testing.T) {
	p := Protocol()
	if len(p.Tools) != len(kinds) {
		t.Fatalf("%d tools for %d kinds", len(p.Tools), len(kinds))
	}
	for _, tool := range p.Tools {
		spec, ok := kinds[tool.Name]
		if !ok || tool.Description != spec.desc || tool.Description == "" {
			t.Errorf("tool %q: description %q", tool.Name, tool.Description)
		}
		data, err := json.Marshal(tool.Parameters)
		if err != nil {
			t.Fatal(err)
		}
		var params struct {
			Properties map[string]struct{ Type string }
			Required   []string
			Additional bool `json:"additionalProperties"`
		}
		if err := json.Unmarshal(data, &params); err != nil || params.Additional {
			t.Fatalf("tool %q: %s (%v)", tool.Name, data, err)
		}
		for _, f := range append(append([]string{}, spec.required...), spec.optional...) {
			if params.Properties[f].Type == "" {
				t.Errorf("tool %q: field %q is not in %s", tool.Name, f, data)
			}
		}
		if strings.Join(params.Required, ",") != strings.Join(spec.required, ",") {
			t.Errorf("tool %q: required = %v, want %v", tool.Name, params.Required, spec.required)
		}
	}
}

func TestSchemaIsOneAnswerObjectWithSayBeforeActions(t *testing.T) {
	data, err := json.Marshal(Protocol().Schema)
	if err != nil {
		t.Fatal(err)
	}
	text := string(data)
	say, actions, more := strings.Index(text, `"say"`), strings.Index(text, `"actions"`), strings.Index(text, `"more"`)
	if say < 0 || say > actions || actions > more {
		t.Errorf("the keys are not in the order say, actions, more: %s", text[:200])
	}
	for name := range kinds {
		if !strings.Contains(text, `"enum":["`+name+`"]`) {
			t.Errorf("the schema has no variant for %q", name)
		}
	}
	if !strings.Contains(text, `"integer"`) {
		t.Error("no integer field in the schema")
	}
	// What a constrained server writes must parse as an answer.
	if _, err := ParseAnswer(`{"say":"s","actions":[{"kind":"read","path":"a.go","from":3},{"kind":"run","cmd":"ls"}],"more":true}`); err != nil {
		t.Error(err)
	}
}

// formatBrain answers with a fixed format, as an openai brain in tools mode does.
type formatBrain struct {
	replies []string
	seen    []brain.Request
}

func (f *formatBrain) Ask(_ context.Context, req brain.Request) (brain.Reply, error) {
	f.seen = append(f.seen, req)
	return brain.Reply{Text: f.replies[len(f.seen)-1], Format: brain.FormatTools, Thinking: brain.ThinkingOff}, nil
}

func TestLoopSendsTheProtocolAndWordsItsMessagesForTools(t *testing.T) {
	b := &formatBrain{replies: []string{
		`{"say":"","actions":[{"kind":"read","path":"nope.txt"}],"more":true}`,
		`{"say":"x","actions":[{"kind":"read"}],"more":true}`, // not valid: a repair
		`{"say":"done","actions":[],"more":false}`,
	}}
	loop, _ := newLoop(t, b)
	var calls []Call
	loop.OnCall = func(c Call) { calls = append(calls, c) }
	if _, err := loop.Run(context.Background(), "go"); err != nil {
		t.Fatal(err)
	}
	if len(b.seen) != 3 {
		t.Fatalf("%d calls", len(b.seen))
	}
	for _, r := range b.seen {
		if r.Protocol != Protocol() {
			t.Fatal("a request went without the protocol")
		}
	}
	// The results message holds both wordings; each brain sends its own.
	results := b.seen[1].Messages[len(b.seen[1].Messages)-1]
	if !strings.Contains(results.Next, "call the next functions") || strings.Contains(results.Next, "JSON object") || len(results.Parts) != 1 {
		t.Errorf("the results message words the JSON format to a tools brain: %+v", results)
	}
	if !strings.Contains(results.Text, "one JSON object") {
		t.Errorf("a text brain is not told to answer the JSON object: %q", results.Text)
	}
	repair := b.seen[2].Last()
	if !strings.Contains(repair, "none of its calls ran") || strings.Contains(repair, "JSON object") {
		t.Errorf("repair = %q", repair)
	}
	if calls[0].Format != brain.FormatTools || calls[0].Thinking != brain.ThinkingOff {
		t.Errorf("call = %+v", calls[0])
	}
}

func TestTheFunctionsSystemTextNamesEveryKindAndWritesNoJSON(t *testing.T) {
	p := Protocol()
	if p.JSONSystem != System || p.ToolsSystem != ToolsSystem {
		t.Fatal("the protocol does not carry both system texts")
	}
	for name := range kinds {
		if !strings.Contains(ToolsSystem, name) {
			t.Errorf("the functions system text does not name %q", name)
		}
	}
	if strings.Contains(ToolsSystem, `{"`) {
		t.Error("the functions system text shows a JSON object")
	}
}
