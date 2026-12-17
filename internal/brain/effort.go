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

// EffortDropped is the effort a Reply reports when the server refused the one
// that was asked, and the call ran without it (docs/brains.md).
const EffortDropped = "-"

// ResolveEffort maps a requested effort for a brain that sends it as a plain
// parameter (openai, command). A brain that lists efforts gets MapEffort. A
// brain that lists none takes the effort as asked: the server decides, and an
// openai server that refuses it is asked again without it.
func ResolveEffort(accepted []string, want string) (string, error) {
	if len(accepted) > 0 || want == "" {
		return MapEffort(accepted, want)
	}
	if effortRank(want) < 0 {
		return "", fmt.Errorf("unknown effort %q (want one of %v)", want, Efforts)
	}
	return want, nil
}
