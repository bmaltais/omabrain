package route

import (
	"fmt"
	"sort"

	"github.com/BurntSushi/toml"
)

// ParseRoles reads roles.toml: one table for each role, with the keys brain,
// model, effort, and the sub-table effort_by_brain. A key left out, or set to
// "-", is unpinned.
//
//	[build]
//	brain = "claude"
//	model = "sonnet"
//	effort = "high"
//
//	[build.effort_by_brain]
//	gx10-qwen = "low"
//
//	[chat]
//	brain = "-"
//	effort = "low"
//
// effort is the effort for every brain. effort_by_brain sets one for a brain
// by its name, in place of effort ("-" says that brain takes none: its own
// default). A name that is not a brain is not an error here: brains come and
// go with discovery.
//
// A model needs its brain: a model name means nothing to another brain, so a
// role with a model and no brain is an error. An unknown key is an error. The
// caller reads the file (a missing file is no pins); ParseRoles does no I/O.
func ParseRoles(data []byte) (map[string]Pin, error) {
	var raw map[string]struct {
		Brain  string `toml:"brain"`
		Model  string `toml:"model"`
		Effort string `toml:"effort"`
		// EffortBy is the table effort_by_brain.
		EffortBy any `toml:"effort_by_brain"`
	}
	md, err := toml.Decode(string(data), &raw)
	if err != nil {
		return nil, fmt.Errorf("roles: %w", err)
	}
	for _, k := range md.Undecoded() {
		if len(k) > 2 && k[1] == "effort_by_brain" {
			continue // the table's entries are read below
		}
		return nil, fmt.Errorf("roles: unknown key %q", k.String())
	}
	roles := make(map[string]Pin, len(raw))
	names := make([]string, 0, len(raw))
	for name := range raw {
		names = append(names, name)
	}
	sort.Strings(names) // a stable error when two roles are wrong
	for _, name := range names {
		r := raw[name]
		p := Pin{Brain: unpinned(r.Brain), Model: unpinned(r.Model), Effort: unpinned(r.Effort)}
		if r.EffortBy != nil {
			table, ok := r.EffortBy.(map[string]any)
			if !ok {
				return nil, fmt.Errorf("roles: role %q: effort_by_brain must be a table of brain name to effort", name)
			}
			p.EffortBy = make(map[string]string, len(table))
			for brain, v := range table {
				e, ok := v.(string)
				if !ok {
					return nil, fmt.Errorf("roles: role %q: the effort of brain %q must be a string", name, brain)
				}
				p.EffortBy[brain] = unpinned(e)
			}
		}
		if p.Model != "" && p.Brain == "" {
			return nil, fmt.Errorf("roles: role %q pins a model but no brain", name)
		}
		roles[name] = p
	}
	return roles, nil
}

func unpinned(s string) string {
	if s == "-" {
		return ""
	}
	return s
}
