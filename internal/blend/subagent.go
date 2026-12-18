package blend

import (
	"context"
	"fmt"
	"strings"

	"github.com/bmaltais/omabrain/internal/act"
	"github.com/bmaltais/omabrain/internal/brain"
	"github.com/bmaltais/omabrain/internal/layer"
	"github.com/bmaltais/omabrain/internal/transcript"
)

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
	if description != "" {
		task += "\n\nTask description: " + description
	}
	task += "\n\nWhen finished, return a concise summary of what you did and what the results show."

	opts := TurnOpts{
		Dir: t.opt.Dir, Confined: t.opt.Confined, Subagent: true, Agents: t.opt.Agents,
		Role: definition.Role, Pin: definition.Brain, Effort: definition.Effort,
	}
	chooser, err := t.set.NewTurn(ctx, task, opts)
	if err != nil {
		return brain.SubagentResult{BackgroundRequested: request.Background, Error: err.Error()}
	}
	system, nativeSystem := parent.System, parent.NativeSystem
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
	return result
}

func turnSummary(turn act.Turn) string {
	for i := len(turn.Rounds) - 1; i >= 0; i-- {
		if summary := strings.TrimSpace(turn.Rounds[i].Answer.Say); summary != "" {
			return summary
		}
	}
	return ""
}
