package blend

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/bmaltais/omabrain/internal/discover"
)

func TestKeysAreTheBrainsKeyValues(t *testing.T) {
	dir := t.TempDir()
	keyFile := filepath.Join(dir, "k")
	t.Setenv("OMABRAIN_TEST_KEYS", "from-the-variable")
	toml := `[[brain]]
name = "a"
kind = "openai"
url = "http://127.0.0.1:1/v1"
model = "m"
api_key_file = "` + keyFile + `"

[[brain]]
name = "b"
kind = "openai"
url = "http://127.0.0.1:1/v1"
model = "m"
api_key_env = "OMABRAIN_TEST_KEYS"

[[brain]]
name = "c"
kind = "openai"
url = "http://127.0.0.1:1/v1"
model = "m"
api_key_env = "OMABRAIN_TEST_KEYS_UNSET"
`
	for p, text := range map[string]string{keyFile: "from-the-file\n", filepath.Join(dir, "brains.toml"): toml} {
		if err := os.WriteFile(p, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	s := Start(Options{ConfigDir: dir, StateDir: t.TempDir(), Discover: func() discover.Found { return discover.Found{} }})
	if err := s.Wait(context.Background()); err != nil {
		t.Fatal(err)
	}
	got := s.Keys()
	slices.Sort(got)
	if !slices.Equal(got, []string{"from-the-file", "from-the-variable"}) {
		t.Errorf("Keys = %q (config errors %q)", got, s.ConfigErrors())
	}
}
