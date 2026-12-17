package act

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/bmaltais/omabrain/internal/brain"
)

// scriptedClaude writes a fake claude that stays open and answers the nth user
// line on its stdin with the nth text of replies, as a stream-json result
// event whose usage splits the input three ways. It records each process start
// in rec/starts and each user line in rec/lines.
func scriptedClaude(t *testing.T, replies []string) (exe, rec string) {
	t.Helper()
	dir := t.TempDir()
	rec = filepath.Join(dir, "rec")
	if err := os.Mkdir(rec, 0o755); err != nil {
		t.Fatal(err)
	}
	var events strings.Builder
	for _, r := range replies {
		ev, _ := json.Marshal(map[string]any{"type": "result", "subtype": "success", "is_error": false, "result": r,
			"total_cost_usd": 0.01, "usage": map[string]any{"input_tokens": 3, "cache_creation_input_tokens": 5, "cache_read_input_tokens": 7, "output_tokens": 4}})
		events.Write(ev)
		events.WriteByte('\n')
	}
	script := filepath.Join(dir, "events")
	if err := os.WriteFile(script, []byte(events.String()), 0o644); err != nil {
		t.Fatal(err)
	}
	exe = filepath.Join(dir, "fakeclaude")
	body := `#!/bin/sh
case "$1" in --version) echo "7.7.7 (fake)"; exit 0;; esac
REC=` + rec + `
echo "$$" >> $REC/starts
n=0
while IFS= read -r line; do
  n=$((n+1))
  printf '%s\n' "$line" >> $REC/lines
  [ $n = 1 ] && echo '{"type":"system","subtype":"init","model":"claude-fake-1","tools":[]}'
  sed -n "$(wc -l < $REC/lines)p" ` + script + `
done
`
	if err := os.WriteFile(exe, []byte(body), 0o755); err != nil {
		t.Fatal(err)
	}
	return exe, rec
}

func fileLines(t *testing.T, path string) []string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return strings.Split(strings.TrimRight(string(data), "\n"), "\n")
}

// A live claude process answers in prose, is repaired, and the next round still
// goes to the same process with only the new message: a repair never costs the
// process (and so the prompt cache) it was made in.
func TestARepairKeepsTheLiveProcessAndTheNextRoundSendsOnlyTheNewMessage(t *testing.T) {
	for _, name := range []string{"XDG_RUNTIME_DIR", "XDG_STATE_HOME", "HOME"} {
		t.Setenv(name, t.TempDir())
	}
	exe, rec := scriptedClaude(t, []string{
		"I'll read it first.\n\n<invoke name=\"read\">\n<parameter name=\"path\">a.txt</parameter>\n</invoke>", // refused: not JSON
		`{"say":"reading","actions":[{"kind":"run","cmd":"true"}],"more":true}`,                                // the repair
		"Then b.\n\n<invoke name=\"run\">\n<parameter name=\"cmd\">true 2</parameter>\n</invoke>",              // a second refusal, in the next round
		`{"say":"again","actions":[{"kind":"run","cmd":"true 2"}],"more":true}`,
		`{"say":"done"}`,
	})
	cli, err := brain.NewAgentCLI("claude")
	if err != nil {
		t.Fatal(err)
	}
	cli.Exe, cli.Timeout = exe, 10*time.Second
	root := t.TempDir()
	loop := &Loop{Chooser: &Fixed{Name: "claude", Brain: cli, Model: "haiku", Effort: "low"}, Tools: FS{Root: root}, Dir: root}
	var calls []Call
	loop.OnCall = func(c Call) { calls = append(calls, c) }
	turn, err := loop.Run(context.Background(), "x")
	if err != nil {
		t.Fatal(err)
	}
	if turn.Stop != StopDone {
		t.Fatalf("stop = %v", turn.Stop)
	}
	for _, c := range calls {
		if c.Replayed {
			t.Errorf("call %d (%s) replayed the record: the process was lost", c.Round, c.Kind)
		}
	}
	if starts := fileLines(t, filepath.Join(rec, "starts")); len(starts) != 1 {
		t.Errorf("%d processes started, want 1: %q", len(starts), starts)
	}
	lines := fileLines(t, filepath.Join(rec, "lines"))
	if len(lines) != 5 {
		t.Fatalf("lines = %d, want one for each of the 5 calls", len(lines))
	}
	for i, line := range lines[1:] { // each later call sends one message, never the record
		if strings.Contains(line, "# Request") || strings.Contains(line, "Earlier in this conversation") {
			t.Errorf("line %d resent the record: %.200s", i+2, line)
		}
	}
	if !strings.Contains(lines[2], "run true") {
		t.Errorf("round 2 sent %.300s, want the results of round 1", lines[2])
	}
}
