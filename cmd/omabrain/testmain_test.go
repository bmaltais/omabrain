package main

import (
	"os"
	"testing"
)

// TestMain gives the tests a cache folder of their own: a confined run keeps
// its Go build cache in $XDG_CACHE_HOME/omabrain, and no test may make one in
// the real cache folder of whoever runs them.
func TestMain(m *testing.M) {
	dir, err := os.MkdirTemp("", "omabrain-cmd-test-")
	if err != nil {
		panic(err)
	}
	os.Setenv("XDG_CACHE_HOME", dir)
	os.Unsetenv("OBSIDIAN_VAULT_PATH") // the person's vault manual is no part of a test's system text
	code := m.Run()
	os.RemoveAll(dir)
	os.Exit(code)
}
