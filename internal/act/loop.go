package act

import (
	"context"
	_ "embed"
	"errors"
	"fmt"
	"strings"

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

// Brain is what the loop asks. *brain.AgentCLI is one; a test passes a fake.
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
	TokensIn  int
	TokensOut int
	CostUSD   float64
}

// ErrRepairs means a brain gave an invalid answer more times than a round
// allows. The turn stops with the rounds so far.
var ErrRepairs = errors.New("the brain's answer stayed invalid after the repairs")

// Loop runs a request through a brain and the tools, round by round.
type Loop struct {
	Brain  Brain
	Tools  Tools
	Dir    string // the working folder, told to the brain
	Model  string
	Effort string
	// Task, when set, is the record that lasts across turns: the request and
	// its outcome are added to it when the turn ends, and the next turn's
	// prompt shows it. Nil means the turn knows nothing earlier (-p).
	Task *Task
	// OnRound, when set, gets each round as soon as its actions have run.
	OnRound func(Round)
	// MaxRounds and MaxRepairs override the limits; 0 keeps them.
	MaxRounds, MaxRepairs int
}

// Run takes request to its end. A brain that is down, a cancelled ctx and a
// brain that cannot give a valid answer return an error and the turn so far.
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
	for len(turn.Rounds) < maxRounds {
		round, err := l.round(ctx, &turn, rec.prompt(), maxRepairs)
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
			return turn, nil
		}
	}
	turn.Stop = StopRounds
	return turn, nil
}

// round asks for one valid answer, sending back the parse error up to
// maxRepairs times.
func (l *Loop) round(ctx context.Context, turn *Turn, prompt string, maxRepairs int) (Round, error) {
	var round Round
	for {
		reply, err := l.Brain.Ask(ctx, brain.Request{System: System, Prompt: prompt, Model: l.Model, Effort: l.Effort})
		if err != nil {
			return round, err
		}
		turn.TokensIn += reply.TokensIn
		turn.TokensOut += reply.TokensOut
		turn.CostUSD += reply.CostUSD
		round.Model = reply.Model
		round.TokensIn += reply.TokensIn
		round.TokensOut += reply.TokensOut
		round.CostUSD += reply.CostUSD
		turn.Model = reply.Model
		ans, perr := ParseAnswer(reply.Text)
		if perr == nil {
			round.Raw, round.Answer = reply.Text, ans
			return round, nil
		}
		if round.Repairs == maxRepairs {
			return round, fmt.Errorf("%w: %v", ErrRepairs, perr)
		}
		round.Repairs++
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
