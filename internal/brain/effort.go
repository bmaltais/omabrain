package brain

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

// MapEffort maps a requested effort to the lowest accepted effort at or
// above it, or to the highest accepted effort when none is high enough. An
// empty request asks for the CLI's own default and maps to "". A brain that
// lists no efforts takes none, and maps to "".
func MapEffort(accepted []string, want string) (string, error) {
	if want == "" {
		return "", nil
	}
	wantRank := effortRank(want)
	if wantRank < 0 {
		return "", fmt.Errorf("unknown effort %q (want one of %v)", want, Efforts)
	}
	best, bestRank, top, topRank := "", -1, "", -1
	for _, a := range accepted {
		r := effortRank(a)
		if r < 0 {
			continue
		}
		if r > topRank {
			top, topRank = a, r
		}
		if r >= wantRank && (best == "" || r < bestRank) {
			best, bestRank = a, r
		}
	}
	if best != "" {
		return best, nil
	}
	return top, nil
}
