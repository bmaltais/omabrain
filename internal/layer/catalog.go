package layer

import (
	"fmt"
	"strings"
)

// Lookup returns the skill of that name.
func (c Catalog) Lookup(name string) (Skill, bool) {
	for _, s := range c.Skills {
		if s.Name == name {
			return s, true
		}
	}
	return Skill{}, false
}

// catalogIntro tells the brain what the list is and how to use it. Skills are
// activated by the brain's own `read` action, as the Agent Skills guide
// describes for a harness whose model can read files.
const catalogIntro = "These skills hold specialized instructions for specific tasks. When a request needs one, `read` its SKILL.md (the path in parentheses) before you begin, and resolve relative paths in a skill against the folder that holds its SKILL.md."

// Shown is how many skills Render lists: the ones the brain may activate. The
// rest are UserOnly, and run only by /name.
func (c Catalog) Shown() int {
	n := 0
	for _, s := range c.Skills {
		if !s.UserOnly {
			n++
		}
	}
	return n
}

// FromPlugins is how many skills came from Claude Code plugins.
func (c Catalog) FromPlugins() int {
	n := 0
	for _, s := range c.Skills {
		if s.Scope == ScopePlugin {
			n++
		}
	}
	return n
}

// Render is the catalog as text for the system prompt, or "" when there is no
// skill to show: the guide says to leave out an empty list. One line for each
// skill that is not UserOnly: "- name (path): description".
func (c Catalog) Render() string {
	if c.Shown() == 0 {
		return ""
	}
	var b strings.Builder
	b.WriteString(catalogIntro)
	b.WriteString("\n\n")
	for _, s := range c.Skills {
		if !s.UserOnly {
			fmt.Fprintf(&b, "- %s (%s): %s\n", s.Name, s.Path, s.Description)
		}
	}
	return strings.TrimRight(b.String(), "\n")
}
