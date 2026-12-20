package layer

import (
	"fmt"
	"path/filepath"
	"strings"
	"testing"

	"github.com/bmaltais/omabrain/internal/act"
)

func agent(name, frontmatter, body string) string {
	return "---\nname: " + name + "\n" + frontmatter + "---\n\n" + body + "\n"
}

func TestLoadAgentsPrecedenceAndOrdering(t *testing.T) {
	root := tree(t, map[string]string{
		"home/r/.git/HEAD":                     "",
		"home/.agents/agents/shared.md":        agent("shared", "description: Global definition.\n", "Global body."),
		"home/.agents/agents/user.md":          agent("user", "description: User definition.\n", "User body."),
		"home/r/.agents/agents/shared.md":      agent("shared", "description: Project definition.\n", "Project body."),
		"home/r/.claude/agents/shared.md":      agent("shared", "description: Claude definition.\n", "Claude body."),
		"home/r/.claude/agents/project.md":     agent("project", "description: Project agent.\n", "Project body."),
		"home/other/.agents/agents/sibling.md": agent("sibling", "description: Sibling.\n", "Sibling body."),
	}, nil)
	workdir := filepath.Join(root, "home/r")
	got, err := LoadAgents(Env{Home: filepath.Join(root, "home")}, workdir)
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Agents) != 3 {
		t.Fatalf("agents = %+v, want shared, project, user", got.Agents)
	}
	wantNames := []string{"project", "shared", "user"}
	for i, name := range wantNames {
		if got.Agents[i].Name != name {
			t.Errorf("agent[%d] = %q, want %q", i, got.Agents[i].Name, name)
		}
	}
	shared, ok := got.Lookup("shared")
	if !ok || shared.Description != "Project definition." || shared.Scope != ScopeProject ||
		shared.Path != filepath.Join(workdir, ".agents/agents/shared.md") {
		t.Errorf("shared = %+v, want the project .agents definition", shared)
	}
	if len(got.Warnings) != 2 || !strings.Contains(got.Warnings[0], "hides") || !strings.Contains(got.Warnings[1], "hides") {
		t.Errorf("warnings = %q, want one warning per shadowed definition", got.Warnings)
	}
	if strings.Contains(got.Render(), "sibling") {
		t.Errorf("catalog included a sibling project's agent: %s", got.Render())
	}
}

func TestLoadAgentsNearestProjectFolderWins(t *testing.T) {
	root := tree(t, map[string]string{
		"home/r/.git/HEAD":                    "",
		"home/r/.agents/agents/reader.md":     agent("reader", "description: Root definition.\n", "Root body."),
		"home/r/pkg/.claude/agents/reader.md": agent("reader", "description: Near definition.\n", "Near body."),
		"home/r/pkg/":                         "",
	}, nil)
	got, err := LoadAgents(Env{Home: filepath.Join(root, "home")}, filepath.Join(root, "home/r/pkg"))
	if err != nil {
		t.Fatal(err)
	}
	reader, ok := got.Lookup("reader")
	if !ok || reader.Description != "Near definition." || reader.Scope != ScopeProject {
		t.Errorf("reader = %+v, want the nearest project definition", reader)
	}
}

func TestLoadAgentsSameFolderDuplicateUsesFirstFilename(t *testing.T) {
	root := tree(t, map[string]string{
		"home/r/.git/HEAD":           "",
		"home/r/.agents/agents/a.md": agent("duplicate", "description: First.\n", "First body."),
		"home/r/.agents/agents/z.md": agent("duplicate", "description: Last.\n", "Last body."),
	}, nil)
	got, err := LoadAgents(Env{Home: filepath.Join(root, "home")}, filepath.Join(root, "home/r"))
	if err != nil {
		t.Fatal(err)
	}
	agent, ok := got.Lookup("duplicate")
	if !ok || agent.Description != "First." || len(got.Warnings) != 3 || !strings.Contains(got.Warnings[2], "hides") {
		t.Errorf("agent = %+v, warnings = %q; want first filename to win with a shadow warning", agent, got.Warnings)
	}
}

func TestLoadAgentsValidation(t *testing.T) {
	tests := []struct {
		name, file, content, warning string
	}{
		{"missing frontmatter", "plain.md", "# Plain\n", "no frontmatter"},
		{"description required", "missing-description.md", "---\nname: missing-description\n---\nBody", "description is missing"},
		{"body required", "missing-body.md", "---\nname: missing-body\ndescription: Has no body.\n---\n", "body is missing"},
		{"invalid effort", "effort.md", agent("effort", "description: Invalid effort.\neffort: extreme\n", "Body"), "effort \"extreme\""},
		{"invalid step limit", "steps.md", agent("steps", "description: Invalid limit.\nstep_limit: 0\n", "Body"), "step_limit must be an integer"},
		{"string step limit", "steps-string.md", agent("steps-string", "description: String limit.\nstep_limit: \"2\"\n", "Body"), "step_limit must be an integer"},
		{"invalid prompt", "prompt.md", agent("prompt", "description: Invalid prompt.\nprompt: tiny\n", "Body"), `prompt "tiny" is not full or lean`},
		{"non-string prompt", "prompt-list.md", agent("prompt-list", "description: Invalid prompt.\nprompt: [lean]\n", "Body"), `"prompt" must be a string`},
		{"non-string model", "model.md", agent("model", "description: Invalid model.\nmodel: [big]\n", "Body"), `"model" must be a string`},
		{"non-string brain", "brain.md", agent("brain", "description: Invalid brain.\nbrain: [local]\n", "Body"), `"brain" must be a string`},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			root := tree(t, map[string]string{
				"home/.agents/agents/" + tc.file: tc.content,
				"home/r/.git/HEAD":               "",
			}, nil)
			got, err := LoadAgents(Env{Home: filepath.Join(root, "home")}, filepath.Join(root, "home/r"))
			if err != nil {
				t.Fatal(err)
			}
			if len(got.Agents) != 0 || len(got.Warnings) != 1 || !strings.Contains(got.Warnings[0], tc.warning) {
				t.Errorf("catalog = %+v, want skipped definition and warning containing %q", got, tc.warning)
			}
		})
	}
}

func TestStepLimitFollowsTheTurnRoundLimit(t *testing.T) {
	root := tree(t, map[string]string{
		"home/.agents/agents/ok.md":   agent("ok", fmt.Sprintf("description: At the limit.\nstep_limit: %d\n", act.MaxRounds), "Body"),
		"home/.agents/agents/over.md": agent("over", fmt.Sprintf("description: Over the limit.\nstep_limit: %d\n", act.MaxRounds+1), "Body"),
		"home/r/.git/HEAD":            "",
	}, nil)
	got, err := LoadAgents(Env{Home: filepath.Join(root, "home")}, filepath.Join(root, "home/r"))
	if err != nil {
		t.Fatal(err)
	}
	ok, found := got.Lookup("ok")
	if !found || ok.StepLimit != act.MaxRounds {
		t.Errorf("ok = %+v found=%v, want step_limit %d", ok, found, act.MaxRounds)
	}
	if _, found := got.Lookup("over"); found {
		t.Errorf("a step_limit above the turn limit was loaded")
	}
	want := fmt.Sprintf("from 1 to %d", act.MaxRounds)
	if len(got.Warnings) != 1 || !strings.Contains(got.Warnings[0], want) {
		t.Errorf("warnings = %q, want one warning containing %q", got.Warnings, want)
	}
}

func TestLoadAgentsUsesFileNameWhenNameIsOmitted(t *testing.T) {
	root := tree(t, map[string]string{
		"home/.claude/agents/reviewer.agent.md": "---\ndescription: Review changes.\n---\nReview carefully.",
		"home/r/.git/HEAD":                      "",
	}, nil)
	got, err := LoadAgents(Env{Home: filepath.Join(root, "home")}, filepath.Join(root, "home/r"))
	if err != nil {
		t.Fatal(err)
	}
	agent, ok := got.Lookup("reviewer")
	if !ok || agent.Body != "Review carefully." || len(got.Warnings) != 1 || !strings.Contains(got.Warnings[0], "using the file name") {
		t.Errorf("agent = %+v, warnings = %q", agent, got.Warnings)
	}
}

func TestLoadAgentsBadWorkdir(t *testing.T) {
	root := tree(t, map[string]string{"home/file": ""}, nil)
	env := Env{Home: filepath.Join(root, "home")}
	for _, workdir := range []string{"relative", filepath.Join(root, "missing"), filepath.Join(root, "home/file")} {
		if _, err := LoadAgents(env, workdir); err == nil {
			t.Errorf("workdir %q: no error", workdir)
		}
	}
}

func TestAgentModelAndPrompt(t *testing.T) {
	root := tree(t, map[string]string{
		"home/.agents/agents/plain.md": agent("plain", "description: No model or prompt.\n", "Body"),
		"home/.agents/agents/lean.md":  agent("lean", "description: Lean runner.\nmodel: qwen3:30b\nprompt: lean\n", "Run it."),
		"home/.agents/agents/full.md":  agent("full", "description: Full prompt.\nmodel: gpt-5/mini\nprompt: full\n", "Body"),
		"home/.agents/agents/inh.md":   agent("inh", "description: Claude Code default.\nmodel: Inherit\nprompt: Lean\n", "Body"),
		"home/r/.git/HEAD":             "",
	}, nil)
	got, err := LoadAgents(Env{Home: filepath.Join(root, "home")}, filepath.Join(root, "home/r"))
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Warnings) != 0 {
		t.Fatalf("warnings = %q", got.Warnings)
	}
	for name, want := range map[string]struct {
		model, prompt string
		lean          bool
	}{
		"plain": {"", "", false},
		"lean":  {"qwen3:30b", PromptLean, true},
		"full":  {"gpt-5/mini", PromptFull, false},
		"inh":   {"", PromptLean, true}, // Claude Code's `inherit` is no pin; values are case-insensitive
	} {
		a, ok := got.Lookup(name)
		if !ok || a.Model != want.model || a.Prompt != want.prompt || a.Lean() != want.lean {
			t.Errorf("%s = %+v found=%v, want %+v", name, a, ok, want)
		}
	}
}
