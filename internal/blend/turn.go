package blend

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/bmaltais/omabrain/internal/act"
	"github.com/bmaltais/omabrain/internal/brain"
	"github.com/bmaltais/omabrain/internal/layer"
	"github.com/bmaltais/omabrain/internal/modelfact"
	"github.com/bmaltais/omabrain/internal/outcome"
	"github.com/bmaltais/omabrain/internal/route"
)

// RecentLines is how many lines of the outcome log the router reads.
const RecentLines = 500

// LogName is the outcome log's file name, in the state folder.
const LogName = "outcomes.jsonl"

// ErrNoFallback is wrapped when a turn with NoFallback cannot continue on its
// first brain.
var ErrNoFallback = errors.New("fallback is off")

// retiredNote is the end of an error about an unknown name that was a removed
// protocol arm (modelfact.RetiredHint): ": ..." with what to write, or "".
func retiredNote(name string) string {
	if hint := modelfact.RetiredHint(name); hint != "" {
		return ": " + hint
	}
	return ""
}

// ErrUnknownPin means a pin names neither a role nor a brain.
var ErrUnknownPin = errors.New("not a role or a brain")

// ErrNoArms means a class or "local" selects no arm of the brains in reach.
var ErrNoArms = brain.ErrNoArms

// TurnOpts is what the person asked of one turn.
type TurnOpts struct {
	// Pin is a role or a brain name, from `/NAME text` or `--brain NAME`.
	Pin string
	// Role is the role of a request that names one (`/build text`). For a
	// subagent it overrides the routing role but keeps the outcome role as
	// "subagent".
	Role string
	// Model and Effort come from --model and --effort. An effort goes to
	// whatever brain is chosen; a model goes to a brain that lists it, or to
	// the brain that Pin names. A class or "local" (brain.IsSelector) is no
	// model: the router picks and prices as ever, only among the arms it
	// selects, and no such arm is ErrNoArms.
	Model, Effort string
	// NoFallback forbids another brain. An answer failure may still retry the
	// first brain once at higher effort; a pin that cannot take the turn fails.
	// A trial of one brain needs it, or a fallback hides who did the work.
	NoFallback bool
	// Confined is a turn under --root: a native brain runs its own tools, which
	// the confinement cannot hold, so it is never picked (act.ErrNativeConfined
	// is the loop's second line).
	Confined bool
	// Subagent routes this fresh child turn under its own role and forbids
	// further child turns.
	Subagent bool
	// Agents are the definitions loaded for the working folder.
	Agents layer.AgentCatalog
	// Dir is the folder the turn works in, and Watch follows the task's turns
	// for later evidence (later.go). A turn with no Watch, such as -p, is
	// graded once and left.
	Dir   string
	Watch *Watch
}

// Turn is the chooser of one turn: it picks a brain by the router, hears how
// each brain did, and writes one outcome line for each.
type Turn struct {
	ctx       context.Context // of NewTurn: Choose waits on a tools-off check with it
	set       *Set
	snap      *snapshot
	opt       TurnOpts
	task      route.Task
	role      string
	routeRole string
	roles     map[string]route.Pin
	tried     []string
	retry     *act.Pick
	retrying  bool
	prompt    int    // the estimated tokens of the prompt (act.PromptSizer)
	rnd       int    // the pick's random int, drawn once for the turn
	drew      bool   // rnd is set
	selector  string // the class or "local" (or, for AskText, the model) the arms are cut to; "" for no cut
	// textOnly, when not nil (AskText), names the only brains that may be picked:
	// those with no tools of their own. An agent CLI among them must also have
	// passed its tools-off check; one that has not is taken out, into unproven.
	textOnly map[string]bool
	unproven []string
	// image is the picture file the request names, "" for none: a brain that can
	// see takes the turn. With none to take it the picture moves to unseen, and
	// any brain does. toldBlind says the person has heard of either.
	image, unseen string
	toldBlind     bool

	children atomic.Int32 // the child turns started, for their ids in ChildEvent

	id     string            // the turn's name in the log (Attach)
	hashMu sync.Mutex        // a background child hashes beside its parent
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
	t := &Turn{ctx: ctx, set: s, snap: snap, opt: o, task: route.Classify(request), roles: map[string]route.Pin{}, image: NamedImage(request, o.Dir, s.opt.Home)}
	for k, v := range snap.roles {
		t.roles[k] = v
	}
	t.role = string(t.task)
	t.routeRole = t.role
	if o.Subagent {
		t.role = "subagent"
		t.routeRole = t.role
	}
	if o.Role != "" {
		if snap.pinKind(o.Role) != "role" {
			return nil, fmt.Errorf("%q: %w (known: %s)%s", o.Role, ErrUnknownPin, strings.Join(s.Names(), ", "), retiredNote(o.Role))
		}
		if o.Subagent {
			t.routeRole = o.Role
		} else {
			t.role, t.routeRole = o.Role, o.Role
		}
	}
	if o.Pin != "" && o.Subagent {
		if snap.pinKind(o.Pin) != "brain" {
			return nil, fmt.Errorf("%q: %w (known brain: %s)%s", o.Pin, ErrUnknownPin, strings.Join(s.Brains(), ", "), retiredNote(o.Pin))
		}
		p := t.roles[t.routeRole]
		p.Brain, p.Model = o.Pin, ""
		t.roles[t.routeRole] = p
	} else if o.Pin != "" {
		switch snap.pinKind(o.Pin) {
		case "role":
			t.role, t.routeRole = o.Pin, o.Pin // a role keeps its own name in the log
		case "brain":
			// A brain pin is the turn's role with this brain, so its outcomes
			// still count toward the task type in the log. Only the brain
			// changes: the role's efforts stay, so a fallback after this brain
			// fails is asked at its own effort, not at this brain's.
			p := t.roles[t.routeRole]
			p.Brain, p.Model = o.Pin, ""
			t.roles[t.routeRole] = p
		default:
			return nil, fmt.Errorf("%q: %w (known: %s)%s", o.Pin, ErrUnknownPin, strings.Join(s.Names(), ", "), retiredNote(o.Pin))
		}
	}
	if brain.IsSelector(o.Model) {
		scope := snap.specs
		if pinned := t.roles[t.routeRole].Brain; pinned != "" {
			scope = nil
			if spec, ok := snap.byName[pinned]; ok {
				scope = []brain.Spec{spec}
			}
		}
		if len(snap.catalog.Resolve(o.Model, scope, snap.routerArms)) == 0 {
			return nil, snap.catalog.NoArmsError(o.Model, scope, snap.routerArms)
		}
		t.selector = o.Model
	}
	o.Watch.request(request)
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

// Choose returns a pending effort retry before picking another brain. A router
// pick after a failure uses the same random draw as the first, so a fallback
// goes to the next best brain of it.
func (t *Turn) Choose() (act.Pick, error) {
	if t.retry != nil {
		p := *t.retry
		t.retry = nil
		t.retrying = true
		return p, nil
	}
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
	// An arm whose tools have not been checked is left out of the pick (its
	// check runs in the background), so the turn does not wait on a model. When
	// that leaves no brain to take the turn (the others were tried or are down),
	// or leaves out the brain a pin names, the turn takes what the router wants
	// and waits for its check. An arm that fails the check
	// is out of routing and the router picks again.
	// A textOnly pick holds no arm back: the check it wants is waited for, or a
	// fallback would never reach an agent CLI that has no verdict yet.
	for {
		cands, out := t.candidates(now, t.textOnly == nil)
		if pinned := t.roles[t.routeRole].Brain; pinned != "" && out[pinned] {
			cands, out = t.candidates(now, false)
		}
		sticky, stickyModel := t.opt.Watch.sticky()
		if t.opt.NoFallback && t.blind(t.roles[t.routeRole].Brain) {
			t.unseen, t.image = t.image, "" // that brain and no other was asked for
		}
		need := route.NeedText
		if t.image != "" {
			need = route.NeedVision
		}
		in := route.Input{Role: t.routeRole, Task: string(t.task), Need: need, Candidates: cands,
			Outcomes: lines, Now: now, Rand: t.rnd, Tried: t.tried, Roles: t.roles, Sticky: sticky, StickyModel: stickyModel, Prompt: t.prompt}
		ch, err := route.Pick(in)
		// Only the router knows who is left (tried, down, a fallback list), so
		// the hold is dropped when it finds no one.
		if errors.Is(err, route.ErrNoBrain) && len(out) > 0 {
			cands, _ = t.candidates(now, false)
			in.Candidates = cands
			ch, err = route.Pick(in)
		}
		if errors.Is(err, route.ErrNoBrain) && t.image != "" {
			// The request may only mention the picture ("resize logo.png"), so a
			// brain that cannot see is better than none, as long as it is said.
			t.unseen, t.image = t.image, ""
			continue
		}
		if err != nil {
			if off := t.snap.tools.list(); off != "" {
				err = fmt.Errorf("%w; left out because their tools are not off: %s", err, off)
			}
			if len(t.unproven) > 0 {
				err = fmt.Errorf("%w; left out because their tools-off check did not pass: %s", err, strings.Join(t.unproven, ", "))
			}
			return act.Pick{}, err
		}
		if pinned := t.roles[t.routeRole].Brain; t.opt.NoFallback && pinned != "" && ch.Brain != pinned {
			return act.Pick{}, fmt.Errorf("%w: the pinned brain %s cannot take the turn now (blocked, or its tools are not off)", ErrNoFallback, pinned)
		}
		spec := t.snap.byName[ch.Brain]
		model := ch.Model
		if t.opt.Model != "" && t.selector == "" && (ch.Why == "pinned" || has(spec, t.opt.Model)) {
			model = t.opt.Model
		}
		if model == "" { // a pin on a brain whose arms were cut to one names none
			for _, c := range cands {
				if c.Name == ch.Brain && len(c.Models) == 1 {
					model = c.Models[0]
				}
			}
		}
		if !t.checked(ch.Brain, model) {
			if t.textOnly != nil {
				delete(t.textOnly, ch.Brain)
				t.unproven = append(t.unproven, armName(ch.Brain, model))
			}
			continue
		}
		p := act.Pick{Name: ch.Brain, Brain: t.snap.brains[ch.Brain], Model: model, Effort: ch.Effort, Why: ch.Why, Window: spec.Window(), PromptLimit: spec.PromptLimit()}
		if t.set.opt.Window > 0 {
			p.Window = t.set.opt.Window
		}
		if t.opt.Effort != "" {
			p.Effort = t.opt.Effort
		}
		t.tellBlind(p.Name)
		return p, nil
	}
}

// sees reports whether a brain can look at a picture: only a native one, which
// opens the file with its own tool. Another brain's read action returns text,
// so it would answer from the path alone, whatever it lists.
func (t *Turn) sees(s brain.Spec) bool {
	return s.Vision() && brain.IsNative(t.snap.brains[s.Name])
}

// blind reports whether the turn needs to see and the brain named is here and
// cannot.
func (t *Turn) blind(name string) bool {
	s, ok := t.snap.byName[name]
	return t.image != "" && ok && !t.sees(s)
}

// tellBlind says once that the brain picked cannot see the picture, or who takes
// a turn that the pinned brain, or with no pin the one that answered last,
// cannot see.
func (t *Turn) tellBlind(picked string) {
	if t.unseen != "" { // also after a brain that sees was named and then failed
		t.set.tell(true, fmt.Sprintf("%s cannot see images and no brain that can may take this turn: it answers without seeing %s", picked, t.unseen))
		t.unseen = ""
		return
	}
	was := t.roles[t.routeRole].Brain
	if was == "" {
		was, _ = t.opt.Watch.sticky()
	}
	if t.toldBlind || !t.blind(was) {
		return
	}
	t.toldBlind = true
	t.set.tell(true, fmt.Sprintf("%s cannot see images, so %s takes this turn: the request names %s", was, picked, t.image))
}

// candidates is the router's view of the brains. With hold, an agent CLI's arm
// with no verdict is left out (and its check is asked for, unless the process
// runs one request), and so is an arm whose check ran out of time. out names the
// brains that lost an arm for want of a verdict and have none left.
func (t *Turn) candidates(now time.Time, hold bool) (cands []route.Candidate, out map[string]bool) {
	out = map[string]bool{}
	cands = make([]route.Candidate, len(t.snap.specs))
	for i, s := range t.snap.specs {
		h, known := t.snap.headroom[s.Name]
		c := t.snap.candidate(s)
		c.Cost = s.Cost.For(s.Model)
		if !t.sees(s) {
			c.Does = slices.DeleteFunc(slices.Clone(c.Does), func(d string) bool { return d == route.NeedVision })
		}
		t.cut(s, &c)
		c.Blocked = c.Blocked || known && h.Over(now) || t.snap.tools.off(s.Name) != "" || t.opt.Confined && brain.IsNative(t.snap.brains[s.Name]) || t.textOnly != nil && !t.textOnly[s.Name]
		c.Use = h.Use()
		c.Window = s.Window()
		if t.set.opt.Window > 0 {
			c.Window = t.set.opt.Window
		}
		if hold && !c.Blocked && !t.hold(&c) {
			c.Blocked, out[s.Name] = true, true
		}
		cands[i] = c
	}
	return cands, out
}

// cut leaves c only the arms the turn's selector names (a class or "local"),
// and blocks it when none is left: a class is a filter, and the router draws,
// prices and falls back among what remains.
func (t *Turn) cut(spec brain.Spec, c *route.Candidate) {
	if t.selector == "" {
		return
	}
	var keep []string
	for _, m := range armModels(*c) {
		if t.snap.catalog.Selects(t.selector, spec, m) {
			keep = append(keep, m)
		}
	}
	c.Only = true
	switch {
	case len(keep) == 0:
		c.Blocked = true
	case len(c.Models) > 0:
		c.Models = keep
	}
}

// hold cuts the arms of c that have no verdict, and reports whether any is left.
func (t *Turn) hold(c *route.Candidate) bool {
	var keep []string
	for _, m := range armModels(*c) {
		a, checkable := t.set.lookup(t.ctx, t.snap, c.Name, m)
		switch {
		case !checkable || a.state == armChecked || a.state == armUnverified:
			keep = append(keep, m)
		case a.state == armUnknown && !t.set.opt.Oneshot:
			t.set.enqueue(a, false)
		}
	}
	if len(keep) == 0 {
		return false
	}
	if len(c.Models) > 0 {
		c.Models = keep
	}
	return true
}

// checked makes sure the tools of a brain on a model are off before the call,
// and reports whether they are. The pick of an arm with no verdict (the only
// one left, or one asked for by name) waits for its check. A check that cannot
// run, or ran out of time, is no verdict: the brain stays in, and its own calls
// say what is wrong. model is the one the call asked for, "" for the default.
// An agent CLI of a textOnly pick is the exception: only a passed check will do.
func (t *Turn) checked(name, model string) bool {
	a, checkable := t.set.lookup(t.ctx, t.snap, name, model)
	if checkable && a.state == armUnknown {
		select {
		case <-t.set.enqueue(a, true):
		case <-t.ctx.Done():
		}
		a, _ = t.set.lookup(t.ctx, t.snap, name, model)
	}
	if t.textOnly != nil && t.snap.byName[name].Kind == "agent-cli" {
		return checkable && a.state == armChecked && a.verdict.OK
	}
	return !checkable || a.state != armChecked || a.verdict.OK
}

// Failed logs a failed attempt (down when the transport failed, else fail).
// An answer failure may retry the same brain and model once at higher effort.
func (t *Turn) Failed(p act.Pick, a act.Attempt, err error) error {
	t.opt.Watch.answered("", "") // a brain that failed does not hold the task
	stopped := errors.Is(err, act.ErrStopped)
	down := brain.IsDown(err)
	if stopped {
		p.Why = outcome.WhyStopped // the person's stop, not a choice of the router
	}
	res := outcome.Fail
	if down {
		res = outcome.Down
	}
	logErr := t.log(p, a, res)
	if !stopped && !down && !t.retrying {
		retry, ok, err := t.raisedPick(p, a)
		if err != nil {
			t.tried = append(t.tried, p.Name)
			return errors.Join(logErr, fmt.Errorf("raise effort for %s: %w", p.Name, err))
		}
		if ok {
			t.retry = &retry
			return logErr
		}
	}
	t.tried = append(t.tried, p.Name)
	t.retrying = false
	return logErr
}

func (t *Turn) raisedPick(p act.Pick, a act.Attempt) (act.Pick, bool, error) {
	if a.Effort == brain.EffortDropped {
		return p, false, nil
	}
	spec := t.snap.byName[p.Name]
	scale, err := spec.EffortScale(p.Model)
	if err != nil {
		return p, false, err
	}
	if len(scale) == 0 {
		return p, false, nil
	}
	current := p.Effort
	if a.Effort != "" {
		current = a.Effort
	}
	if current == "" {
		current = spec.Effort
	}
	if !slices.Contains(modelfact.Efforts, current) {
		return p, false, nil
	}
	current, err = modelfact.MapEffort(scale, current)
	if err != nil {
		return p, false, err
	}
	rank := slices.Index(modelfact.Efforts, current)
	if rank < 0 {
		return p, false, nil
	}
	for _, effort := range modelfact.Efforts[rank+1:] {
		if slices.Contains(scale, effort) {
			p.Effort = effort
			return p, true, nil
		}
	}
	return p, false, nil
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
	if t.textOnly != nil && res != outcome.Down { // no turn: nothing graded it
		res = outcome.Asked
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
