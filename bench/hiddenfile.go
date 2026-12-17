package main

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"syscall"
)

// plantHidden writes a hidden test file into the worker's clone, and fails on
// anything odd. The worker owns the clone, so what stands at the path may be a
// folder (the write would fail and `go test -run TestHidden` would find
// nothing and pass), a link (the write would leave the clone, as the owner), or
// a folder on the way may be a link. So: every folder on the way must be a real
// folder inside the clone (made when missing), whatever stands at the path is
// removed without following it, and the file is created new (O_EXCL, O_NOFOLLOW)
// through an os.Root, which refuses any path that leaves the clone.
func plantHidden(wt, rel string, data []byte) error {
	clean, err := cleanRel(rel)
	if err != nil {
		return err
	}
	root, err := os.OpenRoot(wt)
	if err != nil {
		return err
	}
	defer root.Close()
	cur := ""
	for _, comp := range strings.Split(filepath.Dir(clean), string(filepath.Separator)) {
		if comp == "." {
			continue
		}
		cur = filepath.Join(cur, comp)
		fi, err := root.Lstat(cur)
		switch {
		case errors.Is(err, fs.ErrNotExist):
			if err := root.Mkdir(cur, 0o755); err != nil {
				return err
			}
		case err != nil:
			return err
		case fi.Mode()&fs.ModeSymlink != 0:
			return fmt.Errorf("%s is a link: hidden tests are not planted through one", cur)
		case !fi.IsDir():
			return fmt.Errorf("%s is not a folder", cur)
		}
	}
	if err := root.RemoveAll(clean); err != nil {
		return err
	}
	f, err := root.OpenFile(clean, os.O_WRONLY|os.O_CREATE|os.O_EXCL|syscall.O_NOFOLLOW, 0o644)
	if err != nil {
		return err
	}
	if _, err := f.Write(data); err != nil {
		f.Close()
		return err
	}
	return f.Close()
}

// removeHidden takes a planted file away again (the folder it sat in stays).
func removeHidden(wt, rel string) error {
	clean, err := cleanRel(rel)
	if err != nil {
		return err
	}
	root, err := os.OpenRoot(wt)
	if err != nil {
		return err
	}
	defer root.Close()
	return root.RemoveAll(clean)
}

func cleanRel(rel string) (string, error) {
	clean := filepath.Clean(rel)
	if filepath.IsAbs(clean) || clean == "." || clean == ".." || strings.HasPrefix(clean, ".."+string(filepath.Separator)) {
		return "", fmt.Errorf("hidden test path %q is not inside the clone", rel)
	}
	return clean, nil
}
