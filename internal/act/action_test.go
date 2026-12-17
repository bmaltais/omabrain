package act

import (
	"reflect"
	"strings"
	"testing"
)

func TestParseAnswerValid(t *testing.T) {
	tests := []struct {
		name string
		in   string
		want Answer
	}{
		{"say only", `{"say":"hi"}`, Answer{Say: "hi"}},
		{"empty object", `{}`, Answer{}},
		{"all five kinds", `{"say":"s","more":true,"actions":[
			{"kind":"read","path":"a","from":2,"lines":3},
			{"kind":"edit","path":"a","old":"x","new":""},
			{"kind":"write","path":"b","text":"t"},
			{"kind":"search","pattern":"p"},
			{"kind":"run","cmd":"ls","cwd":"d","timeout":5}]}`,
			Answer{Say: "s", More: true, Actions: []Action{
				Read{Path: "a", From: 2, Lines: 3}, Edit{Path: "a", Old: "x"}, Write{Path: "b", Text: "t"},
				Search{Pattern: "p"}, Run{Cmd: "ls", Cwd: "d", Timeout: 5}}}},
		{"code fence is tolerated", "```json\n{\"say\":\"hi\"}\n```", Answer{Say: "hi"}},
		{"bare fence", "```\n{\"say\":\"hi\"}\n```", Answer{Say: "hi"}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, err := ParseAnswer(tc.in)
			if err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(got, tc.want) {
				t.Errorf("got %+v, want %+v", got, tc.want)
			}
		})
	}
}

func TestParseAnswerRefusals(t *testing.T) {
	tests := []struct{ name, in, part string }{
		{"not JSON", `I will read the file.`, "not one JSON object"},
		{"text after", `{"say":"a"} thanks`, "text after the object"},
		{"two objects", `{"say":"a"}{"say":"b"}`, "text after the object"},
		{"null", `null`, "got null"},
		{"unknown answer field", `{"say":"a","thoughts":"b"}`, `unknown field "thoughts"`},
		{"unknown kind", `{"actions":[{"kind":"delete","path":"a"}]}`, `action 1: unknown kind "delete"`},
		{"missing kind", `{"actions":[{"path":"a"}]}`, `missing field "kind"`},
		{"unknown action field", `{"actions":[{"kind":"read","path":"a","mode":"r"}]}`, `action 1: read: unknown field "mode"`},
		{"second action named", `{"actions":[{"kind":"read","path":"a"},{"kind":"edit","path":"a","old":"x"}]}`, `action 2: edit: missing field "new"`},
		{"wrong type", `{"actions":[{"kind":"read","path":"a","from":"two"}]}`, "action 1: read:"},
		{"actions not a list", `{"actions":{"kind":"read"}}`, `"actions" must be a list`},
		{"say not a string", `{"say":3}`, `"say" must be a string`},
		{"more not a bool", `{"more":"yes"}`, `"more" must be true or false`},
		{"action not an object", `{"actions":["read a"]}`, "action 1: not an object"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			_, err := ParseAnswer(tc.in)
			if err == nil || !strings.Contains(err.Error(), tc.part) {
				t.Errorf("err = %v, want it to hold %q", err, tc.part)
			}
		})
	}
}

func TestEveryKindInTheTableHasAnActionType(t *testing.T) {
	for kind, spec := range kinds {
		fields := `{"kind":"` + kind + `"`
		for _, f := range spec.required {
			fields += `,"` + f + `":"x"`
		}
		a, err := parseAction([]byte(fields + "}"))
		if err != nil {
			t.Errorf("%s: %v", kind, err)
			continue
		}
		if a.Kind() != kind {
			t.Errorf("kind %s decoded to %T", kind, a)
		}
	}
}
