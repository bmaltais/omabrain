package brain

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// claude-thinking.jsonl is written by hand in the shape of claude's partial
// messages (as claude-answer.jsonl has them): a thinking block of two deltas,
// then a text block that holds the reply, cut inside a word.

func TestClaudeDeltaReadsTheReplyAndTheThinking(t *testing.T) {
	var reply, thinking strings.Builder
	for _, line := range strings.Split(string(fixture(t, "claude-thinking.jsonl")), "\n") {
		kind, chunk := claudeDelta([]byte(line))
		switch kind {
		case TextReply:
			reply.WriteString(chunk)
		case TextThinking:
			thinking.WriteString(chunk)
		}
	}
	if got, want := thinking.String(), "Let me think. The user wants a greeting."; got != want {
		t.Errorf("thinking = %q, want %q", got, want)
	}
	if got, want := reply.String(), `{"say":"hello\nworld","actions":[],"more":false}`; got != want {
		t.Errorf("reply = %q, want %q", got, want)
	}
}

func TestClaudeDeltaIgnoresEveryOtherLine(t *testing.T) {
	for _, line := range strings.Split(string(fixture(t, "claude-answer.jsonl")), "\n") {
		if kind, chunk := claudeDelta([]byte(line)); kind == TextThinking || kind == TextReply && !strings.Contains(line, "text_delta") {
			t.Errorf("line %.60q gave %q %q", line, kind, chunk)
		}
	}
	for _, line := range []string{"", "not json", `{"type":"stream_event","event":{"type":"content_block_delta","delta":{"type":"input_json_delta","partial_json":"{}"}}}`} {
		if kind, chunk := claudeDelta([]byte(line)); kind != "" || chunk != "" {
			t.Errorf("line %q gave %q %q", line, kind, chunk)
		}
	}
}

// streamed asks a fake claude that plays the thinking fixture, and returns the
// reply, the pieces that OnText heard and the argv the CLI was given.
func streamed(t *testing.T, thinking bool) (Reply, []string, string) {
	t.Helper()
	exe, rec := fakeCLI(t, "cat "+streamPath("claude-thinking.jsonl")+"\n")
	var heard []string
	req := Request{System: "SYS", Messages: []Message{{Role: User, Text: "PROMPT"}}, Model: "haiku", Thinking: thinking,
		OnText: func(kind TextKind, chunk string) { heard = append(heard, string(kind)+":"+chunk) }}
	reply, err := newFake(t, exe).Ask(context.Background(), req)
	if err != nil {
		t.Fatal(err)
	}
	argv, _ := os.ReadFile(filepath.Join(rec, "argv"))
	return reply, heard, string(argv)
}

func TestAClaudeCallStreamsTheReplyAndTheThinkingAsTheyArrive(t *testing.T) {
	reply, heard, _ := streamed(t, true)
	want := []string{"thinking:Let me think. ", "thinking:The user wants a greeting.", `reply:{"say":"hel`, `reply:lo\nworld","actions":[],"more":false}`}
	if !slices.Equal(heard, want) {
		t.Errorf("heard %q, want %q", heard, want)
	}
	if want := `{"say":"hello\nworld","actions":[],"more":false}`; reply.Text != want {
		t.Errorf("the reply is still read from the whole stream: %q, want %q", reply.Text, want)
	}
}

func TestTheThinkingSettingIsAskedOnlyWhenWanted(t *testing.T) {
	_, _, on := streamed(t, true)
	_, _, off := streamed(t, false)
	if !strings.Contains(on, "--settings\n{\"showThinkingSummaries\":true}\n") {
		t.Errorf("thinking asked for, but argv has no setting: %q", on)
	}
	if strings.Contains(off, "--settings") {
		t.Errorf("thinking not asked for, but argv has a setting: %q", off)
	}
}
