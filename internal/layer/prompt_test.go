package layer

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

// touch writes a file and gives it a modification time n seconds after a fixed
// start, so a test never depends on the clock's granularity.
func touch(t *testing.T, path, text string, n int) {
	t.Helper()
	must(t, os.MkdirAll(filepath.Dir(path), 0o755))
	must(t, os.WriteFile(path, []byte(text), 0o644))
	at := time.Unix(1_700_000_000+int64(n), 0)
	must(t, os.Chtimes(path, at, at))
}

// project is a repository with an AGENTS.md, a private file and two skills,
// one of them user-only, under a home folder.
func project(t *testing.T) (c *Composer, repo string) {
	t.Helper()
	root := tree(t, map[string]string{
		"home/r/.git/HEAD":                    "",
		"home/r/AGENTS.md":                    "Rule one.",
		"home/r/sub/":                         "",
		"home/other/AGENTS.md":                "Another folder.",
		"home/.claude/skills/shown/SKILL.md":  "---\nname: shown\ndescription: Visible skill.\n---\nShown body.\n",
		"home/.claude/skills/hidden/SKILL.md": "---\nname: hidden\ndescription: User only skill.\ndisable-model-invocation: true\n---\nHidden body.\n",
	}, nil)
	home := filepath.Join(root, "home")
	return NewComposer(Env{Home: home}, "BASE"), filepath.Join(home, "r")
}

func TestPromptHoldsBaseThenInstructionsThenCatalog(t *testing.T) {
	c, repo := project(t)
	p, fresh := c.For(repo)
	if len(fresh) != 0 {
		t.Errorf("warnings: %v", fresh)
	}
	i, j, k := strings.Index(p.Text, "BASE"), strings.Index(p.Text, "Rule one."), strings.Index(p.Text, "- shown (")
	if i != 0 || j < i || k < j {
		t.Errorf("order wrong (base %d, instructions %d, catalog %d):\n%s", i, j, k, p.Text)
	}
	if strings.Contains(p.Text, "hidden") {
		t.Errorf("a user-only skill is in the text:\n%s", p.Text)
	}
	if p.BaseBytes != 4 || p.InstructionBytes != len(p.Instructions.Text) || p.CatalogBytes != len(p.Catalog.Render()) {
		t.Errorf("sizes = %d %d %d", p.BaseBytes, p.InstructionBytes, p.CatalogBytes)
	}
	if _, ok := c.Skill("hidden"); !ok {
		t.Error("the user-only skill is not found by name")
	}
}

func TestPromptWithNothingToAddIsTheBase(t *testing.T) {
	root := tree(t, map[string]string{"srv/app/": ""}, nil)
	p, _ := NewComposer(Env{Home: filepath.Join(root, "home")}, "BASE").For(filepath.Join(root, "srv/app"))
	if p.Text != "BASE" {
		t.Errorf("text = %q", p.Text)
	}
}

func TestPromptIsKeptUntilTheFolderOrAFileChanges(t *testing.T) {
	c, repo := project(t)
	touch(t, filepath.Join(repo, "AGENTS.md"), "Rule one.", 1)
	first, _ := c.For(repo)
	if again, _ := c.For(repo); again != first {
		t.Fatal("nothing changed, but the prompt was built again")
	}
	if again, _ := c.For(repo + "/"); again != first {
		t.Error("the same folder spelled with a slash was built again")
	}

	// Another folder: built again, and again when coming back.
	sub, _ := c.For(filepath.Join(repo, "sub"))
	if sub == first || sub.Dir != filepath.Join(repo, "sub") || sub.Text != first.Text {
		t.Errorf("a new folder was not built: %+v", sub.Dir)
	}
	if back, _ := c.For(repo); back == first || back.Text != first.Text {
		t.Error("coming back must build again with the same text")
	}

	tests := []struct {
		name   string
		change func()
		want   string // text that the rebuilt prompt has
	}{
		{"a file read changes", func() { touch(t, filepath.Join(repo, "AGENTS.md"), "Rule two.", 2) }, "Rule two."},
		{"a private file appears", func() { touch(t, filepath.Join(repo, "CLAUDE.local.md"), "Private rule.", 3) }, "Private rule."},
		{"a file read goes away", func() { must(t, os.Remove(filepath.Join(repo, "CLAUDE.local.md"))) }, "Rule two."},
		{"a skill appears", func() {
			touch(t, filepath.Join(filepath.Dir(repo), ".claude/skills/new/SKILL.md"), "---\nname: new\ndescription: Brand new.\n---\n", 4)
		}, "- new ("},
		{"a skill changes", func() {
			touch(t, filepath.Join(filepath.Dir(repo), ".claude/skills/new/SKILL.md"), "---\nname: new\ndescription: Changed words.\n---\n", 5)
		}, "Changed words."},
		{"an agent appears", func() {
			touch(t, filepath.Join(repo, ".agents/agents/reviewer.md"), agent("reviewer", "description: Review changes.\n", "Check the patch."), 6)
		}, "Available subagents"},
		{"a skipped skill is fixed", func() {
			touch(t, filepath.Join(filepath.Dir(repo), ".claude/skills/broken/SKILL.md"), "no frontmatter", 7)
			c.For(repo) // built with the skill skipped
			touch(t, filepath.Join(filepath.Dir(repo), ".claude/skills/broken/SKILL.md"), "---\nname: broken\ndescription: Fixed now.\n---\n", 8)
		}, "- broken ("},
	}
	for _, tc := range tests {
		before, _ := c.For(repo)
		tc.change()
		after, _ := c.For(repo)
		if after == before || !strings.Contains(after.Text, tc.want) {
			t.Errorf("%s: rebuilt = %v, text lacks %q", tc.name, after != before, tc.want)
		}
		if stable, _ := c.For(repo); stable != after {
			t.Errorf("%s: built again with no further change", tc.name)
		}
	}
}

func TestWarningsAreToldOnce(t *testing.T) {
	c, repo := project(t)
	home := filepath.Dir(repo)
	touch(t, filepath.Join(home, ".claude/skills/nofront/SKILL.md"), "no frontmatter", 1)
	p, fresh := c.For(repo)
	if len(fresh) != 1 || !strings.Contains(fresh[0], "nofront") {
		t.Fatalf("fresh = %q", fresh)
	}
	touch(t, filepath.Join(repo, "AGENTS.md"), "Changed.", 2) // a rebuild keeps the warning
	rebuilt, fresh := c.For(repo)
	if rebuilt == p || len(fresh) != 0 || len(rebuilt.Warnings) != 1 {
		t.Errorf("rebuilt = %v, fresh = %q, warnings = %q", rebuilt != p, fresh, rebuilt.Warnings)
	}
}

func TestAWorkingFolderThatIsNotAFolderIsAWarningNotAFailure(t *testing.T) {
	c, repo := project(t)
	p, fresh := c.For(filepath.Join(repo, "missing"))
	if p.Text != "BASE" || len(fresh) != 3 {
		t.Errorf("text = %q, fresh = %q", p.Text, fresh)
	}
}

func TestContextReportsFilesSkillsAndSize(t *testing.T) {
	c, repo := project(t)
	touch(t, filepath.Join(repo, "CLAUDE.local.md"), "Private.", 1)
	touch(t, filepath.Join(repo, ".agents/agents/reviewer.md"), agent("reviewer", "description: Review changes.\n", "Check the patch."), 2)
	p, _ := c.For(repo)
	got := p.Context()
	for _, want := range []string{
		"system text for " + repo + ": ",
		strings.Join([]string{strconv.Itoa(len(p.Text)), "bytes, about", strconv.Itoa(p.Tokens()), "tokens"}, " "),
		"instruction files read (2):",
		"project " + filepath.Join(repo, "AGENTS.md"),
		"project " + filepath.Join(repo, "CLAUDE.local.md"),
		"skills: 2 found, 1 in the catalog, 1 user-only (run by /name)",
		"agents: 1 available to routed child turns",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("context lacks %q:\n%s", want, got)
		}
	}
	if p.Tokens() != (len(p.Text)+3)/4 {
		t.Errorf("tokens = %d", p.Tokens())
	}
}

func TestActivateCarriesTheFolderAndTheFullText(t *testing.T) {
	c, repo := project(t)
	c.For(repo)
	sk, _ := c.Skill("hidden")
	got, err := c.Env.Activate(sk)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"# Skill: hidden", filepath.Dir(sk.Path), "name: hidden", "disable-model-invocation: true", "Hidden body."} {
		if !strings.Contains(got, want) {
			t.Errorf("activation lacks %q:\n%s", want, got)
		}
	}
}
