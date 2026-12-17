package act

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

// Confine keeps the actions of an unattended worker inside a work root
// (docs/safety.md, "A confined run"). Edit and write touch only paths that
// resolve inside Root. Read and search may also touch the paths of AllowRead.
// Run keeps its commands from changing anything but Root, Scratch and Caches:
// the rest of the file system is mounted read-only for them (bubblewrap). A nil *Confine, in FS, is full
// access: the person's own turns.
type Confine struct {
	Root      string   // the work root, with its links resolved
	AllowRead []string // more paths that read and search may touch, resolved
	Scratch   string   // the temp folder of the commands (TMPDIR); removed by Close
	Caches    []string // more folders the commands may write: the Go build and module caches
	NoRun     string   // why the commands cannot be confined, "" when they can
}

// NewConfine confines to root. allowRead lists more paths that may be read.
// A relative path is relative to the current folder. It makes the scratch
// folder, so the caller calls Close.
func NewConfine(root string, allowRead []string) (*Confine, error) {
	r, err := filepath.Abs(root)
	if err == nil {
		r, err = filepath.EvalSymlinks(r)
	}
	if err != nil {
		return nil, fmt.Errorf("--root %s: %w", root, trimPathError(err))
	}
	if info, err := os.Stat(r); err != nil || !info.IsDir() {
		return nil, fmt.Errorf("--root %s is not a folder", root)
	}
	c := &Confine{Root: r}
	for _, p := range allowRead {
		abs, err := filepath.Abs(p)
		if err != nil {
			return nil, fmt.Errorf("--allow-read %s: %w", p, err)
		}
		real, err := realPath(abs)
		if err != nil {
			return nil, fmt.Errorf("--allow-read %s: %w", p, err)
		}
		c.AllowRead = append(c.AllowRead, real)
	}
	if err := bwrapUsable(); err != nil {
		c.NoRun = err.Error()
		return c, nil
	}
	scratch, err := os.MkdirTemp("", "omabrain-root-")
	if err != nil {
		return nil, fmt.Errorf("cannot make the scratch folder: %w", err)
	}
	if c.Scratch, err = filepath.EvalSymlinks(scratch); err != nil {
		os.RemoveAll(scratch)
		return nil, err
	}
	c.Caches = goCaches()
	return c, nil
}

// Close removes the scratch folder.
func (c *Confine) Close() {
	if c != nil && c.Scratch != "" {
		os.RemoveAll(c.Scratch)
	}
}

// goCaches is the Go build cache and module cache, when they exist: `go test`
// in the work root writes them, and they are rebuilt from the sources, so a
// cold scratch copy of them would cost a full build for each run.
func goCaches() []string {
	var out []string
	cache := os.Getenv("GOCACHE")
	if dir, err := os.UserCacheDir(); cache == "" && err == nil {
		cache = filepath.Join(dir, "go-build")
	}
	mod := os.Getenv("GOMODCACHE")
	if gopath, _, _ := strings.Cut(os.Getenv("GOPATH"), string(os.PathListSeparator)); mod == "" {
		if gopath == "" {
			if home, err := os.UserHomeDir(); err == nil {
				gopath = filepath.Join(home, "go")
			}
		}
		if gopath != "" {
			mod = filepath.Join(gopath, "pkg", "mod")
		}
	}
	for _, p := range []string{cache, mod} {
		if real, err := filepath.EvalSymlinks(p); p != "" && err == nil {
			out = append(out, real)
		}
	}
	return out
}

// refused is the result of a path outside the root. The brain sees it as the
// failure of the action, and so does the person.
func (c *Confine) refused(p string) error {
	return fmt.Errorf("outside the work root %s: refused (%s)", c.Root, p)
}

// Inside resolves p, relative to the work root, and returns where it really
// is. A path outside the root is refused: an absolute one, one that climbs
// out with "..", and one that goes through a link out. Edit, write and the
// folder of a run need this.
func (c *Confine) Inside(p string) (string, error) {
	real, err := c.resolve(p)
	if err != nil {
		return "", err
	}
	if !within(real, c.Root) {
		return "", c.refused(p)
	}
	return real, nil
}

// Readable is Inside, and the paths of AllowRead as well. Read and search need
// this.
func (c *Confine) Readable(p string) (string, error) {
	real, err := c.resolve(p)
	if err != nil {
		return "", err
	}
	if within(real, c.Root) {
		return real, nil
	}
	for _, a := range c.AllowRead {
		if within(real, a) {
			return real, nil
		}
	}
	return "", c.refused(p)
}

func (c *Confine) resolve(p string) (string, error) {
	if !filepath.IsAbs(p) {
		p = filepath.Join(c.Root, p)
	}
	return realPath(filepath.Clean(p))
}

// within says whether p is dir or below it, by whole names: /x/root2 is not
// inside /x/root. Both are absolute and resolved.
func within(p, dir string) bool {
	rel, err := filepath.Rel(dir, p)
	return err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

// maxLinks is how many links one path may go through, as the kernel's 40
// but without the loop: a loop fails at it.
const maxLinks = 40

// realPath is abs, an absolute clean path, with every link resolved, as
// EvalSymlinks does, except that it also resolves a path whose end does not
// exist yet (a file that write will make) and a link that points at nothing
// (so a write cannot go out through a link that was never filled).
func realPath(abs string) (string, error) {
	resolved, links := "/", 0
	parts := strings.Split(abs, "/")
	for len(parts) > 0 {
		part := parts[0]
		parts = parts[1:]
		switch part {
		case "", ".":
			continue
		case "..":
			resolved = filepath.Dir(resolved)
			continue
		}
		next := filepath.Join(resolved, part)
		info, err := os.Lstat(next)
		if err != nil && !errors.Is(err, fs.ErrNotExist) {
			return "", trimPathError(err)
		}
		if err != nil || info.Mode()&os.ModeSymlink == 0 {
			resolved = next
			continue
		}
		if links++; links > maxLinks {
			return "", fmt.Errorf("%s: too many levels of links", abs)
		}
		target, err := os.Readlink(next)
		if err != nil {
			return "", trimPathError(err)
		}
		if filepath.IsAbs(target) {
			resolved = "/"
		}
		parts = append(strings.Split(target, "/"), parts...)
	}
	return resolved, nil
}

// dir is the folder a run starts in.
func (f FS) dir(cwd string) (string, error) {
	if f.Confine == nil {
		return f.path(cwd), nil
	}
	return f.Confine.Inside(cwd)
}

// bwrapUsable says whether bubblewrap can make the read-only view: the
// program is installed and the kernel lets it make a mount namespace.
func bwrapUsable() error {
	path, err := exec.LookPath("bwrap")
	if err != nil {
		return errors.New("bubblewrap (bwrap) is not installed")
	}
	if out, err := exec.Command(path, "--ro-bind", "/", "/", "--dev", "/dev", "true").CombinedOutput(); err != nil {
		return fmt.Errorf("bubblewrap cannot start here: %s", oneLine(string(out), 120))
	}
	return nil
}

// shell is what runs a line: bash, or, when confined, bash inside bubblewrap
// with the whole file system read-only except the root, the scratch folder and
// the caches, at the same paths as outside, so a path means the same to the
// brain and to the owner. The environment gets a temp folder of its own. A
// confinement that cannot be made refuses the run: a run that only looks
// confined is worse than none.
func (f FS) shell(line string) (name string, args, env []string, err error) {
	c := f.Confine
	if c == nil {
		return "bash", []string{"-c", line}, nil, nil
	}
	if c.NoRun != "" {
		return "", nil, nil, fmt.Errorf("run is refused under --root: %s", c.NoRun)
	}
	args = []string{"--ro-bind", "/", "/", "--dev", "/dev", "--die-with-parent"}
	for _, w := range append([]string{c.Root, c.Scratch}, c.Caches...) {
		args = append(args, "--bind", w, w)
	}
	args = append(args, "--", "bash", "-c", line)
	return "bwrap", args, append(os.Environ(), "TMPDIR="+c.Scratch), nil
}
