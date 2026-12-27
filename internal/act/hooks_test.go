package act

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/bmaltais/omabrain/internal/brain"
	"github.com/bmaltais/omabrain/internal/hook"
)

// The person's hooks and the loop, with fake checks: no hook command runs.

// longReason is longer than the line a person is shown, and ends in a way to tell.
var longReason = "blocked by a PreToolUse hook: " + strings.Repeat("do it another way, ", 20) + "THE END"

func TestABlockedActionDoesNotRun(t *testing.T) {
	b := &scripted{replies: []string{
		`{"say":"going","actions":[{"kind":"write","path":"a.txt","text":"a"},{"kind":"run","cmd":"touch ran"},{"kind":"write","path":"b.txt","text":"b"}],"more":true}`,
		`{"say":"done"}`,
	}}
	loop, root := newLoop(t, b)
	loop.PreTool = func(_ context.Context, c hook.Call) string {
		if c.Tool == "Bash" || strings.HasSuffix(string(c.Input), `a.txt"}`) {
			return longReason
		}
		return ""
	}
	turn, err := loop.Run(context.Background(), "do it")
	if err != nil {
		t.Fatal(err)
	}
	for name, want := range map[string]bool{"a.txt": false, "ran": false, "b.txt": true} {
		if _, err := os.Stat(filepath.Join(root, name)); (err == nil) != want {
			t.Errorf("%s exists: %v, want %v", name, err == nil, want)
		}
	}
	if got := b.seen[1].Last(); strings.Count(got, longReason) != 2 {
		t.Errorf("the brain does not read each whole reason:\n%s", got)
	}
	if res := turn.Rounds[0].Results; res[0].OK() || res[1].OK() || !res[2].OK() {
		t.Errorf("results = %+v", res)
	}
	if ev := turn.Evidence(); len(ev.Commands) != 0 {
		t.Errorf("a command that never ran is evidence: %+v", ev.Commands)
	}
}

func TestActionsAsTheHooksAreToldOfThem(t *testing.T) {
	loop, root := newLoop(t, &scripted{})
	var got []string
	ids := map[string]bool{}
	loop.PreTool = func(_ context.Context, c hook.Call) string {
		got = append(got, c.Tool+" "+strings.ReplaceAll(string(c.Input), root, "ROOT")+" "+strings.ReplaceAll(c.Cwd, root, "ROOT"))
		ids[c.ID] = true
		return ""
	}
	for _, a := range []Action{
		Read{Path: "a"},
		Read{Path: "/etc/hostname", From: 3, Lines: 10},
		Edit{Path: "sub/../a", Old: "o", New: "n"},
		Write{Path: "a", Text: "x > y && z"},
		Search{Pattern: "p"},
		Search{Pattern: "p", Path: "sub"},
		Run{Cmd: "ls"},
		Run{Cmd: "ls", Cwd: "sub", Timeout: 5},
		Subagent{Prompt: "p"},
	} {
		loop.blocked(context.Background(), a)
	}
	want := []string{
		`Read {"file_path":"ROOT/a"} `,
		`Read {"file_path":"/etc/hostname","limit":10,"offset":3} `,
		`Edit {"file_path":"ROOT/a","new_string":"n","old_string":"o"} `,
		`Write {"content":"x > y && z","file_path":"ROOT/a"} `,
		`Grep {"pattern":"p"} `,
		`Grep {"path":"ROOT/sub","pattern":"p"} `,
		`Bash {"command":"ls"} `,
		`Bash {"command":"ls","timeout":5000} ROOT/sub`,
	}
	if !slices.Equal(got, want) {
		t.Errorf("asked:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
	if len(ids) != len(want) {
		t.Errorf("tool_use_id repeats: %v", ids)
	}
}

// An ACP refusal carries no words: the CLI reads the reason in the next round.
func TestANativeBrainReadsAWholeHookReasonInTheNextRound(t *testing.T) {
	denied := call("execute", "make release", "make release", "")
	denied.Status, denied.Denied = "failed", longReason
	b := &nativeBrain{replies: []brain.Reply{
		{Text: "Trying.", Tools: []brain.ToolCall{denied}, Unfinished: true},
		{Text: "Did something else."},
	}}
	loop, _ := nativeLoop(t, b)
	var asked bool
	loop.PreTool = func(context.Context, hook.Call) string { asked = true; return "" }
	if _, err := loop.Run(context.Background(), "do it"); err != nil {
		t.Fatal(err)
	}
	if got := b.seen[1].Messages[2].Text; !strings.Contains(got, longReason) {
		t.Errorf("the reason is cut:\n%s", got)
	}
	if got := carriedText([]Result{ResultOf(denied, "/work")}); !strings.Contains(got, longReason) {
		t.Errorf("a brain that takes over reads a cut reason:\n%s", got)
	}
	// The loop gives the native brain the check: its calls are put to the hooks there.
	if b.seen[0].PreTool == nil || asked {
		t.Errorf("PreTool passed: %v, asked by the loop: %v", b.seen[0].PreTool != nil, asked)
	}
}
