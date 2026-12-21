package blend

import (
	"slices"

	"github.com/bmaltais/omabrain/internal/brain"
	"github.com/bmaltais/omabrain/internal/route"
)

// DefaultArms are the models the router chooses among for a brain that
// roles.toml ([arms]) does not list, by the brain's name (docs/routing.md,
// "Arms"). A brain that is not here has one arm, its default model.
var DefaultArms = map[string][]string{
	"claude-native": {"sonnet", "opus", "haiku"},
	"copilot":       {"gpt-6-luna", "gpt-5.3-codex", "claude-sonnet-5.5"},
	"grok-native":   {"grok-4.7"},
}

// candidate is the router's view of a brain: its arms are the models of its
// list (roles.toml, else DefaultArms) that the brain says it has (discovery
// may not have found one). A brain left with no list, or with its default
// model alone, has one arm that runs on its own default, as a brain did before
// arms.
func (sn *snapshot) candidate(spec brain.Spec) route.Candidate {
	c := route.Candidate{Name: spec.Name, Does: spec.Does, Model: defaultModel(spec, sn.brains[spec.Name]), Effort: spec.Effort, Local: spec.Local}
	list, ok := sn.arms[spec.Name]
	if !ok {
		list = DefaultArms[spec.Name]
	}
	var models []string
	for _, m := range list {
		if has(spec, m) && !slices.Contains(models, m) {
			models = append(models, m)
		}
	}
	if len(models) > 1 || len(models) == 1 && models[0] != c.Model {
		c.Models = models
	}
	c.Prices = sn.prices(spec, c)
	return c
}

// routerArms are the arms of spec the router draws from (candidate's models),
// the set a class is checked against: a model the brain lists but roles.toml
// ([arms]) leaves out is no arm, so a class only it has selects nothing.
func (sn *snapshot) routerArms(spec brain.Spec) []brain.Arm {
	var out []brain.Arm
	for _, m := range armModels(sn.candidate(spec)) {
		out = append(out, brain.Arm{Brain: spec.Name, Model: m})
	}
	return out
}

// prices is the catalog's price of each arm of c, by the arm's model ("" for
// the brain's default model); an arm the catalog does not price is left out.
func (sn *snapshot) prices(spec brain.Spec, c route.Candidate) map[string]float64 {
	out := map[string]float64{}
	for _, a := range c.Arms() {
		model := a.Model
		if model == "" {
			model = c.Model
		}
		if p, ok := sn.catalog.Price(spec, model); ok {
			out[a.Model] = p.Dollars
		}
	}
	return out
}

// priceText is the price of a turn as the screens show it: the catalog's price
// of a call times rounds, the rounds a turn is expected to take (the log's
// costs are of a turn). "-" when unknown, "free", or dollars, with a "~" in
// front of an estimate (the catalog's own word for a price no source states).
func priceText(p brain.Price, known bool, rounds float64) string {
	switch {
	case !known:
		return "-"
	case p.Source == "estimate":
		return "~" + brain.Dollars(p.Dollars*rounds)
	}
	return brain.Dollars(p.Dollars * rounds)
}

// defaultModel is the model a call that names none runs on: the brain's own,
// else the profile's for an agent CLI.
func defaultModel(spec brain.Spec, b brain.Brain) string {
	if tc, ok := brain.As[brain.ToolChecker](b); ok {
		return tc.Model(spec.Model)
	}
	return spec.Model
}
