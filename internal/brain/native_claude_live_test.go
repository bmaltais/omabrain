//go:build live

package brain

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// The live claude-native tests run the real `claude` (the person's login, the cheapest model) in a scratch folder, with the state folders
// of TestMain. Each costs a call or two. Run them on demand:
//
//	go test -tags live ./internal/brain -run LiveClaudeNative -v
func newLiveClaudeNative(t *testing.T) (*AgentCLI, string) {
	t.Helper()
	b, err := NewAgentCLI("claude-native")
	if err != nil {
		t.Fatal(err)
	}
	b.Timeout = 2 * time.Minute
	t.Cleanup(func() { b.Release("s") })
	return b, t.TempDir()
}

func liveReq(dir, text string) Request {
	return Request{System: "You work in a small scratch folder. Be brief.", Messages: []Message{{Role: User, Text: text}}, Model: "haiku", Effort: "low", Session: "s", Dir: dir}
}

func TestLiveClaudeNativeEditsAndRunsEachCallApproved(t *testing.T) {
	b, dir := newLiveClaudeNative(t)
	if err := os.WriteFile(filepath.Join(dir, "seed.txt"), []byte("alpha beta\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	var heard []ToolCall
	req := liveReq(dir, "In seed.txt replace beta with gamma with the Edit tool, then run `cat seed.txt` with Bash and tell me what it printed.")
	req.OnTool = func(c ToolCall) { heard = append(heard, c) }
	r, err := b.Ask(context.Background(), req)
	if err != nil {
		t.Fatal(err)
	}
	var edit, run *ToolCall
	for i, c := range r.Tools {
		t.Logf("call %s %s %s paths=%v denied=%q exit=%d", c.Tool, c.Kind, c.Status, c.Paths, c.Denied, c.Exit)
		switch c.Tool {
		case "Edit":
			edit = &r.Tools[i]
		case "Bash":
			run = &r.Tools[i]
		}
	}
	data, _ := os.ReadFile(filepath.Join(dir, "seed.txt"))
	if string(data) != "alpha gamma\n" || edit == nil || run == nil || edit.Status != "completed" || run.Status != "completed" || run.Exit != 0 || !strings.Contains(run.Output, "alpha gamma") {
		t.Errorf("file %q, edit %+v, run %+v", data, edit, run)
	}
	if len(heard) < len(r.Tools) || !strings.Contains(r.Text, "gamma") || r.Format != FormatNative {
		t.Errorf("heard %d calls of %d, reply %+v", len(heard), len(r.Tools), r)
	}
}

func TestLiveClaudeNativeADeniedCallLeavesTheFileUntouched(t *testing.T) {
	b, dir := newLiveClaudeNative(t)
	b.Profile.DenyTools = map[string]string{"Write": "the test refuses every write"}
	r, err := b.Ask(context.Background(), liveReq(dir, "Create the file made.txt containing hello with the Write tool, and tell me whether it worked."))
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range r.Tools {
		t.Logf("call %s %s %s denied=%q output=%q", c.Tool, c.Kind, c.Status, c.Denied, c.Output)
	}
	if _, err := os.Stat(filepath.Join(dir, "made.txt")); err == nil {
		t.Error("the refused write made its file")
	}
	denied := false
	for _, c := range r.Tools {
		denied = denied || (c.Tool == "Write" && c.Denied != "" && c.Status == "failed")
	}
	if !denied || !r.Unfinished {
		t.Errorf("no refused Write in %+v", r.Tools)
	}
}
