package term

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestHistoryPersistsAcrossSessions(t *testing.T) {
	path := filepath.Join(t.TempDir(), "state", "omabrain", "history")
	h := LoadHistory(path)
	for _, line := range []string{"ls", "ls", "", "  ", "fix it\nand then \\ this", "git status"} {
		if err := h.Add(line); err != nil {
			t.Fatal(err)
		}
	}
	if h.Len() != 3 {
		t.Fatalf("len = %d, want 3 (a repeat and blank lines are not kept)", h.Len())
	}
	again := LoadHistory(path)
	want := []string{"ls", "fix it\nand then \\ this", "git status"}
	if strings.Join(again.entries, "|") != strings.Join(want, "|") {
		t.Errorf("entries = %q, want %q", again.entries, want)
	}
	if info, err := os.Stat(path); err != nil || info.Mode().Perm() != 0o600 {
		t.Errorf("history file: %v %v", info, err)
	}
}

func TestHistoryUpAndDownKeepTheDraft(t *testing.T) {
	h := LoadHistory("")
	h.Add("one")
	h.Add("two")
	if got, ok := h.Prev("draft"); !ok || got != "two" {
		t.Fatalf("Prev = %q %v", got, ok)
	}
	if got, _ := h.Prev("ignored"); got != "one" {
		t.Errorf("Prev = %q", got)
	}
	if _, ok := h.Prev(""); ok {
		t.Error("Prev past the oldest line")
	}
	if got, _ := h.Next(); got != "two" {
		t.Errorf("Next = %q", got)
	}
	if got, ok := h.Next(); !ok || got != "draft" {
		t.Errorf("Next at the end = %q %v, want the draft", got, ok)
	}
	if _, ok := h.Next(); ok {
		t.Error("Next past the new line")
	}
}

func TestHistorySearchGoesBackwards(t *testing.T) {
	h := LoadHistory("")
	for _, l := range []string{"git status", "ls", "git commit", "make"} {
		h.Add(l)
	}
	i, line, ok := h.Search("git", h.Len())
	if !ok || line != "git commit" {
		t.Fatalf("first = %d %q %v", i, line, ok)
	}
	if _, line, _ = h.Search("git", i); line != "git status" {
		t.Errorf("next older = %q", line)
	}
	if _, _, ok = h.Search("git", 0); ok {
		t.Error("found a line before the first")
	}
	if _, _, ok = h.Search("", h.Len()); ok {
		t.Error("an empty query matched")
	}
}

func TestHistoryPath(t *testing.T) {
	env := func(m map[string]string) func(string) string { return func(k string) string { return m[k] } }
	if got := HistoryPath(env(map[string]string{"XDG_STATE_HOME": "/s"}), "/h"); got != "/s/omabrain/history" {
		t.Errorf("xdg = %q", got)
	}
	if got := HistoryPath(env(nil), "/h"); got != "/h/.local/state/omabrain/history" {
		t.Errorf("default = %q", got)
	}
	if got := HistoryPath(env(map[string]string{"XDG_STATE_HOME": "rel"}), "/h"); got != "/h/.local/state/omabrain/history" {
		t.Errorf("relative xdg = %q", got)
	}
	if HistoryPath(env(nil), "") != "" {
		t.Error("no home")
	}
}
