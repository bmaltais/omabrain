package brain

import (
	"context"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

// holdPipe shortens the wait for a held pipe and returns a script that leaves a
// child holding one behind: body starts it and writes its pid to $PIDFILE.
func holdPipe(t *testing.T, body string) string {
	t.Helper()
	old := waitDelay
	waitDelay = time.Second
	dir := t.TempDir()
	pidfile := filepath.Join(dir, "pid")
	t.Cleanup(func() {
		waitDelay = old
		if data, err := os.ReadFile(pidfile); err == nil {
			if pid, err := strconv.Atoi(strings.TrimSpace(string(data))); err == nil {
				_ = syscall.Kill(pid, syscall.SIGKILL)
			}
		}
	})
	script := filepath.Join(dir, "holder")
	text := "#!/bin/sh\nPIDFILE='" + pidfile + "'\n" + body + "\n"
	if err := os.WriteFile(script, []byte(text), 0o755); err != nil {
		t.Fatal(err)
	}
	return script
}

// A program that exits 0 has answered, whatever still holds its pipe, and
// though its time limit passes during the wait for that pipe.
func TestCommandKeepsTheAnswerWhenAChildHoldsThePipe(t *testing.T) {
	script := holdPipe(t, "cat >/dev/null\necho answer\nsleep 30 &\necho $! >\"$PIDFILE\"")
	b, err := New(Spec{Name: "c", Kind: "command", Command: []string{script}, Timeout: 500 * time.Millisecond})
	if err != nil {
		t.Fatal(err)
	}
	r, err := b.Ask(context.Background(), Request{Messages: []Message{{Role: User, Text: "hi"}}})
	if err != nil || r.Text != "answer" {
		t.Errorf("reply = %q, err = %v", r.Text, err)
	}
}

// The child leaves the process group, so the group kill at the reap misses it,
// and it holds stderr: the exit is still a clean one.
func TestLiveProcExitIsCleanWhenAChildHoldsStderr(t *testing.T) {
	script := holdPipe(t, `setsid sh -c 'echo $$ >"$0"; exec sleep 30' "$PIDFILE" >/dev/null &
while [ ! -s "$PIDFILE" ]; do sleep 0.01; done
echo v1`)
	p, err := launch([]string{script}, t.TempDir(), os.Environ())
	if err != nil {
		t.Fatal(err)
	}
	defer p.kill()
	for range p.lines {
	}
	if err := p.exitError(); err != nil {
		t.Errorf("exit = %v, want a clean one", err)
	}
}
