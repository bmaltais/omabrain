package blend

import (
	"context"
	"slices"
	"strings"
	"testing"

	"github.com/bmaltais/omabrain/internal/brain"
)

func withModels(def string, models ...string) func(*brain.Spec) {
	return func(s *brain.Spec) { s.Model, s.Models = def, models }
}

func armsOfBrain(r *rig, name string) ([]string, string) {
	sn := r.set.current()
	c := sn.candidate(sn.byName[name])
	return c.Models, c.Model
}

func TestArmsComeFromTheBuiltInDefaults(t *testing.T) {
	r := newRig(t,
		spec("claude-native", withModels("sonnet", "sonnet", "opus", "haiku", "fable")),
		spec("copilot", withModels("gpt-6-luna", "gpt-6-luna", "gpt-5.3-codex", "claude-sonnet-5.5", "kimi-k3")),
		spec("local", withModels("qwen", "qwen", "llama")))
	for name, want := range map[string][]string{
		"claude-native": {"sonnet", "opus", "haiku"},
		"copilot":       {"gpt-6-luna", "gpt-5.3-codex", "claude-sonnet-5.5"},
		"local":         nil, // a brain with no list: one arm, its default model
	} {
		if got, _ := armsOfBrain(r, name); !slices.Equal(got, want) {
			t.Errorf("%s arms = %v, want %v", name, got, want)
		}
	}
	if _, def := armsOfBrain(r, "claude-native"); def != "sonnet" {
		t.Errorf("claude-native default model = %q", def)
	}
}

func TestArmsComeFromRolesToml(t *testing.T) {
	r := newRig(t, spec("claude", withModels("sonnet", "sonnet", "opus", "haiku")))
	r.write("roles.toml", "[arms]\nclaude = [\"haiku\", \"opus\"]\n\n[chat]\neffort = \"low\"\n")
	r.set.Refresh()
	if got, _ := armsOfBrain(r, "claude"); !slices.Equal(got, []string{"haiku", "opus"}) {
		t.Errorf("configured arms = %v", got)
	}
	if got := r.set.Roles(); !slices.Equal(got, []string{"chat"}) {
		t.Errorf("roles = %v: [arms] is not a role", got)
	}
	// A list of the default model alone is one arm: the brain keeps its own default.
	r.write("roles.toml", "[arms]\nclaude = [\"sonnet\"]\n")
	r.set.Refresh()
	if got, _ := armsOfBrain(r, "claude"); got != nil {
		t.Errorf("one arm at the default = %v, want none", got)
	}
	// A list that is wrong is a config error, and the brains are still routed.
	r.write("roles.toml", "[arms]\nclaude = \"opus\"\n")
	r.set.Refresh()
	if errs := r.set.ConfigErrors(); len(errs) != 1 || !strings.Contains(errs[0], "arms") {
		t.Errorf("config errors = %v", errs)
	}
}

func TestCandidateCarriesLocalFlag(t *testing.T) {
	r := newRig(t,
		spec("local", func(s *brain.Spec) { s.Local = true }),
		spec("remote", func(s *brain.Spec) { s.Local = false }))
	sn := r.set.current()
	if got := sn.candidate(sn.byName["local"]).Local; !got {
		t.Error("local candidate: Local is false")
	}
	if got := sn.candidate(sn.byName["remote"]).Local; got {
		t.Error("remote candidate: Local is true")
	}
}

func TestAnArmThatTheBrainDoesNotListIsDropped(t *testing.T) {
	// Discovery found copilot without gpt-5.3-codex: the arm is not offered.
	r := newRig(t, spec("copilot", withModels("gpt-6-luna", "gpt-6-luna", "claude-sonnet-5.5")))
	if got, _ := armsOfBrain(r, "copilot"); !slices.Equal(got, []string{"gpt-6-luna", "claude-sonnet-5.5"}) {
		t.Errorf("arms = %v", got)
	}
	// A configured model the brain does not list is dropped too, and a list left empty is the default alone.
	r.write("roles.toml", "[arms]\ncopilot = [\"nope\"]\n")
	r.set.Refresh()
	if got, _ := armsOfBrain(r, "copilot"); got != nil {
		t.Errorf("arms = %v, want none", got)
	}
}

func TestAPinnedBrainRunsTheModelThatEarnedIt(t *testing.T) {
	r := newRig(t, spec("copilot", withModels("gpt-6-luna", "gpt-6-luna", "gpt-5.3-codex", "claude-sonnet-5.5")))
	for _, l := range fails("copilot", "build", 30) {
		l.Model = "gpt-6-luna"
		r.log(l)
	}
	for _, l := range pass("copilot", "build", 30) {
		l.Model = "gpt-5.3-codex"
		r.log(l)
	}
	n := len(r.lines())
	if _, _, err := r.run("build it and run go build", TurnOpts{Pin: "copilot"}); err != nil {
		t.Fatal(err)
	}
	got := r.lines()[n:]
	if len(got) != 1 || got[0].Brain != "copilot" || strings.HasSuffix(got[0].Model, "gpt-6-luna") || got[0].Why != "pinned" {
		t.Errorf("turn = %+v, want copilot on another model than the failing one", got)
	}
	// A pin of brain and model is exact (the fake brain names the model it ran with an m- prefix).
	n = len(r.lines())
	if _, _, err := r.run("build it and run go build", TurnOpts{Pin: "copilot", Model: "gpt-6-luna"}); err != nil {
		t.Fatal(err)
	}
	if got := r.lines()[n:]; len(got) != 1 || !strings.HasSuffix(got[0].Model, "gpt-6-luna") {
		t.Errorf("exact pin = %+v", got)
	}
}

func TestABrainWhoseWindowIsTooSmallForThePromptIsNotPicked(t *testing.T) {
	r := newRig(t,
		spec("small", func(s *brain.Spec) { s.Context = 1000 }),
		spec("big", func(s *brain.Spec) { s.Context = 1_000_000 }))
	r.log(pass("small", "chat", strong)...) // the record favours small
	r.log(fails("big", "chat", strong)...)
	pick := func(prompt int) string {
		ch, err := r.set.NewTurn(context.Background(), "explain it", TurnOpts{})
		if err != nil {
			t.Fatal(err)
		}
		ch.PromptSize(prompt)
		p, err := ch.Choose()
		if err != nil {
			t.Fatal(err)
		}
		return p.Name
	}
	if got := pick(500); got != "small" {
		t.Errorf("a prompt of 500 tokens (50%% of 1000): %q, want small", got)
	}
	if got := pick(700); got != "big" {
		t.Errorf("a prompt of 700 tokens (70%% of 1000): %q, want big", got)
	}
}

// grok's prompt_bytes bounds one prompt, not the record (it resumes its session
// and is sent only the new messages), so the pick judges it by its model's
// window as it does any brain.
func TestABrainsPromptLimitIsNotItsWindowForThePick(t *testing.T) {
	r := newRig(t,
		spec("grok", func(s *brain.Spec) { s.Kind, s.Profile, s.Context = "agent-cli", "grok-native", 0 }),
		spec("big", func(s *brain.Spec) { s.Context = 1_000_000 }))
	r.log(pass("grok", "chat", strong)...) // the record favours grok
	r.log(fails("big", "chat", strong)...)
	limit := brain.Spec{Kind: "agent-cli", Profile: "grok-native"}.PromptLimit()
	if limit <= 0 {
		t.Fatal("grok's profile has no prompt limit")
	}
	ch, err := r.set.NewTurn(context.Background(), "explain it", TurnOpts{})
	if err != nil {
		t.Fatal(err)
	}
	ch.PromptSize(limit * 7 / 10) // 70% of the limit, far under grok's model window
	p, err := ch.Choose()
	if err != nil {
		t.Fatal(err)
	}
	if p.Name != "grok" {
		t.Errorf("a prompt of 70%% of grok's prompt limit went to %q, want grok: its window is its model's", p.Name)
	}
}
