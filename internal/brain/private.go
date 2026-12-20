package brain

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"golang.org/x/sys/unix"
)

// loginCopy is one login file copied into a call's private folder: where it
// came from, where it went, and what it held when it was copied.
type loginCopy struct {
	src, dst string
	orig     []byte
}

// preparePrivate makes the profile's private folders in the call folder dir
// (0700) and copies its login files into them. The files are read into memory
// and written, never printed. A login file that is not found is not an error:
// the CLI says it is signed out.
func (p Profile) preparePrivate(dir string, parent []string) ([]loginCopy, error) {
	for _, rel := range p.Private {
		if err := os.MkdirAll(filepath.Join(dir, rel), 0o700); err != nil {
			return nil, err
		}
	}
	var copies []loginCopy
	for _, l := range p.Login {
		src, data, ok := findLogin(l, parent)
		dst := filepath.Join(dir, l.Into, l.File)
		if !ok {
			// A home that outlives its calls (a native brain's) must not keep a
			// login the person has since signed out of.
			_ = os.Remove(dst)
			continue
		}
		if err := os.MkdirAll(filepath.Dir(dst), 0o700); err != nil {
			return nil, err
		}
		if src != "" && refreshedSince(src, dst) {
			// The home is shared by every process of the brain: another one refreshed the login in it, and
			// the person's file still holds the token that refresh spent. Copying it over would lose the
			// new one. That process copies it back when it ends.
			copies = append(copies, loginCopy{src, dst, data})
			continue
		}
		// Written whole and renamed: another live process of the home may be reading it.
		tmp := dst + ".tmp"
		if err := os.WriteFile(tmp, data, 0o600); err != nil {
			return nil, err
		}
		if info, err := os.Stat(src); src != "" && err == nil {
			_ = os.Chtimes(tmp, info.ModTime(), info.ModTime()) // so only a write of the CLI makes the copy newer than its source
		}
		if err := os.Rename(tmp, dst); err != nil {
			_ = os.Remove(tmp)
			return nil, err
		}
		copies = append(copies, loginCopy{src, dst, data})
	}
	return copies, nil
}

// refreshedSince reports whether the private login dst is a whole login that is newer than
// the person's file src: the CLI wrote it after it was copied (a copy carries its source's time).
func refreshedSince(src, dst string) bool {
	have, err := os.ReadFile(dst)
	if err != nil || !validLogin(have) {
		return false
	}
	si, serr := os.Stat(src)
	di, derr := os.Stat(dst)
	return serr == nil && derr == nil && di.ModTime().After(si.ModTime())
}

// findLogin returns the first file of l.From's folders that exists, else the
// keyring's entry (path "": there is no file of the person's to copy back to).
func findLogin(l LoginFile, parent []string) (path string, data []byte, ok bool) {
	for _, from := range l.From {
		dir := expandFrom(from, parent)
		if dir == "" {
			continue
		}
		path = filepath.Join(dir, l.File)
		if data, err := os.ReadFile(path); err == nil {
			return path, data, true
		}
	}
	if len(l.Keyring) > 0 {
		if data := keyringEntry(l.Keyring, parent); len(data) > 0 {
			return "", data, true
		}
	}
	return "", nil, false
}

// keyringEntry is the text of the secret service's entry with the attributes
// (`secret-tool lookup`), or nil when there is none or the service cannot be asked.
// It runs with the parent's environment (the session bus is in it) and prints nothing.
func keyringEntry(attrs, parent []string) []byte {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "secret-tool", append([]string{"lookup"}, attrs...)...)
	cmd.Env = parent
	out, err := cmd.Output()
	if err != nil {
		return nil
	}
	return bytes.TrimSpace(out)
}

// expandFrom turns "$NAME" into the variable's value in parent and "~/x" into
// a path in the home folder; "" when the variable is not set or the path is
// not absolute.
func expandFrom(from string, parent []string) string {
	env := func(name string) string {
		for _, kv := range parent {
			if k, v, _ := strings.Cut(kv, "="); k == name {
				return v
			}
		}
		return ""
	}
	switch {
	case strings.HasPrefix(from, "$"):
		from = env(from[1:])
	case strings.HasPrefix(from, "~/"):
		if home := env("HOME"); home != "" {
			from = filepath.Join(home, from[2:])
		} else {
			from = ""
		}
	}
	if !filepath.IsAbs(from) {
		return ""
	}
	return from
}

// lockLogin takes the lock of the profile's login: a file of ours in the state
// folder, held from before the login is copied in until it is copied back
// (liveProc.kill). Two calls that ran at once would both refresh from one
// refresh token, and the one that lost would write a login the server no
// longer accepts; the lock also holds the compare and the rename of syncBack
// together against another call of ours. (A live profile with a login would
// hold it for the whole session; none has one.) It waits for the holder until ctx
// ends. A profile with no login file takes no lock.
func (p Profile) lockLogin(ctx context.Context) (unlock func(), err error) {
	if len(p.Login) == 0 {
		return func() {}, nil
	}
	home, _ := os.UserHomeDir()
	dir := XDGDir(os.Getenv, home, "XDG_STATE_HOME", filepath.Join(".local", "state"))
	if dir == "" {
		return nil, errors.New("no state folder for the login lock (set HOME or XDG_STATE_HOME)")
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	f, err := os.OpenFile(filepath.Join(dir, filepath.Base(p.Exe)+"-auth.lock"), os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, err
	}
	for {
		err := unix.Flock(int(f.Fd()), unix.LOCK_EX|unix.LOCK_NB)
		if err == nil {
			break
		}
		if err != unix.EWOULDBLOCK && err != unix.EINTR {
			f.Close()
			return nil, err
		}
		select {
		case <-ctx.Done():
			f.Close()
			return nil, ctx.Err()
		case <-time.After(50 * time.Millisecond):
		}
	}
	return func() { _ = unix.Flock(int(f.Fd()), unix.LOCK_UN); f.Close() }, nil
}

// validLogin reports whether data is a whole login file: a JSON object. A
// CLI that was killed in the middle of writing leaves part of one.
func validLogin(data []byte) bool {
	data = bytes.TrimSpace(data)
	return len(data) > 0 && data[0] == '{' && json.Valid(data)
}

// syncBack copies the login file back to the person's folder when the CLI
// changed it (it refreshed a token), it is whole (validLogin: the CLI may have
// been killed in the middle of a write, but a refresh it finished is kept: its
// old refresh token may be spent), and the person's file is still the one that
// was copied. Without it a refresh would be lost, and a CLI whose refresh
// tokens rotate would leave the person's own copy signed out. It is atomic (a
// temporary file and a rename). When the person's file is a link, the link's
// target is written, and the link stays; the mode is the target's. The caller
// holds the login lock. A failure is ignored: the next call copies again.
func (c loginCopy) syncBack() {
	if c.src == "" { // from the keyring: a refresh stays in the private copy
		return
	}
	now, err := os.ReadFile(c.dst)
	if err != nil || bytes.Equal(now, c.orig) || !validLogin(now) {
		return
	}
	target, err := filepath.EvalSymlinks(c.src)
	if err != nil {
		return
	}
	if cur, err := os.ReadFile(target); err != nil || !bytes.Equal(cur, c.orig) {
		return
	}
	mode := os.FileMode(0o600)
	if fi, err := os.Stat(target); err == nil {
		mode = fi.Mode().Perm()
	}
	tmp, err := os.CreateTemp(filepath.Dir(target), ".omabrain-login-*")
	if err != nil {
		return
	}
	defer os.Remove(tmp.Name())
	_, werr := tmp.Write(now)
	serr := tmp.Sync() // on disk before the rename, or a crash could leave the login empty
	cerr := tmp.Close()
	if werr != nil || serr != nil || cerr != nil || os.Chmod(tmp.Name(), mode) != nil {
		return
	}
	_ = os.Rename(tmp.Name(), target)
}
