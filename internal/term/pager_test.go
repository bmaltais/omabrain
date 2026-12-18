package term

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"

	"github.com/bmaltais/omabrain/internal/act"
	"github.com/bmaltais/omabrain/internal/brain"
	"github.com/bmaltais/omabrain/internal/look"
)

// A turn whose Run prints 40 lines, of which the terminal folds all but 8.
var countReplies = []string{
	`{"say":"Counting.","actions":[{"kind":"run","cmd":"seq 1 40"}],"more":true}`,
	`{"say":"All counted."}`,
}

func pagerEnv(pager string) func(*Config) {
	return func(c *Config) { c.Environ = func() []string { return []string{"HOME=/home/x", "PAGER=" + pager} } }
}

// pagedFile is the file the pager was run on, and its text.
func pagedFile(t *testing.T, r *rig) (string, string) {
	t.Helper()
	if len(r.execs) != 1 {
		t.Fatalf("execs = %d, want 1", len(r.execs))
	}
	args := r.execs[0].Args
	file := args[len(args)-1]
	data, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	return file, string(data)
}

func TestCtrlOWithNoTurnTellsSo(t *testing.T) {
	r := newRig(t, &fakeBrain{})
	if cmd := r.press('o', tea.ModCtrl); cmd != nil {
		t.Errorf("cmd = %v, want none", cmd)
	}
	if len(r.execs) != 0 || !strings.Contains(r.text(), "nothing to page") {
		t.Errorf("execs = %d, printed:\n%s", len(r.execs), r.text())
	}
}

func TestCtrlOPagesTheWholeTurnPrivately(t *testing.T) {
	r := newRigCfg(t, map[string]*fakeBrain{"claude": {replies: countReplies}}, pagerEnv("mypager --flag"))
	r.run(r.enter("count"))
	if !strings.Contains(r.text(), "… +32 lines (ctrl+o)") {
		t.Fatalf("the fold is missing:\n%s", r.text())
	}
	cmd := r.press('o', tea.ModCtrl)
	c := r.execs[0]
	if c.Args[0] != "sh" || c.Args[2] != `mypager --flag "$1"` {
		t.Errorf("args = %q", c.Args)
	}
	file, text := pagedFile(t, r)
	if filepath.Dir(file) != r.state {
		t.Errorf("file %s is not in the state folder %s", file, r.state)
	}
	if info, err := os.Stat(file); err != nil || info.Mode().Perm() != 0o600 {
		t.Errorf("stat = %v, %v", info, err)
	}
	for _, want := range []string{"● Counting.", "● Run seq 1 40", "\n▎     1\n", "\n▎     9\n", "\n▎     40\n", "● All counted."} {
		if !strings.Contains(text, want) {
			t.Errorf("file lacks %q:\n%s", want, text)
		}
	}
	if strings.Contains(text, "(ctrl+o)") || strings.Contains(text, "\x1b") {
		t.Errorf("the file holds a fold or an escape (NO_COLOR):\n%s", text)
	}
	// The pager ends: the file is removed, and nothing is told.
	r.printed = nil
	r.run(cmd)
	if _, err := os.Stat(file); !os.IsNotExist(err) || r.text() != "" {
		t.Errorf("stat = %v, printed:\n%s", err, r.text())
	}
}

func TestCtrlOUsesLessWhenPagerIsUnset(t *testing.T) {
	r := newRigCfg(t, map[string]*fakeBrain{"claude": {replies: countReplies}}, nil)
	r.run(r.enter("count"))
	r.press('o', tea.ModCtrl)
	if got := r.execs[0].Args[2]; got != `less -R "$1"` {
		t.Errorf("command = %q", got)
	}
}

// The file has colours when the screen has them, but no hyperlink, and a read
// shows what it returned.
func TestCtrlOFileIsColouredWithoutLinks(t *testing.T) {
	replies := []string{`{"say":"Looking.","actions":[{"kind":"read","path":"notes.txt"}],"more":true}`, `{"say":"Seen."}`}
	r := newRigCfg(t, map[string]*fakeBrain{"claude": {replies: replies}}, nil)
	writeFile(t, filepath.Join(r.dir, "notes.txt"), "first note\nsecond note\n")
	r.m.style = look.Colour
	r.run(r.enter("look"))
	if !strings.Contains(r.text(), "\x1b]8;;file://") {
		t.Fatalf("the screen has no link:\n%q", r.text())
	}
	r.press('o', tea.ModCtrl)
	_, text := pagedFile(t, r)
	if !strings.Contains(text, "\x1b[") || strings.Contains(text, "\x1b]") {
		t.Errorf("want colours and no link:\n%q", text)
	}
	if !strings.Contains(text, "first note") || !strings.Contains(text, "second note") {
		t.Errorf("the read's lines are missing:\n%s", text)
	}
}

// While a turn runs, the turn so far is paged.
func TestCtrlOPagesTheTurnSoFar(t *testing.T) {
	r := newRig(t, &fakeBrain{})
	r.m.running = true
	r.update(roundMsg{act.Round{Answer: act.Answer{Say: "so far"}}})
	r.press('o', tea.ModCtrl)
	if _, text := pagedFile(t, r); !strings.Contains(text, "● so far") {
		t.Errorf("file:\n%s", text)
	}
}

// A pager that is missing or fails is a notice, never a crash, and its file goes.
func TestAFailedPagerIsANotice(t *testing.T) {
	r := newRigCfg(t, map[string]*fakeBrain{"claude": {replies: countReplies}}, pagerEnv("nopager"))
	r.run(r.enter("count"))
	r.press('o', tea.ModCtrl)
	file, _ := pagedFile(t, r)
	r.update(pagerDoneMsg{file, "nopager", errors.New("exit status 127")})
	if _, err := os.Stat(file); !os.IsNotExist(err) || !strings.Contains(r.flat(), "the pager failed (nopager): exit status 127") {
		t.Errorf("stat = %v, printed:\n%s", err, r.text())
	}
}

// A call of a native brain is printed when it ends, named in the status line
// while it runs, and not printed again by its round.
func TestANativeCallIsPrintedWhenItEndsAndNotAgainByItsRound(t *testing.T) {
	r := newRig(t, &fakeBrain{})
	r.m.running = true
	run := brain.ToolCall{ID: "1", Kind: "execute", Input: "go test ./...", Status: "in_progress"}
	r.update(toolMsg{act.ResultOf(run, r.dir)})
	if r.m.action == nil || strings.Contains(r.flat(), "go test") {
		t.Fatalf("a call that runs is in the status line only: action %v, printed:\n%s", r.m.action, r.text())
	}
	run.Status, run.Output, run.Exit = "completed", "FAIL a", 1
	res := act.ResultOf(run, r.dir)
	r.run(r.update(toolMsg{res}))
	if r.m.action != nil || !strings.Contains(r.flat(), "Run go test ./...") || !strings.Contains(r.flat(), "exit 1") {
		t.Fatalf("a call that ended is printed:\n%s", r.text())
	}
	r.run(r.update(roundMsg{act.Round{Answer: act.Answer{Say: "It fails."}, Results: []act.Result{res}, Format: brain.FormatNative}}))
	if got := r.flat(); strings.Count(got, "go test") != 1 || !strings.Contains(got, "It fails.") {
		t.Errorf("the round prints its words and not the call again:\n%s", got)
	}
	// The pager has the whole turn, calls included.
	r.press('o', tea.ModCtrl)
	if _, text := pagedFile(t, r); !strings.Contains(text, "Run go test ./...") {
		t.Errorf("pager:\n%s", text)
	}
}
