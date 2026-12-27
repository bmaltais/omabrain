package blend

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/bmaltais/omabrain/internal/act"
	"github.com/bmaltais/omabrain/internal/hook"
	"github.com/bmaltais/omabrain/internal/layer"
	"github.com/bmaltais/omabrain/internal/transcript"
)

// The settings files here are the test's own, in temp folders, and so is every
// command in them: none reads the person's.

func TestHooksGuardATurnAndItsChild(t *testing.T) {
	r := newRig(t, spec("local"))
	dir := t.TempDir()
	seen, settings := filepath.Join(dir, "seen"), filepath.Join(dir, "settings.json")
	// It keeps each payload (one line) and blocks the writing of no.txt.
	command := `in=$(cat); printf '%s\n' "$in" >> "` + seen + `"; case $in in *no.txt*) echo "not that file" >&2; exit 2;; esac`
	data, _ := json.Marshal(map[string]any{"hooks": map[string]any{"PreToolUse": []any{map[string]any{"hooks": []any{
		map[string]any{"type": "command", "command": command}, map[string]any{"type": "prompt"}}}}}})
	if err := os.WriteFile(settings, data, 0o600); err != nil {
		t.Fatal(err)
	}
	r.set = Start(Options{ConfigDir: r.config, StateDir: r.state, HookSettings: settings,
		Discover: r.set.opt.Discover, NewBrain: r.set.opt.NewBrain, Now: r.set.opt.Now, Rand: r.set.opt.Rand})
	t.Cleanup(r.set.Close)
	if errs := r.set.ConfigErrors(); len(errs) != 1 || !strings.Contains(errs[0], `not "prompt"`) {
		t.Errorf("the hook left out is not told: %q", errs)
	}
	r.brains["local"].replies = []string{
		`{"say":"Delegating.","actions":[{"kind":"write","path":"no.txt","text":"a"},{"kind":"subagent","agent":"writer","prompt":"write c.txt"}],"more":true}`,
		`{"say":"Done."}`,
	}
	r.brains["local"].childReplies = []string{
		`{"say":"Writing.","actions":[{"kind":"write","path":"c.txt","text":"c"}],"more":true}`,
		`{"say":"Wrote it."}`,
	}
	root := t.TempDir()
	agents := layer.AgentCatalog{Agents: []layer.Agent{{Name: "writer", Description: "Write.", Body: "Write.", Path: "writer.md"}}}
	chooser, err := r.set.NewTurn(context.Background(), "write two files", TurnOpts{Dir: root, Agents: agents})
	if err != nil {
		t.Fatal(err)
	}
	rec := r.set.BeginRecord(context.Background(), transcript.Header{Request: "write two files", Dir: root}, nil, nil)
	loop := &act.Loop{Chooser: chooser, Tools: act.FS{Root: root}, Dir: root, InlineSubagents: true}
	chooser.Attach(rec, loop)
	turn, err := loop.Run(context.Background(), "write two files")
	rec.End(context.Background(), turn, err)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(root, "no.txt")); err == nil {
		t.Error("the blocked file was written")
	}
	if res := turn.Rounds[0].Results[0]; !strings.Contains(res.Err, "not that file") {
		t.Errorf("result = %+v", res)
	}

	lines, err := os.ReadFile(seen)
	if err != nil {
		t.Fatal(err)
	}
	var got []map[string]any
	for _, line := range strings.Split(strings.TrimSpace(string(lines)), "\n") {
		var p map[string]any
		if err := json.Unmarshal([]byte(line), &p); err != nil {
			t.Fatalf("%v in %q", err, line)
		}
		got = append(got, p)
	}
	if len(got) != 2 { // the subagent action itself is put to no hook
		t.Fatalf("payloads = %v", got)
	}
	parent, child := got[0], got[1]
	if parent["agent_id"] != nil || parent["agent_type"] != nil {
		t.Errorf("the parent's call names an agent: %v", parent)
	}
	if id, _ := child["agent_id"].(string); id == "" || child["agent_type"] != "writer" {
		t.Errorf("the child's call does not name its agent: %v", child)
	}
	if parent["session_id"] == "" || child["session_id"] != parent["session_id"] || child["transcript_path"] != rec.Path() {
		t.Errorf("the child's call is not of the parent's session: %v\n%v", parent, child)
	}
}

// A hook runs outside the sandbox, in a folder that a confined worker writes to.
func TestNoHookRunsInAConfinedTurn(t *testing.T) {
	r := newRig(t, spec("local"))
	settings := filepath.Join(t.TempDir(), "settings.json")
	if err := os.WriteFile(settings, []byte(`{"hooks":{"PreToolUse":[{"hooks":[{"type":"command","command":"exit 2"}]}]}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	r.set = Start(Options{ConfigDir: r.config, StateDir: r.state, HookSettings: settings,
		Discover: r.set.opt.Discover, NewBrain: r.set.opt.NewBrain, Now: r.set.opt.Now, Rand: r.set.opt.Rand})
	t.Cleanup(r.set.Close)
	for _, confined := range []bool{false, true} {
		chooser, err := r.set.NewTurn(context.Background(), "write a file", TurnOpts{Confined: confined})
		if err != nil {
			t.Fatal(err)
		}
		loop := &act.Loop{Dir: t.TempDir()}
		chooser.Attach(nil, loop)
		if (loop.PreTool == nil) != confined {
			t.Errorf("confined %v: hooks run = %v", confined, loop.PreTool != nil)
		}
	}
}

func TestDefaultOptionsNameTheUsersSettings(t *testing.T) {
	none := func(string) string { return "" }
	if got := DefaultOptions(none, "/h").HookSettings; got != "/h/.claude/settings.json" {
		t.Errorf("HookSettings = %q", got)
	}
	if got := DefaultOptions(none, "").HookSettings; got != "" {
		t.Errorf("with no home, HookSettings = %q", got)
	}
	if set, _ := hook.Load(""); set.Check(hook.Session{}) != nil {
		t.Error("no settings file, yet there is a check")
	}
}
