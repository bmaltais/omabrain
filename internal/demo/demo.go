// Package demo is the world of `omabrain --demo` (docs/terminal-look.md, "Demo
// mode"): a small fixture repository in a scratch home, and two in-process
// brains that answer from a script. No model is called. The actions are real
// and run in the fixture, so the screen shows what real work prints.
package demo

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/bmaltais/omabrain/internal/blend"
	"github.com/bmaltais/omabrain/internal/brain"
	"github.com/bmaltais/omabrain/internal/discover"
)

// Demo is one scratch world. Close removes it.
type Demo struct {
	Home   string   // the scratch home: all that the demo writes is in it
	Dir    string   // the fixture repository, the working folder
	Replay []string // the lines typed into the prompt

	script *script
	think  time.Duration
}

// The fixture: a shell library with one wrong default, and its test.
const (
	greetSh = `# greet NAME prints a greeting for NAME, or for the world.
greet() {
	printf 'Hello, %s\n' "${1:-word}"
}
`
	testSh = `#!/bin/sh
# Checks greet.sh: one line for each case, then the verdict.
cd "$(dirname "$0")" || exit 1
. ./greet.sh
n=0
fail=0
check() { # NAME WANT
	n=$((n + 1))
	got=$(greet "$1")
	if [ "$got" = "$2" ]; then
		printf 'ok\t%d\tgreet %s\n' "$n" "$1"
	else
		printf 'FAIL\t%d\tgreet %s: got "%s", want "%s"\n' "$n" "$1" "$got" "$2"
		fail=1
	fi
}
for name in Ada Alan Barbara Dennis Edsger Grace Ken Linus Margaret Niklaus Radia Tony; do
	check "$name" "Hello, $name"
done
check "" "Hello, world"
if [ "$fail" -ne 0 ]; then
	echo "test failed"
	exit 1
fi
echo "all $n cases passed"
`
)

// New makes the scratch home and the fixture repository in it, with one
// commit. think is how long a brain takes to answer.
func New(think time.Duration) (*Demo, error) {
	home, err := os.MkdirTemp("", "omabrain-demo-")
	if err != nil {
		return nil, err
	}
	d := &Demo{Home: home, Dir: filepath.Join(home, "demo"), script: newScript(), think: think,
		Replay: []string{"ls --color=always", "The greeting test fails, please fix it and commit"}}
	if err := d.fixture(); err != nil {
		d.Close()
		return nil, fmt.Errorf("demo: %w", err)
	}
	return d, nil
}

// Close removes the scratch home.
func (d *Demo) Close() error { return os.RemoveAll(d.Home) }

func (d *Demo) fixture() error {
	for _, dir := range []string{d.Dir, filepath.Join(d.Home, "tmp")} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			return err
		}
	}
	if err := os.WriteFile(filepath.Join(d.Dir, "greet.sh"), []byte(greetSh), 0o644); err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(d.Dir, "test.sh"), []byte(testSh), 0o755); err != nil {
		return err
	}
	for _, args := range [][]string{{"init", "-q", "-b", "main"}, {"add", "-A"}, {"commit", "-q", "-m", "Add greet and its test"}} {
		c := exec.Command("git", args...)
		c.Dir, c.Env = d.Dir, d.environ(os.Environ())
		if out, err := c.CombinedOutput(); err != nil {
			return fmt.Errorf("git %s: %w: %s", args[0], err, out)
		}
	}
	return nil
}

// vars are the variables that point a program at the scratch home.
func (d *Demo) vars() map[string]string {
	return map[string]string{
		"HOME":            d.Home,
		"XDG_CONFIG_HOME": filepath.Join(d.Home, ".config"),
		"XDG_STATE_HOME":  filepath.Join(d.Home, ".local", "state"),
		"XDG_DATA_HOME":   filepath.Join(d.Home, ".local", "share"),
		"XDG_CACHE_HOME":  filepath.Join(d.Home, ".cache"),
		"TMPDIR":          filepath.Join(d.Home, "tmp"),
		// git reads no configuration of the machine or the person.
		"GIT_CONFIG_GLOBAL":   os.DevNull,
		"GIT_CONFIG_NOSYSTEM": "1",
		"GIT_AUTHOR_NAME":     "demo",
		"GIT_AUTHOR_EMAIL":    "demo@example.com",
		"GIT_COMMITTER_NAME":  "demo",
		"GIT_COMMITTER_EMAIL": "demo@example.com",
	}
}

// drop reports whether a variable must not reach the demo: it can name a file
// outside the scratch home that a shell or git would read or write.
func drop(name string) bool {
	return strings.HasPrefix(name, "GIT_") || slices.Contains([]string{"BASH_ENV", "ENV", "HISTFILE", "LESSHISTFILE", "ZDOTDIR"}, name)
}

// environ is base as the demo's programs get it.
func (d *Demo) environ(base []string) []string {
	vars := d.vars()
	var out []string
	for _, kv := range base {
		name, _, _ := strings.Cut(kv, "=")
		if _, set := vars[name]; !set && !drop(name) {
			out = append(out, kv)
		}
	}
	for name, v := range vars {
		out = append(out, name+"="+v)
	}
	return out
}

// Isolate points the environment of this process, which its shell lines and
// actions inherit, at the scratch home. restore puts it back.
func (d *Demo) Isolate() (restore func()) {
	was := os.Environ()
	set := func(env []string) {
		os.Clearenv()
		for _, kv := range env {
			name, v, _ := strings.Cut(kv, "=")
			os.Setenv(name, v)
		}
	}
	set(d.environ(was))
	return func() { set(was) }
}

// Options are the brains and the folders of the demo: the two fake brains in
// place of discovery, and the config and state of the scratch home. Call it
// after Isolate, with the environment's getenv.
func (d *Demo) Options(getenv func(string) string) blend.Options {
	opt := blend.DefaultOptions(getenv, d.Home)
	opt.Window = 0
	// claude costs less, so the router asks it first.
	spec := func(name, model string, cost float64) brain.Spec {
		return brain.Spec{Name: name, Kind: "command", Command: []string{"demo"}, Models: []string{model}, Model: model,
			Context: 200_000, Cost: brain.Cost{Default: cost}, Source: brain.SourceFound}
	}
	opt.Discover = func() discover.Found {
		return discover.Found{Brains: []brain.Spec{spec("claude", "sonnet", 1), spec("grok", "grok-4", 2)}}
	}
	opt.NewBrain = func(s brain.Spec) (brain.Brain, error) {
		return &fake{name: s.Name, model: s.Model, think: d.think, script: d.script}, nil
	}
	opt.Rand = func() int { return 1 } // a fixed draw, so the demo repeats
	return opt
}
