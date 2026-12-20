package brain

import (
	"bytes"
	"encoding/json"
	"strings"
)

// grok speaks ACP too (`grok agent stdio`, docs/brains.md, "Grok native"). As a
// native brain it runs its own tools when the client offers no fs and no
// terminal, and asks session/request_permission for an edit, a shell command, a
// fetch, a sub-agent and the meta-tool use_tool, not for a read (probed
// 2026-12-18, grok 1.0.106). The stream differs from copilot's in what the
// parser reads: no session events, a message in chunks that carry no id, the
// sub-agents' own messages in the same stream, and the usage in the response to
// the prompt.

// grokDollarTicks is how many `costUsdTicks` make a dollar (xAI's unit: 10^-10).
const grokDollarTicks = 1e10

// parseGrokNative reads the lines of one prompt of `grok agent stdio` in native
// mode. The answer is the text of the last message of the main session: its
// message chunks come with no id, so a message is the run of chunks between two
// tool calls, and the chunks of a sub-agent's session (another sessionId) are
// left out. The tokens, the cost and the context are the response's `_meta` (the
// usage of the prompt, which is the prompt's own and not a sum since the start).
func parseGrokNative(out []byte) (Reply, error) {
	type event struct {
		session, text string // a message chunk's text; "" for a tool call
		tool          bool
	}
	var (
		r     Reply
		stop  string
		ended bool
		main  string // the main session, as the response to the prompt names it
		seen  []event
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
				Stop string `json:"stopReason"`
				Meta struct {
					Session     string `json:"sessionId"`
					Model       string `json:"modelId"`
					TotalTokens int    `json:"totalTokens"`
					Usage       struct {
						In         int   `json:"inputTokens"`
						Out        int   `json:"outputTokens"`
						CacheRead  int   `json:"cachedReadTokens"`
						CacheWrite int   `json:"cacheCreationTokens"`
						Ticks      int64 `json:"costUsdTicks"`
					} `json:"usage"`
				} `json:"_meta"`
			}
			if json.Unmarshal(m.Result, &res) == nil && res.Stop != "" {
				stop, ended, main = res.Stop, true, res.Meta.Session
				u := res.Meta.Usage
				r.TokensIn, r.CacheRead, r.CacheWrite, r.TokensOut = u.In, u.CacheRead, u.CacheWrite, u.Out
				r.CostUSD = float64(u.Ticks) / grokDollarTicks
				r.Model, r.Context = res.Meta.Model, res.Meta.TotalTokens
			}
		case m.Method == "session/update":
			var p struct {
				Session string        `json:"sessionId"`
				Update  acpUpdateBody `json:"update"`
			}
			if json.Unmarshal(m.Params, &p) != nil {
				continue
			}
			switch p.Update.Kind {
			case "agent_message_chunk":
				seen = append(seen, event{session: p.Session, text: p.Update.Content.Text})
			case "tool_call":
				seen = append(seen, event{session: p.Session, tool: true})
			}
		}
	}
	if !ended {
		return Reply{}, ErrNoResult
	}
	// The answer is the last message of the main session that has words: the run of
	// its chunks after its last tool call, else the run before that.
	runs := []string{""}
	for _, e := range seen {
		switch {
		case e.session != main:
		case e.tool:
			runs = append(runs, "")
		default:
			runs[len(runs)-1] += e.text
		}
	}
	for i := len(runs) - 1; i >= 0; i-- {
		if strings.TrimSpace(runs[i]) != "" {
			r.Text = runs[i]
			break
		}
	}
	r.Refused = stop == "refusal"
	r.Truncated = stop == "max_tokens" || stop == "max_turn_requests"
	r.Unfinished = stop == "cancelled" // a refused call, or the CLI's own end of the prompt
	r.Format = FormatNative
	quotaNotice(&r)
	return r, nil
}
