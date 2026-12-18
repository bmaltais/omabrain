package gitfact

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

var bg = context.Background()

func TestFormat(t *testing.T) {
	tests := []struct {
		name string
		f    Facts
		want string
	}{
		{"one commit, clean", Facts{NewCommits: 1, Subjects: []string{"Fix the typo"}}, "git: 1 new commit (Fix the typo), nothing uncommitted"},
		{"two commits, files left", Facts{NewCommits: 2, Subjects: []string{"b", "a"}, Uncommitted: 4}, "git: 2 new commits (b; a), 4 files uncommitted"},
		{"more than shown", Facts{NewCommits: 5, Subjects: []string{"e", "d", "c"}, Uncommitted: 1}, "git: 5 new commits (e; d; c; and 2 more), 1 file uncommitted"},
		{"no commits, files left", Facts{Uncommitted: 3}, "git: no new commits, 3 files uncommitted"},
		{"a long subject is cut", Facts{NewCommits: 1, Subjects: []string{strings.Repeat("é", 70)}}, "git: 1 new commit (" + strings.Repeat("é", 57) + "...), nothing uncommitted"},
	}
	for _, tc := range tests {
		if got := Format(tc.f); got != tc.want {
			t.Errorf("%s: Format = %q, want %q", tc.name, got, tc.want)
		}
	}
}

// repo makes a scratch repository with one commit. The environment is the
// test's own: no global config, no signing, and no variable that would point
// git at the repository the tests run in.
func repo(t *testing.T) string {
	t.Helper()
	scratchEnv(t)
	dir := t.TempDir()
	run(t, dir, "init", "-q", "-b", "main")
	write(t, dir, "notes.txt", "teh\n")
	run(t, dir, "add", "-A")
	run(t, dir, "commit", "-q", "-m", "first")
	return dir
}

// scratchEnv gives git a home and a configuration of the test's own, and
// removes the variables that would point it at another repository (a test run
// from a git hook has them set).
func scratchEnv(t *testing.T) {
	t.Helper()
	for k := range localEnv {
		t.Setenv(k, "")
		os.Unsetenv(k)
	}
	t.Setenv("HOME", t.TempDir())
	t.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	for _, k := range []string{"GIT_AUTHOR", "GIT_COMMITTER"} {
		t.Setenv(k+"_NAME", "T")
		t.Setenv(k+"_EMAIL", "t@example.com")
	}
}

func run(t *testing.T, dir string, args ...string) {
	t.Helper()
	var out strings.Builder
	if err := gitIn(bg, nil, dir, &out, append([]string{"-c", "commit.gpgsign=false"}, args...)...); err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out.String())
	}
}

func write(t *testing.T, dir, name, text string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, name), []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestTheLineSaysWhatGitSawAndNothingWhenNothingChanged(t *testing.T) {
	dir := repo(t)
	// A stray variable of a hook must not send git to another repository.
	t.Setenv("GIT_DIR", filepath.Join(t.TempDir(), "elsewhere"))
	t.Setenv("GIT_INDEX_FILE", filepath.Join(t.TempDir(), "index"))

	w := Begin(bg, dir)
	if w == nil {
		t.Fatal("Begin = nil in a repository")
	}
	if got := w.Line(bg); got != "" {
		t.Errorf("nothing changed, line = %q", got)
	}

	write(t, dir, "notes.txt", "the\n")
	if got, want := w.Line(bg), "git: no new commits, 1 file uncommitted"; got != want {
		t.Errorf("an edit: line = %q, want %q", got, want)
	}

	write(t, dir, "new.txt", "x\n")
	run(t, dir, "add", "-A")
	run(t, dir, "commit", "-q", "-m", "Fix the typo in notes.txt")
	if got, want := w.Line(bg), "git: 1 new commit (Fix the typo in notes.txt), nothing uncommitted"; got != want {
		t.Errorf("a commit: line = %q, want %q", got, want)
	}

	for _, s := range []string{"two", "three", "four", "five"} {
		write(t, dir, s+".txt", s)
		run(t, dir, "add", "-A")
		run(t, dir, "commit", "-q", "-m", s)
	}
	write(t, dir, "left.txt", "x")
	if got, want := w.Line(bg), "git: 5 new commits (five; four; three; and 2 more), 1 file uncommitted"; got != want {
		t.Errorf("five commits: line = %q, want %q", got, want)
	}
}

// A folder that was already dirty before the turn says nothing until the turn
// changes something: a further edit of a dirty file, or of an untracked one.
func TestAFolderThatWasAlreadyDirtyIsQuietUntilTheTurnChangesIt(t *testing.T) {
	dir := repo(t)
	write(t, dir, "notes.txt", "dirty\n")
	write(t, dir, "untracked.txt", "a")
	w := Begin(bg, dir)
	if got := w.Line(bg); got != "" {
		t.Errorf("line = %q before the turn did anything", got)
	}
	write(t, dir, "notes.txt", "dirtier\n")
	if got, want := w.Line(bg), "git: no new commits, 2 files uncommitted"; got != want {
		t.Errorf("a further edit: line = %q, want %q", got, want)
	}
	w = Begin(bg, dir)
	write(t, dir, "untracked.txt", "a longer text")
	if got := w.Line(bg); got == "" {
		t.Error("an edit of an untracked file was not seen")
	}
}

func TestARepositoryWithNoCommitYet(t *testing.T) {
	scratchEnv(t)
	dir := t.TempDir()
	run(t, dir, "init", "-q", "-b", "main")
	w := Begin(bg, dir)
	write(t, dir, "a.txt", "a")
	run(t, dir, "add", "-A")
	run(t, dir, "commit", "-q", "-m", "first")
	if got, want := w.Line(bg), "git: 1 new commit (first), nothing uncommitted"; got != want {
		t.Errorf("line = %q, want %q", got, want)
	}
}

func TestOutsideARepositoryThereIsNoLine(t *testing.T) {
	t.Setenv("GIT_CEILING_DIRECTORIES", filepath.Dir(t.TempDir()))
	dir := t.TempDir()
	if w := Begin(bg, dir); w != nil || w.Line(bg) != "" {
		t.Errorf("Begin outside git = %v", w)
	}
}

// slowGit puts a `git` that hangs first on PATH, as a repository whose status
// takes minutes does.
func slowGit(t *testing.T) {
	t.Helper()
	bin := t.TempDir()
	if err := os.WriteFile(filepath.Join(bin, "git"), []byte("#!/bin/sh\nexec sleep 4\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
}

// quickly fails the test when f takes the time of a hung git.
func quickly(t *testing.T, what string, f func()) {
	t.Helper()
	start := time.Now()
	f()
	if d := time.Since(start); d > 2*time.Second {
		t.Errorf("%s took %v: git was not stopped", what, d)
	}
}

func TestAHungGitDoesNotHoldTheTurn(t *testing.T) {
	dir := repo(t)
	w := Begin(bg, dir)
	write(t, dir, "notes.txt", "changed\n")
	slowGit(t)

	ctx, cancel := context.WithTimeout(bg, 100*time.Millisecond) // stands for Deadline
	defer cancel()
	quickly(t, "Begin", func() {
		if got := Begin(ctx, dir); got != nil {
			t.Errorf("Begin with a hung git = %v, want nil", got)
		}
	})
	ctx2, cancel2 := context.WithTimeout(bg, 100*time.Millisecond)
	defer cancel2()
	quickly(t, "Line", func() {
		if got := w.Line(ctx2); got != "" {
			t.Errorf("Line with a hung git = %q, want none", got)
		}
	})
}

// Ctrl+C ends the turn's context; git must stop at once and a turn that was
// cancelled shows no line.
func TestACancelledTurnShowsNoLineAndGitIsStopped(t *testing.T) {
	dir := repo(t)
	w := Begin(bg, dir)
	write(t, dir, "notes.txt", "changed\n")
	ctx, cancel := context.WithCancel(bg)
	cancel()
	quickly(t, "Line", func() {
		if got := w.Line(ctx); got != "" {
			t.Errorf("Line after a cancel = %q, want none", got)
		}
	})
	slowGit(t)
	ctx, cancel = context.WithCancel(bg)
	time.AfterFunc(200*time.Millisecond, cancel)
	quickly(t, "Line, cancelled while git runs", func() { _ = w.Line(ctx) })
}

// A rebase and a switch of branch move HEAD onto commits the turn did not make.
func TestAMovedHeadIsNotACountOfSomeoneElsesCommits(t *testing.T) {
	dir := repo(t)
	run(t, dir, "checkout", "-q", "-b", "feature")
	write(t, dir, "feature.txt", "f")
	run(t, dir, "add", "-A")
	run(t, dir, "commit", "-q", "-m", "feature work")
	run(t, dir, "checkout", "-q", "main")
	for _, s := range []string{"m1", "m2", "m3"} {
		write(t, dir, s+".txt", s)
		run(t, dir, "add", "-A")
		run(t, dir, "commit", "-q", "-m", "main "+s)
	}
	run(t, dir, "checkout", "-q", "feature")

	w := Begin(bg, dir)
	old := short(w.was.head)
	run(t, dir, "rebase", "-q", "main")
	got := w.Line(bg)
	if !strings.HasPrefix(got, "git: HEAD moved from "+old+" to ") || !strings.HasSuffix(got, ", nothing uncommitted") || strings.Contains(got, "new commit") {
		t.Errorf("after a rebase: %q", got)
	}

	run(t, dir, "checkout", "-q", "-b", "other", "main~3")
	for _, s := range []string{"o1", "o2"} {
		write(t, dir, s+".txt", s)
		run(t, dir, "add", "-A")
		run(t, dir, "commit", "-q", "-m", "other "+s)
	}
	run(t, dir, "checkout", "-q", "feature")
	w = Begin(bg, dir)
	old = short(w.was.head)
	run(t, dir, "checkout", "-q", "other")
	got = w.Line(bg)
	if !strings.HasPrefix(got, "git: HEAD moved from "+old+" to ") || strings.Contains(got, "new commit") {
		t.Errorf("after a switch of branch: %q", got)
	}

	// A fast-forward is still the commits the turn brought.
	run(t, dir, "checkout", "-q", "-b", "ahead")
	w = Begin(bg, dir)
	write(t, dir, "ahead.txt", "a")
	run(t, dir, "add", "-A")
	run(t, dir, "commit", "-q", "-m", "ahead 1")
	if got, want := w.Line(bg), "git: 1 new commit (ahead 1), nothing uncommitted"; got != want {
		t.Errorf("a commit on a branch: %q, want %q", got, want)
	}
}

func TestHeadThatNamesNoCommitAnymore(t *testing.T) {
	dir := repo(t)
	w := Begin(bg, dir)
	old := short(w.was.head)
	run(t, dir, "checkout", "-q", "--orphan", "fresh")
	run(t, dir, "rm", "-q", "-rf", ".")
	if got, want := w.Line(bg), "git: HEAD moved from "+old+" to no commit, nothing uncommitted"; got != want {
		t.Errorf("line = %q, want %q", got, want)
	}
}

func TestFormatOfAMovedHead(t *testing.T) {
	got := Format(Facts{MovedFrom: "abc1234", MovedTo: "def5678", Uncommitted: 2})
	if want := "git: HEAD moved from abc1234 to def5678, 2 files uncommitted"; got != want {
		t.Errorf("Format = %q, want %q", got, want)
	}
}

// The person's own setting wins: a repository that hides untracked files (a
// dotfiles repository in the home folder) must not be walked for them.
func TestShowUntrackedFilesNoIsHonoured(t *testing.T) {
	dir := repo(t)
	run(t, dir, "config", "status.showUntrackedFiles", "no")
	w := Begin(bg, dir)
	write(t, dir, "new.txt", "x")
	if err := os.MkdirAll(filepath.Join(dir, "pkg"), 0o755); err != nil {
		t.Fatal(err)
	}
	write(t, dir, "pkg/a.go", "x")
	if got := w.Line(bg); got != "" {
		t.Errorf("an untracked file of a repository that hides them: line = %q", got)
	}
}

// An untracked folder is one line of git's status, and several files.
func TestAnUntrackedFolderCountsItsFiles(t *testing.T) {
	dir := repo(t)
	w := Begin(bg, dir)
	if err := os.MkdirAll(filepath.Join(dir, "pkg"), 0o755); err != nil {
		t.Fatal(err)
	}
	write(t, dir, "pkg/a.go", "a")
	write(t, dir, "pkg/b.go", "b")
	write(t, dir, ".gitignore", "*.log\n")
	write(t, dir, "pkg/c.log", "ignored")
	if got, want := w.Line(bg), "git: no new commits, 3 files uncommitted"; got != want { // a.go, b.go, .gitignore
		t.Errorf("line = %q, want %q", got, want)
	}
	// A later edit inside the folder shows, though the status line does not change.
	w = Begin(bg, dir)
	write(t, dir, "pkg/a.go", "a longer text")
	if got := w.Line(bg); got == "" {
		t.Error("an edit of a file in an untracked folder was not seen")
	}
}

// The fingerprint covers what the status covers, the whole repository, and
// not only the folder the turn works in.
func TestAnEditOutsideTheWorkingFolderIsSeen(t *testing.T) {
	dir := repo(t)
	sub := filepath.Join(dir, "sub")
	if err := os.MkdirAll(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	write(t, dir, "outside.txt", "a")
	w := Begin(bg, sub)
	write(t, dir, "outside.txt", "a longer text")
	if got := w.Line(bg); got == "" {
		t.Error("an edit of an untracked file outside the working folder was not seen")
	}
}

// omabrain's own state folder gets the transcript while the turn runs; it is
// not something the turn left.
func TestTheStateFolderIsLeftOut(t *testing.T) {
	dir := repo(t)
	state := filepath.Join(dir, ".local", "state", "omabrain")
	if err := os.MkdirAll(state, 0o755); err != nil {
		t.Fatal(err)
	}
	write(t, state, "outcomes.jsonl", "a")
	w := Begin(bg, dir, state)
	write(t, state, "outcomes.jsonl", "a longer line")
	write(t, state, "new.jsonl", "x")
	if got := w.Line(bg); got != "" {
		t.Errorf("a file in the state folder changed: line = %q", got)
	}
	write(t, dir, "real.txt", "x")
	if got, want := w.Line(bg), "git: no new commits, 1 file uncommitted"; got != want {
		t.Errorf("line = %q, want %q", got, want)
	}
	// A folder outside the repository is no business of the pathspec.
	if w := Begin(bg, dir, t.TempDir()); w == nil {
		t.Error("Begin = nil with a skipped folder outside the repository")
	}
}

func TestARenameIsOneFile(t *testing.T) {
	dir := repo(t)
	w := Begin(bg, dir)
	run(t, dir, "mv", "notes.txt", "renamed.txt")
	if got, want := w.Line(bg), "git: no new commits, 1 file uncommitted"; got != want {
		t.Errorf("line = %q, want %q", got, want)
	}
}

func TestIdentityIsThePersonsGitConfigAsTheVariablesGitCommitsWith(t *testing.T) {
	dir := t.TempDir()
	quiet := []string{"GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_NOSYSTEM=1", "PATH=" + os.Getenv("PATH")}
	for _, args := range [][]string{{"init", "-q"}, {"config", "user.name", "A B"}, {"config", "user.email", "a@b.c"}} {
		cmd := exec.Command("git", args...)
		cmd.Dir, cmd.Env = dir, quiet
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	got := Identity(dir, append(quiet, "GIT_DIR=/nowhere")) // a GIT_DIR of the caller's does not point git away from dir
	want := []string{"GIT_AUTHOR_NAME=A B", "GIT_COMMITTER_NAME=A B", "GIT_AUTHOR_EMAIL=a@b.c", "GIT_COMMITTER_EMAIL=a@b.c"}
	slices.Sort(got)
	slices.Sort(want)
	if !slices.Equal(got, want) {
		t.Errorf("identity = %v, want %v", got, want)
	}
	if got := Identity(t.TempDir(), quiet); got != nil {
		t.Errorf("a folder with no identity gives %v", got)
	}
}
