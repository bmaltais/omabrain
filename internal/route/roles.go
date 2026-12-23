package route

import (
	"fmt"
	"maps"
	"slices"
	"sort"
	"strings"

	"github.com/BurntSushi/toml"

	"github.com/bmaltais/omabrain/internal/modelfact"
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
// fallback = ["copilot", "grok"] is the ordered list of brains that take a
// turn when the role's brain fails or cannot serve, and no others. Without the
// key the router scores the brains that are left; with the key, a spent list
// fails the turn. It needs a brain. A name that is not a brain is not an error
// here either (the caller warns); a list that is not an array of non-empty
// strings is.
//
// effort is the effort for every brain. effort_by_brain sets one for a brain
// by its name, in place of effort ("-" says that brain takes none: its own
// default). A name that is not a brain is not an error here: brains come and
// go with discovery.
//
// An effort that is not on the scale ("none" to "max", docs/data-model.md) is
// an error that names the key, for effort and for each effort_by_brain entry:
// a typo must not reach a server as a request for an unknown effort.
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
		// Fallback is the array fallback, checked below.
		Fallback any `toml:"fallback"`
	}
	md, err := toml.Decode(string(data), &raw)
	if err != nil {
		return nil, fmt.Errorf("roles: %w", err)
	}
	delete(raw, ArmsTable) // read by ParseArms, not a role
	for _, k := range md.Undecoded() {
		if k[0] == ArmsTable || len(k) > 2 && k[1] == "effort_by_brain" {
			continue // the tables' entries are read below, and by ParseArms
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
		if err := checkEffort(name, "effort", p.Effort); err != nil {
			return nil, err
		}
		if r.EffortBy != nil {
			table, ok := r.EffortBy.(map[string]any)
			if !ok {
				return nil, fmt.Errorf("roles: role %q: effort_by_brain must be a table of brain name to effort", name)
			}
			p.EffortBy = make(map[string]string, len(table))
			for _, bn := range slices.Sorted(maps.Keys(table)) { // a stable error
				e, ok := table[bn].(string)
				if !ok {
					return nil, fmt.Errorf("roles: role %q: the effort of brain %q must be a string", name, bn)
				}
				p.EffortBy[bn] = unpinned(e)
				if err := checkEffort(name, fmt.Sprintf("effort_by_brain.%q", bn), p.EffortBy[bn]); err != nil {
					return nil, err
				}
			}
		}
		if r.Fallback != nil {
			list, ok := r.Fallback.([]any)
			if !ok {
				return nil, fmt.Errorf("roles: role %q: fallback must be an array of brain names", name)
			}
			p.Fallback = make([]string, 0, len(list))
			for _, v := range list {
				bn, ok := v.(string)
				if !ok || bn == "" {
					return nil, fmt.Errorf("roles: role %q: fallback must be an array of brain names (strings)", name)
				}
				p.Fallback = append(p.Fallback, bn)
			}
			if p.Brain == "" {
				return nil, fmt.Errorf("roles: role %q has a fallback list but no brain", name)
			}
		}
		if p.Model != "" && p.Brain == "" {
			return nil, fmt.Errorf("roles: role %q pins a model but no brain", name)
		}
		roles[name] = p
	}
	return roles, nil
}

// ArmsTable is the name of the table of roles.toml that lists each brain's
// models, so it is not a role's name.
const ArmsTable = "arms"

// ParseArms reads the table [arms] of roles.toml: for a brain's name, the
// models the router chooses among (docs/routing.md, "Arms"). A brain with no
// entry has the built-in list, if any (blend). A name that is not a brain, or
// a model it does not list, is not an error here: brains and models come and
// go with discovery. A value that is not an array of non-empty strings is.
//
//	[arms]
//	claude = ["sonnet", "opus"]
func ParseArms(data []byte) (map[string][]string, error) {
	var doc map[string]any
	if _, err := toml.Decode(string(data), &doc); err != nil {
		return nil, fmt.Errorf("roles: %w", err)
	}
	var out map[string][]string
	table, ok := doc[ArmsTable]
	if !ok {
		return nil, nil
	}
	m, ok := table.(map[string]any)
	if !ok {
		return nil, fmt.Errorf("roles: %s must be a table of brain name to an array of models", ArmsTable)
	}
	out = make(map[string][]string, len(m))
	for _, bn := range slices.Sorted(maps.Keys(m)) { // a stable error
		list, ok := m[bn].([]any)
		if !ok {
			return nil, fmt.Errorf("roles: %s.%q must be an array of models (strings)", ArmsTable, bn)
		}
		models := make([]string, 0, len(list))
		for _, v := range list {
			model, ok := v.(string)
			if !ok || model == "" {
				return nil, fmt.Errorf("roles: %s.%q must be an array of models (strings)", ArmsTable, bn)
			}
			models = append(models, model)
		}
		out[bn] = models
	}
	return out, nil
}

// checkEffort refuses an effort that is not on the scale. "" is unpinned.
func checkEffort(role, key, effort string) error {
	if effort == "" || slices.Contains(modelfact.Efforts, effort) {
		return nil
	}
	return fmt.Errorf("roles: roles.toml, role %q, key %s: unknown effort %q (want one of %s, or \"-\")",
		role, key, effort, strings.Join(modelfact.Efforts, ", "))
}

func unpinned(s string) string {
	if s == "-" {
		return ""
	}
	return s
}
