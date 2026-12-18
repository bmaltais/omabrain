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
		{"all kinds", `{"say":"s","more":true,"actions":[
			{"kind":"read","path":"a","from":2,"lines":3},
			{"kind":"edit","path":"a","old":"x","new":""},
			{"kind":"write","path":"b","text":"t"},
			{"kind":"search","pattern":"p"},
			{"kind":"run","cmd":"ls","cwd":"d","timeout":5},
			{"kind":"subagent","agent":"reviewer","description":"inspect parser","prompt":"trace parser errors"}]}`,
			Answer{Say: "s", More: true, Actions: []Action{
				Read{Path: "a", From: 2, Lines: 3}, Edit{Path: "a", Old: "x"}, Write{Path: "b", Text: "t"},
				Search{Pattern: "p"}, Run{Cmd: "ls", Cwd: "d", Timeout: 5},
				Subagent{Agent: "reviewer", Description: "inspect parser", Prompt: "trace parser errors"}}}},
		{"code fence is tolerated", "```json\n{\"say\":\"hi\"}\n```", Answer{Say: "hi"}},
		{"bare fence", "```\n{\"say\":\"hi\"}\n```", Answer{Say: "hi"}},
		// The shapes claude answered in on 2026-12-17, from the transcripts of that
		// day (docs/decisions.md): each cost a repair, and a restart before the
		// live process outlived one.
		{"words, then the object", "The hangup test is pre-existing (my change only touches `cmd/omabrain`). Let me confirm, then commit.\n\n" +
			`{"say":"Verifying my module.","actions":[{"kind":"run","cmd":"go test -count=1 ./cmd/omabrain/ -v 2>&1"},{"kind":"run","cmd":"bash scripts/check.sh 2>&1 | tail -1"}],"more":true}`,
			Answer{Say: "Verifying my module.", More: true, Actions: []Action{Run{Cmd: "go test -count=1 ./cmd/omabrain/ -v 2>&1"}, Run{Cmd: "bash scripts/check.sh 2>&1 | tail -1"}}}},
		{"the object, then a closing fence", `{"say": "Looking at main.go.", "actions": [{"kind": "search", "pattern": "func add|add\\(", "path": "."}, {"kind": "read", "path": "main.go"}], "more": true}` + "\n```",
			Answer{Say: "Looking at main.go.", More: true, Actions: []Action{Search{Pattern: `func add|add\(`, Path: "."}, Read{Path: "main.go"}}}},
		{"words with braces, then the object", "Use {x} here.\n{\"say\":\"ok\"}", Answer{Say: "ok"}},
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
		{"an example quoted in words that go on", `The protocol wants e.g. {"say":"x","actions":[{"kind":"run","cmd":"rm -rf build"}],"more":true}. First I'll read the Makefile.`, "not one JSON object"},
		{"a fixture shown, then words", "Here is the fixture:\n```json\n{\"say\":\"hello\"}\n```\nNext I'll add it.", "not one JSON object"},
		{"text after", `{"say":"a"} thanks`, "text after the object"},
		{"two answers in words", `First {"say":"a"} or {"say":"b"}.`, "not one JSON object"},
		// Claude's own markup for a tool call, with its filler: not a format this
		// protocol defines, so it is asked again and never read as actions.
		{"invoke markup", "I'll start with the branch state.\n\n\n<invoke name=\"run\">\n<parameter name=\"cmd\">git status --short | head</parameter>\n</invoke>\n<br>\n<invoke name=\"run\">\n<parameter name=\"cmd\">echo stop</parameter>\n</invoke>", "not one JSON object"},
		// Round 9 (an empty block, then a say) is read as an answer now: the block is
		// dropped, and a build turn's nudge is tested in toolblock_test.go.
		{"an answer that starts in the middle", `The race is in the second select. Let me restructure.","actions":[{"kind":"edit","path":"hangup.go","old":"a","new":"b"}],"more":true}`, "not one JSON object"},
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
