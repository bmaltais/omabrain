package blend

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"strings"
	"sync/atomic"

	"github.com/bmaltais/omabrain/internal/act"
	"github.com/bmaltais/omabrain/internal/brain"
	"github.com/bmaltais/omabrain/internal/hook"
	"github.com/bmaltais/omabrain/internal/layer"
	"github.com/bmaltais/omabrain/internal/transcript"
)

// agentIDs numbers the child turns of the process, for the agent_id the hooks are told.
var agentIDs atomic.Int64

func (t *Turn) runSubagent(ctx context.Context, parent *act.Loop, request brain.SubagentRequest) brain.SubagentResult {
	task := strings.TrimSpace(request.Prompt)
	if task == "" {
		return brain.SubagentResult{BackgroundRequested: request.Background, Error: "subagent prompt is empty"}
	}
	var definition layer.Agent
	if request.Agent != "" {
		var ok bool
		definition, ok = t.opt.Agents.Lookup(request.Agent)
		if !ok {
			return brain.SubagentResult{BackgroundRequested: request.Background, Error: fmt.Sprintf("unknown subagent agent %q", request.Agent)}
		}
	}
	description := strings.TrimSpace(request.Description)
	if description == "" {
		description = definition.Description
	}
	shown := task // what a terminal shows as the child's task
	if description != "" {
		task += "\n\nTask description: " + description
	}
	// The child ends alone when its own cancel is called (a terminal's stop of
	// one subagent), and with its parent.
	ctx, stop := context.WithCancel(ctx)
	defer stop()
	if !definition.Lean() { // a lean definition's body owns the output contract
		task += "\n\nWhen finished, return a concise summary of what you did and what the results show."
	}

	opts := TurnOpts{
		Dir: t.opt.Dir, Confined: t.opt.Confined, Subagent: true, Agents: t.opt.Agents,
		Role: definition.Role, Pin: definition.Brain, Effort: definition.Effort, Model: definition.Model,
	}
	chooser, err := t.set.NewTurn(ctx, task, opts)
	if errors.Is(err, ErrNoArms) && opts.Model != "" { // files outlive models: warn, and let the router choose
		if parent.OnNotice != nil {
			parent.OnNotice(fmt.Sprintf("agent %s: model %v; the turn is routed as if no model was set", definition.Name, err))
		}
		opts.Model = ""
		chooser, err = t.set.NewTurn(ctx, task, opts)
	}
	if err != nil {
		return brain.SubagentResult{BackgroundRequested: request.Background, Error: err.Error()}
	}
	system, nativeSystem := parent.System, parent.NativeSystem
	if definition.Lean() { // no AGENTS.md and no skill catalog: the protocol and the body
		system, nativeSystem = act.System, act.NativeBase
	}
	warnUnlistedModel(chooser, definition, parent.OnNotice)
	if definition.Body != "" {
		if system == "" {
			system = act.System
		}
		if nativeSystem == "" {
			nativeSystem = act.NativeBase
		}
		system += "\n\n# Agent instructions: " + definition.Name + "\n\n" + definition.Body
		nativeSystem += "\n\n# Agent instructions: " + definition.Name + "\n\n" + definition.Body
	}
	var confine *act.Confine
	if fs, ok := parent.Tools.(act.FS); ok {
		confine = fs.Confine
	}
	header := transcript.Header{Request: task, Dir: parent.Dir, System: system, Confined: t.opt.Confined}
	if confine != nil {
		header.AllowRead = confine.AllowRead
	}
	rec := t.set.BeginRecord(ctx, header, parent.OnNotice, confine)
	child := &act.Loop{
		Chooser: chooser, Tools: parent.Tools, Dir: parent.Dir, Env: parent.Env,
		System: system, NativeSystem: nativeSystem, Skill: parent.Skill, MaxRounds: definition.StepLimit,
		Shell: parent.Shell, ShowThinking: parent.ShowThinking, OnCall: rec.OnCall,
		OnAction: parent.OnAction, OnTool: parent.OnTool, OnNotice: parent.OnNotice,
	}
	chooser.Attach(rec, child)
	// The child's calls are the parent's session's, made by an agent of it.
	child.PreTool = hook.InAgent(parent.PreTool, fmt.Sprintf("agent-%d", agentIDs.Add(1)), cmp.Or(request.Agent, "general-purpose"))
	emit := t.watchChild(parent, child, request.Agent, description, shown, stop)
	turn, runErr := child.Run(ctx, task)
	rec.End(ctx, turn, runErr)

	result := brain.SubagentResult{
		Brain: turn.Brain, Model: turn.Model, Summary: turnSummary(turn),
		ChangedPaths: turn.ChangedPaths(), BackgroundRequested: request.Background,
	}
	ev := turn.Evidence()
	for _, command := range ev.Commands {
		result.Commands = append(result.Commands, brain.SubagentCommand{Line: command.Line, Exit: command.Exit})
	}
	if runErr != nil {
		result.Error = runErr.Error()
	} else if turn.Stop == act.StopRounds {
		result.Error = "child turn reached the round limit"
	} else if result.Summary == "" {
		result.Error = "child turn returned no summary"
	}
	emit(act.ChildEvent{Kind: act.ChildDone, Result: &result})
	return result
}

// agentDefs is the catalog as a native CLI is told of it: each definition's name,
// description and body (its prompt).
func agentDefs(c layer.AgentCatalog) []brain.AgentDef {
	defs := make([]brain.AgentDef, 0, len(c.Agents))
	for _, a := range c.Agents {
		defs = append(defs, brain.AgentDef{Name: a.Name, Description: a.Description, Prompt: a.Body})
	}
	return defs
}

// warnUnlistedModel tells the person when an agent's model reaches no brain.
// A pinned brain takes the model as named; with no pin, only a brain that lists
// the model takes it, and otherwise the turn routes as if no model was set
// (Turn.pick), so the definition still works and only the pin is lost.
func warnUnlistedModel(child *Turn, def layer.Agent, notice func(string)) {
	if def.Model == "" || brain.IsSelector(def.Model) || notice == nil || child.roles[child.routeRole].Brain != "" {
		return
	}
	for _, spec := range child.snap.byName {
		if has(spec, def.Model) {
			return
		}
	}
	notice(fmt.Sprintf("agent %s: no brain lists the model %q; the turn is routed as if no model was set", def.Name, def.Model))
}

// watchChild has the child's progress told to parent.OnChild and returns the
// function that sends an event for it; without an OnChild it does nothing, and
// the child keeps the parent's hooks. The parent's file watch still hears the
// child's actions, so that the files a child changes count as the turn's.
func (t *Turn) watchChild(parent, child *act.Loop, agent, description, task string, cancel context.CancelFunc) func(act.ChildEvent) {
	if parent.OnChild == nil {
		return func(act.ChildEvent) {}
	}
	id := int(t.children.Add(1))
	emit := func(e act.ChildEvent) {
		e.ID = id
		parent.OnChild(e)
	}
	child.OnPick = func(p act.Pick) { emit(act.ChildEvent{Kind: act.ChildPick, Pick: p}) }
	child.OnRound = func(r act.Round) { emit(act.ChildEvent{Kind: act.ChildRound, Round: r}) }
	child.OnSay = func(s string) { emit(act.ChildEvent{Kind: act.ChildSay, Text: s}) }
	child.OnAction = func(a act.Action) {
		t.before(a)
		emit(act.ChildEvent{Kind: act.ChildAction, Action: a})
	}
	child.OnTool = func(res act.Result) {
		t.beforeCall(res)
		emit(act.ChildEvent{Kind: act.ChildTool, Tool: res})
	}
	if parent.OnThinking != nil {
		child.OnThinking = func(s string) { emit(act.ChildEvent{Kind: act.ChildThink, Text: s}) }
	}
	emit(act.ChildEvent{Kind: act.ChildStart, Name: agent, Desc: description, Task: task, Cancel: cancel})
	return emit
}

func turnSummary(turn act.Turn) string {
	for i := len(turn.Rounds) - 1; i >= 0; i-- {
		if summary := strings.TrimSpace(turn.Rounds[i].Answer.Say); summary != "" {
			return summary
		}
	}
	return ""
}
