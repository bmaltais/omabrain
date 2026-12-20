package term

import (
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

// TestMain makes the test binary stand in for omabrain with one shell line
// running, when a test below starts it as that.
func TestMain(m *testing.M) {
	if line := os.Getenv("OMABRAIN_TEST_LINE"); line != "" {
		standIn := &model{cfg: Config{Script: os.Getenv("OMABRAIN_TEST_SCRIPT")}, out: io.Discard}
		c, _ := standIn.shellCmd(line)
		(lineExec{c, func() { os.WriteFile("hangup", nil, 0o600) }}).Run()
		os.Exit(0)
	}
	if os.Getenv("OMABRAIN_BOX_CHILD") == "1" {
		runResizeChild()
		os.Exit(0)
	}
	os.Exit(m.Run())
}

// running says whether the process still does anything: a zombie does not.
func running(pid int) bool {
	b, err := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/stat")
	return err == nil && !strings.Contains(string(b), ") Z ")
}

// waitFor polls ok for up to limit.
func waitFor(limit time.Duration, ok func() bool) bool {
	for end := time.Now().Add(limit); !ok(); time.Sleep(5 * time.Millisecond) {
		if time.Now().After(end) {
			return false
		}
	}
	return true
}

func TestEndingOmabrainEndsTheRunningLine(t *testing.T) {
	script, err := exec.LookPath("script")
	if err != nil {
		t.Skip("no util-linux script")
	}
	// A subshell, and a command in a process group of its own (timeout): a
	// signal to script or to the shell of the line reaches neither.
	const line = `(echo $BASHPID >sub; exec sleep 20) | timeout 20 sh -c 'echo $$ >own; exec sleep 20'`
	for _, c := range []struct {
		name  string
		sig   syscall.Signal
		group bool // as a closing terminal sends it: to script too
	}{
		{"the window closes", syscall.SIGHUP, true},
		{"kill", syscall.SIGTERM, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			dir := t.TempDir()
			omabrain := exec.Command(os.Args[0])
			omabrain.Dir = dir
			omabrain.Env = append(os.Environ(), "OMABRAIN_TEST_LINE="+line, "OMABRAIN_TEST_SCRIPT="+script)
			omabrain.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
			if _, err := omabrain.StdinPipe(); err != nil { // open, as a terminal is
				t.Fatal(err)
			}
			if err := omabrain.Start(); err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { syscall.Kill(-omabrain.Process.Pid, syscall.SIGKILL) })

			var pids []int
			if !waitFor(3*time.Second, func() bool {
				pids = nil
				for _, name := range []string{"sub", "own"} {
					b, _ := os.ReadFile(filepath.Join(dir, name))
					if pid, err := strconv.Atoi(strings.TrimSpace(string(b))); err == nil {
						pids = append(pids, pid)
					}
				}
				return len(pids) == 2
			}) {
				t.Fatal("the line did not start")
			}
			t.Cleanup(func() {
				for _, pid := range pids {
					if running(pid) {
						syscall.Kill(pid, syscall.SIGKILL)
					}
				}
			})

			target := omabrain.Process.Pid
			if c.group {
				target = -target
			}
			if err := syscall.Kill(target, c.sig); err != nil {
				t.Fatal(err)
			}
			done := make(chan struct{})
			go func() { omabrain.Wait(); close(done) }()
			select {
			case <-done:
			case <-time.After(5 * time.Second):
				t.Fatal("omabrain did not exit")
			}
			if ws := omabrain.ProcessState.Sys().(syscall.WaitStatus); !ws.Signaled() || ws.Signal() != c.sig {
				t.Errorf("omabrain ended with %v, want the signal %v", omabrain.ProcessState, c.sig)
			}
			if _, err := os.Stat(filepath.Join(dir, "hangup")); err != nil {
				t.Error("the clean-up did not run before the signal ended omabrain:", err)
			}
			for i, pid := range pids {
				if !waitFor(time.Second, func() bool { return !running(pid) }) {
					t.Errorf("process %d of the line still runs", i)
				}
			}
		})
	}
}
