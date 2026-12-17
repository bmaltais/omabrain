//go:build live

package discover

import (
	"context"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/bmaltais/omabrain/internal/brain"
)

// TestLiveDiscoverAndAsk finds this machine's Omarchy brains, and makes one
// real call to a qwen3.8 model of a paired machine at effort low. Run with
//
//	go test -tags live ./internal/discover -run Live -v
//
// It prints brain names only, never a key.
func TestLiveDiscoverAndAsk(t *testing.T) {
	home, err := os.UserHomeDir()
	if err != nil {
		t.Fatal(err)
	}
	found := Discover(DefaultEnv(home))
	for _, s := range found.Brains {
		t.Logf("found %s (%s, %s, local=%v, vision=%v, efforts=%v, ctx=%d)", s.Name, s.Kind, s.Source, s.Local, s.Vision(), s.Efforts, s.Context)
	}
	for _, p := range found.Problems {
		t.Logf("problem: %s", p)
	}
	for p, h := range found.Headroom {
		t.Logf("headroom %s: %.2f%% of %.0f%% (%s), resets %s", p, h.Percent, h.Threshold, h.Label, h.ResetsAt.Format(time.RFC3339))
	}
	var pick *brain.Spec
	for i, s := range found.Brains {
		if s.Kind == "openai" && !strings.HasPrefix(s.Name, "omarchy-") && strings.Contains(s.Name, "qwen3.8") {
			pick = &found.Brains[i]
			break
		}
	}
	if pick == nil {
		t.Fatal("no qwen3.8 text model of a paired machine was found")
	}
	pick.Timeout = 120 * time.Second
	b, err := brain.New(*pick)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	start := time.Now()
	reply, err := b.Ask(ctx, brain.Request{System: "Answer in one short sentence.", Messages: []brain.Message{{Role: brain.User, Text: "What is 17 times 23?"}}, Effort: "low"})
	if err != nil {
		t.Fatalf("%s: %v", pick.Name, err)
	}
	t.Logf("%s answered in %s: model=%s effort=%q tokens=%d/%d text=%q", pick.Name, time.Since(start).Round(time.Millisecond), reply.Model, reply.Effort, reply.TokensIn, reply.TokensOut, reply.Text)
	if strings.TrimSpace(reply.Text) == "" {
		t.Error("empty answer")
	}
}
