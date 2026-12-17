package main

// Grading reads the worker's tree, and the worker owns its .git: a config line
// (core.fsmonitor, a filter, a textconv or diff.external driver) runs a program
// of its choice the moment the bench runs `git status` or `git diff` there, as
// the owner, and `update-index --assume-unchanged` or `git replace` can hide an
// edit from the diff. So the bench never asks the worker's repository about its
// work. gradeGit is a git directory the bench owns, made from the run base
// before the worker starts: the diff is the worker's folder, read as plain
// files, against the base commit in that directory. The worker's .git is
// never read for the patch, the paths, the line counts or the lost tests.

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
)

// gradeGit is the bench's own git directory for one run.
type gradeGit struct {
	dir  string // the bare repository, outside the clone
	wt   string // the worker's folder, read as files
	base string // the run base commit in dir; "" when there is none
}

// gitEnv is the environment of every git call on a worker's folder: nothing
// from the owner's GIT_* variables, no system or global config, no attributes
// of the system, and a private index.
func gitEnv(index string) []string {
	var env []string
	for _, kv := range os.Environ() {
		if !strings.HasPrefix(kv, "GIT_") {
			env = append(env, kv)
		}
	}
	env = append(env, "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL=/dev/null", "GIT_ATTR_NOSYSTEM=1", "GIT_OPTIONAL_LOCKS=0", "GIT_TERMINAL_PROMPT=0", "GIT_NO_REPLACE_OBJECTS=1", "GIT_NO_LAZY_FETCH=1")
	if index != "" {
		env = append(env, "GIT_INDEX_FILE="+index)
	}
	return env
}

// gitFlags switch off every config key that runs a program, and the owner's
// ignore and attribute files.
var gitFlags = []string{"-c", "core.fsmonitor=", "-c", "core.hooksPath=/dev/null", "-c", "core.attributesFile=/dev/null",
	"-c", "core.excludesFile=/dev/null", "-c", "core.untrackedCache=false", "-c", "log.showSignature=false", "-c", "core.pager=cat"}

// runGit runs git with the program-running keys off, in dir, and returns its
// stdout; its stderr joins the error.
func runGit(dir string, env []string, args ...string) (string, error) {
	c := exec.Command("git", append(append([]string{}, gitFlags...), args...)...)
	c.Dir = dir
	c.Env = env
	var stderr strings.Builder
	c.Stderr = &stderr
	out, err := c.Output()
	if err != nil {
		err = fmt.Errorf("git %s: %w: %s", args[0], err, strings.TrimSpace(stderr.String()))
	}
	return string(out), err
}

// newGradeGit makes dir from commit base of the repository at wt. It must run
// before the worker does: wt's config is still the bench's own.
func newGradeGit(dir, wt, base string) (gradeGit, error) {
	g := gradeGit{dir: dir, wt: wt, base: base}
	if _, err := runGit(filepath.Dir(dir), gitEnv(""), "init", "--bare", "--quiet", dir); err != nil {
		return g, err
	}
	if _, err := runGit(dir, gitEnv(""), "fetch", "--quiet", "--no-tags", wt, base); err != nil {
		return g, err
	}
	_, err := runGit(dir, gitEnv(""), "update-ref", "refs/bench/base", base)
	return g, err
}

// run is git on the bench's own directory (--git-dir) with the worker's folder
// as the work tree and as the current folder. index is the private index file.
func (g gradeGit) run(index string, args ...string) (string, error) {
	env := gitEnv(index)
	if g.base != "" {
		env = append(env, "GIT_ATTR_SOURCE=refs/bench/base")
	}
	return runGit(g.wt, env, append([]string{"--git-dir=" + g.dir, "--work-tree=" + g.wt}, args...)...)
}

// Snapshot is the worker's folder as a tree and as a diff against the base.
type Snapshot struct {
	Tree    string // the tree id of every file in the folder (ignored files too)
	Patch   string // diff against the base, no renames, fixed prefixes, no external diff or textconv
	Numstat string
}

// snapshot reads the folder into a private index: the base's files, then
// everything on disk (-f: a worker's .gitignore hides nothing). With a base it
// also diffs against it. Attributes come from the base commit, not from the
// worker's .gitattributes (GIT_ATTR_SOURCE), so no conversion hides a change.
func (g gradeGit) snapshot() (Snapshot, error) {
	var s Snapshot
	idx := filepath.Join(g.dir, fmt.Sprintf("bench-index-%d", os.Getpid()))
	defer os.Remove(idx)
	if g.base != "" {
		if _, err := g.run(idx, "read-tree", "refs/bench/base"); err != nil {
			return s, err
		}
	}
	if _, err := g.run(idx, "add", "-A", "-f", "--", "."); err != nil {
		return s, err
	}
	tree, err := g.run(idx, "write-tree")
	if err != nil {
		return s, err
	}
	s.Tree = strings.TrimSpace(tree)
	if g.base == "" {
		return s, nil
	}
	diffArgs := []string{"diff", "--cached", "--no-renames", "--no-ext-diff", "--no-textconv", "--src-prefix=a/", "--dst-prefix=b/"}
	if s.Patch, err = g.run(idx, append(diffArgs, "refs/bench/base")...); err != nil {
		return s, err
	}
	s.Numstat, err = g.run(idx, append(diffArgs, "--numstat", "refs/bench/base")...)
	return s, err
}

// baseFile is a file of the base commit.
func (g gradeGit) baseFile(path string) (string, error) {
	return g.run("", "cat-file", "blob", "refs/bench/base:"+path)
}

// The worker's repository is never asked anything: no git runs in it and none
// reads its config (a partial clone with a promisor remote and core.sshCommand
// runs a program of the worker's on a lazy fetch). What the worker says it did
// is read as data instead: workerHead parses its HEAD and refs files, and
// workerObjects runs the bench's own git on its object folder, which git reads
// as an alternate: objects only, no config, no refs, nothing to fetch from.

var hexID = regexp.MustCompile(`^[0-9a-f]{40}([0-9a-f]{24})?$`)

// readSmall reads a regular file of the worker's repository of at most 1 MB,
// refusing a link, a device or a pipe. A worker's link is no way to reach a file
// of the owner's.
func readSmall(path string) (string, error) {
	fi, err := os.Lstat(path)
	if err != nil {
		return "", err
	}
	if !fi.Mode().IsRegular() || fi.Size() > 1<<20 {
		return "", fmt.Errorf("%s is not a small regular file", path)
	}
	data, err := os.ReadFile(path)
	return string(data), err
}

// workerHead is the commit the worker's HEAD names, read from the files of
// wt/.git (HEAD, then the loose or packed ref it points at). It does not check
// that the object exists. An error says it could not be read: a link, a
// symbolic ref outside refs/, a ref format other than files.
func workerHead(wt string) (string, error) {
	gd := filepath.Join(wt, ".git")
	if fi, err := os.Lstat(gd); err != nil || !fi.IsDir() {
		return "", fmt.Errorf("%s is not a folder", gd)
	}
	head, err := readSmall(filepath.Join(gd, "HEAD"))
	if err != nil {
		return "", err
	}
	head = strings.TrimSpace(head)
	if hexID.MatchString(head) {
		return head, nil
	}
	ref, ok := strings.CutPrefix(head, "ref: ")
	if !ok || !strings.HasPrefix(ref, "refs/") || slices.Contains(strings.Split(ref, "/"), "..") {
		return "", fmt.Errorf("HEAD %q is not a commit or a ref", head)
	}
	if id, err := readSmall(filepath.Join(gd, filepath.FromSlash(ref))); err == nil {
		if id = strings.TrimSpace(id); hexID.MatchString(id) {
			return id, nil
		}
		return "", fmt.Errorf("ref %s holds %q", ref, id)
	}
	packed, err := readSmall(filepath.Join(gd, "packed-refs"))
	if err != nil {
		return "", fmt.Errorf("ref %s not found", ref)
	}
	for _, l := range strings.Split(packed, "\n") {
		if id, name, ok := strings.Cut(l, " "); ok && name == ref && hexID.MatchString(id) {
			return id, nil
		}
	}
	return "", fmt.Errorf("ref %s not found", ref)
}

// workerObjects runs a read-only git command on the bench's own directory with
// the worker's object folder as an alternate, from the bench's directory.
func (g gradeGit) workerObjects(args ...string) (string, error) {
	objs := filepath.Join(g.wt, ".git", "objects")
	if strings.Contains(objs, ":") {
		return "", fmt.Errorf("%s holds a colon", objs)
	}
	env := append(gitEnv(""), "GIT_ALTERNATE_OBJECT_DIRECTORIES="+objs)
	return runGit(g.dir, env, append([]string{"--git-dir=" + g.dir}, args...)...)
}

// headState reports whether the worker's HEAD is a commit past the run base, and
// whether that commit's tree is tree (the folder as it is now). Both are
// information about what the worker says it did, and gate nothing.
func (g gradeGit) headState(tree string) (committed, clean bool) {
	head, err := workerHead(g.wt)
	if err != nil {
		return false, false
	}
	n, err := g.workerObjects("rev-list", "--count", "refs/bench/base.."+head)
	committed = err == nil && strings.TrimSpace(n) != "0"
	t, err := g.workerObjects("rev-parse", head+"^{tree}")
	return committed, err == nil && strings.TrimSpace(t) == tree
}

// workerCommits lists the commits of the worker's HEAD past commit from, one
// line each ("abbrev subject").
func (g gradeGit) workerCommits(from string) string {
	head, err := workerHead(g.wt)
	if err != nil || !hexID.MatchString(from) {
		return ""
	}
	out, _ := g.workerObjects("log", "--format=%h %s", from+".."+head)
	return out
}
