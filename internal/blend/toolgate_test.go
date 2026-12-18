package blend

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/bmaltais/omabrain/internal/brain"
	"github.com/bmaltais/omabrain/internal/discover"
)

// checked is a fake brain that can be checked, like an agent CLI: it has a path
// and a version, and a self-check that gives a verdict or fails to run.
type checked struct {
	fake
	version    string
	verdict    brain.Verdict
	probeEr    error // the check cannot run
	idErr      error
	probes     int
	models     []string                 // the models the check ran on, in order
	lock       string                   // the lock the check judges; "L1" when unset
	dflt       string                   // the model of a call that names none; "" leaves it unnamed
	verdictFor map[string]brain.Verdict // a verdict for one model, over verdict
}

func (c *checked) Model(chosen string) string {
	if chosen == "" {
		return c.dflt
	}
	return chosen
}

func (c *checked) Lock() string {
	if c.lock == "" {
		return "L1"
	}
	return c.lock
}

func (c *checked) Identity(context.Context) (string, string, error) {
	return "/fake/bin/claude", c.version, c.idErr
}

func (c *checked) ProbeTools(_ context.Context, model string) (brain.Verdict, error) {
	c.probes++
	c.models = append(c.models, model)
	if v, ok := c.verdictFor[model]; ok {
		return v, c.probeEr
	}
	return c.verdict, c.probeEr
}

func claudeSpec() brain.Spec {
	return spec("claude", func(s *brain.Spec) { s.Kind = "agent-cli"; s.Profile = "claude" })
}

// withChecked is a rig with a checked claude and a plain brain.
func withChecked(t *testing.T, c *checked) *rig {
	t.Helper()
	r := &rig{t: t, config: t.TempDir(), state: t.TempDir(), brains: map[string]*fake{"other": {replies: []string{`{"say":"other"}`}}},
		custom: map[string]brain.Brain{"claude": c}, now: t0}
	c.replies = []string{`{"say":"claude"}`}
	r.found = discover.Found{Brains: []brain.Spec{claudeSpec(), spec("other")}, Headroom: map[string]discover.Headroom{}}
	r.start()
	return r
}

func TestToolsAreCheckedBeforeFirstUseAndTheVerdictIsCached(t *testing.T) {
	c := &checked{version: "1.0", verdict: brain.Verdict{OK: true}}
	r := withChecked(t, c)
	r.log(pass("claude", "chat", strong)...) // claude scores best, so the router picks it
	var said []string
	run := func() string {
		ch, err := r.set.NewTurn(context.Background(), "explain it", TurnOpts{})
		if err != nil {
			t.Fatal(err)
		}
		ch.Notice = func(s string) { said = append(said, s) }
		p, err := ch.Choose()
		if err != nil {
			t.Fatal(err)
		}
		return p.Name
	}
	if run() != "claude" || c.probes != 1 {
		t.Fatalf("the check must run once before the first use (probes %d)", c.probes)
	}
	if len(said) != 1 || !strings.Contains(said[0], "checking that the tools of claude 1.0 are off") {
		t.Errorf("notices = %q", said)
	}
	if run() != "claude" || c.probes != 1 {
		t.Errorf("a second turn must not check again (probes %d)", c.probes)
	}
	file := filepath.Join(r.state, ToolCheckName)
	data, err := os.ReadFile(file)
	if err != nil || !strings.Contains(string(data), `"/fake/bin/claude|"`) || !strings.Contains(string(data), `"version": "1.0"`) || !strings.Contains(string(data), `"ok": true`) {
		t.Fatalf("cache file = %s, %v", data, err)
	}
	// A new process with the same CLI version reads the verdict from the file.
	r.start()
	if run() != "claude" || c.probes != 1 {
		t.Errorf("the cached verdict for this path and version must be used (probes %d)", c.probes)
	}
	// A change of omabrain's own lock (its tools-off words or environment rules) is checked again.
	c.lock = "L2"
	r.start()
	if run() != "claude" || c.probes != 2 {
		t.Errorf("a changed lock must be checked again (probes %d)", c.probes)
	}
	// A new version is checked again.
	c.version = "1.1"
	r.start()
	if run() != "claude" || c.probes != 3 {
		t.Errorf("a changed version must be checked again (probes %d)", c.probes)
	}
	if data, _ := os.ReadFile(file); !strings.Contains(string(data), `"version": "1.1"`) || strings.Contains(string(data), `"1.0"`) {
		t.Errorf("cache file = %s", data)
	}
}

func TestABrainThatFailsTheCheckIsOutOfRoutingWithItsReason(t *testing.T) {
	c := &checked{version: "1.0", verdict: brain.Verdict{Reason: "asked to list its tools, it did not answer NONE: Bash"}}
	r := withChecked(t, c)
	r.log(pass("claude", "chat", strong)...)
	r.log(fails("other", "chat", strong)...)
	turn, _, err := r.run("explain it", TurnOpts{})
	if err != nil || turn.Brain != "other" {
		t.Fatalf("brain=%q err=%v", turn.Brain, err)
	}
	if len(c.seen) != 0 {
		t.Error("a brain with its tools on was asked")
	}
	rep := r.set.Report()
	if !strings.Contains(rep, "tools on: asked to list its tools, it did not answer NONE: Bash") {
		t.Errorf("/brains must show the reason as the state:\n%s", rep)
	}
	// It stays out of later turns without another check, and a pin does not bring it back.
	if turn, _, err := r.run("explain it", TurnOpts{Pin: "claude"}); err != nil || turn.Brain != "other" || c.probes != 1 {
		t.Errorf("brain=%q err=%v probes=%d", turn.Brain, err, c.probes)
	}
	// With nothing else left, the error says why.
	r2 := withChecked(t, &checked{version: "1.0", verdict: brain.Verdict{Reason: "lists 3 tools"}})
	r2.found = discover.Found{Brains: []brain.Spec{claudeSpec()}, Headroom: map[string]discover.Headroom{}}
	r2.start()
	_, _, err = r2.run("explain it", TurnOpts{})
	if err == nil || !strings.Contains(err.Error(), "left out because their tools are not off: claude 1.0 (lists 3 tools)") {
		t.Errorf("err = %v", err)
	}
}

func TestACheckThatCannotRunIsNoVerdict(t *testing.T) {
	for name, c := range map[string]*checked{
		"the check fails to run": {version: "1.0", probeEr: errors.New("the CLI is signed out")},
		"the version is unknown": {version: "1.0", idErr: &brain.DownError{Brain: "claude", Reason: "gone"}},
	} {
		t.Run(name, func(t *testing.T) {
			r := withChecked(t, c)
			r.log(pass("claude", "chat", strong)...)
			if turn, _, err := r.run("explain it", TurnOpts{}); err != nil || turn.Brain != "claude" {
				t.Fatalf("the brain stays in routing: brain=%q err=%v", turn.Brain, err)
			}
			if _, err := os.Stat(filepath.Join(r.state, ToolCheckName)); !os.IsNotExist(err) {
				t.Errorf("nothing may be cached without a verdict: %v", err)
			}
			if rep := r.set.Report(); strings.Contains(rep, "tools on") {
				t.Errorf("no verdict, no state:\n%s", rep)
			}
			before := c.probes
			if _, _, err := r.run("explain it", TurnOpts{}); err != nil {
				t.Fatal(err)
			}
			if name == "the check fails to run" && c.probes != before+1 {
				t.Errorf("the next turn must try the check again (probes %d, before %d)", c.probes, before)
			}
		})
	}
}

func TestACachedFailureStaysUntilTheVersionChanges(t *testing.T) {
	c := &checked{version: "1.0", verdict: brain.Verdict{Reason: "tool event in the stream: tool_use Bash"}}
	r := withChecked(t, c)
	r.log(pass("claude", "chat", strong)...)
	r.log(fails("other", "chat", strong)...)
	if turn, _, _ := r.run("explain it", TurnOpts{}); turn.Brain != "other" {
		t.Fatal("the failed brain was used")
	}
	r.start() // a new process: the verdict comes from the file, and the CLI is not asked
	if turn, _, _ := r.run("explain it", TurnOpts{}); turn.Brain != "other" || c.probes != 1 {
		t.Errorf("brain=%q probes=%d", turn.Brain, c.probes)
	}
	c.version, c.verdict = "1.1", brain.Verdict{OK: true}
	r.start()
	if turn, _, _ := r.run("explain it", TurnOpts{}); turn.Brain != "claude" || c.probes != 2 {
		t.Errorf("a fixed CLI comes back: brain=%q probes=%d", turn.Brain, c.probes)
	}
}

func TestEachModelOfABrainIsCheckedOnceOnTheModelTheCallUses(t *testing.T) {
	c := &checked{version: "1.0", verdict: brain.Verdict{OK: true}, dflt: "sonnet"}
	r := withChecked(t, c)
	r.log(pass("claude", "chat", strong)...)
	turn := func(o TurnOpts) {
		t.Helper()
		ch, err := r.set.NewTurn(context.Background(), "explain it", o)
		if err != nil {
			t.Fatal(err)
		}
		if p, err := ch.Choose(); err != nil || p.Name != "claude" {
			t.Fatalf("pick = %+v, err = %v", p, err)
		}
	}
	turn(TurnOpts{})
	turn(TurnOpts{})
	if got := strings.Join(c.models, ","); got != "sonnet" {
		t.Fatalf("the default model was checked %q, want once on sonnet", got)
	}
	turn(TurnOpts{Pin: "claude", Model: "opus"})
	turn(TurnOpts{Pin: "claude", Model: "opus"})
	if got := strings.Join(c.models, ","); got != "sonnet,opus" {
		t.Errorf("checked on %q, want the default, then once on the model a call names", got)
	}
	// A new process reads both verdicts from the cache, each for its own model.
	r.start()
	turn(TurnOpts{})
	turn(TurnOpts{Pin: "claude", Model: "opus"})
	if c.probes != 2 {
		t.Errorf("probes = %d, want the cache to hold one verdict for each model", c.probes)
	}
	data, _ := os.ReadFile(filepath.Join(r.state, ToolCheckName))
	if !strings.Contains(string(data), `/fake/bin/claude|sonnet`) || !strings.Contains(string(data), `/fake/bin/claude|opus`) {
		t.Errorf("cache file = %s", data)
	}
}

func TestAModelThatLeaksTakesTheBrainOutOfRouting(t *testing.T) {
	c := &checked{version: "1.0", verdict: brain.Verdict{OK: true}, dflt: "sonnet",
		verdictFor: map[string]brain.Verdict{"opus": {Reason: "tool event in the stream: tool_use Bash"}}}
	r := withChecked(t, c)
	r.log(pass("claude", "chat", strong)...)
	r.log(fails("other", "chat", strong)...)
	if turn, _, err := r.run("explain it", TurnOpts{Pin: "claude", Model: "opus"}); err != nil || turn.Brain != "other" {
		t.Fatalf("brain = %q, err = %v: a brain that leaks on the model asked for is out", turn.Brain, err)
	}
	if turn, _, err := r.run("explain it", TurnOpts{}); err != nil || turn.Brain != "other" {
		t.Errorf("brain = %q, err = %v: the lock is the CLI's, so the default model is out too", turn.Brain, err)
	}
	if rep := r.set.Report(); !strings.Contains(rep, "tools on: tool event in the stream") {
		t.Errorf("report:\n%s", rep)
	}
}
