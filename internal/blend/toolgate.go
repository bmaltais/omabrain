package blend

import (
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
// of each agent CLI that was checked in this process. A refresh makes a new
// gate, so a CLI that was updated is looked at again.
type toolGate struct {
	mu       sync.Mutex
	verdicts map[string]gateEntry
}

type gateEntry struct {
	label   string // the CLI and its version, for a message
	verdict brain.Verdict
}

func newToolGate() *toolGate { return &toolGate{verdicts: map[string]gateEntry{}} }

// off returns why a brain is out of routing, or "" when it is not.
func (g *toolGate) off(name string) string {
	g.mu.Lock()
	defer g.mu.Unlock()
	if e, ok := g.verdicts[name]; ok && !e.verdict.OK {
		return e.verdict.Reason
	}
	return ""
}

// list names the brains that are out, each with its reason, for an error.
func (g *toolGate) list() string {
	g.mu.Lock()
	defer g.mu.Unlock()
	var out []string
	for _, e := range g.verdicts {
		if !e.verdict.OK {
			out = append(out, fmt.Sprintf("%s (%s)", e.label, e.verdict.Reason))
		}
	}
	sort.Strings(out)
	return strings.Join(out, ", ")
}

// checkTools makes sure a brain's tools are off before its first use
// (docs/brains.md, "Why the tools stay off"). Only a brain that can be checked
// (an agent CLI) is. The verdict comes from the cache when the CLI's path and
// version are the ones it was made for, else from the check itself, and is
// kept in the cache. It reports whether the brain may be used. A check that
// cannot run (the CLI is down, signed out, or the question was cancelled) is
// no verdict: the brain stays in, and its own calls say what is wrong. say, when
// set, hears what the person should know.
func (s *Set) checkTools(ctx context.Context, snap *snapshot, name string, say func(string)) bool {
	tc, ok := brain.As[brain.ToolChecker](snap.brains[name])
	if !ok {
		return true
	}
	g := snap.tools
	g.mu.Lock()
	e, known := g.verdicts[name]
	g.mu.Unlock()
	if known {
		return e.verdict.OK
	}
	exe, version, err := tc.Identity(ctx)
	if err != nil {
		return true
	}
	label := fmt.Sprintf("%s %s", name, version)
	cache := brain.ToolCache{}
	if s.opt.StateDir != "" {
		cache.Path = filepath.Join(s.opt.StateDir, ToolCheckName)
	}
	v, cached := cache.Lookup(exe, version, tc.Lock())
	if !cached {
		if say != nil {
			say(fmt.Sprintf("checking that the tools of %s are off (once for each version)...", label))
		}
		if v, err = tc.ProbeTools(ctx); err != nil {
			return true
		}
		if err := cache.Store(exe, version, tc.Lock(), v, s.opt.Now()); err != nil && say != nil {
			say("tool check cache: " + err.Error())
		}
	}
	g.mu.Lock()
	g.verdicts[name] = gateEntry{label, v}
	g.mu.Unlock()
	if !v.OK && say != nil {
		say(fmt.Sprintf("%s left out: its tools are not off (%s)", label, v.Reason))
	}
	return v.OK
}
