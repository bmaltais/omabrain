package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"testing"
	"time"
)

// A signal is cleaned up after the wait, so that what a line that is being
// ended still writes goes too. The test binary stands in for omabrain.
func TestASignalCleansUpAfterTheWait(t *testing.T) {
	if home := os.Getenv("OMABRAIN_TEST_SIGNAL_HOME"); home != "" {
		hangupWait = 200 * time.Millisecond
		onSignal(func() { os.RemoveAll(home) })
		syscall.Kill(os.Getpid(), syscall.SIGTERM)
		time.Sleep(50 * time.Millisecond)
		os.MkdirAll(home, 0o700) // the late write
		time.Sleep(5 * time.Second)
		return
	}
	home := filepath.Join(t.TempDir(), "home")
	c := exec.Command(os.Args[0], "-test.run=^TestASignalCleansUpAfterTheWait$")
	c.Env = append(os.Environ(), "OMABRAIN_TEST_SIGNAL_HOME="+home)
	c.Run()
	if ws := c.ProcessState.Sys().(syscall.WaitStatus); !ws.Signaled() || ws.Signal() != syscall.SIGTERM {
		t.Errorf("ended with %v, want SIGTERM", c.ProcessState)
	}
	if _, err := os.Stat(home); !os.IsNotExist(err) {
		t.Errorf("the folder is left: %v", err)
	}
}
