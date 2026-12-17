// Package gitfact tells the person, from git itself, what a turn left in a
// repository: the commits it made and the files it left uncommitted. A brain's
// own report can be wrong about both (docs/terminal.md, "The git line"); this
// line is not the brain's.
//
// Begin takes a snapshot before the turn, Watch.Line compares after it. Format
// is pure; the rest runs git.
package gitfact

import (
	"crypto/sha256"
	"fmt"
	"hash"
	"io"
	"os"
	"os/exec"
	"strconv"
	"strings"
)

// MaxSubjects is how many commit subjects the line shows.
const MaxSubjects = 3

// maxSubject is the longest a shown subject is, in bytes of runes counted below.
const maxSubject = 60

// maxUntracked is how many untracked files the snapshot looks at: it stats
// each one, and a folder of data must not slow a turn.
const maxUntracked = 5000

// Facts is what git says a turn left.
type Facts struct {
	NewCommits  int      // commits since the turn started
	Subjects    []string // the newest NewCommits' subjects, at most MaxSubjects
	Uncommitted int      // files changed and not committed, untracked ones included
}

// Format is the one line under a turn's last say, such as
// "git: 2 new commits (Fix the typo; Add a test), 1 file uncommitted".
func Format(f Facts) string {
	commits := "no new commits"
	switch {
	case f.NewCommits == 1:
		commits = "1 new commit"
	case f.NewCommits > 1:
		commits = fmt.Sprintf("%d new commits", f.NewCommits)
	}
	if len(f.Subjects) > 0 {
		shown := make([]string, len(f.Subjects))
		for i, s := range f.Subjects {
			shown[i] = shorten(s)
		}
		more := ""
		if f.NewCommits > len(shown) {
			more = fmt.Sprintf("; and %d more", f.NewCommits-len(shown))
		}
		commits += " (" + strings.Join(shown, "; ") + more + ")"
	}
	left := "nothing uncommitted"
	switch {
	case f.Uncommitted == 1:
		left = "1 file uncommitted"
	case f.Uncommitted > 1:
		left = fmt.Sprintf("%d files uncommitted", f.Uncommitted)
	}
	return "git: " + commits + ", " + left
}

func shorten(s string) string {
	r := []rune(strings.TrimSpace(s))
	if len(r) > maxSubject {
		return string(r[:maxSubject-3]) + "..."
	}
	return string(r)
}

// Watch is a folder in a git repository, as it was when a turn started. A nil
// Watch (the folder is not in a repository, or git is missing) has no line.
type Watch struct {
	dir      string
	head     string // the commit HEAD named; "" in a repository with no commit
	tree     string // a fingerprint of the uncommitted changes
	uncommit int
}

// Begin snapshots dir. It returns nil outside a git work tree.
func Begin(dir string) *Watch {
	var out strings.Builder
	if err := git(dir, &out, "rev-parse", "--is-inside-work-tree"); err != nil || strings.TrimSpace(out.String()) != "true" {
		return nil
	}
	w := &Watch{dir: dir}
	w.head, w.tree, w.uncommit = look(dir)
	return w
}

// look reads HEAD, a fingerprint of the uncommitted changes, and their count.
func look(dir string) (head, tree string, uncommitted int) {
	var out strings.Builder
	if git(dir, &out, "rev-parse", "--verify", "-q", "HEAD") == nil {
		head = strings.TrimSpace(out.String())
	}
	sum := sha256.New()
	out.Reset()
	if git(dir, &out, "status", "--porcelain=v1", "-uall") == nil {
		for _, l := range strings.Split(out.String(), "\n") {
			if l != "" {
				uncommitted++
			}
		}
		io.WriteString(sum, out.String())
	}
	// The status names a file but not what is in it, so the changes of tracked
	// files are hashed, and untracked files by size and time.
	diff := []string{"diff"}
	if head != "" {
		diff = append(diff, "HEAD")
	}
	_ = git(dir, sum, append(diff, "--")...)
	untracked(dir, sum)
	return head, fmt.Sprintf("%x", sum.Sum(nil)), uncommitted
}

func untracked(dir string, sum hash.Hash) {
	var out strings.Builder
	if git(dir, &out, "ls-files", "-o", "--exclude-standard", "-z") != nil {
		return
	}
	for i, p := range strings.Split(out.String(), "\x00") {
		if i == maxUntracked {
			return
		}
		if info, err := os.Lstat(dir + "/" + p); p != "" && err == nil {
			fmt.Fprintf(sum, "%s %d %d\n", p, info.Size(), info.ModTime().UnixNano())
		}
	}
}

// Line is the line to show now: "" when the turn changed nothing git can see,
// that is, HEAD and the uncommitted changes are as they were.
func (w *Watch) Line() string {
	if w == nil {
		return ""
	}
	head, tree, n := look(w.dir)
	if head == w.head && tree == w.tree {
		return ""
	}
	f := Facts{Uncommitted: n}
	if head != "" && head != w.head {
		f.NewCommits, f.Subjects = commitsSince(w.dir, w.head)
	}
	return Format(f)
}

// commitsSince counts the commits of HEAD that after does not hold, and names
// the newest few. With no earlier commit, that is every commit.
func commitsSince(dir, after string) (int, []string) {
	rng := "HEAD"
	if after != "" {
		rng = after + "..HEAD"
	}
	var out strings.Builder
	n := 0
	if git(dir, &out, "rev-list", "--count", rng) == nil {
		n, _ = strconv.Atoi(strings.TrimSpace(out.String()))
	}
	out.Reset()
	var subjects []string
	if git(dir, &out, "log", "--format=%s", "-n", strconv.Itoa(MaxSubjects), rng) == nil {
		for _, s := range strings.Split(out.String(), "\n") {
			if s != "" {
				subjects = append(subjects, s)
			}
		}
	}
	return n, subjects
}

// localEnv are the variables git sets for the repository it works in
// (`git rev-parse --local-env-vars`). One left in omabrain's environment, by a
// hook that runs it, would point git at the wrong repository.
var localEnv = map[string]bool{
	"GIT_ALTERNATE_OBJECT_DIRECTORIES": true, "GIT_CONFIG": true, "GIT_CONFIG_PARAMETERS": true, "GIT_CONFIG_COUNT": true,
	"GIT_OBJECT_DIRECTORY": true, "GIT_DIR": true, "GIT_WORK_TREE": true, "GIT_IMPLICIT_WORK_TREE": true,
	"GIT_GRAFT_FILE": true, "GIT_INDEX_FILE": true, "GIT_NO_REPLACE_OBJECTS": true, "GIT_REPLACE_REF_BASE": true,
	"GIT_PREFIX": true, "GIT_SHALLOW_FILE": true, "GIT_COMMON_DIR": true,
}

// git runs `git args...` in dir and writes its output to out. The package only
// reads with it (the tests also commit).
func git(dir string, out io.Writer, args ...string) error {
	cmd := exec.Command("git", append([]string{"--no-optional-locks"}, args...)...)
	cmd.Dir, cmd.Stdout = dir, out
	for _, kv := range os.Environ() {
		if name, _, _ := strings.Cut(kv, "="); !localEnv[name] {
			cmd.Env = append(cmd.Env, kv)
		}
	}
	return cmd.Run()
}
