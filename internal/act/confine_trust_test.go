package act

import (
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/bmaltais/omabrain/internal/gitfact"
)

// The tests of what a confinement trusts in the work root: a run that reuses
// the folder finds what the worker left there (docs/safety.md, "A confined
// run"), and Confine reads it before the worker runs again. Each uses a
// stand-in home folder, in the package folder and not under /tmp.

// forgeGit points the .git of work at gitdir, as a worker that wants a path
// bound into its sandbox would.
func forgeGit(t *testing.T, work, gitdir string) {
	t.Helper()
	write(t, work, ".git", "gitdir: "+gitdir+"\n")
}

// fakeGitDir makes a folder that has the shape of a git folder (HEAD, objects,
// refs) at dir.
func fakeGitDir(t *testing.T, dir string) {
	t.Helper()
	for _, d := range []string{"objects", "refs"} {
		if err := os.MkdirAll(filepath.Join(dir, d), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	write(t, dir, "HEAD", "ref: refs/heads/main\n")
}

// A .git file that names the home folder, or a folder whose commondir climbs
// to it, must bind nothing: the sandbox mounts what the file names after it
// has emptied the home folder, so the file would bring the home folder back.
func TestAForgedGitFileDoesNotBringTheHomeFolderBack(t *testing.T) {
	home, work := homeTree(t)
	fake := filepath.Join(home, "fake")
	climbing := filepath.Join(fake, "worktrees", "n")
	fakeGitDir(t, fake)
	if err := os.MkdirAll(climbing, 0o755); err != nil {
		t.Fatal(err)
	}
	write(t, climbing, "commondir", "../../..\n") // fake/worktrees/n/../../.. is home
	write(t, climbing, "gitdir", filepath.Join(work, ".git")+"\n")
	holdsHome := filepath.Join(home, "worktrees", "n") // a worktree whose common folder is the home folder
	if err := os.MkdirAll(holdsHome, 0o755); err != nil {
		t.Fatal(err)
	}
	fakeGitDir(t, home)
	write(t, holdsHome, "commondir", "../..\n")
	write(t, holdsHome, "gitdir", filepath.Join(work, ".git")+"\n")
	for name, gitdir := range map[string]string{
		"the home folder":                   home,
		"a commondir that climbs to it":     climbing,
		"a worktree of a repository at it":  holdsHome,
		"a folder with no worktree shape":   fake,
		"the home folder, relative to .git": "../",
	} {
		forgeGit(t, work, gitdir)
		if got := gitDirs(work); got != nil {
			t.Errorf("%s: gitDirs = %v, want none", name, got)
		}
		f := homeFS(t, work)
		out, err := confinedRun(t, f, "cat "+filepath.Join(home, "secret.txt")+" 2>/dev/null; ls -A "+home)
		if err != nil || strings.Contains(out, "a secret") || strings.Contains(out, "secret.txt") {
			t.Errorf("%s: the run saw the home folder: %q, %v", name, out, err)
		}
		sb := f.Confine.GitSandbox()
		cmd := exec.Command(sb[0], append(slices.Clone(sb[1:]), "ls", "-A", home)...)
		if got, _ := cmd.CombinedOutput(); strings.Contains(string(got), "secret.txt") {
			t.Errorf("%s: omabrain's git sandbox saw the home folder: %q", name, got)
		}
	}
}

// A real linked worktree is bound, and the shapes that git does not make are
// not: the back-link of the git folder must name this root.
func TestGitDirsAcceptsOnlyTheLinkedWorktreeOfThisRoot(t *testing.T) {
	home, _ := homeTree(t)
	main := filepath.Join(home, "main")
	if err := os.Mkdir(main, 0o755); err != nil {
		t.Fatal(err)
	}
	write(t, main, "app.go", "package app\n")
	work, other := filepath.Join(home, "wt"), filepath.Join(home, "wt2")
	for _, args := range [][]string{{"init", "-q", "-b", "main"}, {"add", "app.go"}, {"commit", "-qm", "base"},
		{"worktree", "add", "-q", work}, {"worktree", "add", "-q", other}} {
		git(t, main, args...)
	}
	common, err := filepath.EvalSymlinks(filepath.Join(main, ".git"))
	if err != nil {
		t.Fatal(err)
	}
	if got := gitDirs(work); !slices.Equal(got, []string{common}) {
		t.Errorf("gitDirs(worktree) = %v, want [%s]", got, common)
	}
	// wt2 claims the git folder of wt: its back-link names wt.
	data, err := os.ReadFile(filepath.Join(work, ".git"))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(other, ".git"), data, 0o644); err != nil {
		t.Fatal(err)
	}
	if got := gitDirs(other); got != nil {
		t.Errorf("a .git file that names another root's git folder: gitDirs = %v, want none", got)
	}
}

// An allowed folder that holds the root must not make the root read-only: the
// read-only binds come first, the writable ones over them.
func TestAnAllowedFolderThatHoldsTheRootDoesNotMakeItReadOnly(t *testing.T) {
	home, _ := homeTree(t)
	proj := filepath.Join(home, "proj")
	root := filepath.Join(proj, "root")
	if err := os.MkdirAll(root, 0o755); err != nil {
		t.Fatal(err)
	}
	write(t, proj, "ref.txt", "ref\n")
	f := homeFS(t, root, proj)
	out, err := confinedRun(t, f, "echo new > made.txt; echo $?; cat "+filepath.Join(proj, "ref.txt")+"; { echo x > "+filepath.Join(proj, "no.txt")+"; } 2>/dev/null; echo $?")
	if err != nil || out != "exit 0\n0\nref\n1\n" {
		t.Errorf("out=%q err=%v", out, err)
	}
	if data, err := os.ReadFile(filepath.Join(root, "made.txt")); err != nil || string(data) != "new\n" {
		t.Errorf("the worker's file: %q, %v", data, err)
	}
}

// A FIFO in the folder is a worker's trap: opening it for reading waits for a
// writer for ever. The actions refuse it.
func TestReadAndEditRefuseAFIFOAtOnce(t *testing.T) {
	for _, confined := range []bool{false, true} {
		tr := newTree(t)
		fifo := filepath.Join(tr.root, "pipe")
		if err := syscall.Mkfifo(fifo, 0o644); err != nil {
			t.Skip("no FIFO here:", err)
		}
		f := FS{Root: tr.root}
		if confined {
			f = tr.fs(t)
		}
		done := make(chan [2]error, 1)
		go func() {
			_, rerr := f.Read("pipe", 0, 0)
			_, eerr := f.Edit("pipe", "a", "b")
			done <- [2]error{rerr, eerr}
		}()
		select {
		case errs := <-done:
			for i, err := range errs {
				if err == nil || !strings.Contains(err.Error(), "not a regular file") {
					t.Errorf("confined=%v action %d: err = %v, want a refusal", confined, i, err)
				}
			}
		case <-time.After(3 * time.Second):
			t.Fatalf("confined=%v: the action waits on the FIFO", confined)
		}
	}
}

// The git that omabrain runs after a turn is not given omabrain's environment,
// the keys of the brains included: only what a confined run is given.
func TestGitSandboxKeepsTheBrainKeysOut(t *testing.T) {
	_, work := homeTree(t)
	t.Setenv("OMABRAIN_TEST_BRAIN_KEY", "sk-stand-in")
	f := homeFS(t, work)
	if f.Confine.NoRun != "" {
		t.Skip(f.Confine.NoRun)
	}
	sb := f.Confine.GitSandbox()
	cmd := exec.Command(sb[0], append(slices.Clone(sb[1:]), "git", "-c", "alias.dump=!env", "dump")...)
	cmd.Dir, cmd.Env = work, gitfact.CleanEnv(os.Environ())
	out, err := cmd.CombinedOutput()
	if err != nil || strings.Contains(string(out), "sk-stand-in") || !strings.Contains(string(out), "PATH=") {
		t.Errorf("the environment of git in the sandbox: %q, %v", out, err)
	}
}

// The Go build cache of a confined run is a folder of omabrain's, not the
// owner's: a cache entry that the worker wrote never reaches the owner's builds.
func TestConfinedRunKeepsItsOwnGoBuildCache(t *testing.T) {
	_, work := homeTree(t)
	owners := os.Getenv("GOCACHE")
	f := homeFS(t, work)
	c := f.Confine
	want := filepath.Join(os.Getenv("XDG_CACHE_HOME"), "omabrain", "worker-gocache")
	if c.GoCache != want || c.GoCache == owners {
		t.Fatalf("GoCache = %q, want %q (the owner's is %q)", c.GoCache, want, owners)
	}
	if info, err := os.Stat(want); err != nil || info.Mode().Perm() != 0o700 {
		t.Errorf("the cache folder: %v, %v, want mode 0700", info, err)
	}
	out, err := confinedRun(t, f, "go env GOCACHE")
	if err != nil || out != "exit 0\n"+want+"\n" {
		t.Errorf("out=%q err=%v", out, err)
	}
}

// A worker cache folder that is a link (an earlier worker under a root that
// holds it could make it point at the home folder) or that lies inside root is
// not used: the run takes a cache in scratch.
func TestWorkerGoCacheRefusesALinkOrAFolderInRoot(t *testing.T) {
	base := t.TempDir()
	t.Setenv("XDG_CACHE_HOME", base)
	target, scratch := t.TempDir(), t.TempDir()
	if err := os.MkdirAll(filepath.Join(base, "omabrain"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, filepath.Join(base, "omabrain", "worker-gocache")); err != nil {
		t.Fatal(err)
	}
	if got := workerGoCache(t.TempDir(), t.TempDir(), scratch); got != filepath.Join(scratch, "gocache") {
		t.Errorf("with a linked cache folder: %q", got)
	}
	os.Remove(filepath.Join(base, "omabrain", "worker-gocache"))
	if got := workerGoCache(t.TempDir(), base, scratch); got != filepath.Join(scratch, "gocache") {
		t.Errorf("with the cache folder inside root: %q", got)
	}
	if got := workerGoCache(t.TempDir(), t.TempDir(), scratch); got != filepath.Join(base, "omabrain", "worker-gocache") {
		t.Errorf("a plain cache folder outside root: %q", got)
	}
}
