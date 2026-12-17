package brain

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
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
		if !ok {
			continue
		}
		dst := filepath.Join(dir, l.Into, l.File)
		if err := os.MkdirAll(filepath.Dir(dst), 0o700); err != nil {
			return nil, err
		}
		if err := os.WriteFile(dst, data, 0o600); err != nil {
			return nil, err
		}
		copies = append(copies, loginCopy{src, dst, data})
	}
	return copies, nil
}

// findLogin returns the first file of l.From's folders that exists.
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
	return "", nil, false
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

// syncBack copies the login file back to the person's folder when the CLI
// changed it (it refreshed a token) and the person's file is still the one that
// was copied. Without it a refresh would be lost, and a CLI whose refresh
// tokens rotate would leave the person's own copy signed out. It is atomic
// (a temporary file and a rename) and keeps the file's mode. A failure is
// ignored: the next call copies again.
func (c loginCopy) syncBack() {
	now, err := os.ReadFile(c.dst)
	if err != nil || len(now) == 0 || bytes.Equal(now, c.orig) {
		return
	}
	if cur, err := os.ReadFile(c.src); err != nil || !bytes.Equal(cur, c.orig) {
		return
	}
	mode := os.FileMode(0o600)
	if fi, err := os.Stat(c.src); err == nil {
		mode = fi.Mode().Perm()
	}
	tmp, err := os.CreateTemp(filepath.Dir(c.src), ".omabrain-login-*")
	if err != nil {
		return
	}
	defer os.Remove(tmp.Name())
	_, werr := tmp.Write(now)
	cerr := tmp.Close()
	if werr != nil || cerr != nil || os.Chmod(tmp.Name(), mode) != nil {
		return
	}
	_ = os.Rename(tmp.Name(), c.src)
}
