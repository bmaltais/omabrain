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

	"github.com/bmaltais/omabrain/internal/act"
	"github.com/bmaltais/omabrain/internal/brain"
	"github.com/bmaltais/omabrain/internal/discover"
	"github.com/bmaltais/omabrain/internal/outcome"
)

var t0 = time.Date(2026, 12, 17, 12, 0, 0, 0, time.UTC)

// fake is a brain that answers from a script and keeps the requests it got.
type fake struct {
	mu      sync.Mutex
	replies []string
	// childReplies, when set, answer the turns of subagents (their task ends
	// with the summary request) in order; replies answer the rest. A child runs
	// beside its parent, so one list in call order would be a race.
	childReplies []string
	children     int
	parents      int
	err          error // returned for every call when set
	errs         []error
	seen         []brain.Request
}

func (f *fake) Ask(_ context.Context, req brain.Request) (brain.Reply, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.seen = append(f.seen, req)
	if f.childReplies != nil && len(req.Messages) > 0 && strings.Contains(req.Messages[0].Text, "When finished, return a concise summary") {
		n := min(f.children, len(f.childReplies)-1)
		f.children++
		return brain.Reply{Text: f.childReplies[n], Model: "m-" + req.Model, Effort: req.Effort, TokensIn: 10, TokensOut: 5, CostUSD: 0.01}, nil
	}
	if f.err != nil {
		return brain.Reply{}, f.err
	}
	if n := len(f.seen) - 1; n < len(f.errs) && f.errs[n] != nil {
		return brain.Reply{}, f.errs[n]
	}
	n := min(len(f.seen), len(f.replies)) - 1
	if f.childReplies != nil {
		f.parents++
		n = min(f.parents, len(f.replies)) - 1
	}
	return brain.Reply{Text: f.replies[n], Model: "m-" + req.Model, Effort: req.Effort, TokensIn: 10, TokensOut: 5, CostUSD: 0.01}, nil
}

// rig is a Set with fake brains and scratch folders.
type rig struct {
	t      *testing.T
	set    *Set
	config string
	state  string
	brains map[string]*fake
	custom map[string]brain.Brain // brains of another type, by name; they win over brains
	found  discover.Found
	now    time.Time

	oneshot bool       // the Set is of a -p run
	nm      sync.Mutex // guards infos and warns, which the background checks write
	infos   []string   // what the checks told as going on
	warns   []string   // what they told as wrong
}

func spec(name string, mods ...func(*brain.Spec)) brain.Spec {
	s := brain.Spec{Name: name, Kind: "command", Command: []string{"x"}, Source: brain.SourceFound, Local: true}
	for _, m := range mods {
		m(&s)
	}
	return s
}

func newRig(t *testing.T, specs ...brain.Spec) *rig {
	t.Helper()
	r := &rig{t: t, config: t.TempDir(), state: t.TempDir(), brains: map[string]*fake{}, now: t0,
		found: discover.Found{Brains: specs, Headroom: map[string]discover.Headroom{}}}
	for _, s := range specs {
		r.brains[s.Name] = &fake{replies: []string{`{"say":"hello"}`}}
	}
	r.start()
	return r
}

func (r *rig) start() {
	r.set = Start(Options{ConfigDir: r.config, StateDir: r.state,
		Discover: func() discover.Found { return r.found },
		NewBrain: func(s brain.Spec) (brain.Brain, error) {
			if b, ok := r.custom[s.Name]; ok {
				return b, nil
			}
			if f, ok := r.brains[s.Name]; ok {
				return f, nil
			}
			return &fake{replies: []string{`{"say":"declared"}`}}, nil
		},
		Now: func() time.Time { return r.now }, Rand: func() int { return 1 }, Oneshot: r.oneshot})
	r.set.Notes(r.note(&r.infos), r.note(&r.warns))
	r.t.Cleanup(r.set.Close)
	if err := r.set.Wait(context.Background()); err != nil {
		r.t.Fatal(err)
	}
}

func (r *rig) note(to *[]string) func(string) {
	return func(s string) {
		r.nm.Lock()
		defer r.nm.Unlock()
		*to = append(*to, s)
	}
}

// told is what the checks said, as going on and as wrong.
func (r *rig) told() (infos, warns []string) {
	r.nm.Lock()
	defer r.nm.Unlock()
	return slices.Clone(r.infos), slices.Clone(r.warns)
}

// idle waits until no check is queued or running.
func (r *rig) idle() {
	r.t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for {
		r.set.pm.Lock()
		busy := r.set.probes.running
		r.set.pm.Unlock()
		if !busy {
			return
		}
		if time.Now().After(deadline) {
			r.t.Fatal("the background checks did not end")
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func (r *rig) write(name, text string) {
	r.t.Helper()
	if err := os.WriteFile(filepath.Join(r.config, name), []byte(text), 0o600); err != nil {
		r.t.Fatal(err)
	}
}

// log seeds the outcome log.
func (r *rig) log(lines ...outcome.Line) {
	r.t.Helper()
	for _, l := range lines {
		if l.Time.IsZero() {
			l.Time = t0.Add(-time.Hour)
		}
		if err := outcome.Append(filepath.Join(r.state, LogName), l); err != nil {
			r.t.Fatal(err)
		}
	}
}

func (r *rig) lines() []outcome.Line {
	r.t.Helper()
	ls, err := outcome.Recent(filepath.Join(r.state, LogName), 5000)
	if err != nil {
		r.t.Fatal(err)
	}
	return ls
}

// run takes a request through the loop with the routed chooser, in a scratch folder.
func (r *rig) run(request string, o TurnOpts) (act.Turn, []string, error) {
	r.t.Helper()
	ch, err := r.set.NewTurn(context.Background(), request, o)
	if err != nil {
		return act.Turn{}, nil, err
	}
	root := r.t.TempDir()
	var notices []string
	loop := &act.Loop{Chooser: ch, Tools: act.FS{Root: root}, Dir: root, OnNotice: func(s string) { notices = append(notices, s) }}
	turn, err := loop.Run(context.Background(), request)
	return turn, notices, err
}

// pass is n passing lines of a brain. Router v2 draws from a posterior, so a
// test that needs a brain to win gives it a record long enough that no draw
// of an unmeasured brain beats it (strong, 30).
const strong = 30

func pass(brain, task string, n int) []outcome.Line {
	var ls []outcome.Line
	for range n {
		ls = append(ls, outcome.Line{Role: task, Task: task, Brain: brain, Result: outcome.OK, Secs: 5})
	}
	return ls
}

// fails is n failing lines of a brain: a brain that only loses draws.
func fails(brain, task string, n int) []outcome.Line {
	var ls []outcome.Line
	for range n {
		ls = append(ls, outcome.Line{Role: task, Task: task, Brain: brain, Result: outcome.Fail, Secs: 5})
	}
	return ls
}

func TestRoutingPicksByTheScoresInTheLog(t *testing.T) {
	r := newRig(t, spec("slow"), spec("good"))
	r.log(pass("good", "chat", strong)...)
	r.log(outcome.Line{Role: "chat", Task: "chat", Brain: "slow", Result: outcome.Fail, Secs: 5})
	turn, _, err := r.run("explain the loop", TurnOpts{})
	if err != nil || turn.Brain != "good" {
		t.Fatalf("brain=%q err=%v", turn.Brain, err)
	}
	if len(r.brains["slow"].seen) != 0 {
		t.Error("the lower score was asked")
	}
}

func TestAHeadroomOverItsThresholdIsBlockedUntilItResets(t *testing.T) {
	r := newRig(t, spec("claude"), spec("other"))
	r.log(pass("claude", "chat", strong)...)
	r.log(fails("other", "chat", strong)...)
	r.found.Headroom["claude"] = discover.Headroom{Provider: "claude", Label: "Weekly", Percent: 95, Threshold: 90, ResetsAt: t0.Add(time.Hour)}
	r.set.Refresh()
	if turn, _, err := r.run("explain it", TurnOpts{}); err != nil || turn.Brain != "other" {
		t.Fatalf("brain=%q err=%v", turn.Brain, err)
	}
	r.now = t0.Add(2 * time.Hour) // the limit has reset
	if turn, _, err := r.run("explain it", TurnOpts{}); err != nil || turn.Brain != "claude" {
		t.Fatalf("after the reset: brain=%q err=%v", turn.Brain, err)
	}
}

func TestFallbackOnDownLogsDownThenTheGrade(t *testing.T) {
	r := newRig(t, spec("a"), spec("b"))
	r.log(pass("a", "chat", strong)...) // a is the best record
	r.brains["a"].err = &brain.DownError{Brain: "a", Reason: "timeout"}
	turn, notices, err := r.run("what does this do", TurnOpts{})
	if err != nil || turn.Brain != "b" {
		t.Fatalf("brain=%q err=%v", turn.Brain, err)
	}
	if len(notices) != 1 || notices[0] != "a failed (timeout), trying b..." {
		t.Errorf("notices = %q", notices)
	}
	ls := r.lines()
	got := ls[len(ls)-2:]
	if len(ls) != strong+2 || got[0].Brain != "a" || got[0].Result != outcome.Down || got[1].Brain != "b" || got[1].Result != outcome.OK {
		t.Errorf("log tail = %+v", got)
	}
	if got[0].Task != "chat" || got[0].Role != "chat" || got[1].Model == "" {
		t.Errorf("fields = %+v", got)
	}
}

func TestFallbackOnABadAnswerAndOnRepairsExhausted(t *testing.T) {
	for name, set := range map[string]func(*fake){
		"bad answer":        func(f *fake) { f.err = &brain.AnswerError{Brain: "a", Reason: "tool event", Cause: brain.ErrToolUse} },
		"repairs exhausted": func(f *fake) { f.replies = []string{"not json"} },
	} {
		t.Run(name, func(t *testing.T) {
			r := newRig(t, spec("a"), spec("b"))
			r.log(pass("a", "chat", strong)...)
			set(r.brains["a"])
			turn, _, err := r.run("explain it", TurnOpts{})
			if err != nil || turn.Brain != "b" {
				t.Fatalf("brain=%q err=%v", turn.Brain, err)
			}
			ls := r.lines()
			if got := ls[len(ls)-2]; got.Brain != "a" || got.Result != outcome.Fail {
				t.Errorf("the failed brain's line = %+v", got)
			}
		})
	}
}

func TestAnswerFailureSucceedsAtRaisedEffortWithoutFallback(t *testing.T) {
	r := retryRig(t, "kimi-k3", "low")
	r.brains["claude"].err = nil
	r.brains["claude"].errs = []error{
		&brain.AnswerError{Brain: "claude", Reason: "tool event", Cause: brain.ErrToolUse},
		nil,
	}

	turn, notices, err := r.run("explain it", TurnOpts{})
	if err != nil || turn.Brain != "claude" {
		t.Fatalf("brain=%q err=%v", turn.Brain, err)
	}
	if got := r.brains["claude"].seen; len(got) != 2 || got[0].Model != "kimi-k3" || got[1].Model != "kimi-k3" ||
		got[0].Effort != "low" || got[1].Effort != "high" {
		t.Errorf("same-brain retry calls = %+v, want kimi-k3 at low then high", got)
	}
	if len(r.brains["copilot"].seen) != 0 {
		t.Errorf("fallback calls = %d, want none", len(r.brains["copilot"].seen))
	}
	if len(notices) != 1 || !strings.Contains(notices[0], "retrying at high effort") {
		t.Errorf("notices = %q, want one raised-effort retry notice", notices)
	}
	lines := r.lines()
	if len(lines) != 2 || lines[0].Brain != "claude" || lines[0].Effort != "low" || lines[0].Result != outcome.Fail ||
		lines[1].Brain != "claude" || lines[1].Effort != "high" || lines[1].Result != outcome.OK {
		t.Errorf("outcomes = %+v, want one low-effort failure then a high-effort success", lines)
	}
}

func TestNothingLeftFailsWithTheRoutersReason(t *testing.T) {
	r := newRig(t, spec("a"))
	r.brains["a"].err = &brain.DownError{Brain: "a", Reason: "refused"}
	_, _, err := r.run("explain it", TurnOpts{})
	if err == nil || !strings.Contains(err.Error(), "no brain left to take the turn: 1 candidates (1 already tried)") || !brain.IsDown(err) {
		t.Errorf("err = %v", err)
	}
	if ls := r.lines(); len(ls) != 1 || ls[0].Result != outcome.Down {
		t.Errorf("log = %+v", ls)
	}
	empty := newRig(t)
	if _, _, err := empty.run("hi", TurnOpts{}); err == nil || !strings.Contains(err.Error(), "no brains") {
		t.Errorf("no brains: err = %v", err)
	}
}

func TestOneLinePerAttemptAndNoTextInTheLog(t *testing.T) {
	r := newRig(t, spec("a"), spec("b"))
	r.log(pass("a", "edit", strong)...)
	r.brains["a"].err = &brain.DownError{Brain: "a", Reason: "secret-reason-text"}
	r.brains["b"].replies = []string{
		`{"say":"UNIQUE-ANSWER-TEXT","actions":[{"kind":"write","path":"f.txt","text":"UNIQUE-FILE-TEXT"}],"more":true}`,
		`{"say":"done"}`}
	if _, _, err := r.run("add UNIQUE-REQUEST-TEXT to f.txt", TurnOpts{}); err != nil {
		t.Fatal(err)
	}
	if ls := r.lines(); len(ls) != strong+2 {
		t.Fatalf("a down line and a grade for two rounds on one brain: %d lines: %+v", len(ls), ls)
	}
	data, _ := os.ReadFile(filepath.Join(r.state, LogName))
	for _, leak := range []string{"UNIQUE", "secret-reason", "f.txt"} {
		if strings.Contains(string(data), leak) {
			t.Errorf("the log holds %q:\n%s", leak, data)
		}
	}
	last := r.lines()[strong+1]
	if last.Brain != "b" || last.Result != outcome.OK || last.Task != "edit" || last.TokensIn != 20 || last.Cost != 0.02 {
		t.Errorf("the grade line = %+v (two calls on b)", last)
	}
	if last.Rounds != 2 || last.Repairs != 0 || last.Restarts != 0 {
		t.Errorf("the grade line counts %d rounds, %d repairs, %d restarts, want 2, 0, 0", last.Rounds, last.Repairs, last.Restarts)
	}
}

// restarting answers a bad answer first, then a good one from a process that
// was started again, like a live claude after a repair.
type restarting struct{ calls int }

func (b *restarting) Ask(context.Context, brain.Request) (brain.Reply, error) {
	b.calls++
	if b.calls == 1 {
		return brain.Reply{Text: "not json", Model: "m"}, nil
	}
	return brain.Reply{Text: `{"say":"fixed"}`, Model: "m", Replayed: true}, nil
}

func TestTheGradeLineCountsRoundsRepairsAndRestarts(t *testing.T) {
	r := newRig(t, spec("a"))
	r.custom = map[string]brain.Brain{"a": &restarting{}}
	r.start()
	if _, _, err := r.run("explain it", TurnOpts{}); err != nil {
		t.Fatal(err)
	}
	ls := r.lines()
	if got := ls[len(ls)-1]; got.Rounds != 1 || got.Repairs != 1 || got.Restarts != 1 {
		t.Errorf("the grade line = %+v, want 1 round, 1 repair, 1 restart", got)
	}
}

func TestGradingPerTaskType(t *testing.T) {
	write := `{"say":"x","actions":[{"kind":"write","path":"f.txt","text":"1"}]}`
	cases := []struct {
		name, request, answer string
		want                  outcome.Result
		task                  string
	}{
		{"chat answered", "explain this", `{"say":"it does x"}`, outcome.OK, "chat"},
		{"chat said nothing", "explain this", `{}`, outcome.Fail, "chat"},
		{"edit changed a file", "add a file f.txt", write, outcome.OK, "edit"},
		{"edit only talked", "add a file f.txt", `{"say":"sure"}`, outcome.Fail, "edit"},
		{"build exit 0", "run the tests", `{"actions":[{"kind":"run","cmd":"true # go test"}]}`, outcome.OK, "build"},
		{"build exit 1", "run the tests", `{"actions":[{"kind":"run","cmd":"false # go test"}]}`, outcome.Fail, "build"},
		{"build ran no build command", "run the tests", `{"actions":[{"kind":"run","cmd":"echo hi"}]}`, outcome.Fail, "build"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			r := newRig(t, spec("a"))
			r.brains["a"].replies = []string{tc.answer, `{"say":"done"}`}
			if _, _, err := r.run(tc.request, TurnOpts{}); err != nil {
				t.Fatal(err)
			}
			ls := r.lines()
			if len(ls) != 1 || ls[0].Result != tc.want || ls[0].Task != tc.task {
				t.Errorf("log = %+v, want %s for %s", ls, tc.want, tc.task)
			}
		})
	}
}

func TestPins(t *testing.T) {
	r := newRig(t, spec("a"), spec("b", func(s *brain.Spec) { s.Models = []string{"big"}; s.Model = "small" }))
	r.log(pass("a", "chat", strong)...)
	r.write("roles.toml", "[review]\nbrain = \"b\"\nmodel = \"big\"\neffort = \"high\"\n")
	r.set.Refresh()

	// A brain name pins that brain, and its outcomes count toward the task type.
	if turn, _, err := r.run("explain it", TurnOpts{Pin: "b"}); err != nil || turn.Brain != "b" {
		t.Fatalf("brain pin: brain=%q err=%v", turn.Brain, err)
	}
	if got := r.lines(); got[len(got)-1].Role != "chat" || got[len(got)-1].Brain != "b" {
		t.Errorf("a brain pin logs the task's role: %+v", got[len(got)-1])
	}
	// A role name pins what its table says, and logs under the role.
	if turn, _, err := r.run("explain it", TurnOpts{Pin: "review"}); err != nil || turn.Brain != "b" {
		t.Fatalf("role pin: brain=%q err=%v", turn.Brain, err)
	}
	got := r.lines()
	if last := got[len(got)-1]; last.Role != "review" || last.Effort != "high" || last.Model != "m-big" {
		t.Errorf("role pin line = %+v", last)
	}
	if seen := r.brains["b"].seen; seen[len(seen)-1].Model != "big" || seen[len(seen)-1].Effort != "high" {
		t.Errorf("the role's model and effort reach the brain: %+v", seen[len(seen)-1])
	}
	// A pin of nothing known is an error that lists the names.
	if _, _, err := r.run("explain it", TurnOpts{Pin: "nope"}); err == nil || !strings.Contains(err.Error(), "known: a, b, review") {
		t.Errorf("unknown pin: err = %v", err)
	}
	if names := strings.Join(r.set.Names(), ","); names != "a,b,review" {
		t.Errorf("Names = %s", names)
	}
}

func TestARolePinnedBrainThatIsMissingIsAnError(t *testing.T) {
	r := newRig(t, spec("a"))
	r.write("roles.toml", "[chat]\nbrain = \"gone\"\n")
	r.set.Refresh()
	if _, _, err := r.run("explain it", TurnOpts{}); err == nil || !strings.Contains(err.Error(), `pins brain "gone", which is not available`) {
		t.Errorf("err = %v", err)
	}
}

func TestAPinnedBrainThatFailsFallsBackToTheNext(t *testing.T) {
	r := newRig(t, spec("a"), spec("b"))
	r.brains["a"].err = &brain.DownError{Brain: "a", Reason: "refused"}
	turn, notices, err := r.run("explain it", TurnOpts{Pin: "a"})
	if err != nil || turn.Brain != "b" || len(notices) != 1 {
		t.Fatalf("brain=%q notices=%q err=%v", turn.Brain, notices, err)
	}
}

func TestModelAndEffortFlags(t *testing.T) {
	r := newRig(t, spec("a", func(s *brain.Spec) { s.Models = []string{"fast", "deep"} }), spec("b", func(s *brain.Spec) { s.Model = "only" }))
	r.log(pass("a", "chat", strong)...)
	if _, _, err := r.run("explain it", TurnOpts{Model: "deep", Effort: "low"}); err != nil {
		t.Fatal(err)
	}
	if got := r.brains["a"].seen[0]; got.Model != "deep" || got.Effort != "low" {
		t.Errorf("a lists deep: %+v", got)
	}
	// A model that the chosen brain does not list is not sent to it.
	if _, _, err := r.run("explain it", TurnOpts{Pin: "b", Model: "deep"}); err != nil {
		t.Fatal(err)
	}
	if got := r.brains["b"].seen[0]; got.Model != "deep" {
		t.Errorf("a pin takes the model as given: %+v", got)
	}
	r.log(pass("b", "chat", strong)...)
	if _, _, err := r.run("explain it", TurnOpts{Model: "deep"}); err != nil {
		t.Fatal(err)
	}
	if got := r.brains["b"].seen[1]; got.Model != "" {
		t.Errorf("b does not list deep: %+v", got)
	}
}

// An explicit --model on one command line wins over a model a config file
// pins for the role; with no flag, the pin's model runs.
func TestModelFlagBeatsTheModelOfARolePin(t *testing.T) {
	r := newRig(t, spec("a", func(s *brain.Spec) { s.Models = []string{"fast", "deep"} }))
	r.write("roles.toml", "[chat]\nbrain = \"a\"\nmodel = \"fast\"\n")
	r.set.Refresh()
	if _, _, err := r.run("explain it", TurnOpts{}); err != nil {
		t.Fatal(err)
	}
	if got := r.brains["a"].seen[0]; got.Model != "fast" {
		t.Errorf("no flag: the pin's model, got %+v", got)
	}
	if _, _, err := r.run("explain it", TurnOpts{Model: "deep"}); err != nil {
		t.Fatal(err)
	}
	if got := r.brains["a"].seen[1]; got.Model != "deep" {
		t.Errorf("--model deep: got %+v", got)
	}
}

func TestStartDoesNotWaitForDiscovery(t *testing.T) {
	gate := make(chan struct{})
	r := &rig{t: t, config: t.TempDir(), state: t.TempDir()}
	r.write("brains.toml", "[[brain]]\nname = \"mine\"\nkind = \"command\"\ncommand = [\"x\"]\n")
	set := Start(Options{ConfigDir: r.config, StateDir: r.state, Discover: func() discover.Found {
		<-gate
		return discover.Found{Brains: []brain.Spec{spec("found")}}
	}, NewBrain: func(brain.Spec) (brain.Brain, error) { return &fake{replies: []string{`{"say":"x"}`}}, nil }})
	if set.Ready() || strings.Join(set.Names(), ",") != "mine" {
		t.Errorf("before discovery: ready=%v names=%v", set.Ready(), set.Names())
	}
	if rep := set.Report(); !strings.Contains(rep, "mine") || !strings.Contains(rep, "discovery is still running") {
		t.Errorf("report:\n%s", rep)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()
	if _, err := set.NewTurn(ctx, "explain it", TurnOpts{}); !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("a turn waits for discovery: %v", err)
	}
	close(gate)
	if err := set.Wait(context.Background()); err != nil || strings.Join(set.Names(), ",") != "found,mine" {
		t.Errorf("after: err=%v names=%v", err, set.Names())
	}
}

func TestDeclaredWinsAndConfigErrorsAreKept(t *testing.T) {
	r := newRig(t, spec("same", func(s *brain.Spec) { s.Local = true }))
	r.write("brains.toml", "[[brain]]\nname = \"same\"\nkind = \"command\"\ncommand = [\"y\"]\n")
	r.set.Refresh()
	if s := r.set.current().byName["same"]; s.Source != brain.SourceDeclared || s.Local {
		t.Errorf("the declared brain must win: %+v", s)
	}
	r.write("brains.toml", "[[brain]]\nname = \"x\"\nbogus = 1\n")
	r.write("roles.toml", "[chat]\nmodel = \"m\"\n")
	r.set.Refresh()
	errs := r.set.ConfigErrors()
	if len(errs) != 2 || !strings.Contains(errs[0], "bogus") || !strings.Contains(errs[1], "pins a model but no brain") {
		t.Errorf("config errors = %q", errs)
	}
	if names := r.set.Names(); strings.Join(names, ",") != "same" {
		t.Errorf("a bad brains.toml declares nothing; the found brain stays: %v", names)
	}
}

func TestRefreshPicksUpNewBrains(t *testing.T) {
	r := newRig(t, spec("a"))
	r.found.Brains = append(r.found.Brains, spec("late"))
	r.brains["late"] = &fake{replies: []string{`{"say":"x"}`}}
	r.set.Refresh()
	if strings.Join(r.set.Names(), ",") != "a,late" {
		t.Errorf("names = %v", r.set.Names())
	}
}

func TestReportHintsAtModelsNoPairingConnects(t *testing.T) {
	r := newRig(t, spec("a"))
	un := func(recipes ...string) []discover.Unpaired {
		var out []discover.Unpaired
		for _, id := range recipes {
			out = append(out, discover.Unpaired{Host: "gx10-f5f4", Recipe: id})
		}
		return out
	}
	r.found.Unpaired = un("inkling-2-mini-tensorfold")
	r.set.Refresh()
	parts := r.set.Parts()
	if want := []string{"gx10-f5f4 also shares inkling-2-mini-tensorfold; to use it: omarchy models pair gx10-f5f4 inkling-2-mini-tensorfold"}; !slices.Equal(parts.Hints, want) {
		t.Errorf("hints = %q", parts.Hints)
	}
	if rep := r.set.Report(); !strings.HasPrefix(rep, "BRAIN") || !strings.Contains(rep, "\n"+parts.Hints[0]) {
		t.Errorf("the hint follows the table:\n%s", rep)
	}
	r.found.Unpaired = un("m1", "m2", "m3", "m4", "m5")
	r.set.Refresh()
	hints := r.set.Parts().Hints
	if len(hints) != 4 || !strings.Contains(hints[2], "pair gx10-f5f4 m3") || hints[3] != "and 2 more" {
		t.Errorf("at most 3 hints, then the rest counted: %q", hints)
	}
	r.found.Unpaired = un("m1", "m2", "m3")
	r.set.Refresh()
	if hints := r.set.Parts().Hints; len(hints) != 3 {
		t.Errorf("3 hints fit: %q", hints)
	}
	r.found.Unpaired = nil
	r.set.Refresh()
	if hints := r.set.Parts().Hints; len(hints) != 0 {
		t.Errorf("no hints: %q", hints)
	}
}

func TestReport(t *testing.T) {
	r := newRig(t, spec("claude", func(s *brain.Spec) { s.Kind = "agent-cli"; s.Profile = "claude"; s.Local = false }), spec("qwen"), spec("broken"))
	r.found.Headroom["claude"] = discover.Headroom{Provider: "claude", Label: "Weekly (7-day)", Percent: 41.4, Threshold: 90}
	r.set.Refresh()
	r.write("roles.toml", "[build]\nbrain = \"claude\"\neffort = \"high\"\n[build.effort_by_brain]\nqwen = \"low\"\n")
	r.set.Refresh()
	r.log(outcome.Line{Role: "chat", Task: "chat", Brain: "qwen", Result: outcome.OK, Secs: 1},
		outcome.Line{Role: "chat", Task: "chat", Brain: "qwen", Result: outcome.Fail, Secs: 1},
		outcome.Line{Role: "chat", Task: "chat", Brain: "broken", Result: outcome.Down, Time: t0.Add(-10 * time.Second)})
	rep := r.set.Report()
	for _, want := range []string{
		"claude", "agent-cli  found", "remote", "Weekly (7-day) 41% (limit 90%)",
		"qwen", "local", "1/2",
		"broken", "down",
		"role build: brain claude, effort high, effort by brain: qwen low",
	} {
		if !strings.Contains(rep, want) {
			t.Errorf("the report lacks %q:\n%s", want, rep)
		}
	}
	if strings.Contains(rep, "discovery is still running") {
		t.Errorf("discovery has finished:\n%s", rep)
	}
	r.found.Headroom["claude"] = discover.Headroom{Provider: "claude", Label: "Weekly", Percent: 95, Threshold: 90, ResetsAt: t0.Add(time.Hour)}
	r.set.Refresh()
	if rep := r.set.Report(); !strings.Contains(rep, "blocked") || !strings.Contains(rep, "resets") {
		t.Errorf("an over-limit brain is blocked:\n%s", rep)
	}
}

func TestARepeatingBrainStopsTheTurnAndIsLoggedAFailure(t *testing.T) {
	r := newRig(t, spec("a"))
	again := `{"actions":[{"kind":"run","cmd":"true"}],"more":true}`
	r.brains["a"].replies = []string{again}
	turn, _, err := r.run("explain it", TurnOpts{})
	if !errors.Is(err, act.ErrLoop) || len(turn.Rounds) != 2 {
		t.Fatalf("err=%v rounds=%d", err, len(turn.Rounds))
	}
	ls := r.lines()
	if len(ls) != 1 || ls[0].Brain != "a" || ls[0].Result != outcome.Fail || ls[0].TokensIn != 30 {
		t.Errorf("log = %+v (one failed line for the three calls)", ls)
	}
}

func TestARefusalIsNudgedThenTheNextBrainTakesTheRoundAndTheFirstIsLoggedAFailure(t *testing.T) {
	r := newRig(t, spec("a"), spec("b"))
	r.log(pass("a", "chat", strong)...)
	r.brains["a"].replies = []string{`{"say":"I can't help with that."}`}
	turn, notices, err := r.run("explain it", TurnOpts{})
	if err != nil || turn.Brain != "b" || len(r.brains["a"].seen) != 2 {
		t.Fatalf("brain=%q err=%v asks=%d", turn.Brain, err, len(r.brains["a"].seen))
	}
	if len(notices) != 1 || notices[0] != "a failed (refused the request), trying b..." {
		t.Errorf("notices = %q", notices)
	}
	ls := r.lines()
	if got := ls[len(ls)-2:]; got[0].Brain != "a" || got[0].Result != outcome.Fail || got[1].Brain != "b" || got[1].Result != outcome.OK {
		t.Errorf("log tail = %+v", got)
	}
}

func TestThePickCarriesTheBrainsWindowAndTheOptionOverridesIt(t *testing.T) {
	r := newRig(t, spec("a", func(s *brain.Spec) { s.Context = 131072 }), spec("b"))
	r.log(pass("b", "chat", strong)...)
	window := func() int {
		ch, err := r.set.NewTurn(context.Background(), "explain it", TurnOpts{})
		if err != nil {
			t.Fatal(err)
		}
		p, err := ch.Choose()
		if err != nil {
			t.Fatal(err)
		}
		return p.Window
	}
	if got := window(); got != brain.DefaultWindow {
		t.Errorf("brain b: window %d", got)
	}
	r.log(pass("a", "chat", strong)...)
	r.log(fails("b", "chat", strong)...)
	if got := window(); got != 131072 {
		t.Errorf("brain a: window %d", got)
	}
	r.set.opt.Window = 4000
	if got := window(); got != 4000 {
		t.Errorf("override: window %d", got)
	}
	getenv := func(k string) string { return map[string]string{WindowEnv: "5000"}[k] }
	if o := DefaultOptions(getenv, "/h"); o.Window != 5000 {
		t.Errorf("env window = %d", o.Window)
	}
	if o := DefaultOptions(func(string) string { return "" }, "/h"); o.Window != 0 {
		t.Errorf("no env, window = %d", o.Window)
	}
}

// The XDG specification: a base directory that is not an absolute path is
// invalid and ignored, so omabrain does not write in the folder it started in.
func TestAnXDGFolderThatIsNotAbsoluteIsIgnored(t *testing.T) {
	env := func(m map[string]string) func(string) string { return func(k string) string { return m[k] } }
	for _, tc := range []struct {
		name string
		env  map[string]string
		home string
		want string
	}{
		{"absolute", map[string]string{"XDG_STATE_HOME": "/s"}, "/h", "/s/omabrain"},
		{"relative", map[string]string{"XDG_STATE_HOME": "state"}, "/h", "/h/.local/state/omabrain"},
		{"dot", map[string]string{"XDG_STATE_HOME": "."}, "/h", "/h/.local/state/omabrain"},
		{"unset", nil, "/h", "/h/.local/state/omabrain"},
		{"relative, no home", map[string]string{"XDG_STATE_HOME": "state"}, "", ""},
	} {
		if got := DefaultOptions(env(tc.env), tc.home).StateDir; got != tc.want {
			t.Errorf("%s: StateDir = %q, want %q", tc.name, got, tc.want)
		}
	}
	if got := DefaultOptions(env(map[string]string{"XDG_CONFIG_HOME": "cfg"}), "/h").ConfigDir; got != "/h/.config/omabrain" {
		t.Errorf("relative XDG_CONFIG_HOME: ConfigDir = %q", got)
	}
}

func TestARolesEffortCanDifferForEachBrain(t *testing.T) {
	r := newRig(t, spec("claude"), spec("gx10.qwen"))
	r.write("roles.toml", "[chat]\neffort = \"high\"\n[chat.effort_by_brain]\n\"gx10.qwen\" = \"low\"\n")
	r.set.Refresh()
	for _, tc := range []struct{ pin, want string }{{"claude", "high"}, {"gx10.qwen", "low"}} {
		if _, _, err := r.run("explain it", TurnOpts{Pin: tc.pin}); err != nil {
			t.Fatal(err)
		}
		seen := r.brains[tc.pin].seen
		if got := seen[len(seen)-1].Effort; got != tc.want {
			t.Errorf("--brain %s: effort %q, want %q", tc.pin, got, tc.want)
		}
	}
	// The router's own pick, and --effort over the table.
	r.log(pass("gx10.qwen", "chat", strong)...)
	if _, _, err := r.run("explain it", TurnOpts{}); err != nil {
		t.Fatal(err)
	}
	if seen := r.brains["gx10.qwen"].seen; seen[len(seen)-1].Effort != "low" {
		t.Errorf("routed to the local brain: %+v", seen[len(seen)-1])
	}
	if _, _, err := r.run("explain it", TurnOpts{Pin: "gx10.qwen", Effort: "max"}); err != nil {
		t.Fatal(err)
	}
	if seen := r.brains["gx10.qwen"].seen; seen[len(seen)-1].Effort != "max" {
		t.Errorf("--effort beats the table: %+v", seen[len(seen)-1])
	}
}

func TestNoFallbackFailsTheTurnWhenThePinnedBrainFails(t *testing.T) {
	r := newRig(t, spec("a"), spec("b"))
	r.brains["a"].err = &brain.DownError{Brain: "a", Reason: "timed out after 10m0s"}
	_, _, err := r.run("explain it", TurnOpts{Pin: "a", NoFallback: true})
	if !errors.Is(err, ErrNoFallback) || !strings.Contains(err.Error(), "a failed") {
		t.Fatalf("err = %v", err)
	}
	if len(r.brains["b"].seen) != 0 {
		t.Error("b was asked though fallback is off")
	}
	// The failure is still logged for the brain that failed.
	if got := r.lines(); len(got) != 1 || got[0].Brain != "a" || got[0].Result != outcome.Down {
		t.Errorf("log = %+v", got)
	}
}

func TestNoFallbackFailsWhenThePinnedBrainIsBlocked(t *testing.T) {
	r := newRig(t, spec("a"), spec("b"))
	r.found.Headroom = map[string]discover.Headroom{"a": {Percent: 99, Threshold: 90, ResetsAt: t0.Add(time.Hour)}}
	r.set.Refresh()
	if _, _, err := r.run("explain it", TurnOpts{Pin: "a", NoFallback: true}); !errors.Is(err, ErrNoFallback) {
		t.Errorf("err = %v", err)
	}
	if len(r.brains["b"].seen) != 0 {
		t.Error("b was asked though fallback is off")
	}
	// With fallback on, the same turn goes to b.
	if turn, _, err := r.run("explain it", TurnOpts{Pin: "a"}); err != nil || turn.Brain != "b" {
		t.Errorf("brain=%q err=%v", turn.Brain, err)
	}
}

func TestNoFallbackLetsAnAnsweringBrainFinish(t *testing.T) {
	r := newRig(t, spec("a"), spec("b"))
	if turn, _, err := r.run("explain it", TurnOpts{Pin: "a", NoFallback: true}); err != nil || turn.Brain != "a" {
		t.Errorf("brain=%q err=%v", turn.Brain, err)
	}
}

func TestAFallbackAfterAPinnedBrainIsAskedAtItsOwnEffort(t *testing.T) {
	r := newRig(t, spec("claude"), spec("gx10.qwen"))
	r.write("roles.toml", "[chat]\neffort = \"high\"\n[chat.effort_by_brain]\n\"gx10.qwen\" = \"low\"\n")
	r.set.Refresh()
	// The pinned local brain fails: claude takes over, at the role's effort, not at "low".
	r.brains["gx10.qwen"].err = &brain.DownError{Brain: "gx10.qwen", Reason: "refused"}
	turn, _, err := r.run("explain it", TurnOpts{Pin: "gx10.qwen"})
	if err != nil || turn.Brain != "claude" {
		t.Fatalf("brain=%q err=%v", turn.Brain, err)
	}
	if got := r.brains["gx10.qwen"].seen[0].Effort; got != "low" {
		t.Errorf("pinned brain asked at %q, want low", got)
	}
	if got := r.brains["claude"].seen[0].Effort; got != "high" {
		t.Errorf("the fallback was asked at %q, want the role's high", got)
	}
	// --effort beats the table for the fallback too.
	r.brains["claude"].seen = nil
	if _, _, err := r.run("explain it", TurnOpts{Pin: "gx10.qwen", Effort: "max"}); err != nil {
		t.Fatal(err)
	}
	if got := r.brains["claude"].seen[0].Effort; got != "max" {
		t.Errorf("--effort: the fallback was asked at %q, want max", got)
	}
}
