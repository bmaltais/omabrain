package main

import (
	"fmt"
	"os"
	"os/exec"
	"strings"
	"testing"
)

// TestMain gives the whole test process the environment the tests used to set
// one by one: a home of its own, and none of the variables that point git at
// another repository. It is set once, so tests need no t.Setenv and can run in
// parallel. The Go caches stay the owner's (GOCACHE and GOMODCACHE are pinned
// before HOME changes), so a test that runs go starts warm, as it did before.
func TestMain(m *testing.M) {
	home, err := os.MkdirTemp("", "bench-test-home-")
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	if out, err := exec.Command("go", "env", "GOCACHE", "GOMODCACHE").Output(); err == nil {
		if l := strings.Split(strings.TrimSpace(string(out)), "\n"); len(l) == 2 {
			os.Setenv("GOCACHE", l[0])
			os.Setenv("GOMODCACHE", l[1])
		}
	}
	for _, kv := range os.Environ() {
		if k, _, _ := strings.Cut(kv, "="); strings.HasPrefix(k, "GIT_") {
			os.Unsetenv(k)
		}
	}
	os.Setenv("HOME", home)
	for _, k := range []string{"XDG_CONFIG_HOME", "XDG_STATE_HOME", "XDG_DATA_HOME"} {
		os.Unsetenv(k)
	}
	code := m.Run()
	os.RemoveAll(home)
	os.Exit(code)
}
