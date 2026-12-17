package act

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/bmaltais/omabrain/internal/gitfact"
)

// The tests of the home folder of a sandbox: it is empty but for the work
// root. Each uses a scratch folder as HOME. The folder is not under /tmp,
// which the sandbox hides anyway, or the tests would prove nothing.

// homeTree is a scratch home folder (in the package folder, removed at the
// end) with the work root inside it, a secret file, a folder of a sibling, a
// file of git config and a socket that answers. HOME points at it; the Go
// caches, which `go env` takes from HOME, are pinned to where they really are.
func homeTree(t *testing.T) (home, work string) {
	t.Helper()
	for _, name := range []string{"GOCACHE", "GOMODCACHE"} {
		out, err := exec.Command("go", "env", name).Output()
		if err != nil {
			t.Skip("go is not installed")
		}
		t.Setenv(name, strings.TrimSpace(string(out)))
	}
	dir, err := os.MkdirTemp(".", "home-")
	if err != nil {
		t.Skip("no scratch folder outside /tmp:", err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	if home, err = filepath.Abs(dir); err != nil {
		t.Fatal(err)
	}
	if home, err = filepath.EvalSymlinks(home); err != nil {
		t.Fatal(err)
	}
	work = filepath.Join(home, "work")
	for _, d := range []string{work, filepath.Join(home, "sibling")} {
		if err := os.Mkdir(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	write(t, work, "in.txt", "in\n")
	write(t, home, "secret.txt", "a secret\n")
	write(t, filepath.Join(home, "sibling"), "key", "a key\n")
	write(t, home, ".gitconfig", "[user]\n\tname = Test Owner\n\temail = owner@example.com\n")
	listenSocket(t, filepath.Join(home, "ctl.sock"))
	t.Setenv("HOME", home)
	keepGoConfigOut(t)
	return home, work
}

func homeFS(t *testing.T, work string, allowRead ...string) FS {
	t.Helper()
	c, err := NewConfine(work, allowRead)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(c.Close)
	return FS{Root: c.Root, Confine: c}
}

func TestConfinedRunHasAnEmptyHomeBesideTheRoot(t *testing.T) {
	if _, err := exec.LookPath("python3"); err != nil {
		t.Skip("python3 is not installed")
	}
	home, work := homeTree(t)
	ref := filepath.Join(home, "ref")
	if err := os.Mkdir(ref, 0o755); err != nil {
		t.Fatal(err)
	}
	write(t, ref, "data.txt", "ref\n")
	f := homeFS(t, work, ref)
	sock := filepath.Join(home, "ctl.sock")
	connect := "python3 -c '" + connectUnix + "' " + sock
	if out, err := (FS{Root: work}).Run(context.Background(), connect, "", 10*time.Second); err != nil || !strings.Contains(out, "connected") {
		t.Fatalf("connect from outside: %q, %v", out, err)
	}
	if out, err := confinedRun(t, f, connect); err != nil || strings.Contains(out, "connected") {
		t.Errorf("a socket in the home folder answered: %q, %v", out, err)
	}
	for _, line := range []string{"cat " + filepath.Join(home, "secret.txt"), "cat " + filepath.Join(home, "sibling", "key"), "cat ~/.gitconfig"} {
		if out, err := confinedRun(t, f, line); err != nil || !strings.HasPrefix(out, "exit 1\n") || strings.Contains(out, "a secret") || strings.Contains(out, "a key") || strings.Contains(out, "Owner") {
			t.Errorf("%s: %q, %v, want a failure with no content", line, out, err)
		}
	}
	out, err := confinedRun(t, f, "ls -A "+home)
	if err != nil || out != "exit 0\nref\nwork\n" {
		t.Errorf("the home folder holds %q, %v, want the root and the allowed folder only", out, err)
	}
	// The root is the worker's, the allowed folder is readable and the rest of
	// the home folder is not writable.
	out, err = confinedRun(t, f, "cat in.txt "+filepath.Join(ref, "data.txt")+" && echo new > made.txt && touch "+filepath.Join(home, "x")+" 2>&1; echo $?")
	if err != nil || !strings.HasPrefix(out, "exit 0\nin\nref\n") || !strings.HasSuffix(out, "1\n") {
		t.Errorf("out=%q err=%v", out, err)
	}
	if data, err := os.ReadFile(filepath.Join(work, "made.txt")); err != nil || string(data) != "new\n" {
		t.Errorf("the worker's file: %q, %v", data, err)
	}
	if _, err := os.Lstat(filepath.Join(home, "x")); err == nil {
		t.Error("a file was made in the home folder")
	}
}

// TestConfinedRunBuildsAndTestsAGoModule uses the real home folder: the Go
// toolchain, the build cache and the module cache are under it on a machine
// that installs Go for one user (mise, the default GOPATH), and the sandbox
// hides it.
func TestConfinedRunBuildsAndTestsAGoModule(t *testing.T) {
	if _, err := exec.LookPath("go"); err != nil {
		t.Skip("go is not installed")
	}
	tr := newTree(t)
	write(t, tr.root, "go.mod", "module example.com/m\n\ngo 1.20\n")
	write(t, tr.root, "m.go", "package m\n\nfunc Two() int { return 2 }\n")
	write(t, tr.root, "m_test.go", "package m\n\nimport \"testing\"\n\nfunc TestTwo(t *testing.T) {\n\tif Two() != 2 {\n\t\tt.Fatal(Two())\n\t}\n}\n")
	f := tr.fs(t)
	f.Confine.GoCache = warmGoCache // the worker's own cache starts cold
	out, err := confinedRun(t, f, "go test -count=1 ./... 2>&1; GOFLAGS=-mod=mod go vet ./... 2>&1; go build ./... 2>&1")
	if err != nil || !strings.HasPrefix(out, "exit 0\nok  \texample.com/m") || strings.Count(out, "\n") != 2 {
		t.Errorf("go in the sandbox: %q, %v", out, err)
	}
}

func TestConfinedRunCommitsWithTheOwnersIdentity(t *testing.T) {
	_, work := homeTree(t)
	f := homeFS(t, work)
	out, err := confinedRun(t, f, "git init -q && git add -A && git commit -qm x && git log -1 --format='%an <%ae> %cn <%ce>'; env | grep -c '^GIT_.*_NAME=Test Owner$'")
	if err != nil || out != "exit 0\nTest Owner <owner@example.com> Test Owner <owner@example.com>\n2\n" {
		t.Errorf("out=%q err=%v", out, err)
	}
}

// TestConfinedRunSeesTheGitFolderOfAWorktreeAndNothingElse: the usual root is a
// linked worktree, whose git folder is in the main checkout, beside it in the
// home folder. git status must work there, in the run and in the git call that
// omabrain makes after the turn (GitSandbox), and the main checkout's other
// files stay hidden.
func TestConfinedRunSeesTheGitFolderOfAWorktreeAndNothingElse(t *testing.T) {
	home, _ := homeTree(t)
	main := filepath.Join(home, "main")
	if err := os.Mkdir(main, 0o755); err != nil {
		t.Fatal(err)
	}
	write(t, main, "app.go", "package app\n")
	write(t, main, "private.txt", "not for the worker\n")
	work := filepath.Join(home, "wt")
	for _, args := range [][]string{{"init", "-q", "-b", "main"}, {"add", "app.go"}, {"commit", "-qm", "base"}, {"worktree", "add", "-q", work}} {
		git(t, main, args...)
	}
	f := homeFS(t, work)
	out, err := confinedRun(t, f, "touch new.txt; git status --short; cat "+filepath.Join(main, "private.txt")+" 2>&1; ls -A "+home)
	if err != nil || !strings.HasPrefix(out, "exit 0\n?? new.txt\n") || strings.Contains(out, "not for the worker") || strings.Contains(out, "secret.txt") {
		t.Errorf("git status in the run: %q, %v", out, err)
	}
	sb := f.Confine.GitSandbox()
	cmd := exec.Command(sb[0], append(slices.Clone(sb[1:]), "git", "-C", work, "status", "--short")...)
	cmd.Env = gitfact.CleanEnv(os.Environ())
	if got, err := cmd.CombinedOutput(); err != nil || string(got) != "?? new.txt\n" {
		t.Errorf("git status in GitSandbox: %q, %v", got, err)
	}
}

// git runs git in dir, for the setup of a test, in a clean environment.
func git(t *testing.T, dir string, args ...string) {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir, cmd.Env = dir, gitfact.CleanEnv(os.Environ())
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
}
