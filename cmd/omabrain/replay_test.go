package main

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/bmaltais/omabrain/internal/outcome"
)

// writeLog writes n passing claude turns and n failing local ones to a scratch log.
func writeLog(t *testing.T, path string, n int) {
	t.Helper()
	var b bytes.Buffer
	at := time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)
	for i := range 2 * n {
		brain, res := "claude", outcome.OK
		if i%2 == 1 {
			brain, res = "local", outcome.Fail
		}
		at = at.Add(time.Minute)
		line, _ := json.Marshal(outcome.Line{Time: at, Role: "edit", Task: "edit", Brain: brain, Result: res, Turn: "t" + string(rune('a'+i)), Secs: 3, Cost: 0.1})
		b.Write(append(line, '\n'))
	}
	if err := os.WriteFile(path, b.Bytes(), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestReplayReportsTheLogAndLeavesItAlone(t *testing.T) {
	s := newScratch(t, nil)
	path := filepath.Join(s.state, "outcomes.jsonl") // the default log
	writeLog(t, path, 10)
	before, _ := os.ReadFile(path)
	code, out, errw := s.runAt(t.TempDir(), "", "replay")
	if code != 0 {
		t.Fatalf("code=%d stderr=%q", code, errw)
	}
	for _, want := range []string{"policy v2", "20 turns", "claude beats local", "POLICY v2", "BRAIN"} {
		if !strings.Contains(out, want) {
			t.Errorf("output lacks %q:\n%s", want, out)
		}
	}
	if after, _ := os.ReadFile(path); !bytes.Equal(before, after) {
		t.Error("replay changed the log")
	}
}

func TestReplayTakesALogAndAPolicy(t *testing.T) {
	s := newScratch(t, nil)
	other := filepath.Join(t.TempDir(), "other.jsonl")
	writeLog(t, other, 6)
	code, out, errw := s.runAt(t.TempDir(), "", "replay", "--log", other, "--policy", "greedy", "--seed", "3")
	if code != 0 || !strings.Contains(out, "policy greedy") || !strings.Contains(out, "12 turns") {
		t.Errorf("code=%d out=%q stderr=%q", code, out, errw)
	}
}

func TestReplayErrors(t *testing.T) {
	s := newScratch(t, nil)
	for name, tc := range map[string]struct {
		args []string
		code int
		want string
	}{
		"unknown policy": {[]string{"replay", "--policy", "nope"}, 2, `unknown policy "nope"`},
		"no log":         {[]string{"replay"}, 1, "outcomes.jsonl"},
		"a stray word":   {[]string{"replay", "now"}, 2, "only flags"},
		"missing roles":  {[]string{"replay", "--roles", filepath.Join(s.config, "none.toml")}, 1, "none.toml"},
	} {
		code, out, errw := s.runAt(t.TempDir(), "", tc.args...)
		if code != tc.code || !strings.Contains(errw, tc.want) || out != "" {
			t.Errorf("%s: code=%d out=%q stderr=%q", name, code, out, errw)
		}
	}
}

func TestReplayReadsThePinsOfRolesToml(t *testing.T) {
	s := newScratch(t, nil)
	writeLog(t, filepath.Join(s.state, "outcomes.jsonl"), 10)
	if err := os.WriteFile(filepath.Join(s.config, "roles.toml"), []byte("[edit]\nbrain = \"local\"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	_, pinned, _ := s.runAt(t.TempDir(), "", "replay")
	_, free, _ := s.runAt(t.TempDir(), "", "replay", "--no-pins")
	if pinned == free || !strings.Contains(pinned, "matched 10 of 20") {
		t.Errorf("the pin to local should match its 10 turns:\n%s\n---\n%s", pinned, free)
	}
}

func TestReplayShowsAnArmRowWithItsCatalogPrice(t *testing.T) {
	s := newScratch(t, nil)
	path := filepath.Join(s.state, "outcomes.jsonl")
	var b bytes.Buffer
	at := time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)
	for i, model := range []string{"claude-sonnet-5-5", "claude-sonnet-5-5", "claude-opus-5-5", "mystery"} {
		at = at.Add(time.Minute)
		line, _ := json.Marshal(outcome.Line{Time: at, Role: "edit", Task: "edit", Brain: "claude-native", Model: model, Result: outcome.OK, Turn: "t" + string(rune('a'+i)), Secs: 3, Cost: 0.1})
		b.Write(append(line, '\n'))
	}
	if err := os.WriteFile(path, b.Bytes(), 0o600); err != nil {
		t.Fatal(err)
	}
	_, out, errw := s.runAt(t.TempDir(), "", "replay")
	for _, want := range []string{"ARM", "claude-native/claude-sonnet-5-5", "price/turn", "$0.5490", "claude-native/claude-opus-5-5", "$1.0980", "claude-native/mystery"} {
		if !strings.Contains(out, want) {
			t.Errorf("output lacks %q (stderr %q):\n%s", want, errw, out)
		}
	}
	// The owner's catalog changes the price shown.
	if err := os.WriteFile(filepath.Join(s.config, "catalog.toml"), []byte("[claude-native.\"sonnet\"]\nprice = 0.5\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	_, out, _ = s.runAt(t.TempDir(), "", "replay")
	if !strings.Contains(out, "$7.5000") {
		t.Errorf("the owner's price is not shown:\n%s", out)
	}
}
