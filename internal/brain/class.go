package brain

import (
	"fmt"
	"slices"
	"strings"
)

// The size classes of a model (docs/routing.md, "Classes"): a rung of the
// ladder, by what the model can do, set in the catalog next to its price.
const (
	ClassSmall  = "small"
	ClassMedium = "medium"
	ClassLarge  = "large"
	ClassTop    = "top"
)

// Classes is the ladder, from the smallest rung up.
var Classes = []string{ClassSmall, ClassMedium, ClassLarge, ClassTop}

// SelectorLocal is the selector for every arm of a local brain, whatever its
// class. Local is a flag of the brain (Spec.Local), not a rung of the ladder.
const SelectorLocal = "local"

// LocalTable is the catalog table that gives a class to a model of any local
// brain with no entry of its own: a local brain's name is its host's, so the
// model is what the class belongs to.
const LocalTable = SelectorLocal

// IsClass says whether name is a rung of the ladder.
func IsClass(name string) bool { return slices.Contains(Classes, name) }

// IsSelector says whether name selects a set of arms by what they are (a class
// or "local") rather than by the model's own name.
func IsSelector(name string) bool { return IsClass(name) || name == SelectorLocal }

// Arm is one brain on one model: the unit a selector resolves to.
type Arm struct{ Brain, Model string }

// Arms lists the arms of spec: its default model and each model it lists. A
// brain that names no model has one arm, with the model "".
func (s Spec) Arms() []Arm {
	var out []Arm
	for _, m := range append([]string{s.Model}, s.Models...) {
		if a := (Arm{s.Name, m}); !slices.Contains(out, a) {
			out = append(out, a)
		}
	}
	return out
}

// Class is the class the catalog gives the model of spec ("" is the brain's
// default model): its entry for the brain, else, for a local brain, the entry
// of that model in the local table. False when it has none.
func (c Catalog) Class(spec Spec, model string) (string, bool) {
	if model == "" {
		model = spec.Model
	}
	if v, ok := c.classes[spec.Name][model]; ok {
		return v, true
	}
	if spec.Local {
		v, ok := c.classes[LocalTable][model]
		return v, ok
	}
	return "", false
}

// Resolve is the set of arms a selector names among specs: "local" is every
// arm of a local brain; a class is every arm the catalog gives that class;
// any other name is a model, with every brain that lists it. The set may be
// empty. It is pure: the caller says what an empty set means (SelectorsOf
// names what exists).
func (c Catalog) Resolve(selector string, specs []Spec) []Arm {
	var out []Arm
	for _, s := range specs {
		for _, a := range s.Arms() {
			var in bool
			switch {
			case selector == SelectorLocal:
				in = s.Local
			case IsClass(selector):
				class, ok := c.Class(s, a.Model)
				in = ok && class == selector
			default:
				in = a.Model == selector && a.Model != ""
			}
			if in {
				out = append(out, a)
			}
		}
	}
	return out
}

// SelectorsOf are the selectors that name at least one arm of specs: the
// classes of the ladder in its order, then "local".
func (c Catalog) SelectorsOf(specs []Spec) []string {
	var out []string
	for _, class := range Classes {
		if len(c.Resolve(class, specs)) > 0 {
			out = append(out, class)
		}
	}
	if len(c.Resolve(SelectorLocal, specs)) > 0 {
		out = append(out, SelectorLocal)
	}
	return out
}

// NoArmsError says that selector names no arm, and which selectors do.
func (c Catalog) NoArmsError(selector string, specs []Spec) error {
	have := c.SelectorsOf(specs)
	if len(have) == 0 {
		return fmt.Errorf("%q selects no arm: no model of a brain has a class (set class in catalog.toml)", selector)
	}
	return fmt.Errorf("%q selects no arm (classes that exist: %s)", selector, strings.Join(have, ", "))
}
