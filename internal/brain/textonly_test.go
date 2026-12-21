package brain

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// The text-only forms (profiles/textonly) are what `omabrain retro` asks in
// place of a native brain: the same CLI, sign-in and models, with nothing to
// act with.

func TestTextOnlyForms(t *testing.T) {
	for _, name := range []string{"claude-native", "grok-native", "agy-native"} {
		native, err := LoadProfile(name)
		if err != nil {
			t.Fatal(err)
		}
		p, ok, err := LoadTextOnly(name)
		if err != nil || !ok {
			t.Fatalf("%s: %v %v", name, ok, err)
		}
		if p.Native() || p.Exe != native.Exe || p.Account != native.Account || p.DefaultModel != native.DefaultModel || p.Window != native.Window ||
			!slices.Equal(p.Models, native.Models) || !slices.Equal(p.Efforts, native.Efforts) {
			t.Errorf("%s: the form is not the same CLI and catalog: %+v", name, p)
		}
		// Only a CLI that cannot turn its tools off goes without a check, and says what is left.
		if unlocked := name == "agy-native"; unlocked != (p.ResidualRisk != "") || unlocked != (len(p.Checks) == 0) {
			t.Errorf("%s: checks %d, residual risk %q", name, len(p.Checks), p.ResidualRisk)
		}
		for _, q := range []string{"shell command", "file", "http"} { // a check asks for each tool the digest could talk the model into
			if len(p.Checks) > 0 && !strings.Contains(strings.Join(p.Checks, " "), q) {
				t.Errorf("%s: no check asks for %q", name, q)
			}
		}
	}
	for _, name := range []string{"copilot-native", "copilot"} {
		if _, ok, err := LoadTextOnly(name); ok || err != nil {
			t.Errorf("%s has a text-only form: %v", name, err)
		}
	}
}

func TestTextOnlyBrain(t *testing.T) {
	build := func(profile string) Brain {
		b, err := New(Spec{Name: profile, Kind: "agent-cli", Profile: profile, Model: "opus", Effort: "low"})
		if err != nil {
			t.Fatal(err)
		}
		return b
	}
	native := build("claude-native")
	form, ok := TextOnly(native)
	if !ok || IsNative(form) || !IsNative(native) || ResidualRisk(form) != "" {
		t.Fatalf("form %v, native %v", ok, IsNative(form))
	}
	if d, isWrapped := form.(withDefaults); !isWrapped || d.model != "opus" || d.effort != "low" {
		t.Errorf("the spec's model and effort are lost: %+v", form)
	}
	if agy, ok := TextOnly(build("agy-native")); !ok || ResidualRisk(agy) == "" {
		t.Error("agy's form says nothing of what is left")
	}
	if _, ok := TextOnly(build("copilot")); ok {
		t.Error("copilot is its own text form")
	}
}

func TestTextOnlyReadersFailOnAToolEvent(t *testing.T) {
	for name, streams := range map[string][2]string{
		"claude-native": {"claude-answer.jsonl", "claude-tool-use.jsonl"},
		"grok-native":   {"grok-answer.jsonl", "grok-tool-call.jsonl"},
	} {
		p, _, err := LoadTextOnly(name)
		if err != nil {
			t.Fatal(err)
		}
		if r, err := p.readers().parse(mustRead(t, streamPath(streams[0]))); err != nil || r.Text == "" {
			t.Errorf("%s answer: %q %v", name, r.Text, err)
		}
		if _, err := p.readers().parse(mustRead(t, streamPath(streams[1]))); !errors.Is(err, ErrToolUse) {
			t.Errorf("%s tool event: %v", name, err)
		}
	}
}

// agyText is the text-only form of agy over the fake `agy acp`.
func agyText(t *testing.T, script ...string) (*AgentCLI, string, string) {
	t.Helper()
	native, dir, rec := newAgyNative(t, script...)
	b, ok := native.TextOnly()
	if !ok {
		t.Fatal("no text form")
	}
	form := b.(*AgentCLI)
	return form, dir, rec
}

const (
	agyChunk   = `{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"S1","update":{"sessionUpdate":"agent_message_chunk","messageId":"step-1","content":{"type":"text","text":"words"}}}}`
	agyDone    = `{"jsonrpc":"2.0","id":ID,"result":{"stopReason":"end_turn","usage":{"inputTokens":10,"outputTokens":2}}}`
	agyToolUse = `{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"S1","update":{"sessionUpdate":"tool_call","toolCallId":"c1","name":"search_web","kind":"search","status":"in_progress"}}}`
	agyAsks    = `{"jsonrpc":"2.0","id":"1","method":"session/request_permission","params":{"sessionId":"S1","toolCall":{"toolCallId":"c2","kind":"execute"},"options":[{"optionId":"allow","kind":"allow_once"},{"optionId":"deny","kind":"reject_once"}]}}`
)

func writeScript(t *testing.T, rec string, lines ...string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(rec, "script-1.jsonl"), []byte(strings.Join(lines, "\n")), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestAgyTextOnlyIsContained(t *testing.T) {
	b, dir, rec := agyText(t)
	writeScript(t, rec, agyChunk, agyDone)
	r, err := b.Ask(context.Background(), Request{System: "SYS", Messages: []Message{{Role: User, Text: "digest"}}, Dir: dir})
	if err != nil || r.Text != "words" {
		t.Fatalf("%q %v", r.Text, err)
	}
	start := recorded(t, rec, "starts.jsonl")[0]
	for _, want := range []string{`\"deny\"`, `read_file(*)`, `command(*)`, `write_file(*)`, `read_url(*)`, "PreToolUse", agyToken[:10]} {
		if !strings.Contains(start, want) && !strings.Contains(start, strings.ReplaceAll(want, `"`, `\"`)) {
			t.Errorf("the start lacks %q: %s", want, start)
		}
	}
	// It works in an empty folder of the call's own, with its home inside, and both are gone after.
	cwd := jsonField(t, start, "cwd")
	if cwd == dir || !strings.HasPrefix(jsonField(t, start, "home"), cwd) {
		t.Errorf("cwd %q, home %q, the person's folder %q", cwd, jsonField(t, start, "home"), dir)
	}
	if _, err := os.Stat(cwd); !os.IsNotExist(err) {
		t.Errorf("the folder is left behind: %v", err)
	}
}

// Any tool event fails the call and ends the process at once: agy asks no
// permission for a search, so what comes after the first call must not run.
func TestAgyTextOnlyEndsAtTheFirstToolEvent(t *testing.T) {
	for name, line := range map[string]string{"a tool call": agyToolUse, "a permission request": agyAsks} {
		b, _, rec := agyText(t)
		writeScript(t, rec, agyChunk, line, "HANG")
		r, err := b.Ask(context.Background(), Request{System: "SYS", Messages: []Message{{Role: User, Text: "digest"}}})
		if !errors.Is(err, ErrToolUse) || r.Text != "" {
			t.Errorf("%s: %q %v", name, r.Text, err)
		}
		if name == "a permission request" {
			if a := recorded(t, rec, "answers.jsonl"); len(a) == 1 && !strings.Contains(a[0], `"optionId":"deny"`) {
				t.Errorf("answered %s", a[0])
			}
		}
	}
}

// jsonField is the string field name of a line of a fake CLI's record.
func jsonField(t *testing.T, line, name string) string {
	t.Helper()
	var m map[string]any
	if err := json.Unmarshal([]byte(line), &m); err != nil {
		t.Fatal(err)
	}
	s, _ := m[name].(string)
	return s
}

// agy logs a hook that fails and lets the tool run, so the files the text-only
// form writes must be JSON it can read, and the hook's command must print a denial.
func TestAgyTextOnlyDenyFiles(t *testing.T) {
	p, _, err := LoadTextOnly("agy-native")
	if err != nil {
		t.Fatal(err)
	}
	var settings struct {
		Permissions struct {
			Deny []string `json:"deny"`
		} `json:"permissions"`
	}
	if err := json.Unmarshal([]byte(p.Files["home/.gemini/antigravity-cli/settings.json"]), &settings); err != nil || !slices.Contains(settings.Permissions.Deny, "read_file(*)") {
		t.Fatalf("settings: %+v %v", settings, err)
	}
	// agy drops a rule of any other action ("unknown action"), which would read as a protection that is not there.
	for _, rule := range settings.Permissions.Deny {
		if action, _, _ := strings.Cut(rule, "("); !slices.Contains([]string{"command", "read_file", "write_file", "read_url", "execute_url", "mcp"}, action) {
			t.Errorf("agy has no rule %q", rule)
		}
	}
	var hooks map[string]struct {
		PreToolUse []struct {
			Matcher string `json:"matcher"`
			Hooks   []struct {
				Command string `json:"command"`
			} `json:"hooks"`
		}
	}
	if err := json.Unmarshal([]byte(p.Files["home/.gemini/config/hooks.json"]), &hooks); err != nil {
		t.Fatal(err)
	}
	gate := hooks["omabrain-no-tools"].PreToolUse
	if len(gate) != 1 || gate[0].Matcher != "*" || len(gate[0].Hooks) != 1 {
		t.Fatalf("hooks: %+v", hooks)
	}
	cmd := exec.Command("sh", "-c", gate[0].Hooks[0].Command)
	cmd.Stdin = strings.NewReader(`{"toolCall":{"name":"search_web"}}`)
	out, err := cmd.Output()
	var answer struct {
		Decision string `json:"decision"`
	}
	if err != nil || json.Unmarshal(out, &answer) != nil || answer.Decision != "deny" {
		t.Errorf("the hook printed %q, %v", out, err)
	}
}
