package act

import (
	"os"
	"testing"
)

// TestMain lets the test binary stand in for omabrain as the helper of a
// confined run (landlock.go).
func TestMain(m *testing.M) {
	MaybeConfinedExec()
	os.Exit(m.Run())
}
