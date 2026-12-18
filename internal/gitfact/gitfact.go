// Package gitfact tells the person, from git itself, what a turn left in a
// repository: the commits HEAD gained since the turn started and the files it
// left uncommitted. A brain's own report can be wrong about both
// (docs/terminal.md, "The git line"); this line is not the brain's. The person
// may also commit from another terminal while a turn runs, and the line then
// counts those commits too: it reports what git shows, not who made it.
//
// Begin takes a snapshot before the turn, Watch.Line compares after it. Format
// is pure; the rest runs git, each call under a deadline and the turn's
// context, so that a slow repository costs the person a few seconds at most
// and Ctrl+C stops it.
package gitfact

import (
	"bytes"
	"context"
	"crypto/sha256"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// Deadline is how long Begin, and Line, may take for all their git calls. A
// call that passes it is killed and the line is left out: the status of a
// folder inside a home-folder repository, or of a modified file of 1 GB, can
// take minutes, and the person must not wait on a line for that.
const Deadline = 3 * time.Second

// MaxSubjects is how many commit subjects the line shows.
const MaxSubjects = 3

// maxSubject is the longest a shown subject is, in bytes of runes counted below.
const maxSubject = 60

// maxFiles is how many changed files the snapshot looks at: it stats each one,
// and a folder of data must not slow a turn. Past it the count stops growing.
const maxFiles = 5000

// listCap is how many bytes of an untracked-file list are read: enough for
// maxFiles names; git is stopped after it.
const listCap = 1 << 20

// Facts is what git says a turn left.
type Facts struct {
	NewCommits  int      // commits HEAD gained since the turn started
	Subjects    []string // the newest NewCommits' subjects, at most MaxSubjects
	Uncommitted int      // files changed and not committed, untracked ones included

	// MovedFrom is set when HEAD is no longer a descendant of the commit it
	// named when the turn started (a rebase, a switch of branch, a reset, an
	// amend): its commits are not the turn's, so they are not counted.
	// MovedTo is "" when HEAD names no commit.
	MovedFrom, MovedTo string
}

// Format is the one line under a turn's last say, such as
// "git: 2 new commits (Fix the typo; Add a test), 1 file uncommitted".
func Format(f Facts) string {
	commits, subjects, left := f.Parts()
	return "git: " + commits + subjects + ", " + left
}

// Line is Format of f, and "" when there are no facts to show.
func (f *Facts) Line() string {
	if f == nil {
		return ""
	}
	return Format(*f)
}

// Parts are the pieces of the line, for a display that styles them: what
// became of the commits, the subjects of the new ones (" (a; b)", or ""), and
// what is left uncommitted.
func (f Facts) Parts() (commits, subjects, left string) {
	commits = "no new commits"
	switch {
	case f.MovedFrom != "":
		to := f.MovedTo
		if to == "" {
			to = "no commit"
		}
		commits = "HEAD moved from " + f.MovedFrom + " to " + to
	case f.NewCommits == 1:
		commits = "1 new commit"
	case f.NewCommits > 1:
		commits = fmt.Sprintf("%d new commits", f.NewCommits)
	}
	if len(f.Subjects) > 0 && f.MovedFrom == "" {
		shown := make([]string, len(f.Subjects))
		for i, s := range f.Subjects {
			shown[i] = shorten(s)
		}
		more := ""
		if f.NewCommits > len(shown) {
			more = fmt.Sprintf("; and %d more", f.NewCommits-len(shown))
		}
		subjects = " (" + strings.Join(shown, "; ") + more + ")"
	}
	left = "nothing uncommitted"
	switch {
	case f.Uncommitted == 1:
		left = "1 file uncommitted"
	case f.Uncommitted > 1:
		left = fmt.Sprintf("%d files uncommitted", f.Uncommitted)
	}
	return commits, subjects, left
}

func shorten(s string) string {
	r := []rune(strings.TrimSpace(s))
	if len(r) > maxSubject {
		return string(r[:maxSubject-3]) + "..."
	}
	return string(r)
}

// state is what a look finds.
type state struct {
	head  string // the commit HEAD names; "" in a repository with no commit
	tree  string // a fingerprint of the uncommitted changes
	files int    // how many files they are
}

// Watch is a repository, as it was when a turn started. A nil Watch (the
// folder is not in a repository, git is missing, or git was too slow) has no
// line.
type Watch struct {
	top     string   // the work tree's root; every git call runs there
	skip    []string // pathspecs that leave the skipped folders out
	sandbox []string // the command that prefixes every git call; nil for none
	was     state
}

// Begin snapshots the repository that holds dir. It returns nil outside a git
// work tree, and when git does not answer within Deadline or ctx ends. The
// folders in skip (omabrain's own state folder, which a turn writes its
// transcript in) are left out of the snapshot, and so of the line.
func Begin(ctx context.Context, dir string, skip ...string) *Watch {
	return BeginIn(ctx, nil, dir, skip...)
}

// BeginIn is Begin for a repository that a worker may have changed (a confined
// turn): every git call is prefixed with sandbox, a command that runs it
// without write access, so that a config, hook, fsmonitor or filter the worker
// planted in the repository runs in it and not with omabrain's rights. With no
// sandbox it is Begin.
func BeginIn(ctx context.Context, sandbox []string, dir string, skip ...string) *Watch {
	ctx, cancel := context.WithTimeout(ctx, Deadline)
	defer cancel()
	var out strings.Builder
	if gitIn(ctx, sandbox, dir, &out, "rev-parse", "--show-toplevel") != nil {
		return nil
	}
	w := &Watch{top: strings.TrimRight(out.String(), "\r\n"), sandbox: sandbox}
	for _, s := range skip {
		if rel := within(w.top, s); rel != "" {
			w.skip = append(w.skip, ":(top,exclude,literal)"+rel)
		}
	}
	var err error
	if w.was, err = look(ctx, w.sandbox, w.top, w.skip); err != nil {
		return nil
	}
	return w
}

// within is dir's path relative to top, or "" when dir is not inside top.
func within(top, dir string) string {
	if dir == "" {
		return ""
	}
	if real, err := filepath.EvalSymlinks(dir); err == nil {
		dir = real
	}
	rel, err := filepath.Rel(top, dir)
	if err != nil || rel == "." || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return ""
	}
	return filepath.ToSlash(rel)
}

// look reads HEAD and the uncommitted changes. The fingerprint is git's own
// status (honouring the person's showUntrackedFiles) and the size and time of
// each file it names, since a status does not say what is in a file; no file
// is read and nothing is diffed, so a 1 GB file costs a stat.
func look(ctx context.Context, sb []string, top string, skip []string) (state, error) {
	var st state
	var out strings.Builder
	if err := gitIn(ctx, sb, top, &out, "rev-parse", "--verify", "-q", "HEAD"); err == nil {
		st.head = strings.TrimSpace(out.String())
	} else if ctx.Err() != nil {
		return st, ctx.Err()
	}
	out.Reset()
	args := []string{"status", "--porcelain=v1", "-z"}
	if len(skip) > 0 {
		args = append(args, "--", ":/") // an exclusion needs something to exclude from
		args = append(args, skip...)
	}
	if err := gitIn(ctx, sb, top, &out, args...); err != nil {
		return st, err
	}
	status := out.String()
	files, dirs := entries(status)
	if len(dirs) > 0 {
		// An untracked folder is one line of the status; its files are what the
		// person counts. Only these folders are listed, never the whole tree.
		more, err := untracked(ctx, sb, top, dirs, skip)
		if err != nil {
			return st, err
		}
		files = append(files, more...)
	}
	sum := sha256.New()
	io.WriteString(sum, status)
	for i, p := range files {
		if i == maxFiles {
			break
		}
		if info, err := os.Lstat(filepath.Join(top, p)); err == nil {
			fmt.Fprintf(sum, "%s %d %d\n", p, info.Size(), info.ModTime().UnixNano())
		} else {
			fmt.Fprintf(sum, "%s gone\n", p)
		}
	}
	st.files, st.tree = len(files), fmt.Sprintf("%x", sum.Sum(nil))
	return st, nil
}

// entries splits the NUL-separated `status --porcelain=v1 -z` into the files
// it names and the untracked folders (a name ending in "/"). A rename is one
// file: its entry is followed by the old name, which is skipped.
func entries(status string) (files, dirs []string) {
	fields := strings.Split(status, "\x00")
	for i := 0; i < len(fields); i++ {
		f := fields[i]
		if len(f) < 4 {
			continue
		}
		code, p := f[:2], f[3:]
		if strings.ContainsAny(code, "RC") {
			i++
		}
		if code == "??" && strings.HasSuffix(p, "/") {
			dirs = append(dirs, p)
		} else {
			files = append(files, p)
		}
	}
	return files, dirs
}

// untracked lists the files git does not ignore inside the untracked folders.
func untracked(ctx context.Context, sb []string, top string, dirs, skip []string) ([]string, error) {
	args := []string{"ls-files", "-o", "--exclude-standard", "-z", "--"}
	for _, d := range dirs {
		args = append(args, ":(top,literal)"+d)
	}
	args = append(args, skip...)
	var list capWriter
	// A list that fills the cap stops git, which is not a failure.
	if err := gitIn(ctx, sb, top, &list, args...); err != nil && !list.full {
		return nil, err
	}
	names := strings.Split(list.buf.String(), "\x00")
	if list.full {
		names = names[:len(names)-1] // the last name may be cut
	}
	var files []string
	for _, n := range names {
		if n != "" && len(files) < maxFiles {
			files = append(files, n)
		}
	}
	return files, nil
}

// capWriter keeps the first listCap bytes written to it and then refuses more,
// which makes git stop.
type capWriter struct {
	buf  bytes.Buffer
	full bool
}

func (c *capWriter) Write(p []byte) (int, error) {
	room := listCap - c.buf.Len()
	if len(p) > room {
		c.buf.Write(p[:room])
		c.full = true
		return room, io.ErrShortWrite
	}
	return c.buf.Write(p)
}

// Describe says the branch of the repository that holds dir, and how many
// files it has changed (untracked ones included). ok is false outside a
// repository, and when git does not answer within Deadline. The environment
// block of a turn shows it, read once per turn.
func Describe(ctx context.Context, dir string) (branch string, files int, ok bool) {
	ctx, cancel := context.WithTimeout(ctx, Deadline)
	defer cancel()
	var out strings.Builder
	if gitIn(ctx, nil, dir, &out, "rev-parse", "--show-toplevel") != nil {
		return "", 0, false
	}
	top := strings.TrimRight(out.String(), "\r\n")
	out.Reset()
	branch = "detached HEAD"
	if gitIn(ctx, nil, top, &out, "symbolic-ref", "--short", "-q", "HEAD") == nil {
		branch = strings.TrimSpace(out.String())
	}
	st, err := look(ctx, nil, top, nil)
	if err != nil {
		return "", 0, false
	}
	return branch, st.files, true
}

// Line is the line to show now, "" when there are no facts.
func (w *Watch) Line(ctx context.Context) string { return w.Facts(ctx).Line() }

// Facts is what to show now: nil when the turn changed nothing git can see
// (HEAD and the uncommitted changes are as they were), when git did not answer
// within Deadline, and when ctx has ended: a turn that was cancelled shows no
// line.
func (w *Watch) Facts(ctx context.Context) *Facts {
	if w == nil {
		return nil
	}
	ctx, cancel := context.WithTimeout(ctx, Deadline)
	defer cancel()
	now, err := look(ctx, w.sandbox, w.top, w.skip)
	if err != nil || now == w.was {
		return nil
	}
	f := Facts{Uncommitted: now.files}
	if now.head != w.was.head {
		switch {
		case now.head == "":
			f.MovedFrom = short(w.was.head)
		case w.was.head == "":
			f.NewCommits, f.Subjects = commitsSince(ctx, w.sandbox, w.top, "")
		case gitIn(ctx, w.sandbox, w.top, io.Discard, "merge-base", "--is-ancestor", w.was.head, "HEAD") == nil:
			f.NewCommits, f.Subjects = commitsSince(ctx, w.sandbox, w.top, w.was.head)
		default: // not a descendant, or git could not tell: the commits are not the turn's
			f.MovedFrom, f.MovedTo = short(w.was.head), short(now.head)
		}
	}
	if ctx.Err() != nil {
		return nil
	}
	return &f
}

func short(commit string) string { return commit[:min(len(commit), 7)] }

// commitsSince counts the commits of HEAD that after does not hold, and names
// the newest few. With no earlier commit, that is every commit.
func commitsSince(ctx context.Context, sb []string, dir, after string) (int, []string) {
	rng := "HEAD"
	if after != "" {
		rng = after + "..HEAD"
	}
	var out strings.Builder
	n := 0
	if gitIn(ctx, sb, dir, &out, "rev-list", "--count", rng) == nil {
		n, _ = strconv.Atoi(strings.TrimSpace(out.String()))
	}
	out.Reset()
	var subjects []string
	if gitIn(ctx, sb, dir, &out, "log", "--format=%s", "-n", strconv.Itoa(MaxSubjects), rng) == nil {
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

// waitDelay is how long a killed git may keep the call waiting on its output
// pipe (a child of git holds it open past the kill).
const waitDelay = 500 * time.Millisecond

// gitIn runs `git args...` in dir and writes its output to out. It ends with
// ctx. The package only reads with it (the tests also commit). With a sandbox, its command and arguments come first.
func gitIn(ctx context.Context, sandbox []string, dir string, out io.Writer, args ...string) error {
	argv := append(append(append([]string{}, sandbox...), "git", "--no-optional-locks"), args...)
	cmd := exec.CommandContext(ctx, argv[0], argv[1:]...)
	cmd.Dir, cmd.Stdout, cmd.WaitDelay = dir, out, waitDelay
	cmd.Env = CleanEnv(os.Environ())
	return cmd.Run()
}

// CleanEnv is environ without the variables that point git at a repository.
func CleanEnv(environ []string) []string {
	var out []string
	for _, kv := range environ {
		if name, _, _ := strings.Cut(kv, "="); !localEnv[name] {
			out = append(out, kv)
		}
	}
	return out
}

// Identity is the person's name and email from git config in dir, as the
// variables that git commits with (GIT_AUTHOR_* and GIT_COMMITTER_*), read from
// the environment environ gives git (its global config, and the repository's).
// A process whose home folder is not the person's cannot read ~/.gitconfig, and
// a commit with no identity fails; it is read here, before that process starts,
// and before anything it runs can plant a config in dir. It is nil when git says none.
func Identity(dir string, environ []string) []string {
	cmd := exec.Command("git", "config", "--get-regexp", `^user\.(name|email)$`)
	cmd.Dir, cmd.Env = dir, CleanEnv(environ)
	out, err := cmd.Output()
	if err != nil {
		return nil
	}
	var ids []string
	for _, line := range strings.Split(string(out), "\n") {
		key, val, _ := strings.Cut(line, " ")
		if val = strings.TrimSpace(val); val == "" {
			continue
		}
		switch key {
		case "user.name":
			ids = append(ids, "GIT_AUTHOR_NAME="+val, "GIT_COMMITTER_NAME="+val)
		case "user.email":
			ids = append(ids, "GIT_AUTHOR_EMAIL="+val, "GIT_COMMITTER_EMAIL="+val)
		}
	}
	return ids
}
