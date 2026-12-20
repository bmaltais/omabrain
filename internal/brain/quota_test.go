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
	cases := map[string]func() error{
		"copilot, JSON-RPC error": func() error { _, err := parseCopilotACP([]byte(rpc), false); return err },
		"grok, JSON-RPC error":    func() error { _, err := parseGrokNative([]byte(rpc)); return err },
		"agy, JSON-RPC error":     func() error { _, err := parseAgyNative([]byte(rpc)); return err },
		"claude result":           func() error { _, err := parseClaudeStream([]byte(claude)); return err },
		"claude native result":    func() error { _, err := parseClaudeNative([]byte(claude)); return err },
		"grok chunk":              func() error { return nativeOf(parseGrokNative([]byte(chunk("", quota) + grokDone))) },
		"agy chunk":               func() error { return nativeOf(parseAgyNative([]byte(chunk("m", quota) + done))) },
		"copilot native chunk":    func() error { return nativeOf(parseCopilotNative([]byte(chunk("", quota) + done))) },
	}
	for name, run := range cases {
		if err := run(); !errors.Is(err, ErrQuota) {
			t.Errorf("%s: err = %v, want ErrQuota", name, err)
		}
	}
	// A real answer that mentions a quota is still an answer.
	r, err := parseAgyNative([]byte(chunk("m", "The quota check is in billing.go") + done))
	if err != nil || nativeOf(r, err) != nil || !strings.Contains(r.Text, "quota check") {
		t.Errorf("answer %+v, err %v", r, err)
	}
}

// nativeOf is the error a native brain's reply gives, as the CLI wrapper sees it.
func nativeOf(r Reply, err error) error {
	if err != nil {
		return err
	}
	return nativeReply(&r, &liveProc{})
}

func TestAQuotaEndsATurnThatRanTools(t *testing.T) {
	r := Reply{Notice: "Error: You have exceeded your monthly quota", Tools: []ToolCall{{ID: "1"}}}
	if err := nativeReply(&r, &liveProc{}); !errors.Is(err, ErrQuota) {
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
