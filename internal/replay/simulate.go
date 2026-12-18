package replay

import (
	"fmt"
	"math/rand/v2"
	"time"

	"github.com/bmaltais/omabrain/internal/outcome"
	"github.com/bmaltais/omabrain/internal/route"
)

// World is a synthetic world: how well each brain really does each task type.
// A test of a router asks whether it finds out.
type World struct{ Brains []WorldBrain }

// WorldBrain is one brain of a World.
type WorldBrain struct {
	Name       string
	Pass       map[string]float64 // the chance of a pass, by task type
	Cost, Secs float64            // of one turn
	// Arms are the models the brain runs on, each with its own world. With
	// none, the brain is one arm and Pass, Cost and Secs are its own.
	Arms []WorldArm
}

// WorldArm is one model of a WorldBrain.
type WorldArm struct {
	Model      string
	Pass       map[string]float64
	Cost, Secs float64
}

// Sim is what Simulate did.
type Sim struct {
	Picks  []string       // the brain of each simulated turn
	Models []string       // and its model ("" for a brain with no arms)
	Value  float64        // the sum of the values the turns got
	Lines  []outcome.Line // the starting log, then the log the simulated turns wrote
}

// Simulate runs policy over turns requests of one task type in the world,
// from a starting log: each turn is picked from the log so far (the last 500
// lines, as the router reads them), its outcome is drawn from the world, and
// the line, with the policy's why, joins the log. The turns are a minute apart
// after the history. Each request counts as the first of its task, so nothing
// is sticky: stickiness only delays a switch, and the replay does not model it
// either. The seed fixes every draw, the policy's and the world's.
func Simulate(policy Policy, w World, history []outcome.Line, task string, turns int, seed uint64) Sim {
	rng := rand.New(rand.NewPCG(seed, seed+1))
	cands := make([]route.Candidate, len(w.Brains))
	for i, b := range w.Brains {
		cands[i] = route.Candidate{Name: b.Name, Cost: b.Cost}
		if len(b.Arms) > 1 {
			for _, a := range b.Arms {
				cands[i].Models = append(cands[i].Models, a.Model)
			}
		}
	}
	sim := Sim{Lines: append([]outcome.Line(nil), history...)}
	now := time.Date(2026, 12, 17, 9, 0, 0, 0, time.UTC)
	if n := len(history); n > 0 {
		now = history[n-1].Time
	}
	for i := range turns {
		now = now.Add(time.Minute)
		from := max(0, len(sim.Lines)-500)
		ch, err := policy(route.Input{Role: task, Task: task, Candidates: cands, Outcomes: sim.Lines[from:], Now: now, Rand: rng.IntN(1 << 30)})
		if err != nil {
			panic(fmt.Sprintf("simulate: %v", err))
		}
		var b WorldBrain
		for _, wb := range w.Brains {
			if wb.Name == ch.Brain {
				b = wb
			}
		}
		arm := WorldArm{Pass: b.Pass, Cost: b.Cost, Secs: b.Secs}
		for _, a := range b.Arms {
			if a.Model == ch.Model {
				arm = a
			}
		}
		res := outcome.Fail
		if rng.Float64() < arm.Pass[task] {
			res = outcome.OK
			sim.Value++
		}
		sim.Picks = append(sim.Picks, ch.Brain)
		sim.Models = append(sim.Models, ch.Model)
		sim.Lines = append(sim.Lines, outcome.Line{Time: now, Role: task, Task: task, Brain: b.Name, Model: ch.Model, Result: res,
			Turn: fmt.Sprintf("sim-%04d", i), Secs: arm.Secs, Cost: arm.Cost, Why: ch.Why})
	}
	return sim
}
