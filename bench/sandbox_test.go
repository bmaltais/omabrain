package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// check.sh and the hidden tests run the worker's code. Under the sandbox the
// owner's home is empty and read-only; without bwrap the environment is a
// scratch one (HOME and XDG_* are not the owner's). Both keep the Go caches.
func TestGradingCommandsDoNotSeeTheOwnersHome(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))
	t.Setenv("XDG_STATE_HOME", filepath.Join(home, ".state"))
	if err := os.WriteFile(filepath.Join(home, "secret"), []byte("keys"), 0o600); err != nil {
		t.Fatal(err)
	}
	wt := t.TempDir()
	if code, _ := shLimit(wt, 10*time.Second, `test -e "$HOME/secret"`); code != 0 {
		t.Fatal("the control: an unconfined command sees the owner's home")
	}
	for _, sandbox := range []bool{true, false} {
		if sandbox && !canSandbox() {
			t.Log("bwrap is not usable here: the sandbox case is skipped")
			continue
		}
		o := runOpts{sandbox: sandbox}
		code, out := o.gradeShell(wt, 30*time.Second, `test ! -e "$HOME/secret" && test ! -e ~/.config && echo "[$HOME][$XDG_CONFIG_HOME][$XDG_STATE_HOME]"`)
		if code != 0 {
			t.Errorf("sandbox=%v: exit %d, the owner's home is visible:\n%s", sandbox, code, out)
		}
		// In the sandbox the variables keep their names and point at an empty folder.
		if !sandbox && strings.Contains(out, home) {
			t.Errorf("the scratch environment names the owner's home:\n%s", out)
		}
	}
}

func TestGradingKeepsTheGoCachesAndExitCodes(t *testing.T) {
	wt := t.TempDir()
	for _, sandbox := range []bool{true, false} {
		if sandbox && !canSandbox() {
			continue
		}
		o := runOpts{sandbox: sandbox}
		if code, out := o.gradeShell(wt, 60*time.Second, `go env GOCACHE GOMODCACHE | grep -c .; exit 3`); code != 3 || !strings.HasPrefix(out, "2") {
			t.Errorf("sandbox=%v: exit %d, %q", sandbox, code, out)
		}
		if code, _ := o.gradeShell(wt, 300*time.Millisecond, `sleep 5`); code == 0 {
			t.Errorf("sandbox=%v: a command over its limit must not pass", sandbox)
		}
	}
	if !canSandbox() {
		return
	}
	// A write outside the folder is refused in the sandbox.
	o := runOpts{sandbox: true}
	if code, out := o.gradeShell(wt, 30*time.Second, `touch /usr/bench-probe`); code == 0 {
		t.Errorf("a write outside the clone must fail:\n%s", out)
	}
	if code, out := o.gradeShell(wt, 30*time.Second, `touch inside && echo ok`); code != 0 {
		t.Errorf("a write inside the clone must work:\n%s", out)
	}
}
