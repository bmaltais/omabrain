package blend

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"testing"

	"github.com/bmaltais/omabrain/internal/brain"
	"github.com/bmaltais/omabrain/internal/discover"
	"github.com/bmaltais/omabrain/internal/outcome"
)

// askRig is a rig whose "claude-native" is an agent CLI with its tools off (the
// checked fake c), after any other brains given.
func askRig(t *testing.T, c *checked, cli brain.Spec, others ...brain.Spec) *rig {
	t.Helper()
	r := &rig{t: t, config: t.TempDir(), state: t.TempDir(), brains: map[string]*fake{},
		custom: map[string]brain.Brain{cli.Name: c}, now: t0}
	for _, s := range others {
		r.brains[s.Name] = &fake{replies: []string{"words"}}
	}
	c.replies = []string{"words"}
	r.found = discover.Found{Brains: append(others, cli), Headroom: map[string]discover.Headroom{}}
	r.oneshot = true // as `omabrain retro`
	r.start()
	return r
}

func openaiSpec(name string) brain.Spec {
	return spec(name, func(s *brain.Spec) {
		s.Kind, s.Command, s.URL, s.Model = "openai", nil, "http://127.0.0.1:1/v1", "qwen"
	})
}

func askText(r *rig, accept func(string) error) (Answered, error) {
	if accept == nil {
		accept = func(string) error { return nil }
	}
	return r.set.AskText(context.Background(), "retro", "", "system", "untrusted words", accept, func(string) {})
}

// The prompt holds untrusted text, so an agent CLI is asked only once its
// tools-off check has passed: no verdict is not enough, as it is for a turn.
func TestAskTextAsksAnAgentCLIOnlyAfterItsCheckPassed(t *testing.T) {
	for name, c := range map[string]*checked{
		"a check that fails":        {version: "1", verdict: brain.Verdict{Reason: "it ran a tool"}},
		"a check that cannot run":   {version: "1", probeEr: errors.New("signed out")},
		"a check that ran too long": {version: "1", probeEr: brain.ErrProbeTimeout},
		"no version":                {idErr: errors.New("not found"), verdict: brain.Verdict{OK: true}},
	} {
		r := askRig(t, c, claudeSpec())
		if got, err := askText(r, nil); err == nil || len(c.seen) != 0 {
			t.Errorf("%s: asked %d times, answer %q, err %v", name, len(c.seen), got.Reply.Text, err)
		}
	}
	c := &checked{version: "1", verdict: brain.Verdict{OK: true}}
	if _, err := askText(askRig(t, c, claudeSpec()), nil); err != nil || len(c.seen) != 1 || c.probes != 1 {
		t.Errorf("a passing check: asked %d times, %d checks, err %v", len(c.seen), c.probes, err)
	}
}

func TestAskTextNeverAsksAProgramOfTheOwners(t *testing.T) {
	c := &checked{version: "1", verdict: brain.Verdict{OK: true}}
	cli := claudeSpec()
	cli.Exe = "/somewhere/copilot"
	r := askRig(t, c, cli)
	if _, err := askText(r, nil); !errors.Is(err, ErrNoTextBrain) || len(c.seen) != 0 || c.probes != 0 {
		t.Errorf("asked %d times, err %v", len(c.seen), err)
	}
	// A turn of the loop still takes it: its tools are checked as before.
	if got, err := choose(t, r, TurnOpts{}); err != nil || got != "claude-native" {
		t.Errorf("turn: %q %v", got, err)
	}
}

func TestAskTextFallsBackToAnAgentCLIThatIsNotCheckedYet(t *testing.T) {
	c := &checked{version: "1", verdict: brain.Verdict{OK: true}}
	r := askRig(t, c, claudeSpec(), openaiSpec("local"))
	r.brains["local"].err = &brain.DownError{Brain: "local", Reason: "off"}
	got, err := askText(r, nil)
	if err != nil || got.Pick.Name != "claude-native" || c.probes != 1 {
		t.Errorf("answered %q after %d checks, err %v", got.Pick.Name, c.probes, err)
	}
}

// The router learns from turns. A call outside the loop is graded by no one, so
// neither its answer nor a refused one may move a brain's score for a turn.
func TestAskTextLogsNothingTheRouterLearnsFrom(t *testing.T) {
	c := &checked{version: "1", verdict: brain.Verdict{OK: true}}
	r := askRig(t, c, claudeSpec(), openaiSpec("local"))
	refused := false
	got, err := askText(r, func(string) error {
		if !refused {
			refused = true
			return errors.New("not the shape asked")
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	lines := r.lines()
	if len(lines) == 0 || lines[len(lines)-1].Brain != got.Pick.Name {
		t.Fatalf("lines: %+v", lines)
	}
	for _, l := range lines {
		if l.Result != outcome.Asked || l.Role != "retro" {
			t.Errorf("line: %+v", l)
		}
	}
}

// The check must be of the model the call runs on, which brains.toml may name.
func TestTheToolsOffCheckRunsOnTheModelTheSpecNames(t *testing.T) {
	c := &checked{version: "1", verdict: brain.Verdict{OK: true}, dflt: "luna"}
	cli := claudeSpec()
	cli.Model = "terra"
	r := askRig(t, c, cli)
	if _, err := askText(r, nil); err != nil || !strings.Contains(c.modelList(), "terra") || strings.Contains(c.modelList(), "luna") {
		t.Errorf("checked %q, err %v", c.modelList(), err)
	}
}

// nativeForm is a native brain with a text-only form: the fake of the brain
// itself runs its own tools, and text is the form a retro may ask.
type nativeForm struct {
	nativeFake
	text brain.Brain
}

func (n *nativeForm) TextOnly() (brain.Brain, bool) { return n.text, true }

// risky is a text-only form of a CLI that cannot turn its tools off.
type risky struct{ *checked }

func (risky) ResidualRisk() string { return "it can still search" }

func nativeSpec(name string) brain.Spec {
	return spec(name, func(s *brain.Spec) {
		s.Kind, s.Command, s.Profile, s.Local = "agent-cli", nil, name, false
		s.Models = []string{map[string]string{"claude-native": "opus", "agy-native": "gemini-helium"}[name]}
		s.Model = s.Models[0]
	})
}

// nativeRig is a rig of native claude and agy, each with a text form.
func nativeRig(t *testing.T) (r *rig, natives map[string]*nativeForm, claude, agy *checked) {
	t.Helper()
	claude = &checked{version: "1", verdict: brain.Verdict{OK: true}}
	agy = &checked{version: "1", probeEr: errors.New("there is nothing to check")}
	claude.replies, agy.replies = []string{"claude words"}, []string{"agy words"}
	natives = map[string]*nativeForm{"claude-native": {text: claude}, "agy-native": {text: risky{agy}}}
	specs := []brain.Spec{nativeSpec("agy-native"), nativeSpec("claude-native")}
	r = &rig{t: t, config: t.TempDir(), state: t.TempDir(), brains: map[string]*fake{}, now: t0, oneshot: true,
		custom: map[string]brain.Brain{"claude-native": natives["claude-native"], "agy-native": natives["agy-native"]},
		found:  discover.Found{Brains: specs, Headroom: map[string]discover.Headroom{}}}
	r.start()
	return r, natives, claude, agy
}

// A native brain runs its own tools, so AskText asks its text-only form and
// never the brain itself: by --model, or by a pin of the role.
func TestAskTextAsksANativeBrainInItsTextOnlyForm(t *testing.T) {
	for name, c := range map[string]struct{ model, pin, want, risk string }{
		"a model":   {model: "opus", want: "claude words"},
		"agy's":     {model: "gemini-helium", want: "agy words", risk: "it can still search"},
		"a pin":     {pin: "claude-native", want: "claude words"},
		"agy's pin": {pin: "agy-native", want: "agy words", risk: "it can still search"},
	} {
		r, natives, claude, agy := nativeRig(t)
		if c.pin != "" {
			r.write("roles.toml", "[retro]\nbrain = \""+c.pin+"\"\n")
			r.set.Refresh()
		}
		var notices []string
		got, err := r.set.AskText(context.Background(), "retro", c.model, "system", "untrusted words", func(string) error { return nil }, func(n string) { notices = append(notices, n) })
		if err != nil || got.Reply.Text != c.want {
			t.Errorf("%s: %q %v %q", name, got.Reply.Text, err, notices)
			continue
		}
		for n, native := range natives {
			if len(native.seen) != 0 {
				t.Errorf("%s: the native %s was asked", name, n)
			}
		}
		if warned := strings.Count(strings.Join(notices, "\n"), "it can still search"); (c.risk != "") != (warned == 1) {
			t.Errorf("%s: notices %q", name, notices)
		}
		if c.risk == "" && claude.probes != 1 || agy.probes != 0 {
			t.Errorf("%s: checks claude %d, agy %d", name, claude.probes, agy.probes)
		}
	}
}

// docs/safety.md, "Retro": what keeps a retro away from agy is fallback = [],
// not the pin alone.
func TestAskTextPinWithNoFallbackNeverAsksAgy(t *testing.T) {
	for name, spoil := range map[string]func(*checked){
		"the pinned brain is down":  func(c *checked) { c.err = &brain.DownError{Brain: "claude-native", Reason: "off"} },
		"its answer fails":          func(c *checked) { c.err = &brain.AnswerError{Brain: "claude-native", Reason: "no words"} },
		"its tools check is failed": func(c *checked) { c.verdict = brain.Verdict{Reason: "it ran a tool"} },
	} {
		for _, fallback := range []bool{false, true} {
			r, _, claude, agy := nativeRig(t)
			spoil(claude)
			toml := "[retro]\nbrain = \"claude-native\"\n"
			if !fallback {
				toml += "fallback = []\n"
			}
			r.write("roles.toml", toml)
			r.set.Refresh()
			got, err := askText(r, nil)
			if fallback && (err != nil || got.Pick.Name != "agy-native") {
				t.Errorf("%s, a pin alone: %q %v", name, got.Pick.Name, err)
			}
			if !fallback && (err == nil || len(agy.seen) != 0) {
				t.Errorf("%s, fallback = []: agy asked %d times, err %v", name, len(agy.seen), err)
			}
		}
	}
}

// The check is the text form's own, so it neither takes nor replaces the
// verdict a turn's brain has in the cache.
func TestAskTextNativeFormWithNoPassedCheckIsNotAsked(t *testing.T) {
	r, _, claude, _ := nativeRig(t)
	claude.verdict = brain.Verdict{Reason: "it ran a tool"}
	got, err := r.set.AskText(context.Background(), "retro", "opus", "system", "words", func(string) error { return nil }, func(string) {})
	if err == nil || len(claude.seen) != 0 {
		t.Errorf("asked %d times, answer %q", len(claude.seen), got.Reply.Text)
	}
	cache := brain.ToolCache{Path: filepath.Join(r.state, ToolCheckName)}
	if _, ok := cache.Lookup("/fake/bin/claude", "opus", "1", "L1"); ok {
		t.Error("the form's verdict took the key of the turn's brain")
	}
}

// A brain that reached for a tool while it read untrusted text is not sent the
// text again.
func TestAskTextNeverRetriesAToolEvent(t *testing.T) {
	r, _, claude, _ := nativeRig(t)
	claude.err = &brain.AnswerError{Brain: "claude-native", Reason: "tool event", Cause: brain.ErrToolUse}
	_, err := r.set.AskText(context.Background(), "retro", "opus", "system", "words", func(string) error { return nil }, func(string) {})
	if err == nil || len(claude.seen) != 1 {
		t.Errorf("asked %d times, err %v", len(claude.seen), err)
	}
}
