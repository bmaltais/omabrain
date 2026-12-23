// Package modelfact holds the plain facts about models that the pure parts of
// omabrain need and that must not cost them the model transports: the one
// ordered effort scale and how a pin maps onto what a brain accepts, the
// estimate of a text's size in tokens, and the hint for a retired brain name.
// They lived in internal/brain, which runs commands and talks HTTP; the router
// and the layers use only these facts, so they sit here, in tier 0, and import
// nothing but the standard library (docs/architecture.md).
package modelfact

import "fmt"

// Efforts is the one ordered effort scale of docs/data-model.md.
var Efforts = []string{"none", "minimal", "low", "medium", "high", "xhigh", "max"}

func effortRank(e string) int {
	for i, name := range Efforts {
		if name == e {
			return i
		}
	}
	return -1
}

// MapEffort maps a requested effort to the highest accepted effort at or
// below it, so a pin never costs more thinking than asked ("high" on a brain
// that takes low and xhigh is low). When no accepted effort is that low, it
// uses the lowest accepted effort. An empty request asks for the CLI's own
// default and maps to "". A brain that lists no efforts takes none, and maps
// to "".
func MapEffort(accepted []string, want string) (string, error) {
	if want == "" {
		return "", nil
	}
	wantRank := effortRank(want)
	if wantRank < 0 {
		return "", fmt.Errorf("unknown effort %q (want one of %v)", want, Efforts)
	}
	best, bestRank, bottom, bottomRank := "", -1, "", len(Efforts)
	for _, a := range accepted {
		r := effortRank(a)
		if r < 0 {
			continue
		}
		if r < bottomRank {
			bottom, bottomRank = a, r
		}
		if r <= wantRank && r > bestRank {
			best, bestRank = a, r
		}
	}
	if best != "" {
		return best, nil
	}
	return bottom, nil
}

// EstimateTokens is the size of text in tokens: bytes divided by four, rounded
// up. It is the one estimate omabrain uses (`/context`, the loop's pruning).
func EstimateTokens(text string) int { return (len(text) + 3) / 4 }

// retiredProfiles are the tools-off protocol profiles removed with issue #106,
// each with the native profile that replaces it. A name here is not mapped: the
// native brain has its tools on, which the person never chose for the old name.
var retiredProfiles = map[string]string{"claude": "claude-native", "grok": "grok-native"}

// RetiredHint is a sentence for an error about a brain, role pin or profile
// named name when name is a removed protocol arm, with what to write instead
// (docs/brains.md, "Removed: the claude and grok protocol arms"); "" otherwise.
func RetiredHint(name string) string {
	native, ok := retiredProfiles[name]
	if !ok {
		return ""
	}
	return fmt.Sprintf("%q, the arm that ran with its tools off, was removed: write %q, whose CLI runs its own tools, approved and shown by omabrain", name, native)
}
