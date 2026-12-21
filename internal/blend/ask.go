package blend

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/bmaltais/omabrain/internal/act"
	"github.com/bmaltais/omabrain/internal/brain"
	"github.com/bmaltais/omabrain/internal/outcome"
	"github.com/bmaltais/omabrain/internal/route"
)

// ErrNoTextBrain means every brain has tools of its own, or may have.
var ErrNoTextBrain = errors.New("no brain here is without tools of its own (an openai brain, or an agent CLI with its tools off and no exe of its own)")

// textOnly reports whether a brain of spec can only answer in words: an openai
// server is sent no tools, and an agent CLI that is not native runs with them
// off, which is checked (docs/brains.md, "Why the tools stay off"). A native CLI
// acts on its own, and a command brain is a program that nobody can vouch for.
// So is the program of an agent CLI whose brains.toml entry names its own (exe):
// only the shipped one can be vouched for.
func textOnly(spec brain.Spec) bool {
	switch spec.Kind {
	case "openai":
		return true
	case "agent-cli":
		p, err := brain.LoadProfile(spec.Profile)
		return spec.Exe == "" && err == nil && !p.Native()
	}
	return false
}

// Answered is a reply of AskText and who gave it.
type Answered struct {
	Pick  act.Pick
	Reply brain.Reply
	Secs  float64
}

// AskText asks one brain one question in plain words, outside the loop: no
// action of the answer is read or run, the call is given nothing to act with,
// and only a textOnly brain is a candidate (an agent CLI only once its tools-off
// check has passed), so the prompt may hold text that nobody trusts. The brain is routed as a turn of role (roles.toml [role] pins
// it) and logged under it. model, when set, cuts the arms to a class, "local" or
// a model. An answer that accept refuses fails the brain, as a transport error
// does, and the next one is asked; notice hears why. The log lines are
// outcome.Asked or outcome.Down.
func (s *Set) AskText(ctx context.Context, role, model, system, prompt string, accept func(string) error, notice func(string)) (Answered, error) {
	if err := s.Wait(ctx); err != nil {
		return Answered{}, err
	}
	snap := s.current()
	var scope []brain.Spec
	only := map[string]bool{}
	for _, spec := range snap.specs {
		if textOnly(spec) {
			scope = append(scope, spec)
			only[spec.Name] = true
		}
	}
	if len(scope) == 0 {
		return Answered{}, ErrNoTextBrain
	}
	if model != "" && len(snap.catalog.Resolve(model, scope, snap.routerArms)) == 0 {
		return Answered{}, fmt.Errorf("among the brains without tools: %w", snap.catalog.NoArmsError(model, scope, snap.routerArms))
	}
	if spec, ok := snap.byName[snap.roles[role].Brain]; ok && !only[spec.Name] {
		notice(fmt.Sprintf("roles.toml pins role %q to %s, which may have tools of its own: another brain is asked", role, spec.Name))
	}
	// Not NewTurn: there is no request to classify, pin or watch.
	t := &Turn{ctx: ctx, set: s, snap: snap, task: route.TaskChat, role: role, routeRole: role, roles: snap.roles,
		selector: model, textOnly: only}
	t.PromptSize(brain.EstimateTokens(system) + brain.EstimateTokens(prompt))
	var last error
	for {
		p, err := t.Choose()
		if ctx.Err() != nil {
			return Answered{}, ctx.Err()
		}
		if err != nil {
			if last != nil {
				err = fmt.Errorf("%w; %w", last, err)
			}
			return Answered{}, err
		}
		notice(fmt.Sprintf("%s: asking %s (%s)", role, p.Name, p.Why)) // a local model can take minutes
		start := time.Now()
		reply, err := p.Brain.Ask(ctx, brain.Request{System: system, Messages: []brain.Message{{Role: brain.User, Text: prompt}}, Model: p.Model, Effort: p.Effort})
		a := act.Attempt{Secs: time.Since(start).Seconds(), Model: reply.Model, Effort: reply.Effort,
			TokensIn: reply.TokensIn, TokensOut: reply.TokensOut, CostUSD: reply.CostUSD, Rounds: 1}
		if err == nil {
			if refused := accept(reply.Text); refused != nil {
				err = fmt.Errorf("%s gave no readable answer: %w", p.Name, refused)
			} else {
				if lerr := t.log(p, a, outcome.OK); lerr != nil {
					notice(lerr.Error())
				}
				return Answered{p, reply, a.Secs}, nil
			}
		}
		if ctx.Err() != nil {
			return Answered{}, ctx.Err()
		}
		last = err
		notice(err.Error())
		if lerr := t.Failed(p, a, err); lerr != nil {
			notice(lerr.Error())
		}
	}
}
