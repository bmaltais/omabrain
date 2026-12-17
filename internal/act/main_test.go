package act

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// warmGoCache is the Go build cache that the tests of go in a sandbox borrow.
var warmGoCache string

// TestMain gives the tests a cache folder of their own: a confined run keeps
// its Go build cache in $XDG_CACHE_HOME/omabrain, and no test may make one in
// the real cache folder of whoever runs them.
func TestMain(m *testing.M) {
	// What `go test` itself uses, found before XDG_CACHE_HOME moves: the test of
	// a Go build in the sandbox runs on it, warm, and not on a cold cache of
	// its own (a cold one costs seconds; docs/safety.md has the number).
	if out, err := exec.Command("go", "env", "GOCACHE").Output(); err == nil {
		warmGoCache = strings.TrimSpace(string(out))
		os.Setenv("GOCACHE", warmGoCache)
	}
	// In the package folder, not under /tmp, which a sandbox hides: some tests
	// count what /tmp holds.
	dir, err := os.MkdirTemp(".", "cache-")
	if err != nil {
		panic(err)
	}
	if dir, err = filepath.Abs(dir); err != nil {
		panic(err)
	}
	os.Setenv("XDG_CACHE_HOME", dir)
	code := m.Run()
	os.RemoveAll(dir)
	os.Exit(code)
}
