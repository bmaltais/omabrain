package discover

import "github.com/bmaltais/omabrain/internal/brain"

// Found is everything discovery learned.
type Found struct {
	Brains   []brain.Spec
	Headroom map[string]Headroom // by provider
	Unpaired []Unpaired          // text models a paired machine shares that no pairing connects
	Problems []string            // a source that could not be read or parsed; names only, no content
}

// Merge returns the declared brains, then each found brain whose name no
// declared brain has: a declared brain wins over a found one of the same name.
func Merge(declared, found []brain.Spec) []brain.Spec {
	taken := map[string]bool{}
	out := make([]brain.Spec, 0, len(declared)+len(found))
	for _, s := range declared {
		taken[s.Name] = true
		out = append(out, s)
	}
	for _, s := range found {
		if !taken[s.Name] {
			taken[s.Name] = true
			out = append(out, s)
		}
	}
	return out
}
