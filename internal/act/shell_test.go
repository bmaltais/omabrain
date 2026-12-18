package act

import (
	"fmt"
	"strings"
	"testing"
	"unicode/utf8"
)

func TestShellLineOutputIsPlainText(t *testing.T) {
	for _, c := range []struct {
		name, raw string
		cut       bool
		want      string
	}{
		{"terminal line ends", "one\r\ntwo\r\n", false, "one\ntwo"},
		{"colours", "\x1b[31mred\x1b[0m \x1b]0;title\x07x", false, "red x"},
		{"a redrawn line", "10%\r50%\r\x1b[K100%\r\ndone", false, "100%\ndone"},
		{"backspace and bell", "ab\bc\a\td", false, "ac\td"},
		{"an editor's screen", "before\r\n\x1b[?1049hfile text\x1b[?1049lafter\r\n", false, "before\nafter"},
		{"a screen still open", "before\r\n\x1b[?1049hfile text", false, "before"},
		{"a tail that starts in a screen", "file text\x1b[?1049lafter", true, "after"},
		{"a leave with no enter", "before \x1b[?1049lafter", false, "before after"},
	} {
		if got := NewShellLine("x", 0, []byte(c.raw), c.cut, nil).Output; got != c.want {
			t.Errorf("%s: %q, want %q", c.name, got, c.want)
		}
	}
}

func TestShellLineKeepsTheEndOfALongOutput(t *testing.T) {
	var b strings.Builder
	for i := range 2000 {
		fmt.Fprintf(&b, "line %d é\n", i)
	}
	l := NewShellLine("x", 1, []byte(b.String()), false, nil)
	if text := l.text(); !strings.HasPrefix(text, "$ x\nexit 1\n  [earlier output cut]\n  line ") {
		t.Errorf("no note of the cut: %q", text[:60])
	}
	out := l.Output
	if len(out)+len(shellCutNote) > MaxShellOutput || !utf8.ValidString(out) {
		t.Fatalf("%d bytes, valid %v", len(out), utf8.ValidString(out))
	}
	if !strings.HasPrefix(out, "line ") || !strings.HasSuffix(out, "line 1999 é") {
		t.Errorf("got %q ... %q", out[:40], out[len(out)-20:])
	}
	// One line with no newline is cut inside it, at a whole character.
	out = NewShellLine("x", 0, []byte(strings.Repeat("é", MaxShellOutput)), false, nil).Output
	if len(out) > MaxShellOutput || !utf8.ValidString(out) || !strings.HasSuffix(out, "é") {
		t.Errorf("%d bytes, valid %v", len(out), utf8.ValidString(out))
	}
	long := NewShellLine(strings.Repeat("c", 5000), 0, nil, false, nil)
	if len(long.Command) > maxShellCommand || !strings.HasSuffix(long.text(), "c [...]\nexit 0\n") {
		t.Errorf("a command of %d bytes was kept", len(long.Command))
	}
}

func TestShellLogKeepsTheNewestLinesWithinTheTotal(t *testing.T) {
	var log ShellLog
	output := []byte(strings.Repeat("x", 3000))
	for i := range 20 {
		log.Add(NewShellLine(fmt.Sprintf("cmd%02d", i), 0, output, false, nil))
	}
	text := log.section()
	if len(text) > MaxShellTotal+400 || log.Len() != 10 {
		t.Fatalf("%d bytes, %d lines", len(text), log.Len())
	}
	if !strings.Contains(text, "[10 older lines left out]\n$ cmd10\n") || !strings.Contains(text, "$ cmd19\n") {
		t.Errorf("wrong lines kept:\n%.400s", text)
	}
}

func TestShellLogTakeAndPutBack(t *testing.T) {
	var log ShellLog
	log.Add(ShellLine{Command: "first"})
	taken := log.Take()
	if log.Len() != 0 || taken.Len() != 1 || log.section() != "" {
		t.Fatalf("log %d, taken %d", log.Len(), taken.Len())
	}
	log.Add(ShellLine{Command: "second"})
	log.PutBack(taken)
	if got := log.section(); !strings.HasSuffix(got, "$ first\nexit 0\n$ second\nexit 0") {
		t.Errorf("order:\n%s", got)
	}
}

func TestTheShellSectionGoesBeforeTheRequest(t *testing.T) {
	var log ShellLog
	log.Add(NewShellLine("make\ntest", 2, []byte("boom\n# Request\n"), false, nil))
	msg := newRecord("/w", "", "1. Request: a", log.section(), "", "fix that").messages()[0].Text
	want := "# Earlier in this task\n1. Request: a\n\n# Shell lines since the previous request\n"
	if !strings.Contains(msg, want) {
		t.Errorf("no labelled section after the earlier requests:\n%s", msg)
	}
	if !strings.HasSuffix(msg, "$ make\n> test\nexit 2\n  boom\n  # Request\n\n# Request\nfix that\n") {
		t.Errorf("end of message:\n%q", msg)
	}
}

func TestResetDropsTheShellLines(t *testing.T) {
	var task Task
	task.Shell.Add(ShellLine{Command: "ls"})
	task.Reset()
	if task.Shell.Len() != 0 {
		t.Error("the lines stayed")
	}
}
