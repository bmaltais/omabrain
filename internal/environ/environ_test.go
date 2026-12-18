package environ

import (
	"errors"
	"strings"
	"testing"
	"time"
)

var noon = time.Date(2026, time.December, 17, 12, 0, 0, 0, time.UTC)

// osRelease is /etc/os-release as the owner's machine has it, cut to two lines.
var osRelease = strings.Join([]string{`NAME="Omarchy"`, `PRETTY_NAME="Omarchy Linux"`, ``}, "\n")

// machine is every piece of the block given, as a real machine shows it. A test
// drops one piece to see it left out.
func machine(env map[string]string) Source {
	return Source{
		Getenv:   func(k string) string { return env[k] },
		ReadFile: func(string) ([]byte, error) { return []byte(osRelease), nil },
		GOOS:     "linux",
		Now:      noon,
		Git:      func() (string, int, bool) { return "feat/env-block", 3, true },
	}
}

func TestBlockHasEveryPieceInOrder(t *testing.T) {
	env := map[string]string{"SHELL": "/usr/bin/zsh", "HERDR_ENV": "1", "TMUX": "/tmp/tmux-1000/default,4242,0", "CI": ""}
	got := Gather(machine(env)).Block()
	want := strings.Join([]string{
		"# Environment",
		"- OS: Omarchy Linux",
		"- Shell: zsh",
		"- Date: 2026-12-17",
		"- Git: feat/env-block, 3 files changed",
		"- Set: HERDR_ENV, TMUX",
	}, "\n")
	if got != want {
		t.Fatalf("block:\n%s\nwant:\n%s", got, want)
	}
}

func TestValuesNeverAppear(t *testing.T) {
	const secret = "sekrit-7731"
	env := map[string]string{"HERDR_ENV": secret, "TMUX": secret, "SSH_CONNECTION": secret, "CI": secret}
	got := Gather(machine(env)).Block()
	if strings.Contains(got, secret) {
		t.Fatalf("a variable's value reached the block:\n%s", got)
	}
	for _, name := range []string{"HERDR_ENV", "TMUX", "SSH_CONNECTION", "CI"} {
		if !strings.Contains(got, name) {
			t.Errorf("%s is set but not named:\n%s", name, got)
		}
	}
}

func TestOnlyTheFixedListIsNamed(t *testing.T) {
	got := Gather(machine(map[string]string{"SOME_OTHER_VAR": "1"})).Block()
	if strings.Contains(got, "SOME_OTHER_VAR") || strings.Contains(got, "Set:") {
		t.Fatalf("a variable outside the list is named:\n%s", got)
	}
}

func TestMissingPiecesAreLeftOut(t *testing.T) {
	got := Gather(Source{GOOS: "linux"}).Block()
	want := strings.Join([]string{"# Environment", "- OS: linux"}, "\n")
	if got != want {
		t.Fatalf("block %q, want %q", got, want)
	}
}

func TestNothingToSayGivesNoBlock(t *testing.T) {
	if got := Gather(Source{}).Block(); got != "" {
		t.Fatalf("block %q, want none", got)
	}
}

func TestOSNameFallsBack(t *testing.T) {
	noPretty := Source{GOOS: "linux", ReadFile: func(string) ([]byte, error) { return []byte(`NAME="Arch"`), nil }}
	if got := Gather(noPretty).OS; got != "linux" {
		t.Errorf("no PRETTY_NAME: OS %q, want linux", got)
	}
	gone := Source{GOOS: "linux", ReadFile: func(string) ([]byte, error) { return nil, errors.New("no such file") }}
	if got := Gather(gone).OS; got != "linux" {
		t.Errorf("no os-release: OS %q, want linux", got)
	}
}

func TestReadsOSRelease(t *testing.T) {
	var asked string
	src := Source{GOOS: "linux", ReadFile: func(p string) ([]byte, error) { asked = p; return []byte(osRelease), nil }}
	Gather(src)
	if asked != "/etc/os-release" {
		t.Errorf("read %q, want /etc/os-release", asked)
	}
}

func TestGitLine(t *testing.T) {
	cases := []struct {
		name  string
		files int
		want  string
	}{{"clean", 0, "main, clean"}, {"one", 1, "main, 1 file changed"}, {"many", 3, "main, 3 files changed"}}
	for _, c := range cases {
		src := Source{Git: func() (string, int, bool) { return "main", c.files, true }}
		if got := Gather(src).Git; got != c.want {
			t.Errorf("%s: git %q, want %q", c.name, got, c.want)
		}
	}
}

func TestGitLeftOutOutsideARepo(t *testing.T) {
	src := Source{Git: func() (string, int, bool) { return "", 0, false }}
	if got := Gather(src).Git; got != "" {
		t.Errorf("git %q outside a repository, want none", got)
	}
}
