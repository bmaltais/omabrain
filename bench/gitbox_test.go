package main

// The worker owns its .git, so what grading reads from it is read as data and
// refused when it points away. These tests play a worker that points its refs at
// a file of the owner's or leaves a pipe where a file belongs.

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

const someID = "0123456789abcdef0123456789abcdef01234567"

// scratchClone is a folder with a .git that holds HEAD and nothing else.
func scratchClone(t *testing.T, head string) (wt, gd string) {
	t.Helper()
	wt = t.TempDir()
	gd = filepath.Join(wt, ".git")
	write(t, filepath.Join(gd, "HEAD"), head)
	return wt, gd
}

func TestAWorkerHeadIsNotReadThroughALinkOnTheWay(t *testing.T) {
	t.Parallel()
	wt, gd := scratchClone(t, "ref: refs/heads/main\n")
	outside := t.TempDir()
	write(t, filepath.Join(outside, "heads/main"), someID+"\n")
	if err := os.Symlink(outside, filepath.Join(gd, "refs")); err != nil {
		t.Fatal(err)
	}
	if id, err := workerHead(wt); err == nil {
		t.Errorf("a refs folder linked outside the clone was read: %s", id)
	}
}

func TestAWorkerHeadErrorHoldsNoFileContents(t *testing.T) {
	t.Parallel()
	for name, tc := range map[string]struct{ head, ref string }{
		"ref file":  {"ref: refs/heads/main\n", "TOPSECRET-ref\n"},
		"HEAD file": {"TOPSECRET-head\n", ""},
	} {
		t.Run(name, func(t *testing.T) {
			wt, gd := scratchClone(t, tc.head)
			if tc.ref != "" {
				write(t, filepath.Join(gd, "refs/heads/main"), tc.ref)
			}
			_, err := workerHead(wt)
			if err == nil {
				t.Fatal("not a commit, and no error")
			}
			if strings.Contains(err.Error(), "TOPSECRET") {
				t.Errorf("the error holds the file's contents: %v", err)
			}
		})
	}
}

func TestAPipeWhereHeadShouldBeDoesNotHangGrading(t *testing.T) {
	t.Parallel()
	wt, gd := scratchClone(t, "")
	if err := os.Remove(filepath.Join(gd, "HEAD")); err != nil {
		t.Fatal(err)
	}
	if err := syscall.Mkfifo(filepath.Join(gd, "HEAD"), 0o644); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { _, err := workerHead(wt); done <- err }()
	select {
	case err := <-done:
		if err == nil {
			t.Error("a pipe is no HEAD")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("reading a pipe as HEAD hung")
	}
}

func TestAFileSmallerThanTheCapIsReadWhole(t *testing.T) {
	t.Parallel()
	wt, _ := scratchClone(t, someID+"\n")
	if id, err := workerHead(wt); err != nil || id != someID {
		t.Errorf("a plain HEAD: %q %v", id, err)
	}
}

func TestACommitListSaysWhyItIsUnknown(t *testing.T) {
	t.Parallel()
	wt, _, runBase, _, _, _ := startMini(t, true)
	g := gradeGit{dir: gradeGitDir(wt), wt: wt, base: runBase}
	got := commitList(g, "", os.ErrPermission)
	if !strings.HasPrefix(got, "commits unknown: ") || !strings.Contains(got, os.ErrPermission.Error()) {
		t.Errorf("a HEAD that could not be read: %q", got)
	}
	// A HEAD that cannot be read after the check is just as unknown.
	write(t, filepath.Join(wt, ".git/HEAD"), "garbage\n")
	if got := commitList(g, runBase, nil); !strings.HasPrefix(got, "commits unknown: ") {
		t.Errorf("a HEAD that cannot be read now: %q", got)
	}
	write(t, filepath.Join(wt, ".git/HEAD"), runBase+"\n")
	if got := commitList(g, runBase, nil); got != "(none)" {
		t.Errorf("no commit past the base: %q", got)
	}
}

func TestControlCharactersNeverReachTheTerminalOrCheckTxt(t *testing.T) {
	t.Parallel()
	in := "ok\ttab\nline \x1b[2Jclear \x1b]0;title\x07 c1\u009b31m del\x7f nul\x00 bad\xff end\r\n"
	got := plainText(in)
	for _, r := range got {
		if r == '\n' || r == '\t' {
			continue
		}
		if r < 0x20 || r == 0x7f || (r >= 0x80 && r <= 0x9f) || r == 0xfffd {
			t.Fatalf("control character %U kept: %q", r, got)
		}
	}
	if !strings.Contains(got, "ok\ttab\nline ") || !strings.Contains(got, "clear") {
		t.Errorf("the text itself must stay: %q", got)
	}
}

func TestARelativeResultsFolderIsMadeAbsoluteAtParseTime(t *testing.T) {
	repo, bin, results := fixture(t, []fixtureTask{{"c2", 2, true, false}})
	t.Chdir(filepath.Dir(results))
	if err := runT([]string{"--brain", "fake", "--bin", bin, "--repo", repo, "--results", "results", "--style", "worker", "--runs", "1"}); err != nil {
		t.Fatal(err)
	}
	rs := readBatch(t, results, "fake")
	if len(rs) != 1 || !filepath.IsAbs(rs[0].Worktree) || !rs[0].Pass() {
		t.Fatalf("a run under a relative --results: %+v", rs)
	}
	checker := filepath.Join(t.TempDir(), "omabrain-check")
	if err := os.WriteFile(checker, script(fakeChecker, map[string]string{"LOG": fakeLog(checker), "HANG": "0"}), 0o755); err != nil {
		t.Fatal(err)
	}
	var buf bytes.Buffer
	if err := checkT(&buf, []string{"--results", "results/fake", "--run", rs[0].ID, "--repo", repo, "--bin", checker, "--limit", "5s"}); err != nil {
		t.Fatal(err)
	}
	if out := buf.String(); !strings.Contains(out, "sonnet check") {
		t.Errorf("the check under a relative --results: %s", out)
	}
}
