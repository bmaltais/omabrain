package blend

import (
	"context"
	"strings"

	"github.com/bmaltais/omabrain/internal/act"
	"github.com/bmaltais/omabrain/internal/brain"
	"github.com/bmaltais/omabrain/internal/transcript"
)

func (t *Turn) runSubagent(ctx context.Context, parent *act.Loop, request brain.SubagentRequest) brain.SubagentResult {
	task := strings.TrimSpace(request.Prompt)
	if task == "" {
		return brain.SubagentResult{BackgroundRequested: request.Background, Error: "subagent prompt is empty"}
	}
	if description := strings.TrimSpace(request.Description); description != "" {
		task += "\n\nTask description: " + description
	}
	task += "\n\nWhen finished, return a concise summary of what you did and what the results show."

	opts := TurnOpts{Dir: t.opt.Dir, Confined: t.opt.Confined, Subagent: true}
	chooser, err := t.set.NewTurn(ctx, task, opts)
	if err != nil {
		return brain.SubagentResult{BackgroundRequested: request.Background, Error: err.Error()}
	}
	var confine *act.Confine
	if fs, ok := parent.Tools.(act.FS); ok {
		confine = fs.Confine
	}
	header := transcript.Header{Request: task, Dir: parent.Dir, System: parent.System, Confined: t.opt.Confined}
	if confine != nil {
		header.AllowRead = confine.AllowRead
	}
	rec := t.set.BeginRecord(ctx, header, parent.OnNotice, confine)
	child := &act.Loop{
		Chooser: chooser, Tools: parent.Tools, Dir: parent.Dir, Env: parent.Env,
		System: parent.System, NativeSystem: parent.NativeSystem, Skill: parent.Skill,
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
