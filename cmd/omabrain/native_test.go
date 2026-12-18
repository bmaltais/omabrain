package main

import (
	"bytes"
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/bmaltais/omabrain/internal/blend"
	"github.com/bmaltais/omabrain/internal/brain"
	"github.com/bmaltais/omabrain/internal/discover"
)

// nativeFake is a native brain: its calls are told to OnTool as they end, and
// its reply holds its words.
type nativeFake struct{ seen []brain.Request }

func (*nativeFake) Native() bool { return true }

func (n *nativeFake) Ask(_ context.Context, req brain.Request) (brain.Reply, error) {
	n.seen = append(n.seen, req)
	calls := []brain.ToolCall{
		{ID: "1", Kind: "edit", Paths: []string{req.Dir + "/hello.txt"}, Status: "completed", Output: "Added 1 file(s)"},
		{ID: "2", Kind: "execute", Input: "cat hello.txt", Output: "hi", Status: "completed"},
	}
	for _, c := range calls {
		if req.OnTool != nil {
			req.OnTool(c)
		}
	}
	return brain.Reply{Text: "hello.txt holds hi.", Format: brain.FormatNative, Model: "native-1", Tools: calls, TokensIn: 7, TokensOut: 3}, nil
}

func nativeRun(t *testing.T, args ...string) (code int, stdout, stderr string, n *nativeFake) {
	t.Helper()
	n = &nativeFake{}
	found := discover.Found{Brains: []brain.Spec{{Name: "copilot-native", Kind: "command", Command: []string{"x"}, Source: brain.SourceFound}}}
	d := deps{options: blend.Options{ConfigDir: t.TempDir(), StateDir: t.TempDir(),
		Discover: func() discover.Found { return found },
		NewBrain: func(brain.Spec) (brain.Brain, error) { return n, nil },
		Rand:     func() int { return 1 }}}
	var out, errw bytes.Buffer
	code = run(context.Background(), append([]string{"-p", "make hello", "--brain", "copilot-native"}, args...), &out, &errw, t.TempDir(), d)
	return code, out.String(), errw.String(), n
}

func TestPShowsEachCallOfANativeBrainAsItEndsAndItsWordsLast(t *testing.T) {
	code, out, errw, n := nativeRun(t)
	want := "  edit hello.txt: ok\n  run cat hello.txt: exit 0\n    hi\nhello.txt holds hi.\n"
	if code != 0 || out != want {
		t.Errorf("code %d, stderr %q, stdout:\n%s\nwant:\n%s", code, errw, out, want)
	}
	if n.seen[0].Dir == "" || strings.Contains(n.seen[0].System, `"actions"`) || !strings.Contains(n.seen[0].System, "your own tools") {
		t.Errorf("a native brain is asked in its folder, with the system text that has no JSON protocol: %q", n.seen[0].System)
	}
}

func TestJSONHoldsTheCallsOfANativeBrain(t *testing.T) {
	code, out, _, _ := nativeRun(t, "--output-format", "json")
	var got struct {
		Say    string
		Rounds []struct {
			Actions []struct {
				Kind, Target string
				OK           bool
				Output       string
			}
		}
	}
	if err := json.Unmarshal([]byte(out), &got); err != nil || code != 0 || len(got.Rounds) != 1 || len(got.Rounds[0].Actions) != 2 {
		t.Fatalf("code %d, err %v, out %s", code, err, out)
	}
	if a := got.Rounds[0].Actions[1]; a.Kind != "run" || a.Target != "cat hello.txt" || !a.OK || !strings.HasPrefix(a.Output, "exit 0\nhi") || got.Say != "hello.txt holds hi." {
		t.Errorf("run = %+v", a)
	}
}
