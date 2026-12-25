package layer

import (
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

// FS is the part of the file system that instructions and skills read. A
// path is absolute. The real one is OSFS; tests use it on a temp dir.
type FS interface {
	ReadFile(path string) ([]byte, error)
	ReadDir(path string) ([]fs.DirEntry, error)
	// Stat follows symlinks.
	Stat(path string) (fs.FileInfo, error)
	// Realpath resolves every symlink in path.
	Realpath(path string) (string, error)
}

// OSFS is the operating system's file system.
type OSFS struct{}

func (OSFS) ReadFile(p string) ([]byte, error)       { return os.ReadFile(p) }
func (OSFS) ReadDir(p string) ([]fs.DirEntry, error) { return os.ReadDir(p) }
func (OSFS) Stat(p string) (fs.FileInfo, error)      { return os.Stat(p) }
func (OSFS) Realpath(p string) (string, error)       { return filepath.EvalSymlinks(p) }

// Env is where instructions and skills are read from. Home is the home folder
// (an absolute path), which holds the global files and the user's skills and
// ends the search for a repository root. A nil FS is the real file system.
// Getenv reads an environment variable; a nil func reads none, so a test sees
// no vault unless it sets one.
type Env struct {
	Home   string
	FS     FS
	Getenv func(string) string
	// Root and AllowRead confine a run's reads (confine.go in internal/act):
	// when Root is set, a file that sits in Root by name, or really, must
	// resolve inside Root or AllowRead, and so must every file it imports, at
	// any depth. Both are absolute and resolved. The files outside Root, the
	// owner's own, are read as ever.
	Root      string
	AllowRead []string
}

// envGetenv reads an environment variable. A nil field reads none, so a test
// sees no vault unless it sets one.
func (e Env) envGetenv(name string) string {
	if e.Getenv == nil {
		return ""
	}
	return e.Getenv(name)
}

func (e Env) fs() FS {
	if e.FS == nil {
		return OSFS{}
	}
	return e.FS
}

// exists reports whether path is there, following symlinks.
func (e Env) exists(path string) bool {
	_, err := e.fs().Stat(path)
	return err == nil
}

// isFile reports whether path is a regular file, following symlinks.
func (e Env) isFile(path string) bool {
	st, err := e.fs().Stat(path)
	return err == nil && st.Mode().IsRegular()
}

// isDir reports whether path is a folder, following symlinks.
func (e Env) isDir(path string) bool {
	st, err := e.fs().Stat(path)
	return err == nil && st.IsDir()
}

// real is Realpath, or path itself when it cannot be resolved.
func (e Env) real(path string) string {
	if r, err := e.fs().Realpath(path); err == nil {
		return r
	}
	return path
}

// inRoot says whether path is the work root's: inside Root by its name, or by
// where it really is. Always false without a Root.
func (e Env) inRoot(path string) bool {
	return e.Root != "" && (within(path, e.Root) || within(e.real(path), e.Root))
}

// readable says whether a file of the work root's may be read: it resolves
// inside Root or AllowRead, so a link that the worker left cannot lead out.
func (e Env) readable(path string) bool {
	real := e.real(path)
	if within(real, e.Root) {
		return true
	}
	for _, a := range e.AllowRead {
		if within(real, a) {
			return true
		}
	}
	return false
}

// within says whether p is dir or below it, by whole names.
func within(p, dir string) bool {
	rel, err := filepath.Rel(dir, p)
	return err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

// tilde expands a leading "~" or "~/" to the home folder.
func (e Env) tilde(p string) string {
	switch {
	case p == "~":
		return e.Home
	case strings.HasPrefix(p, "~/"):
		return filepath.Join(e.Home, p[2:])
	}
	return p
}

// chain is the folders of a project from its root down to workdir, so that
// the nearest folder comes last. The root is the nearest folder, from workdir
// upward, that holds a ".git" (a folder, or a file in a worktree). With none,
// the chain starts at the home folder when workdir is inside it, and is
// workdir alone otherwise, so a stray AGENTS.md higher up is never read.
func (e Env) chain(workdir string) ([]string, error) {
	if !filepath.IsAbs(workdir) {
		return nil, fmt.Errorf("working folder %q is not an absolute path", workdir)
	}
	workdir = filepath.Clean(workdir)
	if !e.isDir(workdir) {
		return nil, fmt.Errorf("working folder %s is not a folder", workdir)
	}
	home := ""
	if e.Home != "" {
		home = filepath.Clean(e.Home)
	}
	var up []string // workdir first
	found := false
	for dir := workdir; ; dir = filepath.Dir(dir) {
		up = append(up, dir)
		if e.exists(filepath.Join(dir, ".git")) {
			found = true
			break
		}
		if dir == home || dir == filepath.Dir(dir) {
			break
		}
	}
	if !found && up[len(up)-1] != home {
		up = up[:1] // outside the home folder with no repository: workdir alone
	}
	for i, j := 0, len(up)-1; i < j; i, j = i+1, j-1 {
		up[i], up[j] = up[j], up[i]
	}
	return up, nil
}
