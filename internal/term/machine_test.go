package term

import (
	"context"

	"github.com/bmaltais/omabrain/internal/environ"
)

// fakeMachine is the machine a turn test runs on: fixed values, so that a test
// never reads the real OS, clock or repository (docs/testing.md).
func fakeMachine(context.Context, string) environ.Source {
	return environ.Source{GOOS: "linux"}
}
