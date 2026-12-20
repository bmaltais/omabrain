package blend

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/bmaltais/omabrain/internal/act"
	"github.com/bmaltais/omabrain/internal/brain"
	"github.com/bmaltais/omabrain/internal/layer"
	"github.com/bmaltais/omabrain/internal/transcript"
)

// classRig has a remote brain with three arms and two brains of one model.
func classRig(t *testing.T) *rig {
	t.Helper()
	r := newRig(t,
		spec("claude-native", remote, withModels("sonnet", "sonnet", "opus", "haiku")),
		spec("near", withModels("tiny", "tiny")),
		spec("farm", remote, withModels("giant", "giant")))
	r.write(brain.CatalogFile, "[near.\"tiny\"]\nclass = \"small\"\n[farm.\"giant\"]\nprice = 0.5\nclass = \"top\"\n[claude-native.\"opus\"]\nclass = \"large\"\n")
	r.set.Refresh()
	return r
}

func TestAClassCutsTheArmsAndTheRouterPicksInsideThem(t *testing.T) {
	r := classRig(t)
	// The log loves opus and farm; the class still holds the router to its arms.
	r.log(pass("claude-native", "chat", strong)...)
	r.log(pass("farm", "chat", strong)...)
	if _, _, err := r.run("explain it", TurnOpts{Model: "small"}); err != nil {
		t.Fatal(err)
	}
	picked := 0
	for name, f := range r.brains {
		for _, req := range f.seen {
			picked++
			switch {
			case name == "claude-native" && req.Model == "haiku", name == "near":
			default:
				t.Errorf("class small reached %s on %q", name, req.Model)
			}
		}
	}
	if picked != 1 {
		t.Fatalf("calls = %d, want 1", picked)
	}
	// Top is farm alone.
	if turn, _, err := r.run("explain it", TurnOpts{Model: "top"}); err != nil || turn.Brain != "farm" {
		t.Errorf("class top: brain %q, err %v; want farm", turn.Brain, err)
	}
	// Large is claude-native's sonnet and opus: the log's love of farm does not count.
	if turn, _, err := r.run("explain it", TurnOpts{Model: "large"}); err != nil || turn.Brain != "claude-native" {
		t.Errorf("class large: brain %q, err %v; want claude-native", turn.Brain, err)
	}
	seen := r.brains["claude-native"].seen
	if m := seen[len(seen)-1].Model; m != "sonnet" && m != "opus" {
		t.Errorf("class large ran on %q", m)
	}
}

func TestLocalIsAFlagNotARung(t *testing.T) {
	r := classRig(t)
	r.log(pass("claude-native", "chat", strong)...)
	r.log(pass("farm", "chat", strong)...)
	if turn, _, err := r.run("explain it", TurnOpts{Model: "local"}); err != nil || turn.Brain != "near" {
		t.Errorf("local: brain %q, err %v; want near, the only Spec.Local brain", turn.Brain, err)
	}
	if got := brain.SelectorLocal; brain.IsClass(got) {
		t.Errorf("%q is a class", got)
	}
}

func TestAClassWithAPinnedBrainStaysInThatBrain(t *testing.T) {
	r := classRig(t)
	if _, _, err := r.run("explain it", TurnOpts{Pin: "claude-native", Model: "small"}); err != nil {
		t.Fatal(err)
	}
	if seen := r.brains["claude-native"].seen; len(seen) != 1 || seen[0].Model != "haiku" {
		t.Errorf("pinned brain: %+v, want one call on haiku", seen)
	}
	// claude-native has no top arm (farm has): the empty set names what exists in claude-native.
	_, _, err := r.run("explain it", TurnOpts{Pin: "claude-native", Model: "top"})
	if !errors.Is(err, ErrNoArms) || !strings.Contains(err.Error(), "classes that exist: small, large)") {
		t.Errorf("err = %v, want ErrNoArms naming the classes of claude-native", err)
	}
}

// A user's selector that selects nothing is an error that names the classes that exist.
func TestAnExplicitClassWithNoArmIsAnError(t *testing.T) {
	r := classRig(t)
	r.write(brain.CatalogFile, "[near.\"tiny\"]\nclass = \"small\"\n")
	r.set.Refresh()
	_, _, err := r.run("explain it", TurnOpts{Model: "medium"})
	if !errors.Is(err, ErrNoArms) || !strings.Contains(err.Error(), `"medium"`) || !strings.Contains(err.Error(), "classes that exist: small, large, top, local") {
		t.Errorf("--model medium: %v", err)
	}
	// /model NAME and --model go through the same rule.
	if _, err := r.set.Select("medium"); !errors.Is(err, ErrNoArms) || !strings.Contains(err.Error(), "classes that exist") {
		t.Errorf("/model medium: %v", err)
	}
	for _, c := range r.brains {
		if len(c.seen) != 0 {
			t.Error("a brain was called")
		}
	}
}

// An agent file that names a class that selects nothing warns and routes as if no model was set.
func TestAClassInAnAgentFileWarnsAndFallsBackToTheRouter(t *testing.T) {
	run := func(model string) (layer.Agent, []string, *brain.SubagentResult) {
		r := newRig(t, spec("cloud", remote), spec("near", withModels("tiny", "tiny")))
		r.write(brain.CatalogFile, "[near.\"tiny\"]\nclass = \"small\"\n")
		r.set.Refresh()
		def := layer.Agent{Name: "runner", Description: "Run.", Model: model, Body: "Run it."}
		r.brains["cloud"].replies = []string{
			`{"say":"Delegating.","actions":[{"kind":"subagent","agent":"runner","prompt":"do it"}],"more":true}`,
			`{"say":"Parent finished."}`, `{"say":"Child finished."}`,
		}
		r.brains["near"].replies = []string{`{"say":"Child finished."}`, `{"say":"Child finished."}`}
		root := t.TempDir()
		chooser, err := r.set.NewTurn(context.Background(), "parent task", TurnOpts{Dir: root, Pin: "cloud", Agents: layer.AgentCatalog{Agents: []layer.Agent{def}}})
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
		return def, notices, childOf(turn)
	}
	_, notices, child := run("large")
	if child == nil || child.Error != "" || child.Summary != "Child finished." {
		t.Fatalf("child = %+v, want it to finish despite the empty class", child)
	}
	if len(notices) != 1 || !strings.Contains(notices[0], "agent runner") || !strings.Contains(notices[0], `"large" selects no arm`) || !strings.Contains(notices[0], "routed as if no model was set") {
		t.Errorf("notices = %q", notices)
	}
	// A class that selects an arm is honoured, with no warning.
	_, notices, child = run("small")
	if child == nil || child.Error != "" || child.Brain != "near" || len(notices) != 0 {
		t.Errorf("class small: child %+v, notices %q; want near, no warning", child, notices)
	}
}

func TestChoicesAndBrainsShowEachArmsClass(t *testing.T) {
	r := classRig(t)
	got := map[string]string{}
	for _, c := range r.set.Choices() {
		got[c.Brain+"/"+c.Label] = c.Class
	}
	for k, want := range map[string]string{"claude-native/opus": "large", "claude-native/sonnet": "large", "claude-native/haiku": "small", "near/tiny": "small", "farm/giant": "top"} {
		if got[k] != want {
			t.Errorf("class of %s = %q, want %q (all: %v)", k, got[k], want, got)
		}
	}
	arms := r.set.Parts().Arms
	for _, line := range strings.Split(arms, "\n") {
		if strings.HasPrefix(line, "claude-native/haiku") && !strings.Contains(line, "small") {
			t.Errorf("haiku line = %q, want its class", line)
		}
	}
	if !strings.Contains(arms, "CLASS") {
		t.Errorf("no CLASS column:\n%s", arms)
	}
}

func TestSelectTakesAClassAndSlashNamesListIt(t *testing.T) {
	r := classRig(t)
	sel, err := r.set.Select("small")
	if err != nil || sel != (Selection{Model: "small"}) || sel.Label() != "small" {
		t.Errorf("Select(small) = %+v, %v", sel, err)
	}
	if !r.set.IsSelector("local") || !r.set.IsSelector("top") || r.set.IsSelector("claude-native") {
		t.Error("IsSelector wrong")
	}
	names := strings.Join(r.set.SlashNames(), ",")
	for _, want := range []string{"small", "medium", "large", "top", "local", "claude-native"} {
		if !strings.Contains(names, want) {
			t.Errorf("SlashNames lacks %q: %s", want, names)
		}
	}
	// A brain or a role named like a class keeps the name.
	r2 := newRig(t, spec("small"))
	if r2.set.IsSelector("small") {
		t.Error("a brain named small lost its name to the class")
	}
}

// armsRig has a brain that lists three models but whose roles.toml [arms] keeps
// two: opus is classed medium and is no arm the router draws from.
func armsRig(t *testing.T) *rig {
	t.Helper()
	r := newRig(t, spec("multi", remote, withModels("sonnet", "sonnet", "opus", "haiku")), spec("near", withModels("tiny", "tiny")))
	r.write("roles.toml", "[arms]\nmulti = [\"sonnet\", \"haiku\"]\n")
	r.write(brain.CatalogFile, "[near.\"tiny\"]\nclass = \"small\"\n[multi.\"sonnet\"]\nclass = \"large\"\n[multi.\"opus\"]\nclass = \"medium\"\n")
	r.set.Refresh()
	return r
}

// A class is checked against the arms the router draws from, not every listed
// model: a class that only a model left out of [arms] has selects nothing.
func TestAClassIsCheckedAgainstTheArmsTheRouterDrawsFrom(t *testing.T) {
	r := armsRig(t)
	_, _, err := r.run("explain it", TurnOpts{Model: "medium"})
	if !errors.Is(err, ErrNoArms) || !strings.Contains(err.Error(), "classes that exist: small, large, local") {
		t.Errorf("--model medium: %v, want ErrNoArms naming the classes of the router's arms", err)
	}
	if _, err := r.set.Select("medium"); !errors.Is(err, ErrNoArms) || !strings.Contains(err.Error(), "classes that exist: small, large, local") {
		t.Errorf("/model medium: %v", err)
	}
	// A pinned brain is checked the same way.
	if _, _, err := r.run("explain it", TurnOpts{Pin: "multi", Model: "medium"}); !errors.Is(err, ErrNoArms) {
		t.Errorf("pinned multi, medium: %v, want ErrNoArms", err)
	}
	// An arm the router draws from still selects.
	if turn, _, err := r.run("explain it", TurnOpts{Model: "large"}); err != nil || turn.Brain != "multi" {
		t.Errorf("large: %q, err %v; want multi", turn.Brain, err)
	}
	if seen := r.brains["multi"].seen; len(seen) != 1 || seen[0].Model != "sonnet" {
		t.Errorf("multi calls = %+v, want one on sonnet", seen)
	}
	if n := len(r.brains["near"].seen); n != 0 {
		t.Errorf("near was called %d times", n)
	}
}

// An agent file whose class only a left-out model has warns and routes unfiltered.
func TestAnAgentClassOfALeftOutModelWarnsAndRoutes(t *testing.T) {
	r := armsRig(t)
	def := layer.Agent{Name: "runner", Description: "Run.", Model: "medium", Body: "Run it."}
	r.brains["multi"].replies = []string{
		`{"say":"Delegating.","actions":[{"kind":"subagent","agent":"runner","prompt":"do it"}],"more":true}`,
		`{"say":"Parent finished."}`, `{"say":"Child finished."}`,
	}
	r.brains["near"].replies = []string{`{"say":"Child finished."}`, `{"say":"Child finished."}`}
	root := t.TempDir()
	chooser, err := r.set.NewTurn(context.Background(), "parent task", TurnOpts{Dir: root, Pin: "multi", Agents: layer.AgentCatalog{Agents: []layer.Agent{def}}})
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
	if child == nil || child.Error != "" || child.Summary != "Child finished." {
		t.Fatalf("child = %+v, want it to finish", child)
	}
	if len(notices) != 1 || !strings.Contains(notices[0], `"medium" selects no arm`) || !strings.Contains(notices[0], "routed as if no model was set") {
		t.Errorf("notices = %q", notices)
	}
}

// A role that pins a brain and a model does not take the turn out of a class:
// the pinned model is outside it, so the router draws among the arms of the brain.
func TestARoleModelPinStaysInsideTheClass(t *testing.T) {
	r := classRig(t)
	r.write("roles.toml", "[chat]\nbrain = \"claude-native\"\nmodel = \"haiku\"\n")
	r.set.Refresh()
	if _, _, err := r.run("explain it", TurnOpts{Role: "chat", Model: "large"}); err != nil {
		t.Fatal(err)
	}
	seen := r.brains["claude-native"].seen
	if len(seen) != 1 || (seen[0].Model != "sonnet" && seen[0].Model != "opus") {
		t.Errorf("calls = %+v, want one on sonnet or opus (class large), not the role's haiku", seen)
	}
	// Without a class the role's model holds, as before.
	r.brains["claude-native"].seen = nil
	if _, _, err := r.run("explain it", TurnOpts{Role: "chat"}); err != nil {
		t.Fatal(err)
	}
	if seen := r.brains["claude-native"].seen; len(seen) != 1 || seen[0].Model != "haiku" {
		t.Errorf("no class: calls = %+v, want one on haiku", seen)
	}
}

// A fallback brain takes the turn on a model of the class, not on its default
// model, which the class may leave out.
func TestAFallbackBrainStaysInsideTheClass(t *testing.T) {
	r := newRig(t,
		spec("pinned", remote, withModels("m1", "m1")),
		spec("fb", remote, withModels("auto", "auto", "big", "bigger")))
	r.write("roles.toml", "[arms]\nfb = [\"big\", \"bigger\"]\n\n[chat]\nbrain = \"pinned\"\nfallback = [\"fb\"]\n")
	r.write(brain.CatalogFile, "[pinned.\"m1\"]\nclass = \"large\"\n[fb.\"big\"]\nclass = \"large\"\n[fb.\"bigger\"]\nclass = \"large\"\n")
	r.set.Refresh()
	r.brains["pinned"].err = &brain.DownError{Brain: "pinned", Reason: "refused"}
	if _, _, err := r.run("explain it", TurnOpts{Role: "chat", Model: "large"}); err != nil {
		t.Fatal(err)
	}
	seen := r.brains["fb"].seen
	if len(seen) != 1 || (seen[0].Model != "big" && seen[0].Model != "bigger") {
		t.Errorf("fb calls = %+v, want one on big or bigger, not its default auto", seen)
	}
}
