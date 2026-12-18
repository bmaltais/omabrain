package layer

import (
	"bytes"
	"fmt"
	"path/filepath"
	"sort"
	"strings"
	"unicode"
)

// Scope says where a skill was found.
type Scope int

const (
	ScopeProject Scope = iota // under the repository root or a folder down to the working folder
	ScopeUser                 // under the home folder
	ScopePlugin               // in an enabled Claude Code plugin, named "<plugin>:<skill>"
)

func (s Scope) String() string { return [...]string{"project", "user", "plugin"}[s] }

// Skill is one Agent Skill (https://agentskills.io/specification). allowed-tools
// is not read, because omabrain has no permission system.
type Skill struct {
	Name          string
	Description   string
	License       string
	Compatibility string
	Metadata      map[string]string
	Path          string // absolute path of the SKILL.md, as found (symlinks not resolved)
	Scope         Scope
	// UserOnly is Claude Code's disable-model-invocation: the catalog leaves
	// the skill out, and the person still runs it with /name.
	UserOnly bool
}

// Catalog is the skills found, ordered by name, and what was odd about them.
type Catalog struct {
	Skills   []Skill
	Warnings []string
}

// Name limits of the specification; a skill past them still loads, with a warning.
const (
	maxNameLen        = 64
	maxDescriptionLen = 1024
	maxCompatLen      = 500
)

// skillRoot is a folder that holds skill folders.
type skillRoot struct {
	dir    string
	scope  Scope
	prefix string // the plugin's name, for a plugin's folder; "" otherwise
}

// skillRoots lists the folders to scan, strongest first: for each folder of
// the project chain from the working folder up to the repository root,
// .agents/skills then .claude/skills; then the user's ~/.agents/skills and
// ~/.claude/skills; then the skills folders of the enabled plugins
// (plugins.go), whose names carry the plugin's as a prefix, so they never
// meet a skill of a folder. A skill found earlier in the list wins over a
// later one of the same name.
func skillRoots(env Env, dirs []string) []skillRoot {
	var roots []skillRoot
	for i := len(dirs) - 1; i >= 0; i-- {
		roots = append(roots,
			skillRoot{filepath.Join(dirs[i], ".agents", "skills"), ScopeProject, ""},
			skillRoot{filepath.Join(dirs[i], ".claude", "skills"), ScopeProject, ""})
	}
	if env.Home != "" {
		roots = append(roots,
			skillRoot{filepath.Join(env.Home, ".agents", "skills"), ScopeUser, ""},
			skillRoot{filepath.Join(env.Home, ".claude", "skills"), ScopeUser, ""})
	}
	return append(roots, pluginRoots(env, dirs)...)
}

// LoadSkills finds the Agent Skills that apply to workdir, per
// docs/standards.md.
//
// Each skills folder is scanned one level deep: a subfolder (or a link to one)
// that holds a file named SKILL.md is a skill. Hidden folders (.trash) and
// node_modules are skipped, and so is a folder deeper down, such as
// ~/.claude/skills/synced/<id>/<skill>, which Claude Code does not list either.
// The folders scanned are .agents/skills and .claude/skills in every folder
// from the repository root down to workdir (the nearest wins, as it does for
// instructions), then ~/.agents/skills and ~/.claude/skills, then the skills
// of the enabled Claude Code plugins, each named "<plugin>:<skill>" (the name
// rules are checked on the skill's own name). A project skill
// overrides a user skill of the same name, and a skill of a nearer folder
// overrides one of a farther folder; the one hidden gets a warning, unless it
// is the same file or has the same text. The error is for a workdir that is
// not an absolute path to a folder.
func LoadSkills(env Env, workdir string) (Catalog, error) {
	dirs, err := env.chain(workdir)
	if err != nil {
		return Catalog{}, err
	}
	var cat Catalog
	byName := map[string]int{}
	for _, root := range skillRoots(env, dirs) {
		entries, err := env.fs().ReadDir(root.dir)
		if err != nil {
			continue // a missing skills folder is normal
		}
		for _, e := range entries {
			n := e.Name()
			if strings.HasPrefix(n, ".") || n == "node_modules" {
				continue
			}
			dir := filepath.Join(root.dir, n)
			path := filepath.Join(dir, "SKILL.md")
			if !env.isDir(dir) || !env.isFile(path) {
				continue
			}
			if env.inRoot(path) && !env.readable(path) {
				cat.Warnings = append(cat.Warnings, fmt.Sprintf("skill %s: resolves outside the work root, skipped", path))
				continue
			}
			sk, warns, ok := parseSkill(env, path, n, root.scope)
			cat.Warnings = append(cat.Warnings, warns...)
			if !ok {
				continue
			}
			if root.prefix != "" {
				sk.Name = root.prefix + ":" + sk.Name
			}
			if i, dup := byName[sk.Name]; dup {
				if w := shadowWarning(env, cat.Skills[i], sk); w != "" {
					cat.Warnings = append(cat.Warnings, w)
				}
				continue
			}
			byName[sk.Name] = len(cat.Skills)
			cat.Skills = append(cat.Skills, sk)
		}
	}
	sort.SliceStable(cat.Skills, func(i, j int) bool { return cat.Skills[i].Name < cat.Skills[j].Name })
	return cat, nil
}

// shadowWarning says that kept hides hidden, or "" when they are the same
// skill (one file reached twice, or a copy with the same text).
func shadowWarning(env Env, kept, hidden Skill) string {
	if env.real(kept.Path) == env.real(hidden.Path) {
		return ""
	}
	a, errA := env.fs().ReadFile(kept.Path)
	b, errB := env.fs().ReadFile(hidden.Path)
	if errA == nil && errB == nil && bytes.Equal(a, b) {
		return ""
	}
	return fmt.Sprintf("skill %q: %s hides %s (a %s skill wins over a %s skill)", kept.Name, kept.Path, hidden.Path, kept.Scope, hidden.Scope)
}

// prefixed reports whether folder is name behind a prefix, "<prefix>-<name>":
// how a skill manager installs a skill. It matches, as in Claude Code
// (docs/standards.md, "Where omabrain departs").
func prefixed(folder, name string) bool {
	prefix, ok := strings.CutSuffix(folder, "-"+name)
	return ok && prefix != ""
}

// parseSkill reads one SKILL.md leniently (docs/standards.md): a name that
// does not match its folder, is too long, or breaks the character rules gets a
// warning, and the skill loads. A missing or empty description, a missing or
// broken frontmatter skips the skill.
func parseSkill(env Env, path, folder string, scope Scope) (Skill, []string, bool) {
	data, err := env.fs().ReadFile(path)
	if err != nil {
		return Skill{}, []string{fmt.Sprintf("skill %s: cannot read: %v", path, err)}, false
	}
	fm, err := parseFrontmatter(data)
	if err != nil {
		return Skill{}, []string{fmt.Sprintf("skill %s: skipped: %v", path, err)}, false
	}
	var warns []string
	warn := func(format string, a ...any) {
		warns = append(warns, fmt.Sprintf("skill %s: ", path)+fmt.Sprintf(format, a...))
	}

	sk := Skill{
		Name: fm.str("name"), Description: fm.str("description"),
		License: fm.str("license"), Compatibility: fm.str("compatibility"),
		Metadata: fm.strMap("metadata"), Path: path, Scope: scope,
		UserOnly: fm.bool("disable-model-invocation"),
	}
	if sk.Description == "" {
		warn("skipped: the description is missing or empty")
		return Skill{}, warns, false
	}
	switch {
	case sk.Name == "":
		sk.Name = folder
		warn("no name; using the folder name %q", folder)
	case sk.Name != folder && !prefixed(folder, sk.Name):
		warn("the name %q does not match its folder %q", sk.Name, folder)
	}
	if n := len([]rune(sk.Name)); n > maxNameLen {
		warn("the name is %d characters; the limit is %d", n, maxNameLen)
	}
	if !validName(sk.Name) {
		warn("the name %q breaks the rules (lowercase letters, digits and single hyphens, none at either end)", sk.Name)
	}
	if n := len([]rune(sk.Description)); n > maxDescriptionLen {
		warn("the description is %d characters; the limit is %d", n, maxDescriptionLen)
	}
	if n := len([]rune(sk.Compatibility)); n > maxCompatLen {
		warn("compatibility is %d characters; the limit is %d", n, maxCompatLen)
	}
	return sk, warns, true
}

// validName applies the name rules of the specification.
func validName(s string) bool {
	if s == "" || strings.HasPrefix(s, "-") || strings.HasSuffix(s, "-") || strings.Contains(s, "--") {
		return false
	}
	for _, r := range s {
		if r != '-' && !unicode.IsDigit(r) && !unicode.IsLower(r) {
			return false
		}
	}
	return true
}
