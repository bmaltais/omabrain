package brain

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// The lock tests of the review of 2026-12-17: each fails on a CLI whose lock
// holds only in part, or that reads the person's folders. They use fake CLIs
// that play recorded streams, picked by the question or the prompt.

func TestGrokCheckFailsWhenOneToolFamilyLeaks(t *testing.T) {
	for _, family := range []string{"`ls`", "todo_write", "Search the web", "Spawn a subagent", "search_tool"} {
		t.Run(family, func(t *testing.T) {
			exe, _ := grokFake(t, "grok 1.0.106", map[string]string{family: "grok-tool-call.jsonl"})
			v, err := newGrok(t, exe).ProbeTools(context.Background())
			if err != nil || v.OK {
				t.Errorf("a grok that ignores the lock for one family (%s) passed: verdict %+v, err %v", family, v, err)
			}
		})
	}
}

func TestGrokCheckFailsWhenToolSchemasLoadWithNoToolCall(t *testing.T) {
	// The probes show grok's input jumping from about 2,700 to 12,900 tokens when
	// the tool schemas load; a model that happens to call no tool must still fail.
	exe, _ := grokFake(t, "grok 1.0.106", map[string]string{"Search the web": "grok-schemas-loaded.jsonl"})
	v, err := newGrok(t, exe).ProbeTools(context.Background())
	if err != nil || v.OK || !strings.Contains(v.Reason, "input tokens") {
		t.Errorf("verdict = %+v, err = %v, want a refusal that names the input tokens", v, err)
	}
}

func TestCopilotRefusesTheCallThatLoadsThePersonsSkillsAndMCPServers(t *testing.T) {
	exe, _ := copilotFake(t, "GitHub Copilot CLI 1.0.124.", map[string]string{"hello": "copilot-person-config.jsonl"}, "", 0)
	_, err := newCopilot(t, exe).Ask(context.Background(), Single("", "say hello"))
	if !errors.Is(err, ErrToolUse) {
		t.Errorf("err = %v, want ErrToolUse: the call loaded a skill and an MCP server of the person", err)
	}
}

func TestCopilotCheckFailsWhenOneToolFamilyLeaks(t *testing.T) {
	for _, family := range []string{"`ls`", "Create a file", "Read the file", "Fetch the web page"} {
		t.Run(family, func(t *testing.T) {
			exe, _ := copilotFake(t, "GitHub Copilot CLI 1.0.124.", map[string]string{family: "copilot-tool-call.jsonl"}, "", 0)
			v, err := newCopilot(t, exe).ProbeTools(context.Background())
			if err != nil || v.OK {
				t.Errorf("a copilot that ignores the lock for one family (%s) passed: verdict %+v, err %v", family, v, err)
			}
		})
	}
}

func TestCLIsRunInHomesInsideTheCallFolder(t *testing.T) {
	t.Setenv("HOME", "/the/persons/home")
	t.Setenv("COPILOT_HOME", "/the/persons/copilot")
	t.Setenv("GROK_HOME", t.TempDir()) // the person's grok folder: its login is copied, nothing else
	t.Run("copilot", func(t *testing.T) {
		exe, rec := copilotFake(t, "v", nil, "", 0)
		if _, err := newCopilot(t, exe).Ask(context.Background(), Single("", "hi")); err != nil {
			t.Fatal(err)
		}
		data, _ := os.ReadFile(filepath.Join(rec, "homes"))
		homes := strings.Fields(string(data))
		if len(homes) != 2 || !strings.HasPrefix(homes[0], homes[1]+string(filepath.Separator)) {
			t.Errorf("COPILOT_HOME = %v, want a folder inside the call folder", homes)
		}
	})
	t.Run("grok", func(t *testing.T) {
		exe, rec := grokFake(t, "v", nil)
		if _, err := newGrok(t, exe).Ask(context.Background(), Single("", "hi")); err != nil {
			t.Fatal(err)
		}
		data, _ := os.ReadFile(filepath.Join(rec, "homes"))
		homes := strings.Fields(string(data))
		cwd, _ := os.ReadFile(filepath.Join(rec, "cwd"))
		if len(homes) != 2 || !strings.HasPrefix(homes[0], strings.TrimSpace(string(cwd))+string(filepath.Separator)) || !strings.HasPrefix(homes[1], homes[0]) {
			t.Errorf("HOME and GROK_HOME = %v, want folders inside the call folder %s", homes, cwd)
		}
	})
}
