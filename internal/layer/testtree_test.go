package layer

import (
	"os"
	"path/filepath"
	"testing"
)

// tree writes files (path relative to a new temp dir -> content) and links
// (path -> target; a target that is not absolute is relative to the temp dir),
// and returns the temp dir. A key that ends in "/" makes an empty folder.
func tree(t *testing.T, files, links map[string]string) string {
	t.Helper()
	root := t.TempDir()
	// Resolve the temp dir so expected paths match the paths the code reports.
	root, err := filepath.EvalSymlinks(root)
	if err != nil {
		t.Fatal(err)
	}
	for p, c := range files {
		full := filepath.Join(root, p)
		if p[len(p)-1] == '/' {
			must(t, os.MkdirAll(full, 0o755))
			continue
		}
		must(t, os.MkdirAll(filepath.Dir(full), 0o755))
		must(t, os.WriteFile(full, []byte(c), 0o644))
	}
	for p, target := range links {
		full := filepath.Join(root, p)
		must(t, os.MkdirAll(filepath.Dir(full), 0o755))
		if !filepath.IsAbs(target) {
			target = filepath.Join(root, target)
		}
		must(t, os.Symlink(target, full))
	}
	return root
}

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}
