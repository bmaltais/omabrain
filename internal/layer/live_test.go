//go:build live

package layer

import (
	"os"
	"testing"
	"unicode/utf8"
)

// TestLiveInstructionsAndSkills reads this machine's real instruction files and
// skills for the working folder $OMABRAIN_WORKDIR (default ~/github/omabrain),
// and prints what was read, never what the files say. Run with
//
//	go test -tags live ./internal/layer -run Live -v
func TestLiveInstructionsAndSkills(t *testing.T) {
	home, err := os.UserHomeDir()
	if err != nil {
		t.Fatal(err)
	}
	workdir := os.Getenv("OMABRAIN_WORKDIR")
	if workdir == "" {
		workdir = home + "/github/omabrain"
	}
	env := Env{Home: home}

	ins, err := LoadInstructions(env, workdir)
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("working folder %s", workdir)
	for _, f := range ins.Files {
		by := ""
		if f.ImportedBy != "" {
			by = " (imported by " + f.ImportedBy + ")"
		}
		t.Logf("instruction file [%s] %s%s", f.Origin, f.Path, by)
	}
	for _, w := range ins.Warnings {
		t.Logf("instruction warning: %s", w)
	}
	t.Logf("instructions text: %d bytes, ~%d tokens", len(ins.Text), tokens(ins.Text))

	cat, err := LoadSkills(env, workdir)
	if err != nil {
		t.Fatal(err)
	}
	text := cat.Render()
	user := 0
	for _, s := range cat.Skills {
		if s.Scope == ScopeUser {
			user++
		}
	}
	t.Logf("skills: %d (%d user, %d project), %d warnings", len(cat.Skills), user, len(cat.Skills)-user, len(cat.Warnings))
	for _, w := range cat.Warnings {
		t.Logf("skill warning: %s", w)
	}
	t.Logf("catalog: %d bytes, %d characters, ~%d tokens (bytes/4), %d bytes per skill", len(text), utf8.RuneCountInString(text), tokens(text), len(text)/max(len(cat.Skills), 1))
	var desc, path int
	for _, s := range cat.Skills {
		desc += len(s.Description)
		path += len(s.Path)
	}
	t.Logf("of which descriptions %d bytes, paths %d bytes, names and punctuation %d bytes", desc, path, len(text)-desc-path-len(catalogIntro))
}

// tokens estimates tokens at four bytes each, the usual rule for English.
func tokens(s string) int { return (len(s) + 3) / 4 }
