package layer

import (
	"path/filepath"
	"strings"
	"testing"
)

// skill is a SKILL.md with the given name and description.
func skill(name, desc string) string {
	return "---\nname: " + name + "\ndescription: " + desc + "\n---\n\n# " + name + "\n\nBody.\n"
}

func names(c Catalog) []string {
	var out []string
	for _, s := range c.Skills {
		out = append(out, s.Name)
	}
	return out
}

func TestSkillsBadWorkdir(t *testing.T) {
	root := tree(t, map[string]string{"home/f": ""}, nil)
	env := Env{Home: filepath.Join(root, "home")}
	for _, w := range []string{"relative/dir", filepath.Join(root, "missing"), filepath.Join(root, "home/f")} {
		if _, err := LoadSkills(env, w); err == nil {
			t.Errorf("workdir %q: no error", w)
		}
	}
}

func TestSkillsFound(t *testing.T) {
	root := tree(t, map[string]string{
		"home/r/.git/HEAD":                            "",
		"home/r/.agents/skills/p1/SKILL.md":           skill("p1", "project agents"),
		"home/r/.claude/skills/p2/SKILL.md":           skill("p2", "project claude"),
		"home/r/pkg/.agents/skills/p3/SKILL.md":       skill("p3", "nested project"),
		"home/.agents/skills/u1/SKILL.md":             skill("u1", "user agents"),
		"home/.claude/skills/u2/SKILL.md":             skill("u2", "user claude"),
		"home/.claude/skills/README.md":               "not a skill",
		"home/.claude/skills/empty/":                  "",
		"home/.claude/skills/.trash/x/SKILL.md":       skill("x", "hidden folder"),
		"home/.claude/skills/node_modules/n/SKILL.md": skill("n", "dependency"),
		"home/.claude/skills/synced/id/deep/SKILL.md": skill("deep", "two levels down"),
		"home/.claude/skills/nofile/notes.md":         "no SKILL.md",
		"home/.claude/skills/lower/skill.md":          skill("lower", "file name must be exactly SKILL.md"),
		// outside the chain
		"home/other/.agents/skills/o/SKILL.md":  skill("o", "another project"),
		"home/r/pkg2/.agents/skills/q/SKILL.md": skill("q", "a sibling folder"),
	}, nil)
	got, err := LoadSkills(Env{Home: filepath.Join(root, "home")}, filepath.Join(root, "home/r/pkg"))
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"p1", "p2", "p3", "u1", "u2"}
	if !eq(names(got), want) {
		t.Errorf("skills = %v, want %v", names(got), want)
	}
	if len(got.Warnings) != 0 {
		t.Errorf("warnings: %v", got.Warnings)
	}
	for _, s := range got.Skills {
		wantScope := ScopeProject
		if strings.HasPrefix(s.Name, "u") {
			wantScope = ScopeUser
		}
		if s.Scope != wantScope {
			t.Errorf("%s scope = %v", s.Name, s.Scope)
		}
		if !filepath.IsAbs(s.Path) || filepath.Base(s.Path) != "SKILL.md" {
			t.Errorf("%s path = %q", s.Name, s.Path)
		}
	}
}

func TestSkillsOverrides(t *testing.T) {
	same := skill("dup", "the same text")
	tests := []struct {
		name      string
		files     map[string]string
		links     map[string]string
		winner    string // path of dup's SKILL.md, relative to the temp dir
		desc      string
		warnings  int // 0 or 1
		warnWords []string
	}{
		{
			name: "project over user",
			files: map[string]string{
				"home/r/.git/HEAD": "", "home/r/.agents/skills/dup/SKILL.md": skill("dup", "project"),
				"home/.agents/skills/dup/SKILL.md": skill("dup", "user"),
			},
			winner: "home/r/.agents/skills/dup/SKILL.md", desc: "project", warnings: 1,
			warnWords: []string{`"dup"`, "hides", "project skill wins over a user skill"},
		},
		{
			name: "nearer folder over the root",
			files: map[string]string{
				"home/r/.git/HEAD": "", "home/r/.agents/skills/dup/SKILL.md": skill("dup", "root"),
				"home/r/pkg/.agents/skills/dup/SKILL.md": skill("dup", "near"),
			},
			winner: "home/r/pkg/.agents/skills/dup/SKILL.md", desc: "near", warnings: 1,
		},
		{
			name: ".agents over .claude in one folder",
			files: map[string]string{
				"home/r/.git/HEAD": "", "home/r/pkg/.agents/skills/dup/SKILL.md": skill("dup", "agents"),
				"home/r/pkg/.claude/skills/dup/SKILL.md": skill("dup", "claude"),
			},
			winner: "home/r/pkg/.agents/skills/dup/SKILL.md", desc: "agents", warnings: 1,
		},
		{
			name: "~/.agents over ~/.claude",
			files: map[string]string{
				"home/r/.git/HEAD": "", "home/.agents/skills/dup/SKILL.md": skill("dup", "agents"),
				"home/.claude/skills/dup/SKILL.md": skill("dup", "claude"),
			},
			winner: "home/.agents/skills/dup/SKILL.md", desc: "agents", warnings: 1,
		},
		{
			name: "a copy with the same text is not a warning",
			files: map[string]string{
				"home/r/.git/HEAD": "", "home/.agents/skills/dup/SKILL.md": same, "home/.claude/skills/dup/SKILL.md": same,
			},
			winner: "home/.agents/skills/dup/SKILL.md", desc: "the same text",
		},
		{
			name:   "the same folder reached by a link is not a warning",
			files:  map[string]string{"home/r/.git/HEAD": "", "home/.agents/skills/dup/SKILL.md": skill("dup", "one")},
			links:  map[string]string{"home/.claude/skills/dup": "home/.agents/skills/dup"},
			winner: "home/.agents/skills/dup/SKILL.md", desc: "one",
		},
		{
			name: "the name decides, not the folder",
			files: map[string]string{
				"home/r/.git/HEAD": "", "home/r/.agents/skills/a/SKILL.md": skill("dup", "from a"),
				"home/.agents/skills/b/SKILL.md": skill("dup", "from b"),
			},
			winner: "home/r/.agents/skills/a/SKILL.md", desc: "from a", warnings: 3, // two name/folder mismatches, then the hidden skill
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			tc.files["home/r/pkg/"] = ""
			root := tree(t, tc.files, tc.links)
			got, err := LoadSkills(Env{Home: filepath.Join(root, "home")}, filepath.Join(root, "home/r/pkg"))
			if err != nil {
				t.Fatal(err)
			}
			s, ok := got.Lookup("dup")
			if !ok {
				t.Fatalf("no dup in %v", names(got))
			}
			if want := filepath.Join(root, tc.winner); s.Path != want || s.Description != tc.desc {
				t.Errorf("winner = %s (%q), want %s (%q)", s.Path, s.Description, want, tc.desc)
			}
			if len(got.Warnings) != tc.warnings {
				t.Errorf("warnings = %q, want %d", got.Warnings, tc.warnings)
			}
			for _, w := range tc.warnWords {
				if len(got.Warnings) == 0 || !strings.Contains(got.Warnings[0], w) {
					t.Errorf("warning %q lacks %q", got.Warnings, w)
				}
			}
			if n := len(got.Skills); n != 1 {
				t.Errorf("%d skills, want one dup: %v", n, names(got))
			}
		})
	}
}

func TestSkillsSymlinks(t *testing.T) {
	root := tree(t, map[string]string{
		"elsewhere/real/SKILL.md":  skill("real", "behind a link"),
		"elsewhere/other/SKILL.md": skill("other", "behind a link"),
		"home/r/.git/HEAD":         "",
	}, map[string]string{
		"home/.claude/skills/real":   "elsewhere/real",
		"home/.agents/skills/other":  "elsewhere/other",
		"home/.agents/skills/broken": "elsewhere/nothing",
	})
	got, err := LoadSkills(Env{Home: filepath.Join(root, "home")}, filepath.Join(root, "home/r"))
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"other", "real"}; !eq(names(got), want) {
		t.Errorf("skills = %v, want %v", names(got), want)
	}
	s, _ := got.Lookup("real")
	if want := filepath.Join(root, "home/.claude/skills/real/SKILL.md"); s.Path != want {
		t.Errorf("path = %s, want the link's path %s", s.Path, want)
	}
	if len(got.Warnings) != 0 {
		t.Errorf("warnings = %q", got.Warnings)
	}
}

func TestSkillsParsing(t *testing.T) {
	long := strings.Repeat("a", 65)
	tests := []struct {
		name     string
		folder   string
		content  string
		wantName string // "" means the skill is skipped
		check    func(*testing.T, Skill)
		warn     string // substring of the one warning; "" means none
	}{
		{
			name: "every field", folder: "full", wantName: "full",
			content: "---\nname: full\ndescription: Does things. Use when needed.\nlicense: MIT\ncompatibility: Needs git\nmetadata:\n  author: me\n  version: 1.0\nallowed-tools: Bash(git:*) Read\n---\nBody",
			check: func(t *testing.T, s Skill) {
				if s.License != "MIT" || s.Compatibility != "Needs git" || s.Metadata["author"] != "me" || s.Metadata["version"] != "1" {
					t.Errorf("%+v", s)
				}
			},
		},
		{
			name: "folded and literal descriptions become one line", folder: "fold", wantName: "fold",
			content: "---\nname: fold\ndescription: >\n  First part\n  second part.\n---\n",
			check: func(t *testing.T, s Skill) {
				if s.Description != "First part second part." {
					t.Errorf("description = %q", s.Description)
				}
			},
		},
		{
			name: "quoted value with a colon", folder: "q", wantName: "q",
			content: "---\nname: q\ndescription: \"Use this skill when: asked\"\n---\n",
			check: func(t *testing.T, s Skill) {
				if s.Description != "Use this skill when: asked" {
					t.Errorf("description = %q", s.Description)
				}
			},
		},
		{
			name: "unquoted colon is rescued", folder: "colon", wantName: "colon",
			content: "---\nname: colon\ndescription: Use this skill when: the user asks about PDFs. It's good.\n---\n",
			check: func(t *testing.T, s Skill) {
				if s.Description != "Use this skill when: the user asks about PDFs. It's good." {
					t.Errorf("description = %q", s.Description)
				}
			},
		},
		{
			name: "CRLF and a byte order mark", folder: "crlf", wantName: "crlf",
			content: "\xef\xbb\xbf---\r\nname: crlf\r\ndescription: windows file\r\n---\r\nBody",
		},
		{
			name: "a number as the description", folder: "num", wantName: "num",
			content: "---\nname: num\ndescription: 42\n---\n",
			check: func(t *testing.T, s Skill) {
				if s.Description != "42" {
					t.Errorf("description = %q", s.Description)
				}
			},
		},
		{
			name: "name does not match the folder", folder: "folder", wantName: "other",
			content: "---\nname: other\ndescription: d\n---\n", warn: `"other" does not match its folder "folder"`,
		},
		{
			name: "a skill manager's prefix on the folder", folder: "Rajvardhman05-claude-model-router", wantName: "claude-model-router",
			content: "---\nname: claude-model-router\ndescription: d\n---\n",
		},
		{
			name: "the name ends the folder with no hyphen before it", folder: "xother", wantName: "other",
			content: "---\nname: other\ndescription: d\n---\n", warn: `"other" does not match its folder "xother"`,
		},
		{
			name: "no name: the folder name", folder: "nameless", wantName: "nameless",
			content: "---\ndescription: d\n---\n", warn: "no name",
		},
		{
			name: "name too long", folder: long, wantName: long,
			content: "---\nname: " + long + "\ndescription: d\n---\n", warn: "65 characters",
		},
		{
			name: "uppercase in the name", folder: "Upper", wantName: "Upper",
			content: "---\nname: Upper\ndescription: d\n---\n", warn: "breaks the rules",
		},
		{
			name: "double hyphen in the name", folder: "a--b", wantName: "a--b",
			content: "---\nname: a--b\ndescription: d\n---\n", warn: "breaks the rules",
		},
		{
			name: "hyphen at the end of the name", folder: "ab-", wantName: "ab-",
			content: "---\nname: ab-\ndescription: d\n---\n", warn: "breaks the rules",
		},
		{
			name: "description too long", folder: "wordy", wantName: "wordy",
			content: "---\nname: wordy\ndescription: " + strings.Repeat("x", 1025) + "\n---\n", warn: "1025 characters",
		},
		{
			name: "compatibility too long", folder: "compat", wantName: "compat",
			content: "---\nname: compat\ndescription: d\ncompatibility: " + strings.Repeat("x", 501) + "\n---\n", warn: "compatibility is 501",
		},
		{
			name: "missing description", folder: "nodesc", content: "---\nname: nodesc\n---\n", warn: "description is missing",
		},
		{
			name: "empty description", folder: "emptydesc", content: "---\nname: emptydesc\ndescription: \"  \"\n---\n", warn: "description is missing",
		},
		{
			name: "null description", folder: "nulldesc", content: "---\nname: nulldesc\ndescription:\n---\n", warn: "description is missing",
		},
		{
			name: "no frontmatter", folder: "plain", content: "# Just markdown\n", warn: "no frontmatter",
		},
		{
			name: "unclosed frontmatter", folder: "open", content: "---\nname: open\ndescription: d\n", warn: "no closing",
		},
		{
			name: "empty frontmatter", folder: "blank", content: "---\n---\nBody", warn: "empty",
		},
		{
			name: "unparseable YAML", folder: "bad", content: "---\nname: [unclosed\ndescription: {{\n---\n", warn: "not valid YAML",
		},
		{
			name: "frontmatter that is a list", folder: "list", content: "---\n- a\n- b\n---\n", warn: "not valid YAML",
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			root := tree(t, map[string]string{
				"home/.agents/skills/" + tc.folder + "/SKILL.md": tc.content, "home/r/.git/HEAD": "",
			}, nil)
			got, err := LoadSkills(Env{Home: filepath.Join(root, "home")}, filepath.Join(root, "home/r"))
			if err != nil {
				t.Fatal(err)
			}
			if tc.wantName == "" {
				if len(got.Skills) != 0 {
					t.Errorf("skill should be skipped, got %v", names(got))
				}
			} else {
				s, ok := got.Lookup(tc.wantName)
				if !ok || len(got.Skills) != 1 {
					t.Fatalf("skills = %v, want %q", names(got), tc.wantName)
				}
				if tc.check != nil {
					tc.check(t, s)
				}
			}
			switch {
			case tc.warn == "" && len(got.Warnings) != 0:
				t.Errorf("warnings: %q", got.Warnings)
			case tc.warn != "" && (len(got.Warnings) != 1 || !strings.Contains(got.Warnings[0], tc.warn)):
				t.Errorf("warnings = %q, want one with %q", got.Warnings, tc.warn)
			}
		})
	}
}

func TestCatalogRender(t *testing.T) {
	if got := (Catalog{}).Render(); got != "" {
		t.Errorf("empty catalog renders %q", got)
	}
	c := Catalog{Skills: []Skill{
		{Name: "a", Description: "Does a.", Path: "/h/.agents/skills/a/SKILL.md"},
		{Name: "b", Description: "Does b. Use when b.", Path: "/h/.claude/skills/b/SKILL.md"},
	}}
	got := c.Render()
	wantLines := []string{
		"- a (/h/.agents/skills/a/SKILL.md): Does a.",
		"- b (/h/.claude/skills/b/SKILL.md): Does b. Use when b.",
	}
	for _, l := range wantLines {
		if !strings.Contains(got, l+"\n") && !strings.HasSuffix(got, l) {
			t.Errorf("line %q missing:\n%s", l, got)
		}
	}
	if !strings.HasPrefix(got, catalogIntro+"\n\n") || !strings.Contains(catalogIntro, "`read`") || strings.HasSuffix(got, "\n") {
		t.Errorf("shape wrong:\n%q", got)
	}
}

func TestUserOnlySkillIsHiddenFromTheCatalogAndStillFound(t *testing.T) {
	userOnly := func(name, line string) string {
		return "---\nname: " + name + "\ndescription: Does " + name + ".\n" + line + "---\nBody.\n"
	}
	root := tree(t, map[string]string{
		"home/.claude/skills/shown/SKILL.md":   skill("shown", "Visible."),
		"home/.claude/skills/yes/SKILL.md":     userOnly("yes", "disable-model-invocation: true\n"),
		"home/.claude/skills/quoted/SKILL.md":  userOnly("quoted", "disable-model-invocation: \"True\"\n"),
		"home/.claude/skills/no/SKILL.md":      userOnly("no", "disable-model-invocation: false\n"),
		"home/.claude/skills/other/SKILL.md":   userOnly("other", "user-invocable: false\n"),
		"home/.claude/skills/neither/SKILL.md": userOnly("neither", ""),
	}, nil)
	got, err := LoadSkills(Env{Home: filepath.Join(root, "home")}, filepath.Join(root, "home"))
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Skills) != 6 || got.Shown() != 4 {
		t.Fatalf("skills = %v, shown = %d", names(got), got.Shown())
	}
	text := got.Render()
	for _, n := range []string{"shown", "no", "other", "neither"} {
		if !strings.Contains(text, "- "+n+" (") {
			t.Errorf("catalog lacks %s:\n%s", n, text)
		}
	}
	for _, n := range []string{"yes", "quoted"} {
		if strings.Contains(text, "- "+n+" (") {
			t.Errorf("catalog lists the user-only skill %s", n)
		}
		if s, ok := got.Lookup(n); !ok || !s.UserOnly {
			t.Errorf("%s: Lookup = %+v, %v", n, s, ok)
		}
	}
	if only := (Catalog{Skills: []Skill{{Name: "u", UserOnly: true}}}); only.Render() != "" {
		t.Error("a catalog of user-only skills renders text")
	}
}
