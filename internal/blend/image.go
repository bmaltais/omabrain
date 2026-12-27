package blend

import (
	"os"
	"path/filepath"
	"strings"

	"github.com/bmaltais/omabrain/internal/layer"
)

// NamedImage is the first picture file that text names and that is there, given
// by an absolute path, one under "~/", or one relative to dir; "" when there is
// none. A request that names one needs a brain that can see it
// (docs/routing.md, "Images").
func NamedImage(text, dir, home string) string {
	for _, ref := range layer.ImageRefs(text) {
		path := ref
		if rest, ok := strings.CutPrefix(ref, "~/"); ok {
			if home == "" {
				continue
			}
			path = filepath.Join(home, rest)
		} else if !filepath.IsAbs(ref) {
			path = filepath.Join(dir, ref)
		}
		if info, err := os.Stat(path); err == nil && info.Mode().IsRegular() {
			return path
		}
	}
	return ""
}
