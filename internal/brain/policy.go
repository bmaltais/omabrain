package brain

import (
	"context"

	"github.com/bmaltais/omabrain/internal/hook"
)

// The policy step of a native brain: what a dialect (acp.go, claude_native.go)
// reads from a line of its CLI's stream becomes neutral events, one step applies
// approval, refusal and child-turn routing to them, and the dialect encodes the
// verdict (GLOSSARY.md, "dialect", "event", "verdict").

// event is one thing a line says. Exactly one field is set.
type event struct {
	Update   *ToolCall // a call that appeared, ended or was judged, to be told of: a copy
	Decision *decision // the CLI waits for a verdict
}

// decision is a call that waits for a verdict.
type decision struct {
	Call    *ToolCall        // the call in the book, judged (Denied), which the verdict may change
	Agent   *SubagentRequest // set when the call starts a child turn
	Refused string           // when Call is nil: why the request cannot be judged
	Uses    []hook.Call      // the call as the PreToolUse hooks are asked about it
}

// verdict is the answer to a decision. A dialect that can say why (claude) tells
// the model; a child turn's report travels there.
type verdict struct {
	Allow bool
	Why   string // why the call is refused; for a routed child turn, its report
}

// policy is the step for one prompt: its hooks, and how the dialect treats a child turn.
type policy struct {
	onTool     func(ToolCall)
	preTool    hook.Check // the person's PreToolUse hooks; nil for none
	onSubagent func(context.Context, SubagentRequest) SubagentResult
	// agents are omabrain's agent definitions the CLI was told of.
	agents map[string]bool
	// ownAgents says the CLI has sub-agents of its own (claude): only a call that
	// names one of agents is routed, and the CLI runs the others. Without it every
	// child-turn call is routed, or refused when nothing can run it.
	ownAgents bool
	// reports says a refusal carries its reason to the model, so a routed child's
	// report is the answer and the refusal does not end the prompt (ToolCall.Reported).
	reports bool
}

// apply tells of the updates of a line and decides its request. decided is false
// when the line asked for nothing.
func (s policy) apply(ctx context.Context, events []event) (v verdict, decided bool) {
	for _, e := range events {
		if e.Update != nil {
			s.hear(*e.Update)
		}
		if e.Decision != nil {
			v, decided = s.decide(ctx, *e.Decision), true
		}
	}
	return v, decided
}

func (s policy) hear(c ToolCall) {
	if s.onTool != nil {
		s.onTool(c)
	}
}

// decide gives the verdict on a call. The person's hooks are asked about a call
// the CLI is to run itself. A child turn that is allowed is run here when it is
// routed: the CLI's own run of it is refused, and no hook is asked about it.
func (s policy) decide(ctx context.Context, d decision) verdict {
	call := d.Call
	if call == nil {
		return verdict{Why: d.Refused}
	}
	routed := d.Agent != nil && s.onSubagent != nil && (!s.ownAgents || s.agents[d.Agent.Agent])
	// Without sub-agents of its own, the CLI runs no child turn: it is routed or refused.
	if call.Denied == "" && (d.Agent == nil || s.ownAgents && !routed) {
		if why := s.blocked(ctx, d.Uses); why != "" {
			call.Denied, call.Status, call.Reported = why, "failed", s.reports
			s.hear(*call)
			return verdict{Why: why}
		}
	}
	if d.Agent != nil && call.Denied == "" {
		switch {
		case routed:
			return s.route(ctx, call, *d.Agent)
		case s.ownAgents:
			// The CLI runs this one itself (an agent of its own: general-purpose, Explore, or a
			// type nobody defined): its calls are in the stream, none is routed. Say so.
			call.Title += " [run by the CLI itself, not routed by omabrain]"
			s.hear(*call)
		default:
			call.Denied, call.Status = "routed child turns are unavailable", "failed"
			s.hear(*call)
		}
	}
	return verdict{Allow: call.Denied == "", Why: call.Denied}
}

// blocked is why a hook blocks the call, or "". A call that names more than
// one file is asked about once for each.
func (s policy) blocked(ctx context.Context, uses []hook.Call) string {
	if s.preTool == nil {
		return ""
	}
	for _, u := range uses {
		if why := s.preTool(ctx, u); why != "" {
			return why
		}
	}
	return ""
}

// route runs a call as a routed child turn (the same one a `subagent` action
// starts: the definition's pin, model, effort, prompt and round limit) and
// refuses the CLI's own run. A model that is shown the reason takes the child's
// report as the tool's result (probed on claude: a refusal comes back as a tool
// error and the model carries on from it).
func (s policy) route(ctx context.Context, call *ToolCall, req SubagentRequest) verdict {
	if call.Subagent == nil { // ACP's book has read the request already, claude's has not
		call.Subagent = &RoutedSubagent{Request: req}
	}
	call.Denied, call.Status = "routed by omabrain", "failed"
	result := s.onSubagent(ctx, req)
	call.Subagent.Result = &result
	call.Reported = s.reports
	s.hear(*call)
	return verdict{Why: "this call was run by omabrain as a child turn of the agent " + req.Agent + ", not by you, and the result is below. Do not run it again.\n" + result.Report("Agent "+req.Agent)}
}
