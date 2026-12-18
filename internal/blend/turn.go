package blend

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"strings"

	"github.com/bmaltais/omabrain/internal/act"
	"github.com/bmaltais/omabrain/internal/brain"
	"github.com/bmaltais/omabrain/internal/outcome"
	"github.com/bmaltais/omabrain/internal/route"
)

// RecentLines is how many lines of the outcome log the router reads.
const RecentLines = 500

// LogName is the outcome log's file name, in the state folder.
const LogName = "outcomes.jsonl"

// ErrNoFallback is wrapped by the error a turn with NoFallback gets when its
// brain is not usable or has failed.
var ErrNoFallback = errors.New("fallback is off")

// ErrUnknownPin means a pin names neither a role nor a brain.
var ErrUnknownPin = errors.New("not a role or a brain")

// TurnOpts is what the person asked of one turn.
type TurnOpts struct {
	// Pin is a role or a brain name, from `/NAME text` or `--brain NAME`.
	Pin string
	// Model and Effort come from --model and --effort. An effort goes to
	// whatever brain is chosen; a model goes to a brain that lists it, or to
	// the brain that Pin names.
	Model, Effort string
	// NoFallback keeps the turn on the first brain: if the brain a pin names
	// cannot take it, or the brain fails, the turn fails, and no other brain
	// answers. A trial of one brain needs it, or a fallback hides who did the work.
	NoFallback bool
	// Dir is the folder the turn works in, and Watch follows the task's turns
	// for later evidence (later.go). A turn with no Watch, such as -p, is
	// graded once and left.
	Dir   string
	Watch *Watch
}

// Turn is the chooser of one turn: it picks a brain by the router, hears how
// each brain did, and writes one outcome line for each.
type Turn struct {
	// Notice, when set, hears what a person should know that is not a round:
	// a tools-off check is running, or has taken a brain out of routing. It may
	// be called while the loop asks for a brain.
	Notice func(string)

	ctx    context.Context // of NewTurn: a tools-off check runs inside Choose
	set    *Set
	snap   *snapshot
	opt    TurnOpts
	task   route.Task
	role   string
	roles  map[string]route.Pin
	tried  []string
	prompt int  // the estimated tokens of the prompt (act.PromptSizer)
	rnd    int  // the pick's random int, drawn once for the turn
	drew   bool // rnd is set

	id     string            // the turn's name in the log (Attach)
	hashes map[string]string // the files an action changed or tried to: their hash before the turn
}

var _ act.Chooser = (*Turn)(nil)

// NewTurn prepares the turn for request. It waits for the first discovery. An
// unknown pin is an error that lists what is known.
func (s *Set) NewTurn(ctx context.Context, request string, o TurnOpts) (*Turn, error) {
	if err := s.Wait(ctx); err != nil {
		return nil, err
	}
	snap := s.current()
	t := &Turn{ctx: ctx, set: s, snap: snap, opt: o, task: route.Classify(request), roles: map[string]route.Pin{}}
	for k, v := range snap.roles {
		t.roles[k] = v
	}
	t.role = string(t.task)
	if o.Pin != "" {
		switch snap.pinKind(o.Pin) {
		case "role":
			t.role = o.Pin // a role keeps its own name in the log
		case "brain":
			// A brain pin is the task's role with this brain, so its outcomes
			// still count toward the task type in the log. Only the brain
			// changes: the role's efforts stay, so a fallback after this brain
			// fails is asked at its own effort, not at this brain's.
			p := t.roles[t.role]
			p.Brain, p.Model = o.Pin, ""
			t.roles[t.role] = p
		default:
			return nil, fmt.Errorf("%q: %w (known: %s)", o.Pin, ErrUnknownPin, strings.Join(s.Names(), ", "))
		}
	}
	o.Watch.request()
	return t, nil
}

// PromptSize hears the size of the prompt before each pick (act.PromptSizer).
func (t *Turn) PromptSize(tokens int) { t.prompt = tokens }

// Task is the task type the request was classified as.
func (t *Turn) Task() route.Task { return t.task }

func (t *Turn) logPath() string {
	if t.set.opt.StateDir == "" {
		return ""
	}
	return filepath.Join(t.set.opt.StateDir, LogName)
}

// Choose picks the next brain. A pick after a failure uses the same random
// draw as the first, so that a fallback goes to the next best brain of it.
func (t *Turn) Choose() (act.Pick, error) {
	if len(t.snap.specs) == 0 {
		return act.Pick{}, fmt.Errorf("no brains: none found and none declared (declare one in brains.toml, or sign in to an agent CLI)")
	}
	if t.opt.NoFallback && len(t.tried) > 0 {
		return act.Pick{}, fmt.Errorf("%w: %s failed", ErrNoFallback, strings.Join(t.tried, ", "))
	}
	now := t.set.opt.Now()
	var lines []outcome.Line
	if p := t.logPath(); p != "" {
		lines, _ = outcome.Recent(p, RecentLines) // an unreadable log is an empty one
	}
	if !t.drew { // one draw for the turn: a pick after a failure takes the next best of the same draw
		t.rnd, t.drew = t.set.opt.Rand(), true
	}
	// The router may pick a brain whose tools have not been checked yet. The
	// check runs now, before the brain's first use; a brain that fails it is out
	// of routing and the router picks again.
	for {
		cands := make([]route.Candidate, len(t.snap.specs))
		for i, s := range t.snap.specs {
			h, known := t.snap.headroom[s.Name]
			cands[i] = t.snap.candidate(s)
			cands[i].Cost = s.Cost.For(s.Model)
			cands[i].Blocked = known && h.Over(now) || t.snap.tools.off(s.Name) != ""
			cands[i].Use = h.Use()
			cands[i].Window = s.Window()
			if t.set.opt.Window > 0 {
				cands[i].Window = t.set.opt.Window
			}
		}
		sticky, stickyModel := t.opt.Watch.sticky()
		ch, err := route.Pick(route.Input{Role: t.role, Task: string(t.task), Need: route.NeedText, Candidates: cands,
			Outcomes: lines, Now: now, Rand: t.rnd, Tried: t.tried, Roles: t.roles, Sticky: sticky, StickyModel: stickyModel, Prompt: t.prompt})
		if err != nil {
			if off := t.snap.tools.list(); off != "" {
				err = fmt.Errorf("%w; left out because their tools are not off: %s", err, off)
			}
			return act.Pick{}, err
		}
		if pinned := t.roles[t.role].Brain; t.opt.NoFallback && pinned != "" && ch.Brain != pinned {
			return act.Pick{}, fmt.Errorf("%w: the pinned brain %s cannot take the turn now (blocked, or its tools are not off)", ErrNoFallback, pinned)
		}
		spec := t.snap.byName[ch.Brain]
		model := ch.Model
		if t.opt.Model != "" && (ch.Why == "pinned" || has(spec, t.opt.Model)) {
			model = t.opt.Model
		}
		// The check runs on the model the call will use ("" is the brain's default).
		if !t.set.checkTools(t.ctx, t.snap, ch.Brain, model, t.Notice) {
			continue
		}
		p := act.Pick{Name: ch.Brain, Brain: t.snap.brains[ch.Brain], Model: model, Effort: ch.Effort, Why: ch.Why, Window: spec.Window()}
		if t.set.opt.Window > 0 {
			p.Window = t.set.opt.Window
		}
		if t.opt.Effort != "" {
			p.Effort = t.opt.Effort
		}
		return p, nil
	}
}

// Failed logs a failed attempt (down when the transport failed, else fail) and
// takes the brain out of the turn.
func (t *Turn) Failed(p act.Pick, a act.Attempt, err error) error {
	t.tried = append(t.tried, p.Name)
	t.opt.Watch.answered("", "") // a brain that failed does not hold the task
	res := outcome.Fail
	if brain.IsDown(err) {
		res = outcome.Down
	}
	return t.log(p, a, res)
}

// Finished logs the brain that took the turn to its end, graded by what the
// turn did (route.Grade).
func (t *Turn) Finished(p act.Pick, a act.Attempt, turn act.Turn) error {
	ev := turn.Evidence()
	res := route.Grade(t.task, ev)
	err := t.log(p, a, res)
	if res == outcome.OK {
		t.opt.Watch.answered(p.Name, p.Model)
	} else {
		t.opt.Watch.answered("", "")
	}
	if werr := t.opt.Watch.ended(t.id, t.opt.Dir, ev.Commands, t.changed(), res); err == nil {
		err = werr
	}
	return err
}

func (t *Turn) log(p act.Pick, a act.Attempt, res outcome.Result) error {
	path := t.logPath()
	if path == "" {
		return nil
	}
	l := outcome.Line{Time: t.set.opt.Now(), Role: t.role, Task: string(t.task), Brain: p.Name,
		Model: orElse(a.Model, p.Model), Effort: orElse(a.Effort, p.Effort), Result: res, Turn: t.id, Why: p.Why,
		Secs: a.Secs, TokensIn: a.TokensIn, TokensOut: a.TokensOut, Cost: a.CostUSD,
		Rounds: a.Rounds, Repairs: a.Repairs, Restarts: a.Restarts}
	return outcome.Append(path, l)
}

func orElse(a, b string) string {
	if a != "" {
		return a
	}
	return b
}
