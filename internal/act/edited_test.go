package act

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

// An edit says where old began and gives the whole lines around it, also when
// old is a part of a line or the edit joins two.
func TestAnEditCarriesItsLines(t *testing.T) {
	const file = "one\ntwo\nthree\nfour\n"
	for _, tc := range []struct {
		name, old, new string
		want           Edited
	}{
		{"the top", "one", "1", Edited{1, "one\n", "1\n"}},
		{"a part of a line", "hre", "HRE", Edited{3, "three\n", "tHREe\n"}},
		{"the end", "four\n", "4\n", Edited{4, "four\n", "4\n"}},
		{"two lines joined", "two\n", "2 ", Edited{2, "two\nthree\n", "2 three\n"}},
		{"from the end of a line", "\nthree", "", Edited{2, "two\nthree\n", "two\n"}},
	} {
		dir := t.TempDir()
		if err := os.WriteFile(filepath.Join(dir, "a"), []byte(file), 0o644); err != nil {
			t.Fatal(err)
		}
		res := Execute(context.Background(), FS{Root: dir}, Edit{Path: "a", Old: tc.old, New: tc.new})
		if !res.OK() || res.Output != "edited a" || res.Edited != tc.want {
			t.Errorf("%s: output %q, error %q, edited %+v, want %+v", tc.name, res.Output, res.Err, res.Edited, tc.want)
		}
	}
}
