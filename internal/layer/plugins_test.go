package layer

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// pluginTree is a scratch home with plugins installed. Each plugin is
// "name@market" with its skills (folder -> SKILL.md text).
func pluginTree(t *testing.T, installed, settings string, plugins map[string]map[string]string, extra map[string]string) (Env, string) {
	t.Helper()
	files := map[string]string{"home/work/.git/HEAD": ""}
	for k, v := range extra {
		files[k] = v
	}
	if installed != "" {
		files["home/.claude/plugins/installed_plugins.json"] = installed
	}
	if settings != "" {
		files["home/.claude/settings.json"] = settings
	}
	for dir, skills := range plugins {
		for folder, text := range skills {
			files["plug/"+dir+"/skills/"+folder+"/SKILL.md"] = text
		}
	}
	root := tree(t, files, nil)
	if installed != "" { // $ROOT stands for the temp dir, known only now
		must(t, writeFile(filepath.Join(root, "home/.claude/plugins/installed_plugins.json"), strings.ReplaceAll(installed, "$ROOT", root)))
	}
	return Env{Home: filepath.Join(root, "home")}, root
}

const installedTwo = `{"version":2,"plugins":{
 "pstack@market":[{"scope":"user","installPath":"$ROOT/plug/pstack","version":"1"}],
 "off@market":[{"scope":"user","installPath":"$ROOT/plug/off","version":"1"}],
 "gone@market":[{"scope":"user","installPath":"$ROOT/plug/gone","version":"1"}]
}}`

func TestPluginSkillsAreNamedPluginColonSkill(t *testing.T) {
	env, root := pluginTree(t, installedTwo,
		`{"enabledPlugins":{"pstack@market":true,"off@market":false,"gone@market":true}}`,
		map[string]map[string]string{
			"pstack": {
				"poteto-mode": "---\nname: poteto-mode\ndescription: a style\ndisable-model-invocation: true\n---\nbody\n",
				"unslop":      skill("unslop", "less slop"),
				"odd-folder":  skill("other", "name differs from folder"),
			},
			"off": {"hidden": skill("hidden", "from a disabled plugin")},
		}, map[string]string{
			// the same bare name as a plugin skill: no clash, the names differ by the prefix
			"home/.claude/skills/unslop/SKILL.md": skill("unslop", "the folder one"),
		})
	got, err := LoadSkills(env, filepath.Join(root, "home/work"))
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"pstack:other", "pstack:poteto-mode", "pstack:unslop", "unslop"}
	if !eq(names(got), want) {
		t.Fatalf("skills = %v, want %v (warnings %v)", names(got), want, got.Warnings)
	}
	for _, s := range got.Skills {
		if strings.HasPrefix(s.Name, "pstack:") && s.Scope != ScopePlugin {
			t.Errorf("%s scope = %v", s.Name, s.Scope)
		}
		if s.Name == "pstack:poteto-mode" && !s.UserOnly {
			t.Error("disable-model-invocation not read for a plugin skill")
		}
	}
	if s, ok := got.Lookup("pstack:poteto-mode"); !ok || filepath.Join(root, "plug/pstack/skills/poteto-mode/SKILL.md") != s.Path {
		t.Errorf("Lookup = %+v, %v", s, ok)
	}
	if s, _ := got.Lookup("unslop"); s.Scope != ScopeUser {
		t.Errorf("the folder skill lost: %+v", s)
	}
	for _, w := range got.Warnings {
		if strings.Contains(w, "pstack:") && strings.Contains(w, "breaks the rules") {
			t.Errorf("the colon of a plugin name is a warning: %s", w)
		}
	}
	if len(got.Warnings) != 1 || !strings.Contains(got.Warnings[0], `"other" does not match its folder`) {
		t.Errorf("warnings = %v", got.Warnings)
	}
}

func TestPluginNotInEnabledPluginsIsNotLoaded(t *testing.T) {
	env, root := pluginTree(t, installedTwo, `{"enabledPlugins":{"pstack@market":true}}`,
		map[string]map[string]string{"pstack": {"a": skill("a", "x")}, "off": {"b": skill("b", "y")}}, nil)
	got, _ := LoadSkills(env, filepath.Join(root, "home/work"))
	if !eq(names(got), []string{"pstack:a"}) {
		t.Errorf("skills = %v", names(got))
	}
}

func TestPluginEnabledInTheProjectSettings(t *testing.T) {
	env, root := pluginTree(t, installedTwo, `{"enabledPlugins":{"pstack@market":true,"off@market":true}}`,
		map[string]map[string]string{"pstack": {"a": skill("a", "x")}, "off": {"b": skill("b", "y")}},
		map[string]string{
			"home/work/.claude/settings.json":       `{"enabledPlugins":{"off@market":false}}`,
			"home/work/.claude/settings.local.json": `{"enabledPlugins":{"pstack@market":false}}`,
		})
	got, _ := LoadSkills(env, filepath.Join(root, "home/work"))
	if len(got.Skills) != 0 {
		t.Errorf("skills = %v: the nearer settings must win", names(got))
	}
}

func TestPluginOfAnotherProjectIsNotLoaded(t *testing.T) {
	installed := `{"version":2,"plugins":{
 "p@m":[{"scope":"project","projectPath":"$ROOT/home/other","installPath":"$ROOT/plug/p"}],
 "q@m":[{"scope":"local","projectPath":"$ROOT/home/work","installPath":"$ROOT/plug/q"}]}}`
	env, root := pluginTree(t, installed, `{"enabledPlugins":{"p@m":true,"q@m":true}}`,
		map[string]map[string]string{"p": {"a": skill("a", "x")}, "q": {"b": skill("b", "y")}}, nil)
	got, _ := LoadSkills(env, filepath.Join(root, "home/work"))
	if !eq(names(got), []string{"q:b"}) {
		t.Errorf("skills = %v", names(got))
	}
}

func TestPluginFilesMissingOrMalformedAreSkippedSilently(t *testing.T) {
	cases := map[string][2]string{
		"no files":           {"", ""},
		"no settings":        {installedTwo, ""},
		"bad installed":      {`{"plugins": [`, `{"enabledPlugins":{"pstack@market":true}}`},
		"bad settings":       {installedTwo, `not json`},
		"wrong shapes":       {`{"plugins":{"pstack@market":"x","a":[1,{"installPath":3}]}}`, `{"enabledPlugins":[true]}`},
		"plugins is a list":  {`{"plugins":[]}`, `{"enabledPlugins":{"pstack@market":true}}`},
		"install path gone":  {`{"plugins":{"pstack@market":[{"installPath":"/no/such/dir"}]}}`, `{"enabledPlugins":{"pstack@market":true}}`},
		"relative path":      {`{"plugins":{"pstack@market":[{"installPath":"plug/pstack"}]}}`, `{"enabledPlugins":{"pstack@market":true}}`},
		"key without plugin": {`{"plugins":{"@market":[{"installPath":"/tmp"}]}}`, `{"enabledPlugins":{"@market":true}}`},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			env, root := pluginTree(t, c[0], c[1], map[string]map[string]string{"pstack": {"a": skill("a", "x")}},
				map[string]string{"home/.claude/skills/f/SKILL.md": skill("f", "a folder skill")})
			got, err := LoadSkills(env, filepath.Join(root, "home/work"))
			if err != nil {
				t.Fatal(err)
			}
			if len(got.Warnings) != 0 {
				t.Errorf("warnings: %v", got.Warnings)
			}
			for _, n := range names(got) {
				if strings.Contains(n, ":") {
					t.Errorf("a plugin skill %s from a bad file", n)
				}
			}
			if _, ok := got.Lookup("f"); !ok {
				t.Error("the folder skill is gone")
			}
		})
	}
}

func TestPluginSkillWithoutDescriptionIsAWarning(t *testing.T) {
	env, root := pluginTree(t, installedTwo, `{"enabledPlugins":{"pstack@market":true}}`,
		map[string]map[string]string{"pstack": {"bad": "---\nname: bad\n---\nbody"}}, nil)
	got, _ := LoadSkills(env, filepath.Join(root, "home/work"))
	if len(got.Skills) != 0 || len(got.Warnings) != 1 {
		t.Errorf("skills %v warnings %v", names(got), got.Warnings)
	}
}

func TestCatalogListsAShownPluginSkillLikeAnyOther(t *testing.T) {
	env, root := pluginTree(t, installedTwo, `{"enabledPlugins":{"pstack@market":true}}`,
		map[string]map[string]string{"pstack": {
			"a": skill("a", "PLUGINDESC"),
			"u": "---\nname: u\ndescription: USERONLY\ndisable-model-invocation: true\n---\n",
		}}, nil)
	got, _ := LoadSkills(env, filepath.Join(root, "home/work"))
	want := "- pstack:a (" + filepath.Join(root, "plug/pstack/skills/a/SKILL.md") + "): PLUGINDESC"
	if out := got.Render(); !strings.HasSuffix(out, want) || strings.Contains(out, "USERONLY") {
		t.Errorf("catalog:\n%s", out)
	}
}

func TestComposerWatchesThePluginFiles(t *testing.T) {
	env, root := pluginTree(t, installedTwo, `{"enabledPlugins":{"pstack@market":true}}`,
		map[string]map[string]string{"pstack": {"a": skill("a", "x")}}, nil)
	c := NewComposer(env, "base")
	dir := filepath.Join(root, "home/work")
	p, _ := c.For(dir)
	if _, ok := p.Catalog.Lookup("pstack:a"); !ok {
		t.Fatal("not loaded")
	}
	if q, _ := c.For(dir); q != p {
		t.Fatal("rebuilt with nothing changed")
	}
	must(t, writeFile(filepath.Join(root, "home/.claude/settings.json"), `{"enabledPlugins":{"pstack@market":false}}`))
	q, _ := c.For(dir)
	if q == p {
		t.Fatal("not rebuilt after the plugin was disabled")
	}
	if _, ok := q.Catalog.Lookup("pstack:a"); ok {
		t.Error("still loaded")
	}
}

func writeFile(path, text string) error { return os.WriteFile(path, []byte(text), 0o644) }

func TestContextCountsThePluginSkills(t *testing.T) {
	env, root := pluginTree(t, installedTwo, `{"enabledPlugins":{"pstack@market":true}}`,
		map[string]map[string]string{"pstack": {"a": skill("a", "x"), "b": skill("b", "y")}}, nil)
	p, _ := NewComposer(env, "base").For(filepath.Join(root, "home/work"))
	if got := p.Context(); !strings.Contains(got, "skills: 2 found, 2 in the catalog, 0 user-only (run by /name); 2 from plugins") {
		t.Errorf("context:\n%s", got)
	}
}
