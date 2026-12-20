package blend

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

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
	models     []string      // the models the check ran on, in order
	gate       chan struct{} // when set, a check waits for it to close (or for the session to end)
	started    chan string   // when set, hears the model of each check as it starts
	active     int           // checks running now
	maxActive  int           // the most that ran at once
	mu         sync.Mutex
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

func (c *checked) ProbeTools(ctx context.Context, model string) (brain.Verdict, error) {
	c.mu.Lock()
	c.probes++
	c.models = append(c.models, model)
	c.active++
	c.maxActive = max(c.maxActive, c.active)
	c.mu.Unlock()
	defer func() { c.mu.Lock(); c.active--; c.mu.Unlock() }()
	if c.started != nil {
		c.started <- model
	}
	if c.gate != nil {
		select {
		case <-c.gate:
		case <-ctx.Done():
			return brain.Verdict{}, ctx.Err()
		}
	}
	if v, ok := c.verdictFor[model]; ok {
		return v, c.probeEr
	}
	return c.verdict, c.probeEr
}

func (c *checked) count() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.probes
}

func (c *checked) modelList() string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return strings.Join(c.models, ",")
}

func claudeSpec() brain.Spec {
	return spec("claude-native", func(s *brain.Spec) { s.Kind = "agent-cli"; s.Profile = "copilot" })
}

// withChecked is a rig with a checked claude and a plain brain.
func withChecked(t *testing.T, c *checked) *rig {
	t.Helper()
	r := &rig{t: t, config: t.TempDir(), state: t.TempDir(), brains: map[string]*fake{"other": {replies: []string{`{"say":"other"}`}}},
		custom: map[string]brain.Brain{"claude-native": c}, now: t0}
	c.replies = []string{`{"say":"claude-native"}`}
	r.found = discover.Found{Brains: []brain.Spec{claudeSpec(), spec("other")}, Headroom: map[string]discover.Headroom{}}
	r.start()
	return r
}

// choose is one turn's pick, with its notices off.
func choose(t *testing.T, r *rig, o TurnOpts) (string, error) {
	t.Helper()
	ch, err := r.set.NewTurn(context.Background(), "explain it", o)
	if err != nil {
		t.Fatal(err)
	}
	p, err := ch.Choose()
	return p.Name, err
}

// started waits for the next check to start and says on which model.
func started(t *testing.T, c *checked) string {
	t.Helper()
	select {
	case m := <-c.started:
		return m
	case <-time.After(10 * time.Second):
		t.Fatal("no check started")
		return ""
	}
}

func TestATurnDoesNotWaitOnACheckWhenAnotherArmIsChecked(t *testing.T) {
	c := &checked{version: "1.0", verdict: brain.Verdict{OK: true}, gate: make(chan struct{}), started: make(chan string, 8)}
	r := withChecked(t, c)
	r.log(pass("claude-native", "chat", strong)...) // claude scores best, but it has no verdict
	if got, err := choose(t, r, TurnOpts{}); err != nil || got != "other" {
		t.Fatalf("pick = %q, err = %v: the turn must take the checked brain", got, err)
	}
	started(t, c) // the check runs in the background, while the check is held
	if got, _ := choose(t, r, TurnOpts{}); got != "other" || c.count() != 1 {
		t.Errorf("pick = %q, checks = %d: a check in flight is not started again", got, c.count())
	}
	close(c.gate)
	r.idle()
	if got, err := choose(t, r, TurnOpts{}); err != nil || got != "claude-native" || c.count() != 1 {
		t.Errorf("pick = %q, err = %v, checks = %d: the arm is a candidate from the next turn", got, err, c.count())
	}
}

func TestAFirstStartWaitsForTheCheckOfTheArmItWants(t *testing.T) {
	c := &checked{version: "1.0", verdict: brain.Verdict{OK: true}, gate: make(chan struct{}), started: make(chan string, 8)}
	r := withChecked(t, c)
	r.found = discover.Found{Brains: []brain.Spec{claudeSpec()}, Headroom: map[string]discover.Headroom{}}
	r.start()
	got := make(chan string, 1)
	go func() { n, _ := choose(t, r, TurnOpts{}); got <- n }()
	started(t, c)
	select {
	case n := <-got:
		t.Fatalf("the turn went on (%q) before its only arm was checked", n)
	case <-time.After(100 * time.Millisecond):
	}
	close(c.gate)
	select {
	case n := <-got:
		if n != "claude-native" {
			t.Errorf("pick = %q", n)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("the turn did not go on after the check")
	}
}

func TestTheNoticeIsDimAndNamesTheArmAndTheVersionNumber(t *testing.T) {
	c := &checked{version: "GitHub Copilot CLI 1.0.124.", verdict: brain.Verdict{OK: true}, dflt: "sonnet"}
	r := withChecked(t, c)
	r.log(pass("claude-native", "chat", strong)...)
	choose(t, r, TurnOpts{})
	r.idle()
	infos, warns := r.told()
	if want := []string{"checking claude-native/sonnet in the background (first use with CLI 1.0.124)"}; !slices.Equal(infos, want) || len(warns) != 0 {
		t.Errorf("info = %q, warn = %q", infos, warns)
	}
	if data, _ := os.ReadFile(filepath.Join(r.state, ToolCheckName)); !strings.Contains(string(data), "GitHub Copilot CLI 1.0.124.") {
		t.Errorf("the cache keeps the whole version line: %s", data)
	}
}

func TestACheckIsCachedAndItsVerdictIsReadByANewProcess(t *testing.T) {
	c := &checked{version: "1.0", verdict: brain.Verdict{OK: true}}
	r := withChecked(t, c)
	r.log(pass("claude-native", "chat", strong)...)
	warm := func() string { // the first turn leaves the arm to the background, the next one uses it
		t.Helper()
		choose(t, r, TurnOpts{})
		r.idle()
		got, err := choose(t, r, TurnOpts{})
		if err != nil {
			t.Fatal(err)
		}
		return got
	}
	if warm() != "claude-native" || c.count() != 1 {
		t.Fatalf("the check must run once (checks %d)", c.count())
	}
	file := filepath.Join(r.state, ToolCheckName)
	data, err := os.ReadFile(file)
	if err != nil || !strings.Contains(string(data), `"/fake/bin/claude|"`) || !strings.Contains(string(data), `"version": "1.0"`) || !strings.Contains(string(data), `"ok": true`) {
		t.Fatalf("cache file = %s, %v", data, err)
	}
	// A new process with the same CLI version reads the verdict from the file: the arm is a candidate at once.
	r.start()
	if got, _ := choose(t, r, TurnOpts{}); got != "claude-native" || c.count() != 1 {
		t.Errorf("the cached verdict for this path and version must be used (pick %q, checks %d)", got, c.count())
	}
	// A change of omabrain's own lock (its tools-off words or environment rules) is checked again.
	c.lock = "L2"
	r.start()
	if warm() != "claude-native" || c.count() != 2 {
		t.Errorf("a changed lock must be checked again (checks %d)", c.count())
	}
	// A new version is checked again.
	c.version = "1.1"
	r.start()
	if warm() != "claude-native" || c.count() != 3 {
		t.Errorf("a changed version must be checked again (checks %d)", c.count())
	}
	if data, _ := os.ReadFile(file); !strings.Contains(string(data), `"version": "1.1"`) || strings.Contains(string(data), `"1.0"`) {
		t.Errorf("cache file = %s", data)
	}
}

func TestABrainThatFailsTheCheckIsOutOfRoutingWithItsReason(t *testing.T) {
	c := &checked{version: "1.0", verdict: brain.Verdict{Reason: "asked to list its tools, it did not answer NONE: Bash"}}
	r := withChecked(t, c)
	r.log(pass("claude-native", "chat", strong)...)
	r.log(fails("other", "chat", strong)...)
	choose(t, r, TurnOpts{})
	r.idle()
	turn, _, err := r.run("explain it", TurnOpts{})
	if err != nil || turn.Brain != "other" {
		t.Fatalf("brain=%q err=%v", turn.Brain, err)
	}
	if len(c.seen) != 0 {
		t.Error("a brain with its tools on was asked")
	}
	if _, warns := r.told(); !slices.Equal(warns, []string{"claude-native left out: its tools are not off (asked to list its tools, it did not answer NONE: Bash)"}) {
		t.Errorf("warn = %q", warns)
	}
	rep := r.set.Report()
	if !strings.Contains(rep, "tools on: asked to list its tools, it did not answer NONE: Bash") {
		t.Errorf("/brains must show the reason as the state:\n%s", rep)
	}
	// It stays out of later turns without another check, and a pin does not bring it back.
	if turn, _, err := r.run("explain it", TurnOpts{Pin: "claude-native"}); err != nil || turn.Brain != "other" || c.count() != 1 {
		t.Errorf("brain=%q err=%v checks=%d", turn.Brain, err, c.count())
	}
	// With nothing else left, the turn waits for the check, and the error says why.
	r2 := withChecked(t, &checked{version: "1.0", verdict: brain.Verdict{Reason: "lists 3 tools"}})
	r2.found = discover.Found{Brains: []brain.Spec{claudeSpec()}, Headroom: map[string]discover.Headroom{}}
	r2.start()
	_, _, err = r2.run("explain it", TurnOpts{})
	if err == nil || !strings.Contains(err.Error(), "left out because their tools are not off: claude-native (lists 3 tools)") {
		t.Errorf("err = %v", err)
	}
}

func TestACheckThatCannotRunIsNoVerdictAndTheBrainStaysIn(t *testing.T) {
	for name, c := range map[string]*checked{
		"the check fails to run": {version: "1.0", probeEr: errors.New("the CLI is signed out")},
		"the version is unknown": {version: "1.0", idErr: &brain.DownError{Brain: "claude-native", Reason: "gone"}},
	} {
		t.Run(name, func(t *testing.T) {
			r := withChecked(t, c)
			r.found = discover.Found{Brains: []brain.Spec{claudeSpec()}, Headroom: map[string]discover.Headroom{}}
			r.start()
			r.log(pass("claude-native", "chat", strong)...)
			if turn, _, err := r.run("explain it", TurnOpts{}); err != nil || turn.Brain != "claude-native" {
				t.Fatalf("the brain stays in routing: brain=%q err=%v", turn.Brain, err)
			}
			if _, err := os.Stat(filepath.Join(r.state, ToolCheckName)); !os.IsNotExist(err) {
				t.Errorf("nothing may be cached without a verdict: %v", err)
			}
			if rep := r.set.Report(); strings.Contains(rep, "tools on") {
				t.Errorf("no verdict, no state:\n%s", rep)
			}
			if _, warns := r.told(); len(warns) != 0 {
				t.Errorf("warn = %q", warns)
			}
			// A later session tries the check again.
			before := c.count()
			r.start()
			if _, _, err := r.run("explain it", TurnOpts{}); err != nil {
				t.Fatal(err)
			}
			if name == "the check fails to run" && c.count() != before+1 {
				t.Errorf("the next session must try the check again (checks %d, before %d)", c.count(), before)
			}
		})
	}
}

func TestACheckThatRunsOutOfTimeIsUnknownForTheSessionAndNotCached(t *testing.T) {
	c := &checked{version: "1.0", probeEr: brain.ErrProbeTimeout}
	r := withChecked(t, c)
	r.log(pass("claude-native", "chat", strong)...)
	choose(t, r, TurnOpts{})
	r.idle()
	for range 2 {
		if got, _ := choose(t, r, TurnOpts{}); got != "other" {
			t.Errorf("pick = %q: an arm whose check timed out is left out while another is checked", got)
		}
	}
	r.idle()
	if c.count() != 1 {
		t.Errorf("checks = %d: a timed-out check is not retried in the session", c.count())
	}
	if _, warns := r.told(); len(warns) != 1 || !strings.Contains(warns[0], "claude-native left out: its tools-off check ran out of time") {
		t.Errorf("warn = %q", warns)
	}
	if _, err := os.Stat(filepath.Join(r.state, ToolCheckName)); !os.IsNotExist(err) {
		t.Errorf("a timeout is not a verdict, so nothing is cached: %v", err)
	}
	// With no other arm, the turn that waited goes on, as for any check that cannot run.
	r.found = discover.Found{Brains: []brain.Spec{claudeSpec()}, Headroom: map[string]discover.Headroom{}}
	r.start()
	if got, err := choose(t, r, TurnOpts{}); err != nil || got != "claude-native" || c.count() != 2 {
		t.Errorf("pick = %q, err = %v, checks = %d: a new session tries again", got, err, c.count())
	}
}

func TestEachArmIsCheckedOnItsModelAndAnUncheckedOneIsLeftOut(t *testing.T) {
	c := &checked{version: "1.0", verdict: brain.Verdict{OK: true}, dflt: "sonnet"}
	r := withChecked(t, c)
	r.found.Brains[0] = spec("claude-native", func(s *brain.Spec) {
		s.Kind, s.Profile, s.Model, s.Models = "agent-cli", "copilot", "sonnet", []string{"sonnet", "opus"}
	})
	r.start()
	// The cache holds sonnet only.
	cache := brain.ToolCache{Path: filepath.Join(r.state, ToolCheckName)}
	if err := cache.Store("/fake/bin/claude", "sonnet", "1.0", "L1", brain.Verdict{OK: true}, t0); err != nil {
		t.Fatal(err)
	}
	arms := func() []string {
		ch, err := r.set.NewTurn(context.Background(), "explain it", TurnOpts{})
		if err != nil {
			t.Fatal(err)
		}
		cands, _, _ := ch.candidates(t0, true)
		for _, cand := range cands {
			if cand.Name == "claude-native" {
				return cand.Models
			}
		}
		return nil
	}
	if got := arms(); !slices.Equal(got, []string{"sonnet"}) {
		t.Errorf("arms = %v, want the checked one only", got)
	}
	r.idle()
	if got := c.modelList(); got != "opus" {
		t.Errorf("checked on %q, want opus alone: sonnet is cached", got)
	}
	if got := arms(); !slices.Equal(got, []string{"sonnet", "opus"}) {
		t.Errorf("arms = %v, want both after the check", got)
	}
	// A model the call names that is not an arm waits for its own check.
	if got, err := choose(t, r, TurnOpts{Pin: "claude-native", Model: "haiku"}); err != nil || got != "claude-native" || c.modelList() != "opus,haiku" {
		t.Errorf("pick = %q, err = %v, checked on %q", got, err, c.modelList())
	}
}

func TestAModelThatLeaksTakesTheBrainOutOfRouting(t *testing.T) {
	c := &checked{version: "1.0", verdict: brain.Verdict{OK: true}, dflt: "sonnet",
		verdictFor: map[string]brain.Verdict{"opus": {Reason: "tool event in the stream: tool_use Bash"}}}
	r := withChecked(t, c)
	r.log(pass("claude-native", "chat", strong)...)
	r.log(fails("other", "chat", strong)...)
	if turn, _, err := r.run("explain it", TurnOpts{Pin: "claude-native", Model: "opus"}); err != nil || turn.Brain != "other" {
		t.Fatalf("brain = %q, err = %v: a brain that leaks on the model asked for is out", turn.Brain, err)
	}
	if turn, _, err := r.run("explain it", TurnOpts{}); err != nil || turn.Brain != "other" {
		t.Errorf("brain = %q, err = %v: the lock is the CLI's, so the default model is out too", turn.Brain, err)
	}
	if rep := r.set.Report(); !strings.Contains(rep, "tools on: tool event in the stream") {
		t.Errorf("report:\n%s", rep)
	}
}

func TestChecksRunOneAtATimeAndWarmupChecksEveryArmInTheBackground(t *testing.T) {
	c := &checked{version: "1.0", verdict: brain.Verdict{OK: true}, dflt: "sonnet"}
	r := withChecked(t, c)
	r.found.Brains[0] = spec("claude-native", func(s *brain.Spec) {
		s.Kind, s.Profile, s.Model, s.Models = "agent-cli", "copilot", "sonnet", []string{"sonnet", "opus", "haiku"}
	})
	r.start()
	r.set.Warmup()
	deadline := time.Now().Add(10 * time.Second)
	for c.count() < 3 && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	r.idle()
	if got := c.modelList(); got != "sonnet,opus,haiku" {
		t.Errorf("warm-up checked %q, want each arm in order", got)
	}
	if c.maxActive != 1 {
		t.Errorf("%d checks ran at once, want one", c.maxActive)
	}
	// The verdicts are in the cache: a new process has nothing to warm up.
	r.start()
	r.set.Warmup()
	r.idle()
	if got, _ := choose(t, r, TurnOpts{}); c.count() != 3 || got == "" {
		t.Errorf("checks = %d after a second warm-up", c.count())
	}
}

func TestClosingTheSetStopsTheWarmupAndItsCheck(t *testing.T) {
	c := &checked{version: "1.0", verdict: brain.Verdict{OK: true}, dflt: "sonnet", gate: make(chan struct{}), started: make(chan string, 8)}
	r := withChecked(t, c)
	r.found.Brains[0] = spec("claude-native", func(s *brain.Spec) {
		s.Kind, s.Profile, s.Model, s.Models = "agent-cli", "copilot", "sonnet", []string{"sonnet", "opus"}
	})
	r.start()
	r.set.Warmup()
	started(t, c)
	done := make(chan struct{})
	go func() { r.set.Close(); close(done) }()
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		t.Fatal("Close did not end the check")
	}
	if c.count() != 1 {
		t.Errorf("checks = %d: the warm-up went on after Close", c.count())
	}
	if _, err := os.Stat(filepath.Join(r.state, ToolCheckName)); !os.IsNotExist(err) {
		t.Errorf("a check that was stopped has no verdict to cache: %v", err)
	}
}

func TestARunOfOneRequestLeavesUncheckedArmsOutWithoutCheckingThem(t *testing.T) {
	c := &checked{version: "1.0", verdict: brain.Verdict{OK: true}}
	r := withChecked(t, c)
	r.oneshot = true
	r.start()
	r.log(pass("claude-native", "chat", strong)...)
	if got, _ := choose(t, r, TurnOpts{}); got != "other" {
		t.Errorf("pick = %q", got)
	}
	r.idle()
	if c.count() != 0 {
		t.Errorf("checks = %d: -p checks only the arm its turn needs", c.count())
	}
}
