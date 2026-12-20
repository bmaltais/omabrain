package brain

import (
	"bytes"
	"encoding/json"
	"strings"
)

// agy (Google's Antigravity CLI) speaks ACP too (`agy acp`, docs/brains.md,
// "Agy native"). As a native brain it runs its own tools when the client offers no
// fs and no terminal. Its stream differs from grok's and copilot's in what the
// parser reads: a message's chunks carry a `messageId` ("step-7"), a tool call
// names itself in `name` (read_file, write_file, edit_file, run_command, ...),
// the request ids of its permission requests are strings, and the usage is in
// the response to the prompt (`usage`) and in `usage_update` notifications (the
// context's size so far, and its limit). It reports no cost: a subscription.

// parseAgyNative reads the lines of one prompt of `agy acp` in native mode. The
// answer is the text of the last message that has words (messages are told
// apart by their ids; the tool calls come between them). The tokens are the
// response's `usage`, summed over the prompt's model calls: the input does not
// count the cached part, and the output counts the thinking. The context is the
// last `usage_update`'s `used`, and the window its `size`.
func parseAgyNative(out []byte) (Reply, error) {
	var (
		r     Reply
		order []string // message ids, in order of arrival
		texts = map[string]*strings.Builder{}
		stop  string
		ended bool
	)
	for _, line := range bytes.Split(out, []byte("\n")) {
		m, ok := decodeACP(line)
		if !ok {
			continue
		}
		switch {
		case m.response():
			if m.Error != nil {
				return Reply{}, cliFailure("the CLI failed", m.Error.Message)
			}
			var res struct {
				Stop  string `json:"stopReason"`
				Usage struct {
					In         int `json:"inputTokens"`
					Out        int `json:"outputTokens"`
					CacheRead  int `json:"cachedReadTokens"`
					CacheWrite int `json:"cachedWriteTokens"`
				} `json:"usage"`
			}
			if json.Unmarshal(m.Result, &res) == nil && res.Stop != "" {
				stop, ended = res.Stop, true
				u := res.Usage
				r.TokensIn, r.TokensOut, r.CacheRead, r.CacheWrite = u.In, u.Out, u.CacheRead, u.CacheWrite
			}
		case m.Method == "session/update":
			var p struct {
				Update struct {
					acpUpdateBody
					Used int `json:"used"`
					Size int `json:"size"`
				} `json:"update"`
			}
			if json.Unmarshal(m.Params, &p) != nil {
				continue
			}
			switch u := p.Update; u.Kind {
			case "usage_update":
				r.Context, r.Window = u.Used, u.Size
			case "agent_message_chunk":
				id := u.MessageID
				b := texts[id]
				if b == nil {
					b = &strings.Builder{}
					texts[id], order = b, append(order, id)
				}
				b.WriteString(u.Content.Text)
			}
		}
	}
	if !ended {
		return Reply{}, ErrNoResult
	}
	for i := len(order) - 1; i >= 0; i-- {
		if text := texts[order[i]].String(); strings.TrimSpace(text) != "" {
			r.Text = text
			break
		}
	}
	r.Refused = stop == "refusal"
	r.Truncated = stop == "max_tokens" || stop == "max_turn_requests"
	r.Unfinished = stop == "cancelled"
	r.Format = FormatNative
	quotaNotice(&r)
	return r, nil
}
