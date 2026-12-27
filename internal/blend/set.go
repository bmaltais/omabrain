// Package blend joins the parts of omabrain into one agent: the brains found
// and declared, the router, the outcome log and the loop's chooser. A Set holds
// the brains of a session; Set.NewTurn gives the loop a chooser that routes,
// falls back and logs (docs/routing.md).
package blend

import (
	"cmp"
	"context"
	"fmt"
	"maps"
	"math/rand/v2"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"sync"
	"time"

	"github.com/bmaltais/omabrain/internal/brain"
	"github.com/bmaltais/omabrain/internal/discover"
	"github.com/bmaltais/omabrain/internal/hook"
	"github.com/bmaltais/omabrain/internal/modelfact"
	"github.com/bmaltais/omabrain/internal/route"
)

// Options is where a Set reads and writes. The functions are fields so that a
// test can replace them; a nil one means the real thing.
type Options struct {
	ConfigDir string // $XDG_CONFIG_HOME/omabrain: brains.toml and roles.toml
	StateDir  string // $XDG_STATE_HOME/omabrain: outcomes.jsonl; "" keeps no log
	Home      string // the home folder, for a "~/" path in a request
	// RatingsPath is the bench results file that /model shows ratings from;
	// "" or a file that is not there shows none.
	RatingsPath string
	// HookSettings is the Claude Code settings file whose PreToolUse hooks
	// guard every turn's tool calls (docs/safety.md, "Hooks"); "" for none. A
	// test must not name the person's.
	HookSettings string
	Discover     func() discover.Found
	NewBrain     func(brain.Spec) (brain.Brain, error) // nil means brain.New
	Now          func() time.Time                      // nil means time.Now
	Rand         func() int                            // nil means a random int
	// Window, when above 0, is the context window in tokens of every brain,
	// in place of its own. It is for tests of the loop's pruning, which would
	// need a hundred thousand tokens of reading to reach the real one.
	Window int
	// Oneshot is a process that runs one request (-p): an arm with no verdict
	// is left out of the pick and not checked in the background, which the
	// process would end before it finished.
	Oneshot bool
}

// WindowEnv names the variable that sets Options.Window from DefaultOptions.
// It exists to prove the pruning on a real brain with a small folder; set it
// in no other case.
const WindowEnv = "OMABRAIN_TEST_WINDOW"

// DefaultOptions is this machine: the XDG folders of getenv and home, and
// Omarchy's own files for discovery.
func DefaultOptions(getenv func(string) string, home string) Options {
	env := discover.DefaultEnv(home)
	window, _ := strconv.Atoi(getenv(WindowEnv)) // not a number: no override
	hooks := ""
	if home != "" { // the user's settings only: a repository's would run its commands unasked
		hooks = filepath.Join(home, ".claude", "settings.json")
	}
	return Options{
		HookSettings: hooks,
		Window:       max(window, 0),
		ConfigDir:    brain.XDGDir(getenv, home, "XDG_CONFIG_HOME", ".config"),
		StateDir:     brain.XDGDir(getenv, home, "XDG_STATE_HOME", filepath.Join(".local", "state")),
		RatingsPath:  cmp.Or(getenv(RatingsEnv), filepath.Join(home, RatingsFile)),
		Discover:     func() discover.Found { return discover.Discover(env) },
		Home:         home,
	}
}

// Set is the brains of a session. It is safe for concurrent use: a turn reads
// a snapshot, and Refresh replaces it.
type Set struct {
	opt   Options
	ready chan struct{} // closed when the first discovery has finished
	// The person's hooks, read once at Start, and what was wrong with them.
	hooks     *hook.Set
	hookWarns []string
	mu        sync.RWMutex
	snap      *snapshot

	// The tools-off checks (probes.go): they outlive a turn, and end with Close.
	life   context.Context
	stop   context.CancelFunc
	wg     sync.WaitGroup
	pm     sync.Mutex // guards probes
	probes prober
}

// snapshot is everything a turn needs, built once and never changed.
type snapshot struct {
	specs    []brain.Spec
	byName   map[string]brain.Spec
	brains   map[string]brain.Brain
	headroom map[string]discover.Headroom
	roles    map[string]route.Pin
	catalog  brain.Catalog       // the price catalog: the built-in one, with the owner's catalog.toml over it
	arms     map[string][]string // roles.toml [arms]: a brain's models to choose among; a brain not in it has DefaultArms
	tools    *toolGate
	config   []string            // brains.toml or roles.toml could not be read: the file's error
	problems []string            // what discovery could not read; names only
	unpaired []discover.Unpaired // text models a paired machine shares that no pairing connects
	warnings []string            // a config line that names a brain that is not there (set once discovery has run)
	found    bool                // discovery has run
}

// Start reads brains.toml and roles.toml now, and starts discovery in the
// background: it can take seconds, and the prompt must not wait for it. A turn
// waits for the first discovery (NewTurn); Names and Report do not.
func Start(opt Options) *Set {
	if opt.Now == nil {
		opt.Now = time.Now
	}
	if opt.Rand == nil {
		opt.Rand = rand.Int
	}
	if opt.NewBrain == nil {
		opt.NewBrain = brain.New
	}
	s := &Set{opt: opt, ready: make(chan struct{})}
	s.life, s.stop = context.WithCancel(context.Background())
	s.hooks, s.hookWarns = hook.Load(opt.HookSettings)
	s.snap = s.build(nil)
	go func() {
		s.Refresh()
		close(s.ready)
	}()
	return s
}

// Refresh reads the two files again and runs discovery again. Turns that
// started before it go on with the snapshot they have.
func (s *Set) Refresh() {
	found := discover.Found{}
	if s.opt.Discover != nil {
		found = s.opt.Discover()
	}
	snap := s.build(&found)
	s.mu.Lock()
	s.snap = snap
	s.mu.Unlock()
}

// Wait blocks until the first discovery has finished, or ctx ends.
func (s *Set) Wait(ctx context.Context) error {
	select {
	case <-s.ready:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

// Ready reports whether the first discovery has finished.
func (s *Set) Ready() bool {
	select {
	case <-s.ready:
		return true
	default:
		return false
	}
}

func (s *Set) current() *snapshot {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.snap
}

// ConfigErrors lists the files of the config folder that could not be read:
// the brains of a bad brains.toml are not used, so the person must be told. It
// also lists the hooks that will not run, and why.
func (s *Set) ConfigErrors() []string {
	return append(slices.Clone(s.hookWarns), s.current().config...)
}

// Keys are the values of the brains' keys that can be read now, for
// act.Secrets. They never leave the process.
func (s *Set) Keys() []string {
	var keys []string
	for _, spec := range s.current().specs {
		if k, err := brain.KeyValue(spec); err == nil && k != "" {
			keys = append(keys, k)
		}
	}
	return keys
}

// Names are the names that `/NAME` and `--brain NAME` pin: each role and each
// brain, sorted.
func (s *Set) Names() []string {
	snap := s.current()
	var names []string
	for r := range snap.roles {
		names = append(names, r)
	}
	for n := range snap.byName {
		if _, role := snap.roles[n]; !role {
			names = append(names, n)
		}
	}

	sort.Strings(names)
	return names
}

// SlashNames are the names `/NAME text` takes: Names, then the selectors (a
// class or "local") that no role or brain has taken.
func (s *Set) SlashNames() []string {
	names := s.Names()
	for _, n := range append([]string{brain.SelectorLocal}, brain.Classes...) {
		if s.IsSelector(n) {
			names = append(names, n)
		}
	}
	return names
}

// Roles are the names of the roles of roles.toml, sorted.
func (s *Set) Roles() []string {
	var names []string
	for r := range s.current().roles {
		names = append(names, r)
	}
	sort.Strings(names)
	return names
}

// Brains are the names of the brains, without the roles, in the order found.
func (s *Set) Brains() []string {
	var names []string
	for _, spec := range s.current().specs {
		names = append(names, spec.Name)
	}
	return names
}

// Holds reports whether a brain still has a process or saved session for the
// terminal session.
func (s *Set) Holds(name, session string) bool {
	return brain.Holds(s.current().brains[name], session)
}

// ReleaseBrain ends one brain's state for a terminal session.
func (s *Set) ReleaseBrain(name, session string) {
	brain.Release(s.current().brains[name], session)
}

// Release ends every brain's state for a terminal session.
func (s *Set) Release(session string) {
	for _, b := range s.current().brains {
		brain.Release(b, session)
	}
}

// build reads the config files and joins them with what discovery found. A nil
// found means discovery has not run.
func (s *Set) build(found *discover.Found) *snapshot {
	snap := &snapshot{byName: map[string]brain.Spec{}, brains: map[string]brain.Brain{},
		headroom: map[string]discover.Headroom{}, roles: map[string]route.Pin{}, tools: newToolGate()}
	var declared, discovered []brain.Spec
	var err error
	if snap.catalog, err = brain.LoadCatalog(catalogPath(s.opt.ConfigDir)); err != nil { // the built-in prices still serve
		snap.config = append(snap.config, err.Error())
	}
	if s.opt.ConfigDir != "" {
		if declared, err = brain.LoadDeclared(filepath.Join(s.opt.ConfigDir, "brains.toml")); err != nil {
			snap.config = append(snap.config, err.Error())
		}
		data, err := os.ReadFile(filepath.Join(s.opt.ConfigDir, "roles.toml"))
		if err == nil {
			if snap.roles, err = route.ParseRoles(data); err != nil {
				snap.config = append(snap.config, err.Error())
				snap.roles = map[string]route.Pin{}
			} else if snap.arms, err = route.ParseArms(data); err != nil {
				snap.config = append(snap.config, err.Error())
			}
		} else if !os.IsNotExist(err) {
			snap.config = append(snap.config, "roles.toml: "+err.Error())
		}
	}
	if found != nil {
		discovered, snap.problems, snap.unpaired, snap.found = found.Brains, found.Problems, found.Unpaired, true
		for k, v := range found.Headroom {
			snap.headroom[k] = v
		}
	}
	for _, spec := range discover.Merge(declared, discovered) {
		b, err := s.opt.NewBrain(spec)
		if err != nil {
			snap.problems = append(snap.problems, err.Error())
			continue
		}
		snap.specs = append(snap.specs, spec)
		snap.byName[spec.Name] = spec
		snap.brains[spec.Name] = b
	}
	if found != nil { // before discovery, a found brain is not known yet
		snap.warnings = fallbackWarnings(snap.roles, snap.byName)
	}
	return snap
}

// catalogPath is the owner's catalog; "" with no config folder, so that a test
// or a run with none never reads another file.
func catalogPath(configDir string) string {
	if configDir == "" {
		return ""
	}
	return filepath.Join(configDir, brain.CatalogFile)
}

// fallbackWarnings names each fallback entry of roles.toml that is not a brain
// now. It is a warning, not an error: brains come and go with discovery, and
// the list skips such a name.
func fallbackWarnings(roles map[string]route.Pin, byName map[string]brain.Spec) []string {
	var out []string
	for _, role := range slices.Sorted(maps.Keys(roles)) {
		if pinned := roles[role].Brain; pinned != "" && modelfact.RetiredHint(pinned) != "" {
			if _, ok := byName[pinned]; !ok {
				out = append(out, fmt.Sprintf("roles.toml: role %q pins brain %q, which is not a brain here%s", role, pinned, retiredNote(pinned)))
			}
		}
		for _, name := range roles[role].Fallback {
			if _, ok := byName[name]; !ok {
				out = append(out, fmt.Sprintf("roles.toml: role %q lists fallback %q, which is not a brain here (it is skipped)%s", role, name, retiredNote(name)))
			}
		}
	}
	return out
}

// Warnings lists what is wrong in the config that does not stop a turn. They
// are known once the first discovery has ended.
func (s *Set) Warnings() []string { return s.current().warnings }

// has reports whether a spec lists model among its own.
func has(s brain.Spec, model string) bool {
	return s.Model == model || slices.Contains(s.Models, model)
}
