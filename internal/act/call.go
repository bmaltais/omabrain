package act

import (
	"time"

	"github.com/bmaltais/omabrain/internal/brain"
)

// CallKind says why a call to a brain was made.
type CallKind string

const (
	CallRound    CallKind = "round"    // the first ask of a round
	CallRepair   CallKind = "repair"   // after an answer that did not parse: the refusal is sent back
	CallNudge    CallKind = "nudge"    // after an answer that declined the request
	CallFallback CallKind = "fallback" // the first ask of a brain that took over after a failure
)

// Call is one ask of a brain, for the transcript (docs/data-model.md, "Transcript"):
// what the brain was sent that its process had not seen, and what it answered.
// A failed call is a Call too, with Err set.
type Call struct {
	Time                time.Time
	Round               int // the round the call belongs to, from 1
	Kind                CallKind
	Brain               string // the brain's name
	Model               string // the model that answered, else the one asked for
	Effort              string
	Replayed            bool            // a new process was started in the middle of the task and sent the earlier messages
	Sent                []brain.Message // the messages sent that the brain had not seen
	Raw                 string          // the brain's reply text, as it came
	Truncated           bool            // the output cap cut the reply off
	Format, Thinking    string          // the answer format and the thinking switch the call used ("" when the brain has none)
	Err                 string          // why the call failed; "" when it answered
	Secs                float64         // wall time of the call
	TokensIn, TokensOut int
	CacheRead           int // the part of TokensIn read from the prompt cache; 0 when the brain does not say
	CacheWrite          int // the part of TokensIn written to it
	CostUSD             float64
	Tools               []brain.ToolCall // the calls a native brain ran by itself, whole, also when the call failed after some
}

// newCall describes one ask. msgs is what the request held; reply.Fresh says
// how many of its last messages the transport sent. A failed call did not
// report, so it shows every message: an upper bound.
func newCall(round int, kind CallKind, p Pick, msgs []brain.Message, start time.Time, reply brain.Reply, err error) Call {
	c := Call{Time: start, Round: round, Kind: kind, Brain: p.Name, Model: p.Model, Effort: p.Effort,
		Sent: msgs, Secs: time.Since(start).Seconds()}
	c.Tools = reply.Tools
	if err != nil {
		c.Err = err.Error()
		return c
	}
	if reply.Fresh > 0 && reply.Fresh <= len(msgs) {
		c.Sent = msgs[len(msgs)-reply.Fresh:]
	}
	if reply.Model != "" {
		c.Model = reply.Model
	}
	if reply.Effort != "" {
		c.Effort = reply.Effort
	}
	c.Replayed, c.Raw, c.Truncated = reply.Replayed, reply.Text, reply.Truncated
	c.Format, c.Thinking = reply.Format, reply.Thinking
	c.TokensIn, c.TokensOut, c.CostUSD = reply.TokensIn, reply.TokensOut, reply.CostUSD
	c.CacheRead, c.CacheWrite = reply.CacheRead, reply.CacheWrite
	return c
}
