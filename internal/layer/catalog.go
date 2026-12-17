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

// Render is the catalog as text for the system prompt, or "" when there is no
// skill: the guide says to leave out an empty list. One line for each skill:
// "- name (path): description".
func (c Catalog) Render() string {
	if len(c.Skills) == 0 {
		return ""
	}
	var b strings.Builder
	b.WriteString(catalogIntro)
	b.WriteString("\n\n")
	for _, s := range c.Skills {
		fmt.Fprintf(&b, "- %s (%s): %s\n", s.Name, s.Path, s.Description)
	}
	return strings.TrimRight(b.String(), "\n")
}
