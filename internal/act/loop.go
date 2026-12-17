package act

import (
	"context"
	_ "embed"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/bmaltais/omabrain/internal/brain"
)

// System is the fixed system text that teaches a brain the protocol.
//
//go:embed system.md
var System string

// The limits of one turn (docs/tool-loop.md).
const (
	MaxRounds  = 20
	MaxRepairs = 2
)

// Brain is what the loop asks. Every brain.Brain is one; a test passes a fake.
type Brain interface {
	Ask(ctx context.Context, req brain.Request) (brain.Reply, error)
}

// Stop says why a turn ended.
type Stop string

const (
	StopDone   Stop = "done"        // the brain set more to false
	StopRounds Stop = "round limit" // the brain still wanted more after MaxRounds
)

// Round is one answer and the results of its actions.
type Round struct {
	Raw     string // the brain's answer text
	Answer  Answer
	Results []Result
	Repairs int // how many corrected answers this round asked for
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
	Brain     string // the brain of the last answer
	TokensIn  int
	TokensOut int
	CostUSD   float64
}

// ErrRepairs means a brain gave an invalid answer more times than a round
// allows. The turn stops with the rounds so far.
var ErrRepairs = errors.New("the brain's answer stayed invalid after the repairs")

// Loop runs a request through the brains a chooser gives it and the tools,
// round by round. When a brain fails, the same round goes to the next one.
type Loop struct {
	Chooser Chooser
	Tools   Tools
	Dir     string // the working folder, told to the brain
	// Task, when set, is the record that lasts across turns: the request and
	// its outcome are added to it when the turn ends, and the next turn's
	// prompt shows it. Nil means the turn knows nothing earlier (-p).
	Task *Task
	// OnRound, when set, gets each round as soon as its actions have run.
	OnRound func(Round)
	// OnPick, when set, hears each brain the chooser gives: the first, and
	// each one a failure moves the turn to.
	OnPick func(Pick)
	// OnNotice, when set, gets a line for the person that is not a round: a
	// brain failed and the turn moves on, or the outcome log cannot be written.
	OnNotice func(string)
	// MaxRounds and MaxRepairs override the limits; 0 keeps them.
	MaxRounds, MaxRepairs int
}

// Run takes request to its end. A cancelled ctx, and a turn that no brain can
// finish, return an error and the turn so far.
func (l *Loop) Run(ctx context.Context, request string) (turn Turn, err error) {
	if l.Task != nil {
		defer func() { l.Task.add(request, turn, err) }()
	}
	maxRounds, maxRepairs := l.MaxRounds, l.MaxRepairs
	if maxRounds == 0 {
		maxRounds = MaxRounds
	}
	if maxRepairs == 0 {
		maxRepairs = MaxRepairs
	}
	rec := record{dir: l.Dir, request: request}
	if l.Task != nil {
		rec.earlier = l.Task.text()
	}
	cur := &current{l: l}
	for len(turn.Rounds) < maxRounds {
		round, err := l.round(ctx, &turn, cur, rec.prompt(), maxRepairs)
		if err != nil {
			return turn, err
		}
		for _, a := range round.Answer.Actions {
			round.Results = append(round.Results, Execute(ctx, l.Tools, a))
			if ctx.Err() != nil {
				return turn, ctx.Err()
			}
		}
		turn.Rounds = append(turn.Rounds, round)
		rec.add(round)
		if l.OnRound != nil {
			l.OnRound(round)
		}
		if !round.Answer.More {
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
	l    *Loop
	pick Pick
	have bool
	att  Attempt
}

// ensure takes a brain from the chooser when the turn has none.
func (c *current) ensure() error {
	if c.have {
		return nil
	}
	p, err := c.l.Chooser.Choose()
	if err != nil {
		return err
	}
	c.pick, c.have, c.att = p, true, Attempt{}
	if c.l.OnPick != nil {
		c.l.OnPick(p)
	}
	return nil
}

// fail tells the chooser that the brain failed with err, then takes the next
// brain. It returns an error when none is left: err, with the chooser's reason.
func (c *current) fail(err error) error {
	failed := c.pick.Name
	c.l.logFailed(c.l.Chooser.Failed(c.pick, c.att, err))
	c.have = false
	if cerr := c.ensure(); cerr != nil {
		return fmt.Errorf("%w (no other brain: %v)", err, cerr)
	}
	c.l.say(fmt.Sprintf("%s failed (%s), trying %s...", failed, reason(err), c.pick.Name))
	return nil
}

// reason is a short word or two for why a brain failed.
func reason(err error) string {
	var d *brain.DownError
	var a *brain.AnswerError
	switch {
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
	}
	return oneLine(err.Error(), 80)
}

// round asks for one valid answer, sending back the parse error up to
// maxRepairs times for each brain. A brain that is down, gives a bad answer or
// stays invalid is replaced, and the round starts again on the next brain.
func (l *Loop) round(ctx context.Context, turn *Turn, cur *current, prompt string, maxRepairs int) (Round, error) {
	var round Round
	base, repairs := prompt, 0
	for {
		if err := cur.ensure(); err != nil {
			return round, err
		}
		p := cur.pick
		start := time.Now()
		reply, err := p.Brain.Ask(ctx, brain.Request{System: System, Prompt: prompt, Model: p.Model, Effort: p.Effort})
		cur.att.Secs += time.Since(start).Seconds()
		if err != nil {
			if ctx.Err() != nil {
				return round, err
			}
			if ferr := cur.fail(err); ferr != nil {
				return round, ferr
			}
			prompt, repairs = base, 0
			continue
		}
		cur.att.TokensIn += reply.TokensIn
		cur.att.TokensOut += reply.TokensOut
		cur.att.CostUSD += reply.CostUSD
		cur.att.Model, cur.att.Effort = reply.Model, reply.Effort
		turn.TokensIn += reply.TokensIn
		turn.TokensOut += reply.TokensOut
		turn.CostUSD += reply.CostUSD
		round.Model = reply.Model
		round.TokensIn += reply.TokensIn
		round.TokensOut += reply.TokensOut
		round.CostUSD += reply.CostUSD
		turn.Model, turn.Brain = reply.Model, p.Name
		ans, perr := ParseAnswer(reply.Text)
		if perr == nil {
			round.Raw, round.Answer = reply.Text, ans
			return round, nil
		}
		if repairs == maxRepairs {
			if ferr := cur.fail(fmt.Errorf("%w: %v", ErrRepairs, perr)); ferr != nil {
				return round, ferr
			}
			prompt, repairs = base, 0
			continue
		}
		round.Repairs++
		repairs++
		prompt = repairPrompt(prompt, reply.Text, perr)
	}
}

// record is what each round sends: the request, then every earlier round's
// answer and results, replayed in full (docs/data-model.md, the task record).
type record struct {
	dir     string
	earlier string // the task's earlier requests (Task.text), or ""
	request string
	rounds  []string
}

func (r *record) add(round Round) {
	var b strings.Builder
	fmt.Fprintf(&b, "## Round %d\nYour answer:\n%s\n", len(r.rounds)+1, strings.TrimSpace(round.Raw))
	if len(round.Results) > 0 {
		b.WriteString("Results:\n")
		for i, res := range round.Results {
			fmt.Fprintf(&b, "%d. %s\n", i+1, res.Feed())
		}
	}
	r.rounds = append(r.rounds, b.String())
}

func (r *record) prompt() string {
	var b strings.Builder
	if r.dir != "" {
		fmt.Fprintf(&b, "Working folder: %s\n\n", r.dir)
	}
	if r.earlier != "" {
		fmt.Fprintf(&b, "# Earlier in this task\n%s\n", r.earlier)
	}
	fmt.Fprintf(&b, "# Request\n%s\n", r.request)
	if len(r.rounds) > 0 {
		b.WriteString("\n# Earlier rounds\n")
		for _, s := range r.rounds {
			b.WriteString(s + "\n")
		}
		b.WriteString("# Now\nContinue: answer with one JSON object, as before.\n")
	}
	return b.String()
}

func repairPrompt(prompt, bad string, err error) string {
	return fmt.Sprintf("%s\n# Repair\nYour last answer was refused:\n%s\n\nThe problem: %v\nAnswer again with one valid JSON object, and nothing else.\n",
		prompt, strings.TrimSpace(bad), err)
}
