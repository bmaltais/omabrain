package replay

import (
	"slices"

	"github.com/bmaltais/omabrain/internal/route"
)

// Policy is a router: it picks the brain of one turn from what the log held
// before it. route.Pick (router v2) is one, and route.PickV1 is another.
type Policy func(route.Input) (route.Choice, error)

// Policies are the policies `omabrain replay --policy` knows.
var Policies = map[string]Policy{
	"v1":     route.PickV1,
	"v2":     route.Pick,
	"greedy": Greedy,
	"mean":   route.PickMean,
}

// PolicyNames lists the keys of Policies, in order.
func PolicyNames() []string {
	names := make([]string, 0, len(Policies))
	for n := range Policies {
		names = append(names, n)
	}
	slices.Sort(names)
	return names
}

// DefaultPolicy is the router the terminal runs.
const DefaultPolicy = "v2"

// Greedy is route.PickV1 with exploration off: the random int never lands on an
// exploring turn. The replay also uses it to tell an exploring try of the log
// from a best-scoring one.
func Greedy(in route.Input) (route.Choice, error) {
	in.Rand = 1 // 1 % route.ExploreEvery != 0
	return route.PickV1(in)
}
