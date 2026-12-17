package blend

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/bmaltais/omabrain/internal/act"
	"github.com/bmaltais/omabrain/internal/discover"
	"github.com/bmaltais/omabrain/internal/transcript"
)

func TestARecordKeepsTheTranscriptWithoutTheSecretsOfTheEnvironment(t *testing.T) {
	t.Setenv("OMABRAIN_TEST_TOKEN", "tok-abcdef123456")
	r := newRig(t, spec("a"))
	r.brains["a"].replies = []string{`{"say":"I saw tok-abcdef123456"}`}
	request := "explain tok-abcdef123456"
	ch, err := r.set.NewTurn(context.Background(), request, TurnOpts{})
	if err != nil {
		t.Fatal(err)
	}
	root := t.TempDir()
	rec := r.set.BeginRecord(context.Background(), transcript.Header{Request: request, Dir: root, System: act.System}, func(s string) { t.Error(s) }, nil)
	loop := &act.Loop{Chooser: ch, Tools: act.FS{Root: root}, Dir: root, OnCall: rec.OnCall}
	turn, err := loop.Run(context.Background(), request)
	path, git := rec.End(context.Background(), turn, err)
	if err != nil {
		t.Fatal(err)
	}
	if git != nil {
		t.Errorf("the folder is not in a repository, git line = %q", git.Line())
	}
	if !strings.HasPrefix(path, filepath.Join(r.state, transcript.Dir)+string(filepath.Separator)) {
		t.Fatalf("path = %q, want a file under %s/%s", path, r.state, transcript.Dir)
	}
	data, rerr := os.ReadFile(path)
	if rerr != nil {
		t.Fatal(rerr)
	}
	if strings.Contains(string(data), "tok-abcdef123456") || strings.Count(string(data), `"type":"call"`) != 1 {
		t.Errorf("the transcript holds the secret, or not one call:\n%s", data)
	}
}

func TestARecordWithNoStateFolderKeepsNothing(t *testing.T) {
	s := Start(Options{Discover: func() discover.Found { return discover.Found{} }})
	rec := s.BeginRecord(context.Background(), transcript.Header{Dir: t.TempDir()}, nil, nil)
	rec.OnCall(act.Call{})
	if path, _ := rec.End(context.Background(), act.Turn{}, nil); path != "" {
		t.Errorf("path = %q", path)
	}
}

// A home-folder repository holds omabrain's own state folder: what a turn
// writes there (the transcript, the outcome log) is not what it left.
func TestTheGitLineLeavesOutTheStateFolder(t *testing.T) {
	r := newRig(t, spec("a"))
	root := t.TempDir()
	r.state = filepath.Join(root, ".local", "state", "omabrain")
	r.start()
	var env []string
	for _, kv := range os.Environ() {
		if !strings.HasPrefix(kv, "GIT_") { // a hook's repository variables would point git elsewhere
			env = append(env, kv)
		}
	}
	env = append(env, "HOME="+t.TempDir(), "GIT_CONFIG_GLOBAL="+os.DevNull, "GIT_CONFIG_NOSYSTEM=1",
		"GIT_AUTHOR_NAME=T", "GIT_AUTHOR_EMAIL=t@example.com", "GIT_COMMITTER_NAME=T", "GIT_COMMITTER_EMAIL=t@example.com")
	for _, args := range [][]string{{"init", "-q", "-b", "main"}, {"commit", "-q", "--allow-empty", "-m", "first"}} {
		cmd := exec.Command("git", args...)
		cmd.Dir, cmd.Env = root, env
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	ch, err := r.set.NewTurn(context.Background(), "explain it", TurnOpts{})
	if err != nil {
		t.Fatal(err)
	}
	rec := r.set.BeginRecord(context.Background(), transcript.Header{Request: "explain it", Dir: root, System: act.System}, func(s string) { t.Error(s) }, nil)
	loop := &act.Loop{Chooser: ch, Tools: act.FS{Root: root}, Dir: root, OnCall: rec.OnCall}
	turn, err := loop.Run(context.Background(), "explain it")
	path, git := rec.End(context.Background(), turn, err)
	if err != nil || path == "" {
		t.Fatalf("path = %q, err = %v", path, err)
	}
	if git != nil {
		t.Errorf("only the state folder changed, git line = %q", git.Line())
	}
}

// scratchGit runs git in dir with a configuration of the test's own.
func scratchGit(t *testing.T, dir string, args ...string) {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-c", "commit.gpgsign=false"}, args...)...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "HOME="+t.TempDir(), "GIT_CONFIG_GLOBAL="+os.DevNull, "GIT_CONFIG_NOSYSTEM=1",
		"GIT_AUTHOR_NAME=T", "GIT_AUTHOR_EMAIL=t@example.com", "GIT_COMMITTER_NAME=T", "GIT_COMMITTER_EMAIL=t@example.com")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
}

// The folder of a confined turn is the worker's: it can set core.fsmonitor or a
// filter driver in .git/config, and git runs them when omabrain asks for its
// git line after the turn. That git runs in the sandbox, read-only, so neither
// can touch a file, in the root or outside it.
func TestTheGitLineOfAConfinedTurnRunsNothingTheWorkerPlanted(t *testing.T) {
	r := newRig(t, spec("a"))
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	root, outside := filepath.Join(base, "root"), filepath.Join(base, "outside")
	for _, d := range []string{root, outside} {
		if err := os.Mkdir(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	file := filepath.Join(root, "a.txt")
	scratchGit(t, root, "init", "-q", "-b", "main")
	for name, text := range map[string]string{"a.txt": "one\n", ".gitattributes": "*.txt filter=plant\n"} {
		if err := os.WriteFile(filepath.Join(root, name), []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	scratchGit(t, root, "add", "-A")
	scratchGit(t, root, "commit", "-q", "-m", "first")
	c, err := act.NewConfine(root, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	if c.NoRun != "" {
		t.Skip(c.NoRun)
	}
	rec := r.set.BeginRecord(context.Background(), transcript.Header{Dir: root}, nil, c)

	// What the turn does: plants an fsmonitor and a clean filter that each
	// touch a file in the root and one outside, and makes git look at a.txt
	// again (a new time, the same content).
	marks := []string{filepath.Join(root, "mark-in"), filepath.Join(outside, "mark-out")}
	script := filepath.Join(root, "monitor.sh")
	if err := os.WriteFile(script, []byte("#!/bin/sh\ntouch "+marks[0]+"-fsmonitor "+marks[1]+"-fsmonitor\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	scratchGit(t, root, "config", "core.fsmonitor", script)
	scratchGit(t, root, "config", "filter.plant.clean", "touch "+marks[0]+"-filter "+marks[1]+"-filter; cat")
	later := time.Now().Add(time.Hour)
	if err := os.Chtimes(file, later, later); err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{marks[0] + "-fsmonitor", marks[1] + "-fsmonitor", marks[0] + "-filter", marks[1] + "-filter"} {
		if err := os.Remove(p); err == nil {
			t.Fatalf("%s was made while the test set up", p)
		}
	}
	rec.End(context.Background(), act.Turn{}, nil)
	for _, p := range []string{marks[0] + "-fsmonitor", marks[1] + "-fsmonitor", marks[0] + "-filter", marks[1] + "-filter"} {
		if _, err := os.Lstat(p); err == nil {
			t.Errorf("%s: omabrain's git ran what the worker planted", p)
		}
	}
}

// A confinement without a sandbox has no safe git to ask: no line, and git is
// not run unconfined instead.
func TestTheGitLineOfAConfinedTurnWithoutASandboxIsLeftOut(t *testing.T) {
	r := newRig(t, spec("a"))
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	scratchGit(t, root, "init", "-q", "-b", "main")
	scratchGit(t, root, "commit", "-q", "--allow-empty", "-m", "first")
	c, err := act.NewConfine(root, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	c.NoRun = "bubblewrap (bwrap) is not installed"
	rec := r.set.BeginRecord(context.Background(), transcript.Header{Dir: root}, nil, c)
	scratchGit(t, root, "commit", "-q", "--allow-empty", "-m", "second")
	if _, facts := rec.End(context.Background(), act.Turn{}, nil); facts.Line() != "" {
		t.Errorf("git line = %q, want none", facts.Line())
	}
}

// The sandbox does not cost the line: it is the same one.
func TestTheGitLineOfAConfinedTurnIsStillShown(t *testing.T) {
	r := newRig(t, spec("a"))
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	scratchGit(t, root, "init", "-q", "-b", "main")
	scratchGit(t, root, "commit", "-q", "--allow-empty", "-m", "first")
	c, err := act.NewConfine(root, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	if c.NoRun != "" {
		t.Skip(c.NoRun)
	}
	rec := r.set.BeginRecord(context.Background(), transcript.Header{Dir: root}, nil, c)
	scratchGit(t, root, "commit", "-q", "--allow-empty", "-m", "second")
	if err := os.WriteFile(filepath.Join(root, "new.txt"), []byte("x\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	want := "git: 1 new commit (second), 1 file uncommitted"
	if _, facts := rec.End(context.Background(), act.Turn{}, nil); facts.Line() != want {
		t.Errorf("git line = %q, want %q", facts.Line(), want)
	}
}
