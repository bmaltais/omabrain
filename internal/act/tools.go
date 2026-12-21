package act

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"
)

// Tools is what the actions run on. FS is the real one; a test points FS at
// t.TempDir(), or passes a fake. A non-nil error means the action failed, and
// its text goes back to the brain.
type Tools interface {
	Read(path string, from, lines int) (string, error)
	Edit(path, old, new string) (Edited, error)
	Write(path, text string) (string, error)
	Search(ctx context.Context, pattern, path string) (string, error)
	Run(ctx context.Context, cmd, cwd string, timeout time.Duration) (string, error)
}

// The bounds on what a tool returns, in bytes or lines (docs/tool-loop.md).
const (
	MaxReadBytes   = 64 << 10
	DefaultLines   = 2000
	MaxSearchBytes = 32 << 10
	MaxRunBytes    = 32 << 10
	DefaultTimeout = 60 * time.Second
	MaxTimeout     = 10 * time.Minute
	searchTimeout  = 30 * time.Second
)

// waitDelay is how long a run waits for the output pipe after the command
// ended or was killed. A test shortens it.
var waitDelay = 2 * time.Second

// heldPipeNote ends the output of a command that succeeded while something it
// started still held the pipe.
const heldPipeNote = "[something it started still holds the output; what that writes later is not kept]"

// FS runs the actions on the machine. A relative path is relative to Root.
// With a Confine the actions stay inside it (confine.go); without one they
// have the person's full access.
type FS struct {
	Root        string
	Confine     *Confine
	OnRunOutput func([]byte)
}

// target is the path that read and search work on: the path as the brain gave
// it, or, when confined, where it really is.
func (f FS) target(p string) (string, error) {
	if f.Confine == nil {
		return f.path(p), nil
	}
	return f.Confine.Readable(p)
}

// files is what edit and write do to a file. Unconfined it is the operating
// system. Confined it is an os.Root of the work root: a folder of the path that
// is swapped for a link after the check cannot send the change outside, because
// the root does not follow a link out (a swap is the one thing that the check
// of a path cannot catch).
type files interface {
	OpenFile(name string, flag int, perm os.FileMode) (*os.File, error)
	WriteFile(name string, data []byte, perm os.FileMode) error
	MkdirAll(name string, perm os.FileMode) error
	Stat(name string) (os.FileInfo, error)
}

type osFiles struct{}

func (osFiles) OpenFile(name string, flag int, perm os.FileMode) (*os.File, error) {
	return os.OpenFile(name, flag, perm)
}
func (osFiles) WriteFile(name string, data []byte, perm os.FileMode) error {
	return os.WriteFile(name, data, perm)
}
func (osFiles) MkdirAll(name string, perm os.FileMode) error { return os.MkdirAll(name, perm) }
func (osFiles) Stat(name string) (os.FileInfo, error)        { return os.Stat(name) }

// change opens what an action that changes the file at p works with, and the
// name of the file for it. The caller calls done.
func (f FS) change(p string) (fs files, name string, done func(), err error) {
	c := f.Confine
	if c == nil {
		return osFiles{}, f.path(p), func() {}, nil
	}
	real, err := c.Inside(p)
	if err != nil {
		return nil, "", nil, err
	}
	if c.afterCheck != nil {
		c.afterCheck()
	}
	root, err := os.OpenRoot(c.Root)
	if err != nil {
		return nil, "", nil, trimPathError(err)
	}
	name, err = filepath.Rel(c.Root, real)
	if err != nil {
		root.Close()
		return nil, "", nil, c.refused(p)
	}
	return root, name, func() { root.Close() }, nil
}

// readRegular reads the file that open opens, and refuses what is not a regular
// file: opening a FIFO for reading waits for a writer for ever (a worker can
// leave one in its folder), and reading a device has no end. It opens without
// waiting, so a file swapped for a FIFO after a look at it is caught too: the
// kind is judged on what is open.
func readRegular(open func(flag int) (*os.File, error)) ([]byte, error) {
	fl, err := open(os.O_RDONLY | syscall.O_NONBLOCK)
	if err != nil {
		return nil, err
	}
	defer fl.Close()
	info, err := fl.Stat()
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() && !info.IsDir() {
		return nil, &os.PathError{Op: "read", Path: fl.Name(), Err: errors.New("not a regular file")}
	}
	return io.ReadAll(fl)
}

// Abs is the absolute path that a path of an action names: a relative one is
// relative to Root.
func (f FS) Abs(p string) string {
	abs, err := filepath.Abs(f.path(p))
	if err != nil {
		return ""
	}
	return abs
}

func (f FS) path(p string) string {
	if filepath.IsAbs(p) {
		return p
	}
	return filepath.Join(f.Root, p)
}

func (f FS) Read(path string, from, lines int) (string, error) {
	full, err := f.target(path)
	if err != nil {
		return "", err
	}
	data, err := readRegular(func(flag int) (*os.File, error) { return os.OpenFile(full, flag, 0) })
	if err != nil {
		return "", trimPathError(err)
	}
	if from < 1 {
		from = 1
	}
	if lines < 1 {
		lines = DefaultLines
	}
	all := strings.Split(strings.TrimSuffix(string(data), "\n"), "\n")
	if len(data) == 0 {
		all = nil
	}
	if from > len(all) {
		return "", fmt.Errorf("%s has %d lines; from %d is past the end", path, len(all), from)
	}
	end := min(from-1+lines, len(all))
	out := strings.Join(all[from-1:end], "\n")
	if end < len(all) {
		out = bound(out, MaxReadBytes) + fmt.Sprintf("\n[%d more lines; read from %d]", len(all)-end, end+1)
	} else {
		out = bound(out, MaxReadBytes)
	}
	return out, nil
}

// Edited is what an edit changed, in whole lines, for the person's view of it
// (docs/terminal-look.md, "Diff view"). The brain is not sent it.
type Edited struct {
	At int // the line where old began, counted from 1
	// The file from the start of that line to the end of the line that holds
	// what follows old, as it was and as it is now.
	Before, After string
}

func (f FS) Edit(path, old, new string) (Edited, error) {
	if old == "" {
		return Edited{}, errors.New(`"old" is empty; use write for a new file`)
	}
	fs, full, done, err := f.change(path)
	if err != nil {
		return Edited{}, err
	}
	defer done()
	data, err := readRegular(func(flag int) (*os.File, error) { return fs.OpenFile(full, flag, 0) })
	if err != nil {
		return Edited{}, trimPathError(err)
	}
	text := string(data)
	switch n := strings.Count(text, old); n {
	case 1:
	case 0:
		return Edited{}, fmt.Errorf("old text not found in %s", path)
	default:
		return Edited{}, fmt.Errorf("old text matches %d times in %s; give more text so it matches once", n, path)
	}
	at := strings.Index(text, old)
	end := at + len(old)
	if err := fs.WriteFile(full, []byte(text[:at]+new+text[end:]), 0o644); err != nil {
		return Edited{}, trimPathError(err)
	}
	start, stop := strings.LastIndexByte(text[:at], '\n')+1, len(text)
	if i := strings.IndexByte(text[end:], '\n'); i >= 0 {
		stop = end + i + 1
	}
	return Edited{
		At:     strings.Count(text[:at], "\n") + 1,
		Before: strings.Clone(text[start:stop]), // a slice would keep the whole file
		After:  text[start:at] + new + text[end:stop],
	}, nil
}

func (f FS) Write(path, text string) (string, error) {
	fs, full, done, err := f.change(path)
	if err != nil {
		return "", err
	}
	defer done()
	if err := fs.MkdirAll(filepath.Dir(full), 0o755); err != nil {
		return "", trimPathError(err)
	}
	old := int64(-1) // the size of the file this replaces; -1 when there is none
	if info, err := fs.Stat(full); err == nil {
		if !info.Mode().IsRegular() && !info.IsDir() {
			return "", fmt.Errorf("%s: not a regular file", path) // a write to a FIFO waits for a reader
		}
		if info.Mode().IsRegular() {
			old = info.Size()
		}
	}
	if err := fs.WriteFile(full, []byte(text), 0o644); err != nil {
		return "", trimPathError(err)
	}
	return writeResult(path, old, int64(len(text))), nil
}

// writeResult is what a write reports. A write that replaces a file says so,
// with both sizes and, when the file shrank, the share removed, so that a
// brain that meant to change part of a file sees that it replaced all of it.
// It is a message, not a refusal.
func writeResult(path string, old, size int64) string {
	if old < 0 {
		return fmt.Sprintf("wrote %s bytes to %s", thousands(size), path)
	}
	out := writeReplacedPrefix + path + ": " + thousands(old) + " bytes -> " + thousands(size) + " bytes"
	if size < old {
		if pct := (old - size) * 100 / old; pct > 0 {
			out += fmt.Sprintf(", %d%% removed", pct)
		} else {
			out += ", <1% removed"
		}
	}
	return out + writeAdvice
}

// The parts of a replacing write's result. The person's action line shows the
// result without the advice, which is for the brain.
const (
	writeReplacedPrefix = "replaced "
	writeAdvice         = "; use edit to change part of a file"
)

// thousands writes n with a comma between each group of three digits.
func thousands(n int64) string {
	s := strconv.FormatInt(n, 10)
	for i := len(s) - 3; i > 0; i -= 3 {
		s = s[:i] + "," + s[i:]
	}
	return s
}

func (f FS) Search(ctx context.Context, pattern, path string) (string, error) {
	if path == "" {
		path = "."
	}
	real, err := f.target(path)
	if err != nil {
		return "", err
	}
	if f.Confine != nil {
		// Search where the path was judged to be, not where the line says: the
		// judgement folds ".." before it follows a link, the kernel after.
		path = f.Confine.relative(real)
	}
	out, code, err := f.exec(ctx, f.Root, searchTimeout, MaxSearchBytes, nil, nil,
		"rg", "--line-number", "--with-filename", "--no-heading", "--color", "never", "--max-columns", "300", "-e", pattern, "--", path)
	switch {
	case err != nil:
		return "", err
	case code == 1:
		return NoMatches, nil
	case code != 0:
		return "", fmt.Errorf("rg failed (exit %d): %s", code, out)
	}
	return out, nil
}

func (f FS) Run(ctx context.Context, cmd, cwd string, timeout time.Duration) (string, error) {
	if timeout <= 0 {
		timeout = DefaultTimeout
	}
	timeout = min(timeout, MaxTimeout)
	dir := f.Root
	if cwd != "" {
		var err error
		if dir, err = f.dir(cwd); err != nil {
			return "", err
		}
	}
	name, args, env, err := f.shell(cmd)
	if err != nil {
		return "", err
	}
	out, code, err := f.exec(ctx, dir, timeout, MaxRunBytes, env, f.OnRunOutput, name, args...)
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("exit %d\n%s", code, out), nil
}

// exec runs a program in its own process group, bounded in time and output,
// and returns its combined output and exit code. A program that cannot start
// or that times out is an error; a non-zero exit is not.
func (f FS) exec(ctx context.Context, dir string, timeout time.Duration, maxOut int, env []string, onOutput func([]byte), name string, args ...string) (string, int, error) {
	callCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	var buf bytes.Buffer
	var output io.Writer = &buf
	if onOutput != nil {
		output = io.MultiWriter(&buf, outputFunc(onOutput))
	}
	c := exec.CommandContext(callCtx, name, args...)
	c.Dir, c.Env = dir, env
	c.Stdout, c.Stderr = output, output
	c.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	c.Cancel = func() error { return syscall.Kill(-c.Process.Pid, syscall.SIGKILL) }
	c.WaitDelay = waitDelay
	err := c.Run()
	out := bound(buf.String(), maxOut)
	var exit *exec.ExitError
	switch {
	case ctx.Err() != nil:
		return "", 0, ctx.Err()
	case errors.Is(err, exec.ErrWaitDelay):
		// It exited with 0; something it started still held the pipe. Judged
		// before the time limit, which may have passed during that wait.
		return strings.TrimSuffix(out, "\n") + "\n" + heldPipeNote, 0, nil
	case errors.Is(callCtx.Err(), context.DeadlineExceeded):
		return "", 0, fmt.Errorf("timed out after %s; output so far:\n%s", timeout, out)
	case errors.As(err, &exit):
		return out, exit.ExitCode(), nil
	case err != nil:
		return "", 0, fmt.Errorf("cannot run %s: %w", name, err)
	}
	return out, 0, nil
}

type outputFunc func([]byte)

func (write outputFunc) Write(p []byte) (int, error) {
	write(p)
	return len(p), nil
}

// bound keeps the head and the tail of s when it is longer than max bytes.
func bound(s string, max int) string {
	if len(s) <= max {
		return s
	}
	half := max / 2
	cut := len(s) - 2*half
	return strings.ToValidUTF8(s[:half], "") + fmt.Sprintf("\n[... %d bytes cut ...]\n", cut) + strings.ToValidUTF8(s[len(s)-half:], "")
}

// trimPathError drops the operation and keeps the path and the reason.
func trimPathError(err error) error {
	var pe *os.PathError
	if errors.As(err, &pe) {
		return fmt.Errorf("%s: %s", pe.Path, pe.Err)
	}
	return err
}
