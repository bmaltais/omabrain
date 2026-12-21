package blend

import (
	"cmp"
	"context"
	"fmt"
	"path/filepath"
	"sort"
	"strings"
	"sync"

	"github.com/bmaltais/omabrain/internal/brain"
)

// ToolCheckName is the file of cached tools-off verdicts, in the state folder.
const ToolCheckName = "toolcheck.json"

// toolGate holds what a snapshot knows of its brains' tool locks: the verdict
// of each agent CLI and model that was checked in this process. A refresh makes
// a new gate, so a CLI that was updated is looked at again.
type toolGate struct {
	mu       sync.Mutex
	verdicts map[gateKey]gateEntry
	ids      map[string]identity // by brain: what its CLI said of itself
	forms    map[string]bool     // brains that are a text-only form here (AskText): their verdicts have their own cache entries
}

// gateKey is a brain and the model a check ran on.
type gateKey struct{ brain, model string }

// armState is what is known of an arm (a brain on a model) whose tools are checked.
type armState int

const (
	armUnknown    armState = iota // no verdict yet: not a candidate while a checked arm is left
	armChecked                    // a verdict, from the cache or from a check of this process
	armUnverified                 // the check could not run (CLI down, signed out): the arm stays in, as it always did
	armHeld                       // the check ran out of time: not checked again this session, and used only when no checked arm is left
)

type gateEntry struct {
	state   armState
	verdict brain.Verdict
}

// identity is a CLI's path and version line, or why they are not known.
type identity struct {
	exe, version string
	err          error
}

func newToolGate() *toolGate {
	return &toolGate{verdicts: map[gateKey]gateEntry{}, ids: map[string]identity{}, forms: map[string]bool{}}
}

func (g *toolGate) set(k gateKey, e gateEntry) {
	g.mu.Lock()
	g.verdicts[k] = e
	g.mu.Unlock()
}

// cacheModel is the model as the cache file names it for a brain: a text-only
// form shares its CLI and its models with the brain of a turn, and neither may
// overwrite the other's verdict.
func (g *toolGate) cacheModel(name, model string) string {
	if g.forms[name] {
		return model + " (text only)"
	}
	return model
}

// off returns why a brain is out of routing, or "" when it is not. A brain is
// out when the lock failed on any model: the CLI's lock is the same for every
// model, so one that leaks puts the brain in doubt.
func (g *toolGate) off(name string) string {
	g.mu.Lock()
	defer g.mu.Unlock()
	for k, e := range g.verdicts {
		if k.brain == name && e.state == armChecked && !e.verdict.OK {
			return e.verdict.Reason
		}
	}
	return ""
}

// list names the arms that are out, each with its reason, for an error.
func (g *toolGate) list() string {
	g.mu.Lock()
	defer g.mu.Unlock()
	var out []string
	for k, e := range g.verdicts {
		if e.state == armChecked && !e.verdict.OK {
			out = append(out, fmt.Sprintf("%s (%s)", armName(k.brain, k.model), e.verdict.Reason))
		}
	}
	sort.Strings(out)
	return strings.Join(out, ", ")
}

// armName is how a notice names an arm: "copilot/claude-sonnet-5.5", or the
// brain alone when it names no model.
func armName(name, model string) string {
	if model == "" {
		return name
	}
	return name + "/" + model
}

// arm is an arm that can be checked, with what its check needs.
type arm struct {
	snap         *snapshot
	name, model  string // model as the brain gives it ("" never: the default is named)
	tc           brain.ToolChecker
	exe, version string
	state        armState
	verdict      brain.Verdict
}

func (a arm) key() gateKey { return gateKey{a.name, a.model} }

// lookup says what is known of a brain on a model without asking the model:
// from this process, else from the cache file for the CLI's path, model and
// version. A brain that is not an agent CLI is always checked. It runs
// `--version` once for each brain and snapshot. model is the one a call asked
// for, "" for the brain's default: its spec's model, else the CLI profile's.
func (s *Set) lookup(ctx context.Context, snap *snapshot, name, model string) (arm, bool) {
	tc, ok := brain.As[brain.ToolChecker](snap.brains[name])
	if !ok {
		return arm{}, false
	}
	a := arm{snap: snap, name: name, model: tc.Model(cmp.Or(model, snap.byName[name].Model)), tc: tc}
	g := snap.tools
	g.mu.Lock()
	e, known := g.verdicts[a.key()]
	id, haveID := g.ids[name]
	g.mu.Unlock()
	if known {
		a.state, a.verdict = e.state, e.verdict
		return a, true
	}
	if brain.ResidualRisk(snap.brains[name]) != "" { // a CLI with no lock has none to check: it is contained
		a.state, a.verdict = armChecked, brain.Verdict{OK: true}
		return a, true
	}
	if !haveID {
		id.exe, id.version, id.err = tc.Identity(ctx)
		if ctx.Err() == nil {
			g.mu.Lock()
			g.ids[name] = id
			g.mu.Unlock()
		}
	}
	if id.err != nil { // the CLI is down or not found: its own calls say so
		a.state = armUnverified
		return a, true
	}
	a.exe, a.version = id.exe, id.version
	if v, cached := s.cache().Lookup(a.exe, g.cacheModel(name, a.model), a.version, tc.Lock()); cached {
		a.state, a.verdict = armChecked, v
		g.set(a.key(), gateEntry{armChecked, v})
	}
	return a, true
}

func (s *Set) cache() brain.ToolCache {
	if s.opt.StateDir == "" {
		return brain.ToolCache{}
	}
	return brain.ToolCache{Path: filepath.Join(s.opt.StateDir, ToolCheckName)}
}
