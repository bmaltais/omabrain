package brain

import (
	"errors"
	"strings"
	"testing"
)

// A CLI that says its quota is spent must come back as ErrQuota from every
// parser, so the brain goes down and is not retried at higher effort.
func TestEveryCLIReportsASpentQuota(t *testing.T) {
	chunk := func(id, text string) string {
		m := ""
		if id != "" {
			m = `"messageId":"` + id + `",`
		}
		return `{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"s","update":{"sessionUpdate":"agent_message_chunk",` + m + `"content":{"type":"text","text":"` + text + `"}}}}` + "\n"
	}
	const done = `{"jsonrpc":"2.0","id":3,"result":{"stopReason":"end_turn"}}` + "\n"
	const grokDone = `{"jsonrpc":"2.0","id":3,"result":{"stopReason":"end_turn","_meta":{"sessionId":"s"}}}` + "\n"
	rpc := `{"jsonrpc":"2.0","id":3,"error":{"code":-32000,"message":"You have exceeded your monthly quota"}}` + "\n"
	quota := "Error: You have exceeded your monthly quota (Request ID: x)"
	claude := `{"type":"result","subtype":"success","is_error":true,"result":"You've hit your limit · resets 3pm"}` + "\n"
	said := func(profile, lines string) (Reply, error) {
		return dialectOf(t, profile, nil).reply([]byte(lines))
	}
	failed := func(profile, lines string) error { _, err := said(profile, lines); return err }
	cases := map[string]func() error{
		"copilot, JSON-RPC error": func() error { return failed("copilot", rpc) },
		"grok, JSON-RPC error":    func() error { return failed("grok-native", rpc) },
		"agy, JSON-RPC error":     func() error { return failed("agy-native", rpc) },
		"claude result":           func() error { return failed("claude", claude) },
		"claude native result":    func() error { return failed("claude-native", claude) },
		"grok chunk":              func() error { return failed("grok-native", chunk("", quota)+grokDone) },
		"agy chunk":               func() error { return failed("agy-native", chunk("m", quota)+done) },
		"copilot native chunk":    func() error { return failed("copilot-native", chunk("", quota)+done) },
	}
	for name, run := range cases {
		if err := run(); !errors.Is(err, ErrQuota) {
			t.Errorf("%s: err = %v, want ErrQuota", name, err)
		}
	}
	// A real answer that mentions a quota is still an answer.
	r, err := said("agy-native", chunk("m", "The quota check is in billing.go")+done)
	if err != nil || !strings.Contains(r.Text, "quota check") {
		t.Errorf("answer %+v, err %v", r, err)
	}
}

func TestAQuotaEndsATurnThatRanTools(t *testing.T) {
	r := Reply{Notice: "Error: You have exceeded your monthly quota", Tools: []ToolCall{{ID: "1"}}}
	if err := nativeReply(&r, nil); !errors.Is(err, ErrQuota) {
		t.Errorf("err = %v, want ErrQuota", err)
	}
}

func TestOtherLimitsAreNotQuota(t *testing.T) {
	for _, text := range []string{"Context limit reached", "max turns limit reached", "token limit reached", "model not found"} {
		if isQuota(text) {
			t.Errorf("%q is not a spent quota", text)
		}
	}
}
