package act

import (
	"cmp"
	"context"
	_ "embed"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync/atomic"
	"time"

	"github.com/bmaltais/omabrain/internal/brain"
	"github.com/bmaltais/omabrain/internal/hook"
	"github.com/bmaltais/omabrain/internal/modelfact"
)

// System is the fixed system text that teaches a brain the protocol.
//
//go:embed system.md
var System string

// WorkerSystem is the shorter system text of the worker style (--style worker,
// docs/decisions.md): the same protocol, with one example for each action and
// the rules a small local model broke in the gx10 trial.
//
//go:embed worker.md
var WorkerSystem string

// ToolsSystem is System for a brain that takes the actions as functions: the
// same role and rules, with no JSON object to write. A brain whose server takes
// functions swaps it for System (brain.Protocol).
//
//go:embed system_tools.md
var ToolsSystem string

// NativeBase is the start of the system text of a native brain: it works with
// its own tools, in plain words, and none of the JSON protocol applies.
//
//go:embed system_native.md
var NativeBase string

// The limits of one turn (docs/tool-loop.md). A long turn stays inside the
// brain's window by pruning old results (Prune), so the round limit guards
// against a spin, not against a full window.
const (
	MaxRounds  = 500
	MaxRepairs = 2
	// MaxRepeats is how many rounds in a row may send the same actions. The
	// round that sends them this many times stops the turn (docs/tool-loop.md,
	// "Guards").
	MaxRepeats = 3
)

// Brain is what the loop asks. Every brain.Brain is one; a test passes a fake.
type Brain interface {
	Ask(ctx context.Context, req brain.Request) (brain.Reply, error)
}

// Stop says why a turn ended.
type Stop string

const (
	StopDone   Stop = "done"        // the brain answered with more false and no action
	StopRounds Stop = "round limit" // the brain still wanted more after MaxRounds
)

// Round is one answer and the results of its actions.
type Round struct {
	Raw     string // the brain's answer text
	Answer  Answer
	Results []Result
	Repairs int    // how many corrected answers this round asked for
	Format  string // the answer format of the round's last call (brain.Format*); "" when the brain has no choice
	// The input tokens of the call that gave the answer: what the context of
	// the brain that took the round held, for its share of the window.
	ContextIn int
	// Window is the context window, in tokens, that the loop judged the
	// brain's context by for this round: what the brain reported, or the
	// pick's. The status line shares it with the prune.
	Window int
	// The brain that gave the answer and why it was picked (Pick.Why), for /cost.
	Brain, Why string
	// What the round's calls used, repairs included.
	Model               string // the model that gave the answer
	TokensIn, TokensOut int
	CostUSD             float64
}

// Turn is one request taken to its end.
type Turn struct {
	Rounds    []Round
	Stop      Stop
	Model     string // the model of the last answer
	ModelPick string // the requested model of the last answer; "" means the brain's configured default
	Brain     string // the brain of the last answer
	TokensIn  int
	TokensOut int
	CostUSD   float64
	Uses      []Use // what each brain did, in the order they were first asked
}

// Use is what one brain did in a turn, failed calls included.
type Use struct {
	Brain, Model        string
	Rounds              int // rounds of the turn that it answered
	TokensIn, TokensOut int
	CostUSD             float64
	Time                time.Duration // asking it, and running the actions it asked for
	Failed              string        // why the turn left it; "" when it did not
}

// use is the entry of the brain name, added when it is new.
func (t *Turn) use(name string) *Use {
	for i := range t.Uses {
		if t.Uses[i].Brain == name {
			return &t.Uses[i]
		}
	}
	t.Uses = append(t.Uses, Use{Brain: name})
	return &t.Uses[len(t.Uses)-1]
}

// ErrRepairs means a brain gave an invalid answer more times than a round
// allows. The turn stops with the rounds so far.
var ErrRepairs = errors.New("the brain's answer stayed invalid after the repairs")

// ErrLoop means a brain sent the same actions MaxRepeats rounds in a row. The
// turn stops, and the brain is logged as a failure.
var ErrLoop = errors.New("the brain repeated the same actions")

// ErrNativeConfined means a native brain was picked for a confined turn
// (--root): its own tools run outside what the confinement holds, so the turn
// goes to the next brain.
var ErrNativeConfined = errors.New("a native brain runs its own tools, which --root cannot confine")

// ErrRefused means a brain refused the request again after the nudge. The
// round goes to the next brain.
var ErrRefused = errors.New("the brain refused the request")

// ErrStopped is what the chooser hears when the person stops a runaway turn:
// a build or edit turn that finished StopMinRounds rounds or more and changed
// no file (docs/tool-loop.md, Cancel). The chooser logs it as a failure.
var ErrStopped = errors.New("the person stopped the turn")

// StopMinRounds is how many rounds a build or edit turn must finish, with no
// file changed, before the person's stop of it counts as a runaway.
const StopMinRounds = 5

// stopped logs the person's stop of a runaway turn (ErrStopped). The round the
// stop cut short is passed in cut; the rounds counted are the finished ones.
// A stop of a chat turn, before StopMinRounds rounds, or after a file changed
// logs nothing.
func (l *Loop) stopped(turn *Turn, cur *current, cut []Result) {
	if !cur.have || !l.Changes || len(turn.Rounds) < StopMinRounds || changedFile(turn) || changedIn(cut) {
		return
	}
	att := cur.att
	att.Rounds = len(turn.Rounds)
	turn.use(cur.pick.Name).Failed = ErrStopped.Error()
	l.logFailed(l.Chooser.Failed(cur.pick, att, ErrStopped))
}

// Loop runs a request through the picks a chooser gives it and the tools,
// round by round. When a brain fails, the same round goes to the next pick.
type Loop struct {
	Chooser Chooser
	Tools   Tools
	Dir     string // the working folder, told to the brain
	Env     string // the environment block of the first message (environ.Gather, once per turn); "" for none
	// SessionID names the interactive terminal session. Empty gives this turn
	// its own session, as used by -p.
	SessionID string
	// KeepSession leaves the last successful brain's session alive between
	// requests. Other brains used as fallbacks are released.
	KeepSession bool
	// SessionBrain and its last measured context let the loop continue and
	// compact an interactive CLI conversation across requests.
	SessionBrain     string
	SessionContextIn int
	SessionWindow    int
	// Task, when set, is the record that lasts across turns: the request and
	// its outcome are added to it when the turn ends, and the next turn's
	// prompt shows it. Nil means the turn knows nothing earlier (-p).
	Task *Task
	// OnRound, when set, gets each round as soon as its actions have run.
	OnRound func(Round)
	// OnAction, when set, hears each action before it runs, so that a long one
	// can be named while it runs.
	OnAction func(Action)
	// OnTool, when set, hears each tool call that a native brain runs by itself,
	// when it appears (its result is not over: Result.Ended says) and when it ends,
	// so that the person sees a long round as it goes. The round's own print then
	// leaves these results out (Result.Streamed).
	OnTool func(Result)
	// Steer, when set, is asked after each round for lines the person typed
	// while it ran. They go to the brain with that round's results, and a turn
	// that was about to end goes on to answer them.
	Steer func() []string
	// InlineSubagents makes a subagent action hold the loop until the child
	// ends, as a refusal must. Without it the child runs in the background.
	InlineSubagents bool
	// PreTool, when set, is asked about each action before it runs, and by a
	// native brain about each call it asks permission for: the person's
	// PreToolUse hooks. A blocked action fails with the reason.
	PreTool hook.Check
	// OnSubagent routes a child-turn request made by an action or a native brain.
	OnSubagent func(context.Context, brain.SubagentRequest) brain.SubagentResult
	// Agents are the named definitions a native CLI that takes custom agents is told of
	// (brain.Request.Agents); a call of its own agent tool that names one comes to OnSubagent.
	// A child turn has none.
	Agents []brain.AgentDef
	// OnChild, when set, is where a child turn reports its progress. blend sends
	// the child's picks, rounds, words, actions and tools here instead of to
	// this loop's OnPick, OnRound, OnSay, OnAction and OnTool, so a terminal
	// can keep them apart from the parent's. With OnChild unset, the child
	// keeps those hooks.
	OnChild func(ChildEvent)
	// OnSay, when set, gets the words the brain is saying while it answers: the
	// text of the answer's "say" so far, whole each time, so that the text of a
	// new call (a repair, a fallback) replaces it. A brain that cannot stream
	// never calls it. The answer is still read from the whole reply.
	OnSay func(string)
	// OnThinking, when set, gets each piece of the brain's thinking as it
	// arrives. Brains send it only when ShowThinking is set or they always do.
	OnThinking func(string)
	// ShowThinking asks the brains that hide their thinking to send it.
	ShowThinking bool
	// OnPick, when set, hears each brain the chooser gives: the first, and
	// each one a failure moves the turn to.
	OnPick func(Pick)
	// OnCall, when set, gets each ask of a brain, whatever came of it: a
	// round's, a repair's, a nudge's, a fallback's, and a failed one. It is how
	// the transcript is written (docs/data-model.md, "Transcript").
	OnCall func(Call)
	// OnNotice, when set, gets a line for the person that is not a round: a
	// brain failed and the turn moves on, or the outcome log cannot be written.
	OnNotice func(string)
	// MaxRounds and MaxRepairs override the limits; 0 keeps them.
	MaxRounds, MaxRepairs int
	// System is the system text every brain gets; empty means act.System. A
	// caller that extends the protocol text (instructions, skills) sets it.
	System string
	// NativeSystem is System for a native brain, which runs its own tools and
	// answers in plain words: the same instructions and skills with no JSON
	// protocol. Empty means NativeBase alone.
	NativeSystem string
	// Skill, when its Name is set, is a skill the person ran by name: its text
	// goes in the turn's first message, before the request.
	Skill Skill
	// Shell is the lines the person ran in the shell since the last turn: they
	// go in the turn's first message. They are not kept in the Task.
	Shell ShellLog
	// Changes is set for a build or edit turn, one that is asked to change
	// files. When its brain ends the turn with no file changed, it is nudged
	// once (docs/tool-loop.md, "Guards"). A chat turn leaves it false.
	Changes bool
}

// Skill is a skill run by name (/name text, --skill NAME).
type Skill struct {
	Name string
	Text string // what the first message carries: the skill's folder and its SKILL.md
}

// Request is text, the person's words after the skill's name, or when there
// are none the line that tells the brain to follow the skill alone.
func (s Skill) Request(text string) string {
	if strings.TrimSpace(text) == "" {
		return "Follow the skill " + s.Name + "."
	}
	return text
}

// system is the text the brains get.
func (l *Loop) system() string {
	if l.System != "" {
		return l.System
	}
	return System
}

// systemFor is the text the brain of a pick gets: a native brain's own.
func (l *Loop) systemFor(b Brain) string {
	if !brain.IsNative(b) {
		return l.system()
	}
	if l.NativeSystem != "" {
		return l.NativeSystem
	}
	return NativeBase
}

// toolHook is what a native brain tells of each call of its round: the result
// of it, to OnTool. nil when the loop has no OnTool.
func (l *Loop) toolHook() func(brain.ToolCall) {
	if l.OnTool == nil {
		return nil
	}
	return func(c brain.ToolCall) { l.OnTool(ResultOf(c, l.Dir)) }
}

// sessions numbers one-shot turns. The terminal gives its Loop a stable
// SessionID instead (docs/brains.md).
var sessions atomic.Int64

// Run takes request to its end. A cancelled ctx, and a turn that no brain can
// finish, return an error and the turn so far.
func (l *Loop) Run(ctx context.Context, request string) (turn Turn, err error) {
	if l.Task != nil {
		recorded := request
		if l.Skill.Name != "" {
			recorded = "/" + l.Skill.Name + " " + request // the record shows that a skill ran
		}
		defer func() { l.Task.add(recorded, turn, err) }()
	}
	maxRounds, maxRepairs := l.MaxRounds, l.MaxRepairs
	if maxRounds == 0 {
		maxRounds = MaxRounds
	}
	if maxRepairs == 0 {
		maxRepairs = MaxRepairs
	}
	earlier := ""
	if l.Task != nil {
		earlier = l.Task.text()
	}
	rec := newRecord(l.Dir, l.Env, earlier, l.Shell.section(), l.Skill.Text, request)
	session := l.SessionID
	if session == "" {
		session = fmt.Sprintf("turn-%d", sessions.Add(1))
	}
	cur := &current{l: l, session: session, asked: map[string]bool{}}
	defer func() { cur.release(l.KeepSession && err == nil && turn.Stop != "") }()
	bg := newJobs(ctx)
	defer bg.stop()
	for len(turn.Rounds) < maxRounds {
		round, err := l.round(ctx, &turn, cur, rec, maxRepairs)
		if err != nil && len(round.Results) > 0 {
			// The round failed after a native brain's calls ran: they are in the turn
			// and its record, whatever came of the round.
			turn.Rounds = append(turn.Rounds, round)
		}
		if err != nil && ctx.Err() != nil {
			l.stopped(&turn, cur, nil)
		}
		if err != nil {
			return turn, err
		}
		if n := cur.repeats.add(roundActions(round)); n >= MaxRepeats {
			// Stop before the actions run: a third copy of a command is not
			// run to see whether it does better.
			err := fmt.Errorf("%w: %s, %d rounds in a row", ErrLoop, describe(roundActions(round)), n)
			turn.use(cur.pick.Name).Failed = "repeated the same actions"
			l.logFailed(l.Chooser.Failed(cur.pick, cur.att, err))
			return turn, err
		}
		for _, a := range round.Answer.Actions {
			if l.OnAction != nil {
				l.OnAction(a)
			}
			var res Result
			if why := l.blocked(ctx, a); why != "" {
				res = Result{Action: a, Err: why, Blocked: true}
			} else if sa, ok := a.(Subagent); ok {
				res = bg.start(l, sa)
			} else {
				res = l.execute(ctx, a)
			}
			turn.use(cur.pick.Name).Time += res.Elapsed
			round.Results = append(round.Results, res)
			if ctx.Err() != nil {
				l.stopped(&turn, cur, round.Results)
				return turn, ctx.Err()
			}
		}
		turn.Rounds = append(turn.Rounds, round)
		turn.use(cur.pick.Name).Rounds++
		rec.add(round)
		// Lines typed and children finished since the round began go to the
		// brain with its results.
		gather := func() bool {
			noted := false
			if l.Steer != nil {
				if lines := l.Steer(); len(lines) > 0 {
					rec.note("The person added while you worked:\n" + strings.Join(lines, "\n"))
					noted = true
				}
			}
			for _, b := range bg.finished() {
				// The child's files and commands count in the turn's evidence.
				last := &turn.Rounds[len(turn.Rounds)-1]
				last.Results = append(last.Results, b.res)
				rec.note(b.text())
				noted = true
			}
			return noted
		}
		steered := gather()
		if l.OnRound != nil {
			l.OnRound(round)
		}
		// A round with no action leaves the brain nothing to do while a child
		// runs: wait for a child or a typed line, so the answer can use them.
		for !steered && len(round.Answer.Actions) == 0 && bg.waiting() > 0 {
			if ctx.Err() != nil {
				l.stopped(&turn, cur, nil)
				return turn, ctx.Err()
			}
			bg.wait(ctx)
			steered = gather()
		}
		// A final answer with actions has not seen their results, so its say
		// is unchecked: the results go back, and only an answer with no
		// action ends the turn.
		if !round.Answer.More && len(round.Answer.Actions) == 0 && !steered {
			turn.Stop = StopDone
			break
		}
	}
	if turn.Stop == "" {
		turn.Stop = StopRounds
	}
	l.logFailed(l.Chooser.Finished(cur.pick, cur.att, turn))
	return turn, nil
}

func (l *Loop) execute(ctx context.Context, a Action) Result {
	subagent, ok := a.(Subagent)
	if !ok {
		return Execute(ctx, l.Tools, a)
	}
	start := time.Now()
	if strings.TrimSpace(subagent.Prompt) == "" {
		return Result{Action: a, Err: "subagent prompt is empty", Elapsed: time.Since(start)}
	}
	if l.OnSubagent == nil {
		return Result{Action: a, Err: "routed child turns are unavailable", Elapsed: time.Since(start)}
	}
	child := l.OnSubagent(ctx, brain.SubagentRequest{Agent: subagent.Agent, Description: subagent.Description, Prompt: subagent.Prompt})
	res := Result{Action: a, Output: child.Summary, Elapsed: time.Since(start), Subagent: &child}
	if child.Error != "" {
		res.Err = child.Error
	}
	return res
}

func (l *Loop) say(line string) {
	if l.OnNotice != nil {
		l.OnNotice(line)
	}
}

// logFailed says that the chooser could not write its log. The turn goes on.
func (l *Loop) logFailed(err error) {
	if err != nil {
		l.say("outcome log: " + err.Error())
	}
}

// current is the brain a turn is on, and what it has spent in the turn.
type current struct {
	l          *Loop
	session    string // what a brain keeps a live process for
	used       []Brain
	asked      map[string]bool
	pick       Pick
	have       bool
	continuing bool
	att        Attempt
	repeats    repeats // the actions of the last rounds of the brain on
	ctx        measure // what the brain's live process held at its last call
	learned    int     // the window the brain reported, 0 for none
	prompt     int     // the estimated tokens of the system text and the record, for the next Choose
	idled      bool    // the turn was nudged once for ending with no file changed
	native     bool    // the brain runs its own tools (brain.IsNative)
}

// measure is what the last call of the brain on told of its own context: the
// tokens it read and wrote, and how many messages of the record it was sent.
// It is true only of the process that made it: a cut, or another brain, ends
// it (unmeasure, ensure).
type measure struct{ in, out, entries int }

// measure keeps what a call read and wrote, and the size of the record it was
// sent. The estimate cannot see the brain's thinking, which a live process
// keeps in its context; the CLI counts it.
func (c *current) measure(in, out, entries int) { c.ctx = measure{in, out, entries} }

// unmeasure forgets the measure: the live process it came from is replaced by
// a cut, and the new one holds the record and nothing more.
func (c *current) unmeasure() { c.ctx = measure{} }

// floor is the least the live process holds for its next call, in tokens, from
// its last call: what it read, what it wrote since (the answer and its
// thinking), and the estimate of the messages the record has gained from the
// person's side (the results). 0 when there is no measure: the brain gave no
// token counts, or a cut or a new brain ended it.
func (c *current) floor(rec *record) int {
	if c.ctx.in == 0 || c.ctx.entries > len(rec.entries) {
		return 0
	}
	total := c.ctx.in + c.ctx.out
	for i := c.ctx.entries; i < len(rec.entries); i++ {
		e := rec.entries[i]
		if e.Role == brain.User {
			text := e.Message.Text
			if c.continuing && i == 0 {
				text = rec.continuation
			}
			total += modelfact.EstimateTokens(text)
		}
	}
	return total
}

// learn takes the window a reply reports.
func (c *current) learn(r brain.Reply) {
	if r.Window > 0 {
		c.learned = r.Window
	}
}

// window is the context window the turn judges the brain by: the pick's, or
// the smaller window that the brain reports (docs/tool-loop.md, "Long turns").
func (c *current) window() int {
	w := c.pick.window()
	if c.learned > 0 {
		w = min(w, c.learned)
	}
	return w
}

// release ends what the brains of the turn keep for its session.
func (c *current) release(keepCurrent bool) {
	for _, b := range c.used {
		if keepCurrent && c.have && b == c.pick.Brain && brain.Holds(b, c.session) {
			continue
		}
		brain.Release(b, c.session)
	}
}

// ensure takes a brain from the chooser when the turn has none.
func (c *current) ensure() error {
	if c.have {
		return nil
	}
	if s, ok := c.l.Chooser.(PromptSizer); ok {
		s.PromptSize(c.prompt)
	}
	p, err := c.l.Chooser.Choose()
	if err != nil {
		return err
	}
	c.pick, c.have, c.att, c.repeats, c.ctx, c.learned, c.native = p, true, Attempt{}, repeats{}, measure{}, 0, brain.IsNative(p.Brain)
	if c.l.KeepSession && c.l.SessionBrain == p.Name && brain.Holds(p.Brain, c.session) {
		c.ctx = measure{in: c.l.SessionContextIn}
		c.learned = c.l.SessionWindow
	}
	if !slices.Contains(c.used, p.Brain) {
		c.used = append(c.used, p.Brain)
	}
	if c.l.OnPick != nil {
		c.l.OnPick(p)
	}
	return nil
}

// fail tells the chooser that the brain failed with err, then takes the next
// pick. It returns an error when none is left: err, with the chooser's reason.
func (c *current) fail(err error) error {
	failed := c.pick.Name
	c.l.logFailed(c.l.Chooser.Failed(c.pick, c.att, err))
	c.have = false
	if cerr := c.ensure(); cerr != nil {
		return fmt.Errorf("%w (no other brain: %w)", err, cerr)
	}
	if c.pick.Name == failed {
		c.l.say(fmt.Sprintf("%s failed (%s), retrying at %s effort...", failed, reason(err), c.pick.Effort))
	} else {
		c.l.say(fmt.Sprintf("%s failed (%s), trying %s...", failed, reason(err), c.pick.Name))
	}
	return nil
}

// reason is a short word or two for why a brain failed.
func reason(err error) string {
	var d *brain.DownError
	var a *brain.AnswerError
	switch {
	case errors.As(err, &d) && strings.HasPrefix(d.Reason, brain.ErrQuota.Error()+": "):
		// The CLI's own words, whole: they end with a request id, not a cause.
		return oneLine(strings.TrimPrefix(d.Reason, brain.ErrQuota.Error()+": "), 80)
	case errors.As(err, &d):
		// A transport error nests its causes (Post "url": dial tcp ...: connect:
		// connection refused); the last one is the reason a person wants.
		if i := strings.LastIndex(d.Reason, ": "); i >= 0 {
			return oneLine(d.Reason[i+2:], 80)
		}
		return oneLine(d.Reason, 80)
	case errors.As(err, &a):
		return oneLine(a.Reason, 80)
	case errors.Is(err, ErrRepairs):
		return "answers stayed invalid"
	case errors.Is(err, ErrRefused):
		return "refused the request"
	}
	return oneLine(err.Error(), 80)
}

// round asks for one valid answer, sending back the parse error up to
// maxRepairs times for each brain. A brain that is down, gives a bad answer or
// stays invalid is replaced, and the round starts again on the next brain.
//
// A repair is two messages after the record: the refused answer as the brain's,
// then the user's refusal. They are marked Repair and are not in the record:
// once the round has a valid answer, the later rounds do not see them. A live
// process has seen them, and knows them by the mark: the next round, which
// holds the valid answer and no repair, still extends what it saw, so the
// process goes on and its cache holds.
//
// A refusal is nudged once the same way (two messages, not in the record). A
// second refusal fails the brain, and the round goes to the next one.
//
// A build or edit turn (Loop.Changes) whose brain ends it with no file changed
// is nudged once in the turn, the same way (idle). A second such stop ends the
// turn as it would have.
//
// Before each call the record is pruned to the window of the brain that gets it
// (Prune). The pruning stays in the record, so a long turn pays one restart of
// a live process for each prune, not for each round.
func (l *Loop) round(ctx context.Context, turn *Turn, cur *current, rec *record, maxRepairs int) (Round, error) {
	var round Round
	var extra []brain.Message // the repairs and the nudge: sent after the record, not kept
	repairs, nudged, blockNudged := 0, false, false
	kind := CallRound // why the next call is made
	reset := func() { extra, repairs, nudged, blockNudged, kind = nil, 0, false, false, CallFallback }
	leave := func(err error) error { // the brain failed: the next one takes the round
		turn.use(cur.pick.Name).Failed = reason(err)
		return cur.fail(err)
	}
	for {
		cur.prompt = recordTokens(rec.entries, modelfact.EstimateTokens(l.system())) // for the choice: before the brain is known
		if err := cur.ensure(); err != nil {
			return round, err
		}
		p := cur.pick
		cur.continuing = l.KeepSession && (l.SessionBrain == p.Name || cur.asked[p.Name])
		if fs, ok := l.Tools.(FS); ok && fs.Confine != nil && cur.native {
			if ferr := leave(ErrNativeConfined); ferr != nil {
				return round, ferr
			}
			reset()
			continue
		}
		system := l.systemFor(p.Brain)
		sysTokens := modelfact.EstimateTokens(system)
		cuts := Cuts{}
		if cur.native {
			l.handoff(cur, rec)
		} else {
			cuts = rec.prune(sysTokens, cur.window(), cur.floor(rec))
		}
		if cuts.Results > 0 || cuts.Measured {
			// The process is replaced, and the new one has no thinking. End
			// it even when the request is a terminal delta: the compact record
			// must be replayed after a prune.
			brain.Release(p.Brain, cur.session)
			cur.unmeasure()
		}
		l.pruned(cuts)
		// The limit bounds one prompt: a brain that holds the turn's session is sent
		// only the new messages, so only a call that sends the whole record (a new
		// session, or one a prune just ended) is kept under it.
		whole := cuts.Results > 0 || cuts.Measured || !brain.Holds(p.Brain, cur.session)
		if whole {
			if fit := rec.fit(p.PromptLimit); fit.Results > 0 {
				cur.unmeasure()
				l.say(fmt.Sprintf("the record passed what %s takes in one prompt (about %d tokens): %d older results cut to one line each (about %d tokens, from %d)",
					p.Name, p.PromptLimit, fit.Results, fit.After, fit.Before))
			}
		}
		start := time.Now()
		msgs := append(rec.messages(), extra...)
		delta := rec.delta(extra)
		continuation := cur.continuing
		if !continuation && l.KeepSession && brain.Holds(p.Brain, cur.session) {
			continuation = true
		}
		reply, err := p.Brain.Ask(ctx, brain.Request{System: system, Messages: msgs, Delta: delta, Continuation: continuation, Model: p.Model, Effort: p.Effort, Session: cur.session, Protocol: Protocol(), OnText: l.streamHook(), Thinking: l.ShowThinking,
			Dir: l.Dir, OnTool: l.toolHook(), PreTool: l.PreTool, OnSubagent: l.OnSubagent, Agents: l.Agents})
		took := time.Since(start)
		cur.asked[p.Name] = true
		cur.att.Secs += took.Seconds()
		used := turn.use(p.Name)
		used.Time += took
		used.Model = cmp.Or(used.Model, p.Model)
		if l.OnCall != nil {
			call := newCall(len(turn.Rounds)+1, kind, p, msgs, start, reply, err)
			if err == nil && continuation && reply.Fresh > 0 {
				call.Sent = delta
			}
			l.OnCall(call)
		}
		if err != nil {
			// A native call that failed or was cancelled may have run tools: they
			// happened, so they are the round's results, shown in the record, and
			// told to the brain that takes the round next.
			ran := resultsOf(reply.Tools, l.Dir)
			round.Results = append(round.Results, ran...)
			if len(ran) > 0 {
				round.Format, round.Raw, round.Brain, round.Why = brain.FormatNative, brain.NoAnswer(""), p.Name, p.Why
			}
			if ctx.Err() != nil {
				return round, err
			}
			if ferr := leave(err); ferr != nil {
				return round, ferr
			}
			reset()
			if len(ran) > 0 {
				extra = append(extra, brain.Message{Role: brain.Assistant, Text: brain.NoAnswer(""), Repair: true}, brain.Message{Role: brain.User, Text: carriedText(ran), Repair: true})
			}
			continue
		}
		cur.att.TokensIn += reply.TokensIn
		cur.att.TokensOut += reply.TokensOut
		cur.att.CostUSD += reply.CostUSD
		if reply.Replayed {
			cur.att.Restarts++
		}
		cur.att.Model, cur.att.Effort = reply.Model, reply.Effort
		cur.learn(reply)
		native := reply.Format == brain.FormatNative
		if native {
			// Its one call is many model calls: TokensIn is their sum, and the size of
			// its context is what the last one held. It holds its own thinking and
			// answers, which the size counts.
			cur.measure(cmp.Or(reply.Context, reply.TokensIn), 0, len(rec.entries))
		} else {
			cur.measure(reply.TokensIn, reply.TokensOut, len(rec.entries))
		}
		turn.TokensIn += reply.TokensIn
		turn.TokensOut += reply.TokensOut
		turn.CostUSD += reply.CostUSD
		round.Model = reply.Model
		round.TokensIn += reply.TokensIn
		round.TokensOut += reply.TokensOut
		round.CostUSD += reply.CostUSD
		turn.Model, turn.ModelPick, turn.Brain = reply.Model, p.Model, p.Name
		used.Model = cmp.Or(reply.Model, used.Model)
		used.TokensIn += reply.TokensIn
		used.TokensOut += reply.TokensOut
		used.CostUSD += reply.CostUSD
		var (
			ans  Answer
			perr error
		)
		if native { // plain words and the calls it made: no JSON object to read
			ans = Answer{Say: reply.Text, More: reply.Unfinished}
			round.Results = append(round.Results, resultsOf(reply.Tools, l.Dir)...)
		} else {
			ans, perr = ParseAnswer(reply.Text)
		}
		if refusal(reply, ans, perr) {
			if nudged {
				if ferr := leave(ErrRefused); ferr != nil {
					return round, ferr
				}
				reset()
				continue
			}
			nudged, kind = true, CallNudge
			extra = append(extra, brain.Message{Role: brain.Assistant, Text: brain.NoAnswer(reply.Text), Repair: true}, brain.Message{Role: brain.User, Text: nudgeFor(reply), Repair: true})
			continue
		}
		if perr == nil && l.idle(turn, cur, ans, round.Results) {
			cur.idled, kind = true, CallNudge
			extra = append(extra, brain.Message{Role: brain.Assistant, Text: brain.NoAnswer(reply.Text), Repair: true}, brain.Message{Role: brain.User, Text: idleNudgeFor(reply), Repair: true})
			continue
		}
		if perr == nil && !blockNudged && repairs < maxRepairs && l.Changes && reply.Format != brain.FormatTools && !native && !ans.More && len(ans.Actions) == 0 && brain.HasEmptyToolBlock(reply.Text) {
			// A build or edit turn ends with a say after an empty tool block: the brain
			// may have meant to act. It is asked once for the actions or a stop; its
			// next say ends the turn.
			blockNudged = true
			round.Repairs++
			cur.att.Repairs++
			repairs++
			kind = CallRepair
			extra = append(extra, brain.Message{Role: brain.Assistant, Text: brain.NoAnswer(reply.Text), Repair: true}, brain.Message{Role: brain.User, Text: blockText, Repair: true})
			continue
		}
		if perr == nil {
			round.Raw, round.Answer, round.Format = reply.Text, ans, reply.Format
			if native {
				round.Raw = brain.NoAnswer(reply.Text) // a native round of calls may end with no words, and a message cannot be empty
			}
			round.Brain, round.Why = p.Name, p.Why
			round.ContextIn, round.Window = cmp.Or(reply.Context, reply.TokensIn), cur.window()
			cur.att.Rounds++
			return round, nil
		}
		if repairs == maxRepairs {
			if ferr := leave(fmt.Errorf("%w: %v", ErrRepairs, perr)); ferr != nil {
				return round, ferr
			}
			reset()
			continue
		}
		round.Repairs++
		cur.att.Repairs++
		repairs++
		kind = CallRepair
		extra = append(extra, brain.Message{Role: brain.Assistant, Text: brain.NoAnswer(reply.Text), Repair: true}, brain.Message{Role: brain.User, Text: repairFor(l.Changes, perr, reply), Repair: true})
	}
}

// HandoffPercent is the share of its window that a native brain's context may
// hold when a round ends unfinished: past it, its process is ended and the next
// round starts a new one, which is told the record as a brief (nativeText). The
// CLI compacts its own context well before the window is full, so this is the
// rare case of a compaction that did not keep up.
const HandoffPercent = 85

// handoff ends the process of a native brain whose context has filled, so that
// the next call starts a new one with the record. It does nothing when the
// context is not measured, or is not full.
func (l *Loop) handoff(cur *current, rec *record) {
	held, window := cur.floor(rec), cur.window()
	if held == 0 || window <= 0 || held*100 < window*HandoffPercent {
		return
	}
	brain.Release(cur.pick.Brain, cur.session)
	cur.unmeasure()
	l.say(fmt.Sprintf("the context of %s passed %d%% of its window (%d of %d tokens): its process restarts with the record of the task as its brief",
		cur.pick.Name, HandoffPercent, held, window))
}

// roundActions are the actions a round asked for, for the repeat guard: the
// answer's, or for a native round the calls it made.
func roundActions(r Round) []Action {
	if r.Format != brain.FormatNative {
		return r.Answer.Actions
	}
	out := make([]Action, len(r.Results))
	for i, res := range r.Results {
		out[i] = res.Action
	}
	return out
}

// pruned tells the person that old results were cut.
func (l *Loop) pruned(c Cuts) {
	if c.Results == 0 && c.Measured {
		l.say(fmt.Sprintf("the context passed %d%% of the window (%d tokens measured) with nothing to cut: the brain's process restarted to drop its thinking",
			PrunePercent, c.Before))
		return
	}
	if c.Results > 0 {
		if c.Measured {
			l.say(fmt.Sprintf("the context passed %d%% of the window (%d tokens measured): %d older results cut to one line each (about %d tokens after)",
				PrunePercent, c.Before, c.Results, c.After))
			return
		}
		l.say(fmt.Sprintf("the record passed %d%% of the window: %d older results cut to one line each (about %d tokens, from %d)",
			PrunePercent, c.Results, c.After, c.Before))
	}
}

// window is the brain's context window in tokens.
func (p Pick) window() int {
	if p.Window > 0 {
		return p.Window
	}
	return brain.DefaultWindow
}

// record is the messages of a turn: the request, then for each round the
// brain's answer and the results of its actions (docs/data-model.md, the task
// record). Each round sends all of it; a brain that keeps state sends only what
// is new. Old results are pruned in place (Prune); the rounds of the Turn
// keep everything.
type record struct {
	entries      []entry
	continuation string
}

// newRecord starts a turn: its first message is the working folder, the environment, the task's
// earlier requests, the shell lines since the last one, the skill that was run
// by name, and this request.
func newRecord(dir, env, earlier, shell, skill, request string) *record {
	first := func(includeEarlier bool) string {
		var b strings.Builder
		if dir != "" {
			fmt.Fprintf(&b, "Working folder: %s\n\n", dir)
		}
		if env != "" {
			fmt.Fprintf(&b, "%s\n\n", env)
		}
		if includeEarlier && earlier != "" {
			fmt.Fprintf(&b, "# Earlier in this task\n%s\n\n", earlier)
		}
		if shell != "" {
			fmt.Fprintf(&b, "%s\n\n", shell)
		}
		if skill != "" {
			fmt.Fprintf(&b, "%s\n\n", skill)
		}
		fmt.Fprintf(&b, "# Request\n%s\n", request)
		return b.String()
	}
	continuation := request
	if shell != "" || skill != "" {
		var b strings.Builder
		if shell != "" {
			b.WriteString(strings.TrimRight(shell, "\n"))
			b.WriteString("\n\n")
		}
		if skill != "" {
			b.WriteString(strings.TrimRight(skill, "\n"))
			b.WriteString("\n\n")
		}
		fmt.Fprintf(&b, "# Request\n%s\n", request)
		continuation = b.String()
	}
	return &record{
		entries:      []entry{{Message: brain.Message{Role: brain.User, Text: first(true)}}},
		continuation: continuation,
	}
}

// delta is the newest user message to append to a held CLI session.
func (r *record) delta(extra []brain.Message) []brain.Message {
	if len(extra) > 0 {
		return []brain.Message{extra[len(extra)-1]}
	}
	if len(r.entries) == 1 {
		return []brain.Message{{Role: brain.User, Text: r.continuation}}
	}
	last := r.entries[len(r.entries)-1].Message
	if last.Role == brain.User {
		return []brain.Message{last}
	}
	return nil
}

// messages is the record as the brain gets it.
func (r *record) messages() []brain.Message {
	msgs := make([]brain.Message, len(r.entries))
	for i, e := range r.entries {
		msgs[i] = e.Message
	}
	return msgs
}

// prune applies Prune to the record.
func (r *record) prune(systemTokens, window, floor int) Cuts {
	out, cuts := Prune(r.entries, systemTokens, window, floor)
	r.entries = out
	return cuts
}

func (r *record) fit(limit int) Cuts {
	out, cuts := Fit(r.entries, limit)
	r.entries = out
	return cuts
}

// The words after the results, for a brain that answers the JSON object and
// for one that takes the actions as functions. The record keeps both, and each
// brain is sent the one for its own format (brain.Message), so a turn that
// changes brains in the middle is not told to answer in the old one's way.
const (
	continueJSON  = "\nContinue: answer with one JSON object, as before.\n"
	continueTools = "Continue: call the next functions, or answer in plain text with no call when the work is done.\n"
	unseenJSON    = "\nYour answer set more to false, but its actions ran only now. Check these results, then answer with one JSON object: with no action when the work is done.\n"
	unseenTools   = "Your answer set more to false, but its actions ran only now. Check these results, then answer in plain text with no call when the work is done.\n"
)

// add records a round: the answer as the brain's message, its results as the
// next user message. The message keeps each result apart (Message.Parts), so a
// result that holds a numbered list is never cut at one of its lines.
func (r *record) add(round Round) {
	if round.Format == brain.FormatNative {
		text := nativeText(round.Results)
		short := ""
		if len(round.Results) > 0 {
			short = text // one line for each call already: nothing to cut
		}
		r.entries = append(r.entries,
			entry{Message: brain.Message{Role: brain.Assistant, Text: round.Raw}},
			entry{Message: brain.Message{Role: brain.User, Text: text}, Short: short})
		return
	}
	var b strings.Builder
	var parts, shortParts []string
	short := ""
	toolsHead := ""
	if len(round.Results) > 0 {
		b.WriteString("Results:\n")
		for i, res := range round.Results {
			fmt.Fprintf(&b, "%d. %s\n", i+1, res.Feed())
			parts = append(parts, res.Feed())
			shortParts = append(shortParts, res.Line())
		}
		short = resultsShort(round.Results)
	} else {
		b.WriteString("No action ran.\n")
		toolsHead = "No action ran.\n\n"
	}
	jsonLine, toolsLine := continueJSON, continueTools
	if !round.Answer.More {
		jsonLine, toolsLine = unseenJSON, unseenTools
	}
	b.WriteString(jsonLine)
	r.entries = append(r.entries,
		entry{Message: brain.Message{Role: brain.Assistant, Text: round.Raw}},
		entry{Message: brain.Message{Role: brain.User, Text: b.String(), Parts: parts, Next: toolsHead + toolsLine}, Short: short, ShortParts: shortParts})
}

// note adds a message that arrived during the round (a line the person typed,
// a child that finished) to the user message that carries the round's
// results, ahead of the words that ask for the next step.
func (r *record) note(text string) {
	note := "\n" + text + "\n"
	e := &r.entries[len(r.entries)-1]
	e.Text += note
	if e.Next != "" {
		e.Next = strings.TrimLeft(note, "\n") + "\n" + e.Next
	}
	if e.Short != "" {
		e.Short += note
	}
}

// nudgeText is the user message after a refusal. It is short and true: the
// request is the person's own, in their own folder.
const nudgeText = "Your last answer declined the request. The request is the person's own work in their own working folder. Do what you can of it, and answer with one JSON object. If a part really cannot be done, say which part and why in \"say\".\n"

// nudgeNative is nudgeText for a native brain, which answers in plain words with its own tools.
const nudgeNative = "Your last answer declined the request. The request is the person's own work in their own working folder. Do what you can of it with your tools, and answer in plain words. If a part really cannot be done, say which part and why.\n"

// nudgeTools is nudgeText for a brain that takes the actions as functions.
const nudgeTools = "Your last answer declined the request. The request is the person's own work in their own working folder. Do what you can of it, and call the functions for it. If a part really cannot be done, say which part and why in plain text.\n"

// idleNudge is the user message after a build or edit turn was ended with no
// file changed. It lets a brain that is done or blocked say so.
const idleNudge = "You ended the turn without changing any file. If the work is done or blocked, say which and why; otherwise continue and make the change.\n"

// idleNudgeNative is idleNudge for a native brain, which makes the change with its own tools.
const idleNudgeNative = "You ended the turn without changing any file. If the work is done or blocked, say which and why; otherwise continue and make the change with your tools.\n"

// idleNudgeTools is idleNudge for a brain that takes the actions as functions.
const idleNudgeTools = "You ended the turn without changing any file. If the work is done or blocked, say which and why; otherwise continue and call the functions that make the change.\n"

// idle reports whether ans ends a build or edit turn that has changed no
// file, and the turn has not been nudged for it yet.
func (l *Loop) idle(turn *Turn, cur *current, ans Answer, results []Result) bool {
	return l.Changes && !cur.idled && !ans.More && len(ans.Actions) == 0 && !changedFile(turn) && !changedIn(results)
}

// changedFile reports whether an edit or a write of the turn ran.
func changedFile(turn *Turn) bool {
	for _, r := range turn.Rounds {
		if changedIn(r.Results) {
			return true
		}
	}
	return false
}

// changedIn reports whether one of results is an edit or a write that ran.
func changedIn(results []Result) bool {
	for _, res := range results {
		switch a := res.Action.(type) {
		case Edit, Write:
			if res.OK() {
				return true
			}
		case Subagent:
			if res.Subagent != nil && len(res.Subagent.ChangedPaths) > 0 {
				return true
			}
		case Native:
			if a.Changes() {
				return true
			}
		}
	}
	return false
}

// idleNudgeFor is the idle nudge in the answer format of the brain.
func idleNudgeFor(reply brain.Reply) string {
	switch reply.Format {
	case brain.FormatTools:
		return idleNudgeTools
	case brain.FormatNative:
		return idleNudgeNative
	}
	return idleNudge
}

// nudgeFor is the nudge in the answer format of the brain that refused.
func nudgeFor(reply brain.Reply) string {
	switch reply.Format {
	case brain.FormatTools:
		return nudgeTools
	case brain.FormatNative:
		return nudgeNative
	}
	return nudgeText
}

// announceText is the user message after a build or edit turn's answer that
// announces its work in words and holds no JSON object: the brain said what it
// would do, so it is asked to send it.
const announceText = "Send the actions you described as the JSON answer.\n"

// blockText is the user message after a build or edit turn's say that follows an
// empty tool-call block: the actions are asked for, or the stop.
const blockText = "Your last answer had a tool-call block and no actions. If the work is done or blocked, say which and why in \"say\"; otherwise send the actions as the JSON answer.\n"

// announcePhrases are the words a reply uses to say it will act next.
var announcePhrases = []string{"i'll ", "i’ll ", "i will ", "i'm going to ", "i’m going to ", "let me "}

// repairFor is the user message of a repair. A build or edit turn whose answer
// is a sentence that announces work, with no JSON object in it, gets the short
// nudge; every other repair gets repairText.
func repairFor(changes bool, err error, reply brain.Reply) string {
	if changes && !reply.Truncated && reply.Format != brain.FormatTools && !strings.Contains(reply.Text, "{") && announces(reply.Text) {
		return announceText
	}
	return repairText(err, reply)
}

// announces reports whether text says in words that work comes next.
func announces(text string) bool {
	low := strings.ToLower(text)
	for _, p := range announcePhrases {
		if strings.Contains(low, p) {
			return true
		}
	}
	return false
}

// repairText is the user message that asks for a corrected answer. An answer
// the output cap cut off says so: the fix is a shorter answer, not a repair of
// the JSON, or of the calls.
func repairText(err error, reply brain.Reply) string {
	if reply.Truncated && reply.Format == brain.FormatTools {
		// The parse error would talk of a JSON object that this brain never writes.
		return fmt.Sprintf("Your last answer was cut off by the output limit (%d tokens), and none of its calls ran.\nCall the functions again, and keep each call shorter: split a long file or a long reply over several rounds.\n", reply.TokensOut)
	}
	if reply.Truncated {
		return fmt.Sprintf("Your last answer was cut off by the output limit (%d tokens), so it is not complete JSON, and none of its actions ran.\nThe problem: %v\nAnswer again with one valid JSON object, and nothing else, and keep it shorter: split a long file or a long reply over several rounds.\n", reply.TokensOut, err)
	}
	if reply.Format == brain.FormatTools {
		return fmt.Sprintf("Your last answer was refused, and none of its calls ran.\nThe problem: %v\nCall the functions again, with every argument they need and nothing else.\n", err)
	}
	return fmt.Sprintf("Your last answer was refused, and none of its actions ran.\nThe problem: %v\nAnswer again with one valid JSON object, and nothing else.\n", err)
}
