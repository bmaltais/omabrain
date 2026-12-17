package act

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/bmaltais/omabrain/internal/brain"
	"github.com/bmaltais/omabrain/internal/gitfact"
)

// Confine keeps the actions of an unattended worker inside a work root
// (docs/safety.md, "A confined run"). Edit and write touch only paths that
// resolve inside Root. Read and search may also touch the paths of AllowRead.
// Run keeps its commands from changing anything but Root, Scratch and GoCache:
// the rest of the file system is mounted read-only for them (bubblewrap), and
// the home folder is empty but for what the commands need from it. A nil
// *Confine, in FS, is full access: the person's own turns.
//
// What the worker leaves in Root is not trusted by the next run, which reuses
// the folder: Root's .git file, its instruction files and its links are judged
// again before they widen anything (gitDirs, layer.Env.Root, realPath).
type Confine struct {
	Root      string   // the work root, with its links resolved
	AllowRead []string // more paths that read and search may touch, resolved
	Scratch   string   // the temp folder of the commands (TMPDIR); removed by Close
	Home      string   // the home folder, resolved: empty in a sandbox, "" when there is none
	GoCache   string   // the Go build cache of the confined runs, not the owner's: the commands may write it
	ModCache  string   // the Go module cache: the commands may read it
	GoRoot    string   // the Go toolchain, which may sit in Home: the commands may read it
	GitDirs   []string // the git folders of a linked worktree, outside Root: read-only, so that git status works
	Identity  []string // GIT_AUTHOR_* and GIT_COMMITTER_* from the owner's git config: Home is hidden, so a commit cannot read it
	NoRun     string   // why the commands cannot be confined, "" when they can

	afterCheck func() // a test's: runs between the judgement of a path and its use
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
	if err := refuseBroadRoot(r); err != nil {
		return nil, fmt.Errorf("--root %s: %w", root, err)
	}
	c := &Confine{Root: r, Home: homeDir()}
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
	c.ModCache, c.GoRoot = goDirs()
	c.GoCache = workerGoCache(c.Home, c.Root, c.Scratch)
	c.GitDirs = gitDirs(r)
	c.Identity = gitIdentity(r)
	return c, nil
}

// refuseBroadRoot refuses a root that confines nothing worth the name: the
// whole file system, the home folder, and any folder that holds the home folder.
// A worker with such a root can change the owner's dotfiles, keys and every
// project (a mistaken --root ~ is the mistake this is for).
func refuseBroadRoot(root string) error {
	if root == "/" {
		return errors.New("is the whole file system")
	}
	if home := homeDir(); home != "" && within(home, root) {
		return errors.New("is the home folder or holds it")
	}
	return nil
}

// homeDir is the owner's home folder with its links resolved, "" when there is
// none or it is the whole file system.
func homeDir() string {
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return ""
	}
	if real, err := filepath.EvalSymlinks(home); err == nil && real != "/" {
		return real
	}
	return ""
}

// Close removes the scratch folder.
func (c *Confine) Close() {
	if c != nil && c.Scratch != "" {
		os.RemoveAll(c.Scratch)
	}
}

// goDirs are where the Go tools keep what the commands need, from `go env`
// (so `go env -w` settings count), each "" when it does not exist: the module
// cache, which a build only reads (measured: go vet, build and test ./... pass
// with it read-only, and a missing module fails the same either way, with no
// network), and the toolchain, which may sit in the home folder (mise puts it
// there). The build cache is not the owner's (workerGoCache).
func goDirs() (mod, root string) {
	cmd := exec.Command("go", "env", "GOMODCACHE", "GOROOT")
	cmd.Dir, cmd.Env = "/", append(os.Environ(), "GOTOOLCHAIN=local")
	out, err := cmd.Output()
	lines := strings.Split(strings.TrimRight(string(out), "\n"), "\n")
	if err != nil || len(lines) != 2 {
		return "", ""
	}
	dirs := make([]string, 2)
	for i, p := range lines {
		if real, err := filepath.EvalSymlinks(p); p != "" && err == nil {
			dirs[i] = real
		}
	}
	return dirs[0], dirs[1]
}

// workerGoCache is the Go build cache of the confined runs: a folder that
// omabrain owns ($XDG_CACHE_HOME/omabrain/worker-gocache, mode 0700), apart
// from the owner's GOCACHE. A command in the sandbox can write the cache, and
// a worker-written entry in the owner's cache would reach the owner's own
// builds; here it reaches only the next confined run. The first run pays for a
// cold cache (docs/safety.md). With no such folder it is one in scratch, and
// so it is when the folder lies inside root or a link is on its path: root is
// the worker's, so it could have made either point at the home folder, which
// the sandbox would then mount writable.
func workerGoCache(home, root, scratch string) string {
	if base := brain.XDGDir(os.Getenv, home, "XDG_CACHE_HOME", ".cache"); base != "" {
		dir := filepath.Clean(filepath.Join(base, "worker-gocache"))
		if os.MkdirAll(dir, 0o700) == nil && os.Chmod(dir, 0o700) == nil {
			if real, err := filepath.EvalSymlinks(dir); err == nil && real == dir && !within(real, root) {
				return real
			}
		}
	}
	dir := filepath.Join(scratch, "gocache")
	if os.MkdirAll(dir, 0o700) != nil {
		return ""
	}
	return dir
}

// gitDirs is the git folder that a linked worktree shares, when root's .git is
// a file in git's own shape for one: the commands need it to see the repository
// (git status), and the sandbox lets them read it. It is read before the worker
// runs, but root is the worker's from an earlier run, and the sandbox mounts
// what is returned after it has emptied the home folder, so a forged .git file
// must not widen it. Only this shape is taken, and each part is checked:
//   - .git is a regular file whose gitdir is <common>/worktrees/<name>, outside root;
//   - <name>/gitdir, the back-link, names root's .git, and <name>/commondir is
//     <common>: git writes both, the worker cannot (they are outside root);
//   - <common> has a git folder's HEAD, objects and refs, and does not hold
//     the home folder, /run or /tmp (a common folder that does would bring them
//     back).
//
// Anything else binds nothing: git then finds no repository in the sandbox. That
// holds for a submodule's .git file too (its git folder has no worktrees/ part).
func gitDirs(root string) []string {
	dotGit := filepath.Join(root, ".git")
	if info, err := os.Lstat(dotGit); err != nil || !info.Mode().IsRegular() {
		return nil
	}
	data, err := os.ReadFile(dotGit)
	dir, ok := strings.CutPrefix(strings.TrimSpace(string(data)), "gitdir: ")
	if err != nil || !ok {
		return nil
	}
	if !filepath.IsAbs(dir) {
		dir = filepath.Join(root, dir)
	}
	wt, err := filepath.EvalSymlinks(dir)
	if err != nil || filepath.Base(filepath.Dir(wt)) != "worktrees" {
		return nil
	}
	common := filepath.Dir(filepath.Dir(wt))
	if within(wt, root) || within(root, common) {
		return nil
	}
	if !resolvesTo(wt, filepath.Join(wt, "gitdir"), dotGit) || !resolvesTo(wt, filepath.Join(wt, "commondir"), common) {
		return nil
	}
	if info, err := os.Stat(filepath.Join(common, "HEAD")); err != nil || !info.Mode().IsRegular() {
		return nil
	}
	for _, d := range []string{"objects", "refs"} {
		if info, err := os.Stat(filepath.Join(common, d)); err != nil || !info.IsDir() {
			return nil
		}
	}
	for _, d := range []string{homeDir(), "/run", "/tmp"} {
		if d != "" && within(d, common) {
			return nil
		}
	}
	return []string{common}
}

// resolvesTo says whether the one-line file at file, a path (relative ones are
// relative to base), resolves to want.
func resolvesTo(base, file, want string) bool {
	data, err := os.ReadFile(file)
	if err != nil {
		return false
	}
	p := strings.TrimSpace(string(data))
	if !filepath.IsAbs(p) {
		p = filepath.Join(base, p)
	}
	real, err := filepath.EvalSymlinks(p)
	if err != nil {
		return false
	}
	wantReal, err := filepath.EvalSymlinks(want)
	return err == nil && real == wantReal
}

// gitIdentity is the owner's name and email from git config, as the variables
// that git commits with: the commands cannot read ~/.gitconfig, and a commit
// with no identity fails. Read here, outside the sandbox, before the worker
// can plant a config in root.
func gitIdentity(root string) []string {
	cmd := exec.Command("git", "config", "--get-regexp", `^user\.(name|email)$`)
	cmd.Dir, cmd.Env = root, gitfact.CleanEnv(os.Environ())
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

// relative names real, a resolved path, as a program that runs in Root takes
// it: relative to Root when it is inside, "." for Root itself.
func (c *Confine) relative(real string) string {
	if rel, err := filepath.Rel(c.Root, real); err == nil && within(real, c.Root) {
		return rel
	}
	return real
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

// hiddenDirs are the folders that a sandbox replaces with an empty one. /tmp
// and /run hold the sockets of the owner's session (X11, tmux, ssh-agent, the
// bus, the compositor, the Docker daemon): connecting to a unix socket needs
// no write access, so a read-only mount does not stop it. The home folder
// holds more of them (the terminal host's, the drive's control socket, a
// browser's), and the owner's keys.
func (c *Confine) hiddenDirs() []string {
	dirs := []string{"/tmp", "/run"}
	if c.Home != "" {
		dirs = append(dirs, c.Home)
	}
	return dirs
}

// sandbox is the bubblewrap command line that runs a program with the whole
// file system read-only, at the same paths as outside, except Root, Scratch and
// the Go build cache (Root read-only when readOnly), and with its own
// processes, network, IPC and session:
//   - /tmp, /run and the home folder are empty (hiddenDirs); what is bound back
//     into them: the AllowRead paths, read-only, and Root, Scratch and the Go
//     caches wherever they sit, with the Go toolchain and the git folders of a
//     linked worktree, read-only;
//   - /proc shows the sandbox's processes only, and kill reaches nothing else;
//   - the network namespace has no interface, which also closes abstract unix
//     sockets;
//   - a session of its own: no controlling terminal, so /dev/tty cannot open the
//     owner's terminal (TIOCSTI);
//   - --die-with-parent and the process namespace: nothing outlives the run.
func (c *Confine) sandbox(readOnly bool) []string {
	args := []string{"--ro-bind", "/", "/", "--dev", "/dev", "--proc", "/proc",
		"--unshare-pid", "--unshare-net", "--unshare-ipc", "--new-session", "--die-with-parent"}
	hidden := c.hiddenDirs()
	for _, d := range hidden {
		args = append(args, "--tmpfs", d)
	}
	var readable, writable []string
	for _, a := range c.AllowRead {
		for _, d := range hidden {
			if within(a, d) && !within(a, c.Root) {
				readable = append(readable, a)
			}
		}
	}
	readable = append(readable, c.GitDirs...)
	if readOnly {
		readable = append(readable, c.Root)
	} else {
		readable = append(readable, c.GoRoot, c.ModCache)
		writable = []string{c.Root, c.Scratch, c.GoCache}
	}
	// Read-only binds first: a later mount covers an earlier one, so a
	// writable path inside a readable one (an allowed folder that holds the
	// root) stays writable.
	for _, r := range readable {
		if r != "" {
			args = append(args, "--ro-bind", r, r)
		}
	}
	for _, w := range writable {
		if w != "" {
			args = append(args, "--bind", w, w)
		}
	}
	// The empty folders are read-only too, once everything is mounted in them:
	// a folder that holds the root's parents is not a place to write.
	for _, d := range hidden {
		args = append(args, "--remount-ro", d)
	}
	return args
}

// GitSandbox is the command that prefixes a git call of omabrain's own that
// reads the work root after the turn: the repository is the worker's to
// change, so its config, hooks and filters run in the sandbox, read-only, with
// the environment of a confined run's allowlist (keptEnv) and not omabrain's:
// the keys of the brains stay out of what the worker's hooks see.
// nil when the sandbox cannot be made (NoRun).
func (c *Confine) GitSandbox() []string {
	if c.NoRun != "" {
		return nil
	}
	args := append([]string{"bwrap"}, c.sandbox(true)...)
	args = append(args, "--clearenv")
	for _, kv := range keptEnv(os.Environ()) {
		name, val, _ := strings.Cut(kv, "=")
		args = append(args, "--setenv", name, val)
	}
	return append(args, "--")
}

// envKeep are the variables a confined run keeps: what a shell and the Go
// tools need. The rest (the owner's session, and the keys of the brains) is
// left out, not listed one by one.
var envKeep = map[string]bool{
	"PATH": true, "HOME": true, "USER": true, "LOGNAME": true, "SHELL": true, "TERM": true, "TZ": true, "NO_COLOR": true,
	"LANG": true, "LANGUAGE": true, "GOPATH": true, "GOROOT": true, "GOFLAGS": true,
	"CARGO_HOME": true, "RUSTUP_HOME": true, "XDG_CACHE_HOME": true, "XDG_CONFIG_HOME": true, "XDG_DATA_HOME": true, "XDG_STATE_HOME": true,
}

// keptEnv is environ cut to the allowlist: envKeep and LC_*.
func keptEnv(environ []string) []string {
	var out []string
	for _, kv := range environ {
		if name, _, _ := strings.Cut(kv, "="); envKeep[name] || strings.HasPrefix(name, "LC_") {
			out = append(out, kv)
		}
	}
	return out
}

// env is the environment of a confined run: keptEnv, a TMPDIR of the
// turn, the Go caches where the sandbox has them (the Go config file in the
// home folder is hidden, so they are named), the Go tools told to use only
// what is cached (no network: a module that is missing fails at once, it does
// not wait), and the owner's git identity.
func (c *Confine) env(environ []string) []string {
	out := keptEnv(environ)
	out = append(out, "TMPDIR="+c.Scratch, "GOPROXY=off", "GOTOOLCHAIN=local")
	if c.GoCache != "" {
		out = append(out, "GOCACHE="+c.GoCache)
	}
	if c.ModCache != "" {
		out = append(out, "GOMODCACHE="+c.ModCache)
	}
	return append(out, c.Identity...)
}

// shell is what runs a line: bash, or, when confined, bash inside the sandbox
// (sandbox) with the environment of env. A confinement that cannot be made
// refuses the run: a run that only looks confined is worse than none.
func (f FS) shell(line string) (name string, args, env []string, err error) {
	c := f.Confine
	if c == nil {
		return "bash", []string{"-c", line}, nil, nil
	}
	if c.NoRun != "" {
		return "", nil, nil, fmt.Errorf("run is refused under --root: %s", c.NoRun)
	}
	args = append(c.sandbox(false), "--", "bash", "-c", line)
	return "bwrap", args, c.env(os.Environ()), nil
}
