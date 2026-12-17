//go:build live

package main

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/bmaltais/omabrain/internal/act"
	"github.com/bmaltais/omabrain/internal/brain"
)

// TestLiveHello runs the whole path with the real claude CLI: one request,
// real files in a temp folder. It costs a few calls. Run it on demand:
//
//	go test -tags live ./cmd/omabrain -run Live -v
func TestLiveHello(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	dir := t.TempDir()
	var out, errw bytes.Buffer
	code := run(ctx, []string{"-p", "create hello.txt containing hi, then show its contents with cat", "--model", "haiku", "--effort", "low"},
		&out, &errw, dir, deps{newBrain: func() (act.Brain, error) { return brain.NewAgentCLI("claude") }})
	t.Logf("stdout:\n%s\nstderr:\n%s", out.String(), errw.String())
	if code != 0 {
		t.Fatalf("exit code %d", code)
	}
	data, err := os.ReadFile(filepath.Join(dir, "hello.txt"))
	if err != nil || !strings.Contains(string(data), "hi") {
		t.Errorf("hello.txt = %q, %v", data, err)
	}
	if !strings.Contains(out.String(), "cat hello.txt") {
		t.Errorf("the output does not show the cat: %q", out.String())
	}
}
