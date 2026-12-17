package route

import (
	"fmt"
	"slices"
	"sort"

	"github.com/BurntSushi/toml"

	"github.com/bmaltais/omabrain/internal/brain"
)

// ParseRoles reads roles.toml: one table for each role, with the keys brain,
// model, and effort. A key left out, or set to "-", is unpinned.
//
//	[build]
//	brain = "claude"
//	model = "sonnet"
//	effort = "high"
//
//	[chat]
//	brain = "-"
//	effort = "low"
//
// A model needs its brain: a model name means nothing to another brain, so a
// role with a model and no brain is an error. An unknown key is an error, and
// so is an effort that is not on the scale: every brain would fail on it. The
// caller reads the file (a missing file is no pins); ParseRoles does no I/O.
func ParseRoles(data []byte) (map[string]Pin, error) {
	var raw map[string]struct {
		Brain  string `toml:"brain"`
		Model  string `toml:"model"`
		Effort string `toml:"effort"`
	}
	md, err := toml.Decode(string(data), &raw)
	if err != nil {
		return nil, fmt.Errorf("roles: %w", err)
	}
	if un := md.Undecoded(); len(un) > 0 {
		return nil, fmt.Errorf("roles: unknown key %q", un[0].String())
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
		if p.Model != "" && p.Brain == "" {
			return nil, fmt.Errorf("roles: role %q pins a model but no brain", name)
		}
		if p.Effort != "" && !slices.Contains(brain.Efforts, p.Effort) {
			return nil, fmt.Errorf("roles: role %q has the unknown effort %q (want one of %v)", name, p.Effort, brain.Efforts)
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
