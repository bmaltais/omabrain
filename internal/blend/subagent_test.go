package blend

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/bmaltais/omabrain/internal/act"
	"github.com/bmaltais/omabrain/internal/brain"
	"github.com/bmaltais/omabrain/internal/layer"
	"github.com/bmaltais/omabrain/internal/outcome"
	"github.com/bmaltais/omabrain/internal/transcript"
)

func TestRoutedChildUsesFreshContextAndLocalFirstRole(t *testing.T) {
	r := newRig(t, spec("local"), spec("cloud", func(s *brain.Spec) { s.Local = false }))
	r.write("roles.toml", "[edit]\nbrain = \"cloud\"\n[review]\nbrain = \"cloud\"\n")
	var history []outcome.Line
	for name, passes := range map[string]int{"local": 245, "cloud": 240} {
		for i := 0; i < 250; i++ {
			result := outcome.OK
			if i >= passes {
				result = outcome.Fail
			}
			history = append(history, outcome.Line{
				Role: "subagent", Task: "edit", Brain: name, Result: result,
			})
		}
	}

	r.log(history...)
	r.set.Refresh()
	r.brains["cloud"].replies = []string{
		`{"say":"Delegating.","actions":[{"kind":"subagent","agent":"writer","description":"create a note","prompt":"create file note.txt containing hi"}],"more":true}`,
		`{"say":"The child created note.txt."}`,
	}
	r.brains["local"].replies = []string{
		`{"say":"Writing the note.","actions":[{"kind":"write","path":"note.txt","text":"hi"}],"more":true}`,
		`{"say":"Created note.txt with hi."}`,
	}

	root := t.TempDir()
	request := "add a note; parent-only-context"
	agents := layer.AgentCatalog{Agents: []layer.Agent{{
		Name: "writer", Description: "Write files.", Role: "review", Brain: "local", Effort: "high", StepLimit: 2,
		Body: "Use concise edits.", Path: "writer.md",
	}}}
	parent, err := r.set.NewTurn(context.Background(), request, TurnOpts{Dir: root, Watch: r.set.NewWatch(), Agents: agents})
	if err != nil {
		t.Fatal(err)
	}
	rec := r.set.BeginRecord(context.Background(), transcript.Header{Request: request, Dir: root, System: "project system"}, nil, nil)
	loop := &act.Loop{Chooser: parent, Tools: act.FS{Root: root}, Dir: root, System: "project system"}
	parent.Attach(rec, loop)
	turn, err := loop.Run(context.Background(), request)
	rec.End(context.Background(), turn, err)
	if err != nil {
		t.Fatal(err)
	}
	if turn.Brain != "cloud" {
		t.Fatalf("parent brain = %q, want its edit role's cloud pin", turn.Brain)
	}
	child := childOf(turn)
	if child == nil || child.Brain != "local" {
		t.Fatalf("child route = %+v, parent results = %+v, outcomes = %+v", child, turn.Rounds[0].Results, r.lines())
	}
	if data, err := os.ReadFile(filepath.Join(root, "note.txt")); err != nil || string(data) != "hi" {
		t.Fatalf("child file = %q, err = %v, child = %+v", data, err, child)
	}
	if child.Summary != "Created note.txt with hi." || len(child.ChangedPaths) != 1 || child.ChangedPaths[0] != filepath.Join(root, "note.txt") {
		t.Fatalf("child result = %+v", child)
	}
	if len(r.brains["local"].seen) != 2 || r.brains["local"].seen[0].Session == r.brains["cloud"].seen[0].Session {
		t.Fatalf("child did not get a fresh session: parent=%q child=%+v", r.brains["cloud"].seen[0].Session, r.brains["local"].seen)
	}
	childPrompt := r.brains["local"].seen[0]
	if strings.Contains(childPrompt.Messages[0].Text, "parent-only-context") ||
		childPrompt.System != "project system\n\n# Agent instructions: writer\n\nUse concise edits." ||
		childPrompt.Effort != "high" {
		t.Errorf("child prompt inherited parent context or lost system instructions: %+v", childPrompt)
	}
	var parentPassed, childPassed bool
	for _, line := range r.lines() {
		switch {
		case line.Role == "subagent" && line.Brain == "local":
			childPassed = line.Result == outcome.OK
		case line.Role == "edit" && line.Brain == "cloud":
			parentPassed = line.Result == outcome.OK
		}
	}
	if !childPassed || !parentPassed {
		t.Errorf("parent and child outcomes were not graded independently: %+v", r.lines())
	}
}

func TestNamedAgentStepLimitAppliesToChildLoop(t *testing.T) {
	r := newRig(t, spec("local"))
	r.brains["local"].replies = []string{
		`{"say":"Delegating.","actions":[{"kind":"subagent","agent":"reviewer","prompt":"inspect this"}],"more":true}`,
		`{"say":"The child stopped."}`,
	}
	r.brains["local"].childReplies = []string{`{"say":"Still working.","more":true}`}
	root := t.TempDir()
	agents := layer.AgentCatalog{Agents: []layer.Agent{{Name: "reviewer", Description: "Review.", StepLimit: 1, Body: "Review carefully."}}}
	chooser, err := r.set.NewTurn(context.Background(), "independent task", TurnOpts{Dir: root, Agents: agents})
	if err != nil {
		t.Fatal(err)
	}
	rec := r.set.BeginRecord(context.Background(), transcript.Header{Request: "independent task", Dir: root}, nil, nil)
	loop := &act.Loop{Chooser: chooser, Tools: act.FS{Root: root}, Dir: root}
	chooser.Attach(rec, loop)
	turn, err := loop.Run(context.Background(), "independent task")
	rec.End(context.Background(), turn, err)
	if err != nil {
		t.Fatal(err)
	}
	child := childOf(turn)
	if child == nil || child.Error != "child turn reached the round limit" || r.brains["local"].children != 1 {
		t.Errorf("child = %+v, child calls = %d; wanted exactly one child round", child, r.brains["local"].children)
	}
}

func TestNamedAgentRoleSelectsConfiguredRole(t *testing.T) {
	r := newRig(t, spec("local"), spec("cloud", func(s *brain.Spec) { s.Local = false }))
	r.write("roles.toml", "[review]\nbrain = \"cloud\"\n")
	r.set.Refresh()
	r.brains["local"].replies = []string{
		`{"say":"Delegating.","actions":[{"kind":"subagent","agent":"reviewer","prompt":"review this"}],"more":true}`,
		`{"say":"The review is complete."}`,
	}
	r.brains["cloud"].replies = []string{`{"say":"Review finished."}`}
	root := t.TempDir()
	agents := layer.AgentCatalog{Agents: []layer.Agent{{
		Name: "reviewer", Description: "Review changes.", Role: "review", Body: "Check correctness.",
	}}}
	chooser, err := r.set.NewTurn(context.Background(), "parent task", TurnOpts{Dir: root, Pin: "local", Agents: agents})
	if err != nil {
		t.Fatal(err)
	}
	rec := r.set.BeginRecord(context.Background(), transcript.Header{Request: "parent task", Dir: root}, nil, nil)
	loop := &act.Loop{Chooser: chooser, Tools: act.FS{Root: root}, Dir: root}
	chooser.Attach(rec, loop)
	turn, err := loop.Run(context.Background(), "parent task")
	rec.End(context.Background(), turn, err)
	if err != nil {
		t.Fatal(err)
	}
	child := childOf(turn)
	if child == nil || child.Brain != "cloud" || child.Summary != "Review finished." {
		t.Errorf("child = %+v, want the configured review role's cloud brain", child)
	}
}

func TestRoutedChildWithoutAgentKeepsDefaultBehavior(t *testing.T) {
	r := newRig(t, spec("local"))
	r.brains["local"].replies = []string{
		`{"say":"Delegating.","actions":[{"kind":"subagent","prompt":"independent task"}],"more":true}`,
		`{"say":"Parent finished."}`,
	}
	r.brains["local"].childReplies = []string{`{"say":"Child finished."}`}
	root := t.TempDir()
	request := "parent task"
	chooser, err := r.set.NewTurn(context.Background(), request, TurnOpts{Dir: root})
	if err != nil {
		t.Fatal(err)
	}
	rec := r.set.BeginRecord(context.Background(), transcript.Header{Request: request, Dir: root}, nil, nil)
	loop := &act.Loop{Chooser: chooser, Tools: act.FS{Root: root}, Dir: root, System: "parent system"}
	chooser.Attach(rec, loop)
	turn, err := loop.Run(context.Background(), request)
	rec.End(context.Background(), turn, err)
	if err != nil {
		t.Fatal(err)
	}
	child := childOf(turn)
	if child == nil || child.Summary != "Child finished." || child.Brain != "local" ||
		r.brains["local"].seen[1].System != "parent system" {
		t.Errorf("unnamed child = %+v, calls = %+v", child, r.brains["local"].seen)
	}
}

func TestChildProgressIsReportedApartFromTheParent(t *testing.T) {
	r := newRig(t, spec("local"))
	r.brains["local"].replies = []string{
		`{"say":"Delegating.","actions":[{"kind":"subagent","description":"write the note","prompt":"write note.txt"}],"more":true}`,
		`{"say":"The child wrote the note."}`,
	}
	r.brains["local"].childReplies = []string{
		`{"say":"Wrote it.","actions":[{"kind":"write","path":"note.txt","text":"hi"}],"more":true}`,
		`{"say":"note.txt holds hi."}`,
	}
	root := t.TempDir()
	var kinds []act.ChildKind
	var parentRounds int
	chooser, err := r.set.NewTurn(context.Background(), "parent task", TurnOpts{Dir: root})
	if err != nil {
		t.Fatal(err)
	}
	rec := r.set.BeginRecord(context.Background(), transcript.Header{Request: "parent task", Dir: root}, nil, nil)
	loop := &act.Loop{Chooser: chooser, Tools: act.FS{Root: root}, Dir: root,
		OnRound: func(act.Round) { parentRounds++ },
		OnChild: func(e act.ChildEvent) { kinds = append(kinds, e.Kind) },
	}
	chooser.Attach(rec, loop)
	turn, err := loop.Run(context.Background(), "parent task")
	rec.End(context.Background(), turn, err)
	if err != nil {
		t.Fatal(err)
	}
	want := []act.ChildKind{act.ChildStart, act.ChildPick, act.ChildAction, act.ChildRound, act.ChildRound, act.ChildDone}
	if len(kinds) != len(want) {
		t.Fatalf("child events = %v, want %v", kinds, want)
	}
	for i := range want {
		if kinds[i] != want[i] {
			t.Fatalf("child events = %v, want %v", kinds, want)
		}
	}
	// Two rounds when the child ended before the second, three when the parent
	// had to wait for it; never the child's own rounds.
	if parentRounds < 2 || parentRounds > 3 {
		t.Errorf("parent heard %d rounds; the child's rounds must stay on OnChild", parentRounds)
	}
	if _, err := os.Stat(filepath.Join(root, "note.txt")); err != nil {
		t.Errorf("the child's write did not land: %v", err)
	}
}

func TestRoutedChildCannotDelegateAgain(t *testing.T) {
	r := newRig(t, spec("local"))
	r.brains["local"].replies = []string{
		`{"say":"Delegating again.","actions":[{"kind":"subagent","prompt":"another task"}],"more":true}`,
		`{"say":"Nested delegation was refused."}`,
	}
	root := t.TempDir()
	request := "independent task"
	chooser, err := r.set.NewTurn(context.Background(), request, TurnOpts{Dir: root, Subagent: true})
	if err != nil {
		t.Fatal(err)
	}
	rec := r.set.BeginRecord(context.Background(), transcript.Header{Request: request, Dir: root}, nil, nil)
	loop := &act.Loop{Chooser: chooser, Tools: act.FS{Root: root}, Dir: root}
	chooser.Attach(rec, loop)
	turn, err := loop.Run(context.Background(), request)
	rec.End(context.Background(), turn, err)
	if err != nil {
		t.Fatal(err)
	}
	if len(turn.Rounds) != 2 {
		t.Fatalf("child rounds = %d, want the refused delegation followed by a response", len(turn.Rounds))
	}
	nested := turn.Rounds[0].Results[0]
	if nested.OK() || nested.Err != "nested child turns are disabled" {
		t.Errorf("nested request = %+v, want explicit refusal", nested)
	}
	if len(r.brains["local"].seen) != 2 {
		t.Errorf("child requests = %d, want no further routed turn", len(r.brains["local"].seen))
	}
}

// childOf is the first subagent result of the turn: a child runs in the
// background, so its result comes with a later round.
func childOf(turn act.Turn) *brain.SubagentResult {
	for _, r := range turn.Rounds {
		for _, res := range r.Results {
			if res.Subagent != nil {
				return res.Subagent
			}
		}
	}
	return nil
}

// runChild runs a parent that delegates once to agent def and returns what the
// two brains saw. The child is routed to "local" by the definition's pin.
func runChild(t *testing.T, r *rig, def layer.Agent, notices *[]string) (parent, child brain.Request) {
	t.Helper()
	r.brains["cloud"].replies = []string{
		`{"say":"Delegating.","actions":[{"kind":"subagent","agent":"` + def.Name + `","prompt":"do it"}],"more":true}`,
		`{"say":"Parent finished."}`,
	}
	r.brains["local"].replies = []string{`{"say":"Child finished."}`}
	root := t.TempDir()
	chooser, err := r.set.NewTurn(context.Background(), "parent task", TurnOpts{Dir: root, Pin: "cloud", Agents: layer.AgentCatalog{Agents: []layer.Agent{def}}})
	if err != nil {
		t.Fatal(err)
	}
	rec := r.set.BeginRecord(context.Background(), transcript.Header{Request: "parent task", Dir: root}, nil, nil)
	loop := &act.Loop{Chooser: chooser, Tools: act.FS{Root: root}, Dir: root, System: "parent system with AGENTS.md and skills",
		NativeSystem: "parent native system", OnNotice: func(s string) { *notices = append(*notices, s) }}
	chooser.Attach(rec, loop)
	turn, err := loop.Run(context.Background(), "parent task")
	rec.End(context.Background(), turn, err)
	if err != nil {
		t.Fatal(err)
	}
	if c := childOf(turn); c == nil || c.Summary != "Child finished." || c.Brain != "local" {
		t.Fatalf("child = %+v", c)
	}
	return r.brains["cloud"].seen[0], r.brains["local"].seen[0]
}

func TestLeanAgentGetsProtocolAndBodyOnly(t *testing.T) {
	const summary = "When finished, return a concise summary"
	newR := func() *rig {
		return newRig(t, spec("cloud", func(s *brain.Spec) { s.Local = false }), spec("local"))
	}
	body := "\n\n# Agent instructions: runner\n\nRun the command; return only its output."

	var notices []string
	_, lean := runChild(t, newR(), layer.Agent{Name: "runner", Description: "Run.", Brain: "local", Prompt: layer.PromptLean, Body: "Run the command; return only its output."}, &notices)
	if lean.System != act.System+body {
		t.Errorf("lean system = %q, want the protocol and the body only", lean.System)
	}
	if strings.Contains(lean.System, "parent system") || strings.Contains(lean.Messages[0].Text, summary) || !strings.Contains(lean.Messages[0].Text, "do it") {
		t.Errorf("lean child inherited parent text or the summary suffix: system=%q message=%q", lean.System, lean.Messages[0].Text)
	}

	for _, prompt := range []string{"", layer.PromptFull} {
		_, full := runChild(t, newR(), layer.Agent{Name: "runner", Description: "Run.", Brain: "local", Prompt: prompt, Body: "Run the command."}, &notices)
		if want := "parent system with AGENTS.md and skills\n\n# Agent instructions: runner\n\nRun the command."; full.System != want {
			t.Errorf("prompt %q system = %q, want %q", prompt, full.System, want)
		}
		if !strings.Contains(full.Messages[0].Text, summary) {
			t.Errorf("prompt %q: the summary suffix is missing: %q", prompt, full.Messages[0].Text)
		}
	}
	if len(notices) != 0 {
		t.Errorf("notices = %q, want none", notices)
	}
}

func TestAgentModelReachesTheChild(t *testing.T) {
	newR := func() *rig {
		return newRig(t, spec("cloud", func(s *brain.Spec) { s.Local = false }),
			spec("local", func(s *brain.Spec) { s.Model = "small"; s.Models = []string{"small", "tiny"} }))
	}
	var notices []string
	// With a pinned brain, the model goes to it as named.
	def := layer.Agent{Name: "runner", Description: "Run.", Brain: "local", Model: "tiny", Body: "Run it."}
	if _, child := runChild(t, newR(), def, &notices); child.Model != "tiny" {
		t.Errorf("child model = %q, want tiny", child.Model)
	}
	if len(notices) != 0 {
		t.Errorf("notices = %q, want none", notices)
	}
}

func TestAgentModelNoBrainListsWarnsAndRoutesAsUnset(t *testing.T) {
	r := newRig(t, spec("local", func(s *brain.Spec) { s.Model = "small"; s.Models = []string{"small"} }))
	r.brains["local"].replies = []string{
		`{"say":"Delegating.","actions":[{"kind":"subagent","agent":"runner","prompt":"do it"}],"more":true}`,
		`{"say":"Parent finished."}`,
	}
	r.brains["local"].childReplies = []string{`{"say":"Child finished."}`}
	root := t.TempDir()
	agents := layer.AgentCatalog{Agents: []layer.Agent{{Name: "runner", Description: "Run.", Model: "nope-9", Body: "Run it."}}}
	chooser, err := r.set.NewTurn(context.Background(), "parent task", TurnOpts{Dir: root, Agents: agents})
	if err != nil {
		t.Fatal(err)
	}
	var notices []string
	rec := r.set.BeginRecord(context.Background(), transcript.Header{Request: "parent task", Dir: root}, nil, nil)
	loop := &act.Loop{Chooser: chooser, Tools: act.FS{Root: root}, Dir: root, OnNotice: func(s string) { notices = append(notices, s) }}
	chooser.Attach(rec, loop)
	turn, err := loop.Run(context.Background(), "parent task")
	rec.End(context.Background(), turn, err)
	if err != nil {
		t.Fatal(err)
	}
	child := childOf(turn)
	if child == nil || child.Summary != "Child finished." || child.Error != "" {
		t.Fatalf("child = %+v, want it to finish despite the unknown model", child)
	}
	for _, req := range r.brains["local"].seen {
		if req.Model == "nope-9" {
			t.Errorf("an unlisted model reached the brain: %+v", req)
		}
	}
	if len(notices) != 1 || !strings.Contains(notices[0], `no brain lists the model "nope-9"`) {
		t.Errorf("notices = %q", notices)
	}
}

// A native claude parent is told the definitions (loop.Agents), and its Agent call naming one comes to
// loop.OnSubagent with the name as the agent: it runs as the child a `subagent` action starts, with the
// definition's pin, model and lean prompt. A child turn is told of none.
func TestNativeAgentCallRunsTheNamedDefinitionAsARoutedChild(t *testing.T) {
	r := newRig(t, spec("cloud", func(s *brain.Spec) { s.Local = false }),
		spec("local", func(s *brain.Spec) { s.Model = "small"; s.Models = []string{"small", "tiny"} }))
	r.brains["local"].replies = []string{`{"say":"ran go version"}`}
	root := t.TempDir()
	def := layer.Agent{Name: "runner", Description: "Runs commands.", Brain: "local", Model: "tiny", Prompt: layer.PromptLean, Body: "Run the command; return only its output."}
	chooser, err := r.set.NewTurn(context.Background(), "parent task", TurnOpts{Dir: root, Pin: "cloud", Agents: layer.AgentCatalog{Agents: []layer.Agent{def}}})
	if err != nil {
		t.Fatal(err)
	}
	rec := r.set.BeginRecord(context.Background(), transcript.Header{Request: "parent task", Dir: root}, nil, nil)
	loop := &act.Loop{Chooser: chooser, Tools: act.FS{Root: root}, Dir: root, System: "parent system", NativeSystem: "parent native system"}
	chooser.Attach(rec, loop)
	want := []brain.AgentDef{{Name: "runner", Description: "Runs commands.", Prompt: "Run the command; return only its output."}}
	if !slices.Equal(loop.Agents, want) {
		t.Fatalf("loop.Agents = %+v, want %+v", loop.Agents, want)
	}

	// What the native path sends for {"name":"Agent","input":{"subagent_type":"runner","prompt":"run go version"}}.
	result := loop.OnSubagent(context.Background(), brain.SubagentRequest{ID: "toolu_1", Agent: "runner", Prompt: "run go version"})
	if result.Error != "" || result.Brain != "local" || result.Summary != "ran go version" {
		t.Fatalf("result = %+v", result)
	}
	child := r.brains["local"].seen[0]
	if child.Model != "tiny" || child.System != act.System+"\n\n# Agent instructions: runner\n\nRun the command; return only its output." ||
		strings.Contains(child.Messages[0].Text, "When finished, return a concise summary") {
		t.Errorf("child request = model %q, system %q, message %q", child.Model, child.System, child.Messages[0].Text)
	}

	// An agent nobody defined is the CLI's own: omabrain refuses to guess a route for it.
	if got := loop.OnSubagent(context.Background(), brain.SubagentRequest{Agent: "general-purpose", Prompt: "x"}); got.Error == "" {
		t.Errorf("unknown agent result = %+v, want an error", got)
	}

	// A child turn cannot delegate, so a child's CLI is told of no definition.
	nested, err := r.set.NewTurn(context.Background(), "child", TurnOpts{Dir: root, Subagent: true, Agents: layer.AgentCatalog{Agents: []layer.Agent{def}}})
	if err != nil {
		t.Fatal(err)
	}
	childLoop := &act.Loop{Chooser: nested, Tools: act.FS{Root: root}, Dir: root}
	nested.Attach(rec, childLoop)
	if len(childLoop.Agents) != 0 {
		t.Errorf("a child turn's agents = %+v, want none", childLoop.Agents)
	}
}
