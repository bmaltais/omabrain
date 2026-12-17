package term

// Closing the window, or `kill`, must end the line that runs (docs/terminal.md,
// "Closing the terminal"). Its processes ignore the hang-up (ptyScript), and
// script would end only the shell of the line, so omabrain ends them itself.

import (
	"bufio"
	"bytes"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"
)

// runScript runs c, a line under script, which tells its session on fd 3. A
// SIGHUP or SIGTERM to omabrain meanwhile ends every process of the line, then
// runs atHangup if it is set, and then ends omabrain, by the same signal.
func runScript(c *exec.Cmd, atHangup func()) error {
	session, tell, err := os.Pipe()
	if err != nil {
		return err
	}
	defer session.Close()
	c.ExtraFiles = []*os.File{tell}

	signals := make(chan os.Signal, 1)
	for _, s := range []os.Signal{syscall.SIGHUP, syscall.SIGTERM} {
		if !signal.Ignored(s) { // under nohup it stays so
			signal.Notify(signals, s)
		}
	}
	defer signal.Stop(signals)
	err = c.Start()
	tell.Close()
	if err != nil {
		return err
	}
	done := make(chan error, 1)
	go func() { done <- c.Wait() }()

	var got os.Signal
	select {
	case got = <-signals:
	case err = <-done:
		// The hang-up reaches script too, which can end before it is seen here.
		signal.Stop(signals)
		select {
		case got = <-signals:
			done <- err
		default:
			return err
		}
	}
	endSession(toldSession(session))
	c.Process.Signal(syscall.SIGTERM)
	err = <-done
	if atHangup != nil {
		atHangup()
	}
	signal.Reset(got)
	syscall.Kill(os.Getpid(), got.(syscall.Signal))
	time.Sleep(time.Second) // the signal ends the process before this
	return err
}

// toldSession is the session that the shell of a line wrote to r; 0 when it
// wrote none.
func toldSession(r *os.File) int {
	r.SetReadDeadline(time.Now().Add(time.Second))
	s, _ := bufio.NewReader(r).ReadString('\n')
	n, _ := strconv.Atoi(strings.TrimSpace(s))
	return n
}

// endSession sends SIGTERM to every process of a session, and SIGCONT, so that
// a stopped one gets it: first to the group of its leader at once, then to what
// has a group of its own (timeout, a shell with job control).
func endSession(session int) {
	if session <= 1 {
		return
	}
	end := func(pid int) {
		syscall.Kill(pid, syscall.SIGTERM)
		syscall.Kill(pid, syscall.SIGCONT)
	}
	end(-session)
	stats, _ := filepath.Glob("/proc/[0-9]*/stat")
	for _, path := range stats {
		b, err := os.ReadFile(path)
		if err != nil {
			continue // it has ended
		}
		// "pid (name) state ppid pgrp session ...", and the name may hold spaces.
		f := strings.Fields(string(b[bytes.LastIndexByte(b, ')')+1:]))
		pid, err := strconv.Atoi(filepath.Base(filepath.Dir(path)))
		if err == nil && len(f) > 3 && f[3] == strconv.Itoa(session) {
			end(pid)
		}
	}
}
