package retro

import (
	"bytes"
	"errors"
	"os"
	"slices"
	"testing"
	"time"

	"github.com/bmaltais/omabrain/internal/act"
	"github.com/bmaltais/omabrain/internal/brain"
	"github.com/bmaltais/omabrain/internal/transcript"
)

// record writes one turn with the real writer and reads it back.
func record(t *testing.T, request string, calls []act.Call, end act.Turn, err error) Turn {
	t.Helper()
	return recordAs(t, transcript.Header{Request: request, Dir: "/home/u/proj"}, calls, end, err)
}

func recordAs(t *testing.T, h transcript.Header, calls []act.Call, end act.Turn, err error) Turn {
	t.Helper()
	w := transcript.Start(t.TempDir(), h, nil,
		time.Date(2026, 12, 20, 10, 0, 0, 0, time.UTC), func(s string) { t.Error(s) })
	for _, c := range calls {
		w.OnCall(c)
	}
	w.End(end, err)
	data, rerr := os.ReadFile(w.Path())
	if rerr != nil {
		t.Fatal(rerr)
	}
	turn, rerr := ReadTurn(bytes.NewReader(data), "id1")
	if rerr != nil {
		t.Fatal(rerr)
	}
	return turn
}

func results(text string) []brain.Message {
	return []brain.Message{{Role: brain.User, Text: "Request\nfix it"}, {Role: brain.User, Text: text}}
}

func TestAProtocolTurnTellsItsFailedCommandsAndRefusedActions(t *testing.T) {
	got := record(t, "fix the\ntest", []act.Call{
		{Round: 1, Kind: act.CallRound, Brain: "gx10", Model: "qwen", Secs: 2, Raw: `{"say":"","actions":[{"kind":"run","cmd":"cd x && go test ./..."},{"kind":"edit","path":"a.go","old":"x","new":"y"},{"kind":"write","path":"/etc/x","text":"z"}],"more":true}`},
		{Round: 2, Kind: act.CallRound, Brain: "gx10", Model: "qwen", Secs: 3, Sent: results("Results:\n1. run cd x && go test ./...:\nexit 1\n2. not a header\n2. edit a.go FAILED: old matches 0 times\n3. write /etc/x FAILED: outside the work root /w: refused (/etc/x)\n\nContinue: answer with one JSON object, as before.\n"), Raw: "not json"},
		{Round: 2, Kind: act.CallRepair, Brain: "gx10", Model: "qwen", Secs: 1, Raw: `{"say":"done","actions":[],"more":false}`},
	}, act.Turn{Stop: act.StopDone, Brain: "gx10", Rounds: make([]act.Round, 2)}, nil)

	if got.ID != "id1" || got.Request != "fix the test" || got.Dir != "/home/u/proj" || got.Stop != "done" {
		t.Errorf("head: %+v", got)
	}
	if got.Rounds != 2 || got.Repairs != 1 || got.Secs != 6 || !slices.Equal(got.By, []string{"gx10/qwen"}) {
		t.Errorf("rounds=%d repairs=%d secs=%v by=%v", got.Rounds, got.Repairs, got.Secs, got.By)
	}
	if got.Tools["run"] != 1 || got.Tools["edit"] != 1 || got.Tools["write"] != 1 {
		t.Errorf("tools: %v", got.Tools)
	}
	if want := []string{"cd x && go test ./... (exit 1)", "edit a.go: old matches 0 times"}; !slices.Equal(got.Failed, want) {
		t.Errorf("failed: %q, want %q", got.Failed, want)
	}
	if len(got.Denied) != 1 || got.Denied[0] != "write /etc/x: outside the work root /w: refused (/etc/x)" {
		t.Errorf("denied: %q", got.Denied)
	}
	if want := []string{"$go test", "edit", "write"}; !slices.Equal(got.Steps, want) {
		t.Errorf("steps: %q, want %q", got.Steps, want)
	}
}

func TestANativeTurnTellsItsCallsAndItsError(t *testing.T) {
	got := record(t, "look", []act.Call{
		{Round: 1, Kind: act.CallRound, Brain: "claude-native", Model: "sonnet", Format: brain.FormatNative, CostUSD: 0.5, Err: "boom\nsecond line",
			Tools: []brain.ToolCall{
				{Kind: "execute", Title: "Bash", Input: "GH_CONFIG_DIR=/x gh pr view 3", Status: "completed"},
				{Kind: "execute", Title: "Bash", Input: "false", Status: "completed", Exit: 2},
				{Kind: "switch_mode", Title: "ExitPlanMode", Status: "failed", Denied: "it changes its own mode"},
				{Kind: "read", Title: "Read a.go", Status: "completed"},
				{Kind: "edit", Title: "Edit", Paths: []string{"/home/u/proj/b.go"}, Status: "failed", Output: "String to replace not found\nin file"},
			}},
		{Round: 1, Kind: act.CallFallback, Brain: "copilot", Model: "luna", Raw: `{"say":"ok"}`},
		{Round: 1, Kind: act.CallRound, Brain: "copilot", Err: "cancelled"}, // a failed call may name no model
		{Round: 1, Kind: act.CallNudge, Brain: "copilot", Model: "luna", Raw: `{"say":"ok"}`},
	}, act.Turn{Brain: "copilot", CostUSD: 0.75}, errors.New("no brain left"))

	if got.Cost != 0.75 || got.Fallbacks != 1 || got.Nudges != 1 {
		t.Errorf("cost=%v fallbacks=%d nudges=%d", got.Cost, got.Fallbacks, got.Nudges)
	}
	if want := []string{"claude-native/sonnet", "copilot/luna"}; !slices.Equal(got.By, want) {
		t.Errorf("by: %q", got.By)
	}
	if want := []string{"boom", "cancelled", "no brain left"}; !slices.Equal(got.Errors, want) {
		t.Errorf("errors: %q", got.Errors)
	}
	if want := []string{"false (exit 2)", "Edit b.go: String to replace not found"}; !slices.Equal(got.Failed, want) {
		t.Errorf("failed: %q", got.Failed)
	}
	if len(got.Denied) != 1 || got.Denied[0] != "ExitPlanMode: it changes its own mode" {
		t.Errorf("denied: %q", got.Denied)
	}
	if want := []string{"$gh pr view", "$false", "switch_mode", "read", "edit"}; !slices.Equal(got.Steps, want) {
		t.Errorf("steps: %q", got.Steps)
	}
}
