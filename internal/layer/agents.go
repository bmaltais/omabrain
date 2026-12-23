package layer

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/bmaltais/omabrain/internal/act"
	"github.com/bmaltais/omabrain/internal/modelfact"
)

// Agent is a reusable child-turn definition.
type Agent struct {
	Name        string
	Description string
	Role        string
	Brain       string
	Effort      string
	Model       string // exact model name for the child turn; empty leaves the choice to the router
	Prompt      string // PromptFull (or empty) or PromptLean
	StepLimit   int
	Body        string
	Path        string
	Scope       Scope
}

// The values of an agent definition's `prompt` field. Full (the default) gives
// the child the parent's system text; lean gives it the protocol and the
// agent's body only.
const (
	PromptFull = "full"
	PromptLean = "lean"
)

// Lean reports whether the child gets the protocol and the body only.
func (a Agent) Lean() bool { return a.Prompt == PromptLean }

// AgentCatalog is the set of definitions that apply to one working folder.
type AgentCatalog struct {
	Agents   []Agent
	Warnings []string
}

type agentRoot struct {
	dir   string
	scope Scope
}

// agentRoots lists definitions in increasing precedence: global before
// project, farther project folders before nearer ones, and .claude before
// .agents within one folder.
func agentRoots(env Env, dirs []string) []agentRoot {
	var roots []agentRoot
	if env.Home != "" {
		roots = append(roots,
			agentRoot{filepath.Join(env.Home, ".claude", "agents"), ScopeUser},
			agentRoot{filepath.Join(env.Home, ".agents", "agents"), ScopeUser})
	}
	for _, dir := range dirs {
		roots = append(roots,
			agentRoot{filepath.Join(dir, ".claude", "agents"), ScopeProject},
			agentRoot{filepath.Join(dir, ".agents", "agents"), ScopeProject})
	}
	return roots
}

// LoadAgents finds Markdown agent definitions for workdir. Project files
// override global files; nearer project folders and .agents/agents take
// precedence when names collide. Invalid definitions are skipped with a
// warning; only an invalid working folder is an error.
func LoadAgents(env Env, workdir string) (AgentCatalog, error) {
	dirs, err := env.chain(workdir)
	if err != nil {
		return AgentCatalog{}, err
	}
	var cat AgentCatalog
	byName := map[string]int{}
	for _, root := range agentRoots(env, dirs) {
		seenInRoot := map[string]bool{}
		entries, err := env.fs().ReadDir(root.dir)
		if err != nil {
			if !errors.Is(err, os.ErrNotExist) {
				cat.Warnings = append(cat.Warnings, fmt.Sprintf("agents %s: cannot read folder: %v", root.dir, err))
			}
			continue
		}
		sort.Slice(entries, func(i, j int) bool { return entries[i].Name() < entries[j].Name() })
		for _, entry := range entries {
			name := entry.Name()
			if strings.HasPrefix(name, ".") || !strings.HasSuffix(strings.ToLower(name), ".md") {
				continue
			}
			path := filepath.Join(root.dir, name)
			if !env.isFile(path) {
				continue
			}
			if env.inRoot(path) && !env.readable(path) {
				cat.Warnings = append(cat.Warnings, fmt.Sprintf("agent %s: resolves outside the work root, skipped", path))
				continue
			}
			agent, warnings, ok := parseAgent(env, path, root.scope)
			cat.Warnings = append(cat.Warnings, warnings...)
			if !ok {
				continue
			}
			if seenInRoot[agent.Name] {
				if warning := agentShadowWarning(env, cat.Agents[byName[agent.Name]], agent); warning != "" {
					cat.Warnings = append(cat.Warnings, warning)
				}
				continue
			}
			if i, dup := byName[agent.Name]; dup {
				if warning := agentShadowWarning(env, agent, cat.Agents[i]); warning != "" {
					cat.Warnings = append(cat.Warnings, warning)
				}
				cat.Agents[i] = agent
				seenInRoot[agent.Name] = true
				continue
			}
			byName[agent.Name] = len(cat.Agents)
			cat.Agents = append(cat.Agents, agent)
			seenInRoot[agent.Name] = true
		}
	}
	sort.SliceStable(cat.Agents, func(i, j int) bool { return cat.Agents[i].Name < cat.Agents[j].Name })
	return cat, nil
}

// Lookup finds an agent by its declared name.
func (c AgentCatalog) Lookup(name string) (Agent, bool) {
	for _, agent := range c.Agents {
		if agent.Name == name {
			return agent, true
		}
	}
	return Agent{}, false
}

// Render tells a parent turn which reusable definitions it can request.
func (c AgentCatalog) Render() string {
	if len(c.Agents) == 0 {
		return ""
	}
	var b strings.Builder
	b.WriteString("Available subagents (a `subagent` action selects one with its `agent` field; a native brain calls its own Agent tool with the name as `subagent_type`, and omabrain runs it as a routed child):\n")
	for _, agent := range c.Agents {
		fmt.Fprintf(&b, "- %s (%s): %s\n", agent.Name, agent.Path, agent.Description)
	}
	return strings.TrimSuffix(b.String(), "\n")
}

func parseAgent(env Env, path string, scope Scope) (Agent, []string, bool) {
	data, err := env.fs().ReadFile(path)
	if err != nil {
		return Agent{}, []string{fmt.Sprintf("agent %s: cannot read: %v", path, err)}, false
	}
	fm, body, err := parseFrontmatterBody(data)
	if err != nil {
		return Agent{}, []string{fmt.Sprintf("agent %s: skipped: %v", path, err)}, false
	}
	warn := func(format string, args ...any) string {
		return fmt.Sprintf("agent %s: %s", path, fmt.Sprintf(format, args...))
	}
	var warnings []string

	agent := Agent{Path: path, Scope: scope, Body: body}
	if _, exists := fm["name"]; exists {
		if agent.Name, err = agentString(fm, "name"); err != nil {
			return Agent{}, []string{warn("skipped: %q must be a string", "name")}, false
		}
	} else {
		agent.Name = agentFileName(path)
		warnings = append(warnings, warn("no name; using the file name %q", agent.Name))
	}
	if agent.Description, err = agentString(fm, "description"); err != nil {
		return Agent{}, []string{warn("skipped: %q must be a string", "description")}, false
	}
	if agent.Role, err = agentString(fm, "role"); err != nil {
		return Agent{}, []string{warn("skipped: %q must be a string", "role")}, false
	}
	if agent.Brain, err = agentString(fm, "brain"); err != nil {
		return Agent{}, []string{warn("skipped: %q must be a string", "brain")}, false
	}
	if agent.Effort, err = agentString(fm, "effort"); err != nil {
		return Agent{}, []string{warn("skipped: %q must be a string", "effort")}, false
	}
	if agent.Model, err = agentString(fm, "model"); err != nil {
		return Agent{}, []string{warn("skipped: %q must be a string", "model")}, false
	}
	if strings.EqualFold(agent.Model, "inherit") { // Claude Code's "use the parent's model": no pin
		agent.Model = ""
	}
	if agent.Prompt, err = agentString(fm, "prompt"); err != nil {
		return Agent{}, []string{warn("skipped: %q must be a string", "prompt")}, false
	}
	agent.Prompt = strings.ToLower(agent.Prompt)
	switch {
	case agent.Name == "":
		return Agent{}, []string{warn("skipped: the name is missing or empty")}, false
	case !validName(agent.Name):
		return Agent{}, []string{warn("skipped: the name %q breaks the rules (lowercase letters, digits and single hyphens, none at either end)", agent.Name)}, false
	case agent.Description == "":
		return Agent{}, []string{warn("skipped: the description is missing or empty")}, false
	case strings.TrimSpace(body) == "":
		return Agent{}, []string{warn("skipped: the Markdown body is missing or empty")}, false
	}
	if n := len([]rune(agent.Description)); n > maxDescriptionLen {
		warnings = append(warnings, warn("the description is %d characters; the limit is %d", n, maxDescriptionLen))
	}
	if _, ok := fm["name"]; ok && agent.Name != agentFileName(path) {
		warnings = append(warnings, warn("the name %q does not match the file name %q", agent.Name, agentFileName(path)))
	}
	if agent.Role != "" && !validAgentTarget(agent.Role) {
		return Agent{}, []string{warn("skipped: the role %q is not a valid role name", agent.Role)}, false
	}
	if agent.Brain != "" && !validAgentTarget(agent.Brain) {
		return Agent{}, []string{warn("skipped: the brain %q is not a valid brain name", agent.Brain)}, false
	}
	if agent.Effort != "" && !contains(modelfact.Efforts, agent.Effort) {
		return Agent{}, []string{warn("skipped: effort %q is not one of %s", agent.Effort, strings.Join(modelfact.Efforts, ", "))}, false
	}
	if agent.Prompt != "" && agent.Prompt != PromptFull && agent.Prompt != PromptLean {
		return Agent{}, []string{warn("skipped: prompt %q is not %s or %s", agent.Prompt, PromptFull, PromptLean)}, false
	}
	if raw, exists := fm["step_limit"]; exists {
		stepLimit, ok := agentStepLimit(raw)
		if !ok {
			return Agent{}, []string{warn("skipped: step_limit must be an integer from 1 to %d", act.MaxRounds)}, false
		}
		agent.StepLimit = stepLimit
	}
	return agent, warnings, true
}

func agentStepLimit(value any) (int, bool) {
	switch n := value.(type) {
	case int:
		if n >= 1 && n <= act.MaxRounds {
			return n, true
		}
	case int64:
		if n >= 1 && n <= int64(act.MaxRounds) {
			return int(n), true
		}
	case uint:
		if n >= 1 && n <= uint(act.MaxRounds) {
			return int(n), true
		}
	case uint64:
		if n >= 1 && n <= uint64(act.MaxRounds) {
			return int(n), true
		}
	}
	return 0, false
}

func agentString(fm frontmatter, key string) (string, error) {
	value, exists := fm[key]
	if !exists || value == nil {
		return "", nil
	}
	text, ok := value.(string)
	if !ok {
		return "", fmt.Errorf("must be a string")
	}
	return strings.Join(strings.Fields(text), " "), nil
}

func agentFileName(path string) string {
	name := strings.TrimSuffix(filepath.Base(path), filepath.Ext(path))
	return strings.TrimSuffix(name, ".agent")
}

func validAgentTarget(name string) bool {
	if name == "" || strings.HasPrefix(name, "-") || strings.HasSuffix(name, "-") {
		return false
	}
	for _, r := range name {
		if r != '-' && r != '_' && r != '.' && !(r >= 'a' && r <= 'z') && !(r >= '0' && r <= '9') {
			return false
		}
	}
	return true
}

func contains(values []string, value string) bool {
	for _, candidate := range values {
		if candidate == value {
			return true
		}
	}
	return false
}

func agentShadowWarning(env Env, kept, hidden Agent) string {
	if env.real(kept.Path) == env.real(hidden.Path) {
		return ""
	}
	a, errA := env.fs().ReadFile(kept.Path)
	b, errB := env.fs().ReadFile(hidden.Path)
	if errA == nil && errB == nil && bytes.Equal(a, b) {
		return ""
	}
	return fmt.Sprintf("agent %q: %s hides %s (a %s definition wins over a %s definition)", kept.Name, kept.Path, hidden.Path, kept.Scope, hidden.Scope)
}
