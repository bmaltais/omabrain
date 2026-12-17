package act

import (
	"bytes"
	"context"
	"errors"
	"fmt"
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

// FS runs the actions on the machine. A relative path is relative to Root.
type FS struct{ Root string }

func (f FS) path(p string) string {
	if filepath.IsAbs(p) {
		return p
	}
	return filepath.Join(f.Root, p)
}

func (f FS) Read(path string, from, lines int) (string, error) {
	data, err := os.ReadFile(f.path(path))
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
	full := f.path(path)
	data, err := os.ReadFile(full)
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
	if err := os.WriteFile(full, []byte(text[:at]+new+text[end:]), 0o644); err != nil {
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
	full := f.path(path)
	if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
		return "", trimPathError(err)
	}
	old := int64(-1) // the size of the file this replaces; -1 when there is none
	if info, err := os.Stat(full); err == nil && info.Mode().IsRegular() {
		old = info.Size()
	}
	if err := os.WriteFile(full, []byte(text), 0o644); err != nil {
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
	out, code, err := f.exec(ctx, f.Root, searchTimeout, MaxSearchBytes,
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
		dir = f.path(cwd)
	}
	out, code, err := f.exec(ctx, dir, timeout, MaxRunBytes, "bash", "-c", cmd)
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("exit %d\n%s", code, out), nil
}

// exec runs a program in its own process group, bounded in time and output,
// and returns its combined output and exit code. A program that cannot start
// or that times out is an error; a non-zero exit is not.
func (f FS) exec(ctx context.Context, dir string, timeout time.Duration, maxOut int, name string, args ...string) (string, int, error) {
	callCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	var buf bytes.Buffer
	c := exec.CommandContext(callCtx, name, args...)
	c.Dir = dir
	c.Stdout, c.Stderr = &buf, &buf
	c.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	c.Cancel = func() error { return syscall.Kill(-c.Process.Pid, syscall.SIGKILL) }
	c.WaitDelay = 2 * time.Second
	err := c.Run()
	out := bound(buf.String(), maxOut)
	var exit *exec.ExitError
	switch {
	case ctx.Err() != nil:
		return "", 0, ctx.Err()
	case errors.Is(callCtx.Err(), context.DeadlineExceeded):
		return "", 0, fmt.Errorf("timed out after %s; output so far:\n%s", timeout, out)
	case errors.As(err, &exit):
		return out, exit.ExitCode(), nil
	case err != nil:
		return "", 0, fmt.Errorf("cannot run %s: %w", name, err)
	}
	return out, 0, nil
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
