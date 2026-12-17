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
	env = append(env, "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL=/dev/null", "GIT_ATTR_NOSYSTEM=1", "GIT_OPTIONAL_LOCKS=0", "GIT_TERMINAL_PROMPT=0", "GIT_NO_REPLACE_OBJECTS=1")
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

// emptyGradeGit is a git directory with no commit, for trees only.
func emptyGradeGit(dir, wt string) (gradeGit, error) {
	_, err := runGit(filepath.Dir(dir), gitEnv(""), "init", "--bare", "--quiet", dir)
	return gradeGit{dir: dir, wt: wt}, err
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

// workerGit asks the worker's own repository a read-only question whose
// answer is information and not a verdict (is HEAD past the base, which tree
// does it hold). Nothing in the worker's config can run: only commands that
// read refs and objects, with replace refs off and the program keys cleared.
func workerGit(wt string, args ...string) (string, error) {
	return runGit(wt, gitEnv(""), args...)
}
