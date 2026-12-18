package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// -p runs omabrain's own /commands and asks no brain.
func TestHeadlessCommands(t *testing.T) {
	home, repo := promptTree(t)
	f := &fake{}
	s := newScratch(t, map[string]*fake{"claude": f})
	for line, want := range map[string][]string{
		"/brains":         {"BRAIN", "claude", "command", "ready"},
		"/brains refresh": {"brains refreshed", "claude"},
		"/context":        {"system text for " + repo, "instruction files read (2):", "skills: 2 found"},
		"/help":           {"/NAME request", "/effort LEVEL request", "Skills (/NAME request runs one):", " shown"},
		"/cost":           {"0 requests"},
		"/clear":          {"new task record"},
		"/effort":         {"none set (--effort"},
		"/transcript":     {"no transcript yet"},
		"/model":          {"model: auto", "claude", "(default)", "ready", "/model NAME pins"},
		"/model claude":   {"model: claude pinned for this session", "-p has no session"},
		"/model auto":     {"model: auto"},
	} {
		code, out, errw := s.runAt(repo, home, "-p", line)
		if code != 0 {
			t.Errorf("%s: code=%d stderr=%q", line, code, errw)
		}
		for _, w := range want {
			if !strings.Contains(out, w) {
				t.Errorf("%s lacks %q:\n%s", line, w, out)
			}
		}
	}
	if _, out, _ := s.runAt(repo, home, "-p", "/effort", "--effort", "max"); !strings.Contains(out, "effort: max for every request") {
		t.Errorf("/effort with --effort: %q", out)
	}
	if len(f.seen) != 0 {
		t.Errorf("a brain was asked %d times", len(f.seen))
	}
	if _, err := os.Stat(filepath.Join(s.state, "outcomes.jsonl")); err == nil {
		t.Error("a command was logged as a turn")
	}
}

func TestHeadlessTranscriptNamesTheNewestFile(t *testing.T) {
	s := newScratch(t, map[string]*fake{"claude": {replies: []string{`{"say":"ok"}`}}})
	if code, _, errw, _ := s.run(t, "-p", "hi"); code != 0 {
		t.Fatalf("code=%d stderr=%q", code, errw)
	}
	made := s.transcript
	code, out, _, _ := s.run(t, "-p", "/transcript")
	if code != 0 || made == "" || out != made+"\n" {
		t.Errorf("code=%d out=%q, the turn wrote %q", code, out, made)
	}
}

// -p reads /NAME and /effort as the terminal does; other lines stay requests.
func TestHeadlessSlashRequests(t *testing.T) {
	home, repo := promptTree(t)
	for _, tc := range []struct {
		args                 []string
		brain, request, more string
		effort               string
	}{
		{args: []string{"-p", "/beta say hi"}, brain: "beta", request: "say hi"},
		{args: []string{"-p", "/shown explain it", "--brain", "beta"}, brain: "beta", request: "explain it", more: "Steps of shown."},
		{args: []string{"-p", "/hidden", "--brain", "alpha"}, brain: "alpha", request: "Follow the skill hidden.", more: "Steps of hidden."},
		{args: []string{"-p", "/effort high /beta say hi", "--effort", "low"}, brain: "beta", request: "say hi", effort: "high"},
		{args: []string{"-p", "/etc/hosts has a typo", "--brain", "alpha"}, brain: "alpha", request: "/etc/hosts has a typo"},
	} {
		brains := map[string]*fake{"alpha": {replies: []string{`{"say":"a"}`}}, "beta": {replies: []string{`{"say":"b"}`}}}
		code, _, errw := newScratch(t, brains).runAt(repo, home, tc.args...)
		asked := brains[tc.brain].seen
		if code != 0 || len(asked) != 1 {
			t.Errorf("%q: code=%d, %s asked %d times, stderr=%q", tc.args, code, tc.brain, len(asked), errw)
			continue
		}
		first := asked[0].Messages[0].Text
		if !strings.HasSuffix(strings.TrimSpace(first), "# Request\n"+tc.request) || !strings.Contains(first, tc.more) || asked[0].Effort != tc.effort {
			t.Errorf("%q: effort %q, first message:\n%s", tc.args, asked[0].Effort, first)
		}
	}
}

func TestHeadlessUsageErrors(t *testing.T) {
	for _, tc := range []struct {
		args []string
		want string
	}{
		{[]string{"-p", "/claude"}, "usage: /claude request"},
		{[]string{"-p", "/nobody fix it"}, "unknown command /nobody (see /help)"},
		{[]string{"-p", "/model nosuch"}, `"nosuch": not a role or a brain and no brain lists it as a model (known: auto, claude)`},
		{[]string{"-p", "/effort huge x"}, `unknown effort "huge"`},
		{[]string{"-p", "/claude x", "--brain", "claude"}, "both pin the turn"},
		{[]string{"-p", "/brains", "--output-format", "json"}, "prints text only"},
		{[]string{"-p", "x", "--effort", "huge"}, `unknown effort "huge"`},
		{[]string{"--effort", "huge"}, `unknown effort "huge"`},
	} {
		f := &fake{}
		code, out, errw, _ := try(t, f, tc.args...)
		if code != 2 || out != "" || !strings.Contains(errw, tc.want) || len(f.seen) != 0 {
			t.Errorf("%q: code=%d stdout=%q stderr=%q asked=%d", tc.args, code, out, errw, len(f.seen))
		}
	}
}
