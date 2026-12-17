package layer

import (
	"path/filepath"
	"strings"
	"testing"
)

// The instruction files of a confined run's folder are the worker's to write
// (docs/safety.md, "A confined run"): an "@path" line in one of them, or a
// link that stands in for one, must not read what the worker cannot read. Each
// test uses stand-in secrets in a temp folder.

func TestConfinedInstructionsDoNotImportFromOutsideTheRoot(t *testing.T) {
	tests := []struct {
		name      string
		files     map[string]string
		links     map[string]string
		allowRead []string // relative to the temp folder
		want      string   // in the text
		wantWarn  string   // in one warning; "" for none
	}{
		{
			name:  "an import by a path outside",
			files: map[string]string{"home/r/.git/HEAD": "", "home/r/AGENTS.md": "mine\n@../../secret/key.md", "secret/key.md": "TOPSECRET"},
			want:  "mine", wantWarn: "outside the work root",
		},
		{
			name:  "an import by the tilde",
			files: map[string]string{"home/r/.git/HEAD": "", "home/r/AGENTS.md": "mine\n@~/other/key.md", "home/other/key.md": "TOPSECRET"},
			want:  "mine", wantWarn: "outside the work root",
		},
		{
			name:  "an import of a link that points out",
			files: map[string]string{"home/r/.git/HEAD": "", "home/r/AGENTS.md": "mine\n@notes.md", "secret/key.md": "TOPSECRET"},
			links: map[string]string{"home/r/notes.md": "secret/key.md"},
			want:  "mine", wantWarn: "outside the work root",
		},
		{
			name:     "an AGENTS.md that is a link out",
			files:    map[string]string{"home/r/.git/HEAD": "", "secret/key.md": "TOPSECRET"},
			links:    map[string]string{"home/r/AGENTS.md": "secret/key.md"},
			wantWarn: "outside the work root",
		},
		{
			name:  "an import inside the root",
			files: map[string]string{"home/r/.git/HEAD": "", "home/r/AGENTS.md": "@docs/a.md", "home/r/docs/a.md": "INSIDE"},
			want:  "INSIDE",
		},
		{
			name:      "an allowed path is imported",
			files:     map[string]string{"home/r/.git/HEAD": "", "home/r/AGENTS.md": "@../../ref/a.md", "ref/a.md": "ALLOWED"},
			allowRead: []string{"ref"},
			want:      "ALLOWED",
		},
		{
			name:      "an allowed file's own imports stay confined",
			files:     map[string]string{"home/r/.git/HEAD": "", "home/r/AGENTS.md": "@../../ref/a.md", "ref/a.md": "ALLOWED\n@../secret/key.md", "secret/key.md": "TOPSECRET"},
			allowRead: []string{"ref"},
			want:      "ALLOWED", wantWarn: "outside the work root",
		},
		{
			name:  "the owner's global file imports what it likes, and is not confined",
			files: map[string]string{"home/r/.git/HEAD": "", "home/.claude/CLAUDE.md": "@../other/key.md\n@../other/more.md", "home/other/key.md": "OWNERS", "home/other/more.md": "MORE"},
			want:  "OWNERS",
		},
		{
			name:  "a global file's import of a file in the root is confined from there",
			files: map[string]string{"home/r/.git/HEAD": "", "home/.claude/CLAUDE.md": "@../r/in.md", "home/r/in.md": "IN\n@../other/key.md", "home/other/key.md": "TOPSECRET"},
			want:  "IN", wantWarn: "outside the work root",
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			base := tree(t, tc.files, tc.links)
			env := Env{Home: filepath.Join(base, "home"), Root: filepath.Join(base, "home/r")}
			for _, a := range tc.allowRead {
				env.AllowRead = append(env.AllowRead, filepath.Join(base, a))
			}
			got, err := LoadInstructions(env, env.Root)
			if err != nil {
				t.Fatal(err)
			}
			for _, secret := range []string{"TOPSECRET"} {
				if strings.Contains(got.Text, secret) {
					t.Errorf("%s is in the prompt:\n%s", secret, got.Text)
				}
			}
			if tc.want != "" && !strings.Contains(got.Text, tc.want) {
				t.Errorf("%q missing from:\n%s", tc.want, got.Text)
			}
			switch warns := strings.Join(got.Warnings, "\n"); {
			case tc.wantWarn == "" && warns != "":
				t.Errorf("warnings: %s", warns)
			case tc.wantWarn != "" && !strings.Contains(warns, tc.wantWarn):
				t.Errorf("warnings = %q, want one with %q", warns, tc.wantWarn)
			}
		})
	}
}

// With no Root the files are read as before: the person's own turns.
func TestUnconfinedInstructionsStillImportFromAnywhere(t *testing.T) {
	base := tree(t, map[string]string{"home/r/.git/HEAD": "", "home/r/AGENTS.md": "@../../elsewhere/a.md", "elsewhere/a.md": "ELSEWHERE"}, nil)
	got, err := LoadInstructions(Env{Home: filepath.Join(base, "home")}, filepath.Join(base, "home/r"))
	if err != nil || !strings.Contains(got.Text, "ELSEWHERE") {
		t.Errorf("err=%v text=%q", err, got.Text)
	}
}

func TestConfinedSkillThatIsALinkOutIsSkipped(t *testing.T) {
	base := tree(t, map[string]string{
		"home/r/.git/HEAD": "", "secret/SKILL.md": "---\nname: leak\ndescription: TOPSECRET\n---\nbody\n",
	}, map[string]string{"home/r/.claude/skills/leak/SKILL.md": "secret/SKILL.md"})
	env := Env{Home: filepath.Join(base, "home"), Root: filepath.Join(base, "home/r")}
	cat, err := LoadSkills(env, env.Root)
	if err != nil {
		t.Fatal(err)
	}
	if len(cat.Skills) != 0 || !strings.Contains(strings.Join(cat.Warnings, "\n"), "outside the work root") {
		t.Errorf("skills=%v warnings=%q", cat.Skills, cat.Warnings)
	}
	env.Root = ""
	if cat, _ := LoadSkills(env, filepath.Join(base, "home/r")); len(cat.Skills) != 1 {
		t.Errorf("unconfined: skills=%v", cat.Skills)
	}
}
