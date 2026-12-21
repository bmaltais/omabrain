package blend

import (
	"context"
	"errors"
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
