package brain

import (
	"fmt"
	"slices"

	"github.com/bmaltais/omabrain/internal/modelfact"
)

// EffortDropped is the effort a Reply reports when the server refused the one
// that was asked, and the call ran without it (docs/brains.md).
const EffortDropped = "-"

// ResolveEffort maps a requested effort for a brain that sends it as a plain
// parameter (openai, command). A brain that lists efforts gets modelfact.MapEffort. A
// brain that lists none takes the effort as asked: the server decides, and an
// openai server that refuses it is asked again without it.
func ResolveEffort(accepted []string, want string) (string, error) {
	if len(accepted) > 0 || want == "" {
		return modelfact.MapEffort(accepted, want)
	}
	if !slices.Contains(modelfact.Efforts, want) {
		return "", fmt.Errorf("unknown effort %q (want one of %v)", want, modelfact.Efforts)
	}
	return want, nil
}
