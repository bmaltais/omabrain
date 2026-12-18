package brain

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

// liveFake writes a fake claude that stays open: for each stdin line it answers
// "answer N" in a result event, N counting the lines of that process. It
// records one line in `starts` for each process (its pid and argv) and each
// stdin line in `lines`. A word in a line makes it misbehave: CRASH exits 3,
// HANG sleeps, EMPTY answers with no text, TOOL shows a tool_use block, DOUBLE sends two results, FAIL
// sends a result that reports an error.
func liveFake(t *testing.T) (exe, rec string) {
	t.Helper()
	dir := t.TempDir()
	rec = filepath.Join(dir, "rec")
	if err := os.Mkdir(rec, 0o755); err != nil {
		t.Fatal(err)
	}
	exe = filepath.Join(dir, "fakeclaude")
	script := `#!/bin/sh
case "$1" in --version) echo "7.7.7 (fake)"; exit 0;; esac
REC=` + rec + `
echo "$$ $*" >> $REC/starts
n=0
while IFS= read -r line; do
  n=$((n+1))
  printf '%s\n' "$line" >> $REC/lines
  [ $n = 1 ] && echo '{"type":"system","subtype":"init","model":"claude-fake-1","tools":[]}'
  case "$line" in
  *CRASH*) echo boom >&2; exit 3;;
  *HANG*) sleep 30;;
  *TOOL*) echo '{"type":"assistant","message":{"content":[{"type":"tool_use","name":"Bash"}]}}';;
  *EMPTY*) echo '{"type":"result","subtype":"success","is_error":false,"result":"","total_cost_usd":0.01,"usage":{"input_tokens":3,"output_tokens":4}}'; continue;;
  *FAIL*) echo '{"type":"result","subtype":"error","is_error":true,"result":"Invalid API key"}'; continue;;
  esac
  r='{"type":"result","subtype":"success","is_error":false,"result":"answer '$n'","total_cost_usd":0.0'$n',"usage":{"input_tokens":3,"output_tokens":4}}'
  echo "$r"
  case "$line" in *DOUBLE*) echo "$r";; esac
done
`
	if err := os.WriteFile(exe, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	return exe, rec
}

func liveBrain(t *testing.T, exe string) *AgentCLI {
	t.Helper()
	b := newFake(t, exe)
	t.Cleanup(func() { b.Release("s"); b.Release("other") })
	return b
}

// recorded returns the lines of a record file; none when it does not exist.
func recorded(t *testing.T, rec, name string) []string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(rec, name))
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		t.Fatal(err)
	}
	return strings.Split(strings.TrimRight(string(data), "\n"), "\n")
}

// ask runs one request and fails the test on an error.
func ask(t *testing.T, b *AgentCLI, req Request) Reply {
	t.Helper()
	r, err := b.Ask(context.Background(), req)
	if err != nil {
		t.Fatal(err)
	}
	return r
}

// turnMsgs builds the record of round n of a task: the request, then each earlier
// answer and a user message of results.
func turnMsgs(n int) []Message {
	msgs := []Message{{Role: User, Text: "request"}}
	for i := 1; i < n; i++ {
		msgs = append(msgs, Message{Role: Assistant, Text: "answer " + string(rune('0'+i))}, Message{Role: User, Text: "results " + string(rune('0'+i))})
	}
	return msgs
}

func live(msgs []Message) Request {
	return Request{System: "SYS", Messages: msgs, Model: "haiku", Effort: "low", Session: "s"}
}

func alive(pid string) bool {
	var n int
	for _, c := range pid {
		n = n*10 + int(c-'0')
	}
	return syscall.Kill(n, 0) == nil
}

func pidOf(start string) string { p, _, _ := strings.Cut(start, " "); return p }

func TestLiveOneProcessAcrossRoundsSendsOnlyTheNewMessages(t *testing.T) {
	exe, rec := liveFake(t)
	b := liveBrain(t, exe)
	for n := 1; n <= 3; n++ {
		r := ask(t, b, live(turnMsgs(n)))
		if r.Text != "answer "+string(rune('0'+n)) || r.Model != "claude-fake-1" {
			t.Errorf("round %d reply = %+v", n, r)
		}
		if r.CostUSD < 0.0099 || r.CostUSD > 0.0101 || r.TokensIn != 3 || r.TokensOut != 4 {
			t.Errorf("round %d: the cost is the call's own, not the sum so far: %+v", n, r)
		}
		if wantFresh := min(n-1, 1); r.Replayed || r.Fresh != wantFresh {
			t.Errorf("round %d: Replayed=%v Fresh=%d, want no replay and Fresh %d (all on the first call, the newest after)", n, r.Replayed, r.Fresh, wantFresh)
		}
	}
	if starts := recorded(t, rec, "starts"); len(starts) != 1 {
		t.Fatalf("starts = %q, want one process for the three rounds", starts)
	}
	lines := recorded(t, rec, "lines")
	if len(lines) != 3 {
		t.Fatalf("lines = %d", len(lines))
	}
	if !strings.Contains(lines[0], `"text":"request"`) {
		t.Errorf("round 1 line = %s", lines[0])
	}
	for i, want := range []string{`"text":"results 1"`, `"text":"results 2"`} {
		if !strings.Contains(lines[i+1], want) || strings.Contains(lines[i+1], "request") || strings.Contains(lines[i+1], "answer") {
			t.Errorf("round %d must send only the new message %s, got %s", i+2, want, lines[i+1])
		}
	}
	if b.Sessions() != 1 {
		t.Errorf("sessions = %d", b.Sessions())
	}
	b.Release("s")
	if b.Sessions() != 0 {
		t.Errorf("sessions after Release = %d", b.Sessions())
	}
	pid := pidOf(recorded(t, rec, "starts")[0])
	if alive(pid) {
		t.Errorf("process %s outlived Release", pid)
	}
}

func TestLiveStartsInTheMiddleByReplayingTheRecord(t *testing.T) {
	exe, rec := liveFake(t)
	b := liveBrain(t, exe)
	if r := ask(t, b, live(turnMsgs(3))); !r.Replayed || r.Fresh != 0 { // a fallback brain, or a restarted process, gets a whole record
		t.Errorf("Replayed=%v Fresh=%d, want a replay of everything", r.Replayed, r.Fresh)
	}
	lines := recorded(t, rec, "lines")
	if len(lines) != 1 {
		t.Fatalf("lines = %d, want the record as one line", len(lines))
	}
	for _, want := range []string{"replayed", "request", "## assistant", "answer 1", "answer 2", "results 1", "The newest message follows", "results 2"} {
		if !strings.Contains(lines[0], want) {
			t.Errorf("replay lacks %q: %s", want, lines[0])
		}
	}
	// The next round then goes to the same process, with the new message only.
	ask(t, b, live(append(turnMsgs(3), Message{Role: Assistant, Text: "answer 1"}, Message{Role: User, Text: "results 3"})))
	if len(recorded(t, rec, "starts")) != 1 || len(recorded(t, rec, "lines")) != 2 {
		t.Errorf("starts=%q lines=%d", recorded(t, rec, "starts"), len(recorded(t, rec, "lines")))
	}
}

func TestLiveContinuesAcrossTerminalRequestsAndReplaysAfterRestart(t *testing.T) {
	exe, rec := liveFake(t)
	b := liveBrain(t, exe)

	first := live([]Message{{Role: User, Text: "first request"}})
	ask(t, b, first)

	secondMessages := []Message{
		{Role: User, Text: "first request"},
		{Role: Assistant, Text: "answer 1"},
		{Role: User, Text: "second request"},
	}
	second := live(secondMessages)
	second.Continuation = true
	second.Delta = []Message{{Role: User, Text: "second request"}}
	if r := ask(t, b, second); r.Replayed || r.Fresh != 1 {
		t.Errorf("continued reply: Replayed=%v Fresh=%d, want the new prompt only", r.Replayed, r.Fresh)
	}
	lines := recorded(t, rec, "lines")
	if len(lines) != 2 || !strings.Contains(lines[1], `"text":"second request"`) ||
		strings.Contains(lines[1], "first request") || strings.Contains(lines[1], "answer 1") {
		t.Fatalf("the second prompt was not incremental: %q", lines)
	}

	b.Release("s")
	thirdMessages := append(slices.Clone(secondMessages),
		Message{Role: Assistant, Text: "answer 2"},
		Message{Role: User, Text: "third request"})
	third := live(thirdMessages)
	third.Continuation = true
	third.Delta = []Message{{Role: User, Text: "third request"}}
	if r := ask(t, b, third); !r.Replayed || r.Fresh != 0 {
		t.Errorf("restarted reply: Replayed=%v Fresh=%d, want the task record replayed", r.Replayed, r.Fresh)
	}
	lines = recorded(t, rec, "lines")
	if len(lines) != 3 {
		t.Fatalf("lines = %d, want one replay after restart", len(lines))
	}
	for _, want := range []string{"first request", "second request", "third request", "replayed"} {
		if !strings.Contains(lines[2], want) {
			t.Errorf("restart replay lacks %q: %s", want, lines[2])
		}
	}
}

// round2 is the record at the second round, its results message holding word.
func round2(word string) []Message {
	return []Message{{Role: User, Text: "request"}, {Role: Assistant, Text: "answer 1"}, {Role: User, Text: "results " + word}}
}

func TestLiveFailureKillsTheProcessAndTheNextCallReplays(t *testing.T) {
	cases := []struct {
		name, word string
		check      func(error) bool
	}{
		{"crash", "CRASH", func(e error) bool { return IsDown(e) && strings.Contains(e.Error(), "boom") }},
		{"tool event", "TOOL", func(e error) bool { return errors.Is(e, ErrToolUse) && !IsDown(e) }},
		{"CLI error result", "FAIL", func(e error) bool {
			var a *AnswerError
			return errors.As(e, &a) && !IsDown(e) && strings.Contains(e.Error(), "Invalid API key")
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			exe, rec := liveFake(t)
			b := liveBrain(t, exe)
			ask(t, b, live(turnMsgs(1)))
			first := pidOf(recorded(t, rec, "starts")[0])
			_, err := b.Ask(context.Background(), live(round2(tc.word)))
			if err == nil || !tc.check(err) {
				t.Fatalf("err = %v", err)
			}
			if alive(first) || b.Sessions() != 0 {
				t.Errorf("the failed process %s must be killed (sessions %d)", first, b.Sessions())
			}
			// The next call replays the whole record into a new process.
			r := ask(t, b, live(round2("again")))
			if r.Text != "answer 1" || len(recorded(t, rec, "starts")) != 2 {
				t.Errorf("reply %q, starts %q: want a new process", r.Text, recorded(t, rec, "starts"))
			}
			lines := recorded(t, rec, "lines")
			last := lines[len(lines)-1]
			for _, want := range []string{"replayed", "request", "answer 1", "results again"} {
				if !strings.Contains(last, want) {
					t.Errorf("the new process was not given the record (lacks %q): %s", want, last)
				}
			}
		})
	}
}

func TestLiveCancelAndTimeoutKillTheProcess(t *testing.T) {
	t.Run("cancel", func(t *testing.T) {
		exe, rec := liveFake(t)
		b := liveBrain(t, exe)
		ask(t, b, live(turnMsgs(1)))
		ctx, cancel := context.WithCancel(context.Background())
		time.AfterFunc(100*time.Millisecond, cancel)
		start := time.Now()
		_, err := b.Ask(ctx, live(round2("HANG")))
		if !errors.Is(err, context.Canceled) || time.Since(start) > 5*time.Second {
			t.Fatalf("err = %v after %s", err, time.Since(start))
		}
		if alive(pidOf(recorded(t, rec, "starts")[0])) || b.Sessions() != 0 {
			t.Error("a cancel must kill the process")
		}
		ask(t, b, live(round2("ok")))
		if len(recorded(t, rec, "starts")) != 2 {
			t.Error("the next call must start a new process")
		}
	})
	t.Run("timeout", func(t *testing.T) {
		exe, rec := liveFake(t)
		b := liveBrain(t, exe)
		b.Timeout = 300 * time.Millisecond
		ask(t, b, live(turnMsgs(1)))
		_, err := b.Ask(context.Background(), live(round2("HANG")))
		if !IsDown(err) || !strings.Contains(err.Error(), "timed out") {
			t.Fatalf("err = %v, want down by timeout", err)
		}
		if alive(pidOf(recorded(t, rec, "starts")[0])) {
			t.Error("a timeout must kill the process")
		}
		ask(t, b, live(round2("ok")))
		if len(recorded(t, rec, "starts")) != 2 {
			t.Error("the next call must start a new process")
		}
	})
}

func TestLiveRestartsWhenWhatItStartedWithChanges(t *testing.T) {
	changes := map[string]func(*Request){
		"model":  func(r *Request) { r.Model = "sonnet" },
		"effort": func(r *Request) { r.Effort = "high" },
		"system": func(r *Request) { r.System = "SYS, extended" },
	}
	for name, change := range changes {
		t.Run(name, func(t *testing.T) {
			exe, rec := liveFake(t)
			b := liveBrain(t, exe)
			ask(t, b, live(turnMsgs(1)))
			first := pidOf(recorded(t, rec, "starts")[0])
			req := live(turnMsgs(2))
			change(&req)
			ask(t, b, req)
			starts := recorded(t, rec, "starts")
			if len(starts) != 2 || alive(first) {
				t.Fatalf("starts = %q, first alive %v", starts, alive(first))
			}
			lines := recorded(t, rec, "lines")
			if last := lines[len(lines)-1]; !strings.Contains(last, "replayed") || !strings.Contains(last, "answer 1") {
				t.Errorf("the new process must get the record: %s", last)
			}
		})
	}
	t.Run("a model that is not in the argv does not restart it", func(t *testing.T) {
		exe, rec := liveFake(t)
		b := liveBrain(t, exe)
		ask(t, b, live(turnMsgs(1)))
		ask(t, b, live(turnMsgs(2)))
		if len(recorded(t, rec, "starts")) != 1 {
			t.Error("the same model, effort and system must keep the process")
		}
	})
}

func TestLiveRestartsWhenTheRecordDoesNotExtendWhatItSaw(t *testing.T) {
	cases := map[string][]Message{
		"a repair was dropped":       {{Role: User, Text: "request"}, {Role: Assistant, Text: "answer 2"}, {Role: User, Text: "results 1"}},
		"an earlier message changed": {{Role: User, Text: "request, edited"}, {Role: Assistant, Text: "answer 1"}, {Role: User, Text: "results 1"}},
		"two new messages":           {{Role: User, Text: "request"}, {Role: Assistant, Text: "answer 1"}, {Role: User, Text: "results 1"}, {Role: Assistant, Text: "x"}, {Role: User, Text: "y"}},
		"nothing new":                {{Role: User, Text: "request"}},
	}
	for name, msgs := range cases {
		t.Run(name, func(t *testing.T) {
			exe, rec := liveFake(t)
			b := liveBrain(t, exe)
			ask(t, b, live(turnMsgs(1)))
			ask(t, b, live(msgs))
			if len(recorded(t, rec, "starts")) != 2 {
				t.Errorf("starts = %q, want a new process", recorded(t, rec, "starts"))
			}
		})
	}
}

func TestLiveSessionsAreSeparateAndOneShotKeepsNothing(t *testing.T) {
	exe, rec := liveFake(t)
	b := liveBrain(t, exe)
	ask(t, b, live(turnMsgs(1)))
	other := live(turnMsgs(1))
	other.Session = "other"
	ask(t, b, other)
	ask(t, b, live(turnMsgs(2)))
	if len(recorded(t, rec, "starts")) != 2 || b.Sessions() != 2 {
		t.Errorf("starts = %q, sessions = %d", recorded(t, rec, "starts"), b.Sessions())
	}
	one := live(turnMsgs(1))
	one.Session = ""
	ask(t, b, one)
	if b.Sessions() != 2 || len(recorded(t, rec, "starts")) != 3 {
		t.Errorf("a call with no session keeps no process: sessions = %d", b.Sessions())
	}
	if alive(pidOf(recorded(t, rec, "starts")[2])) {
		t.Error("the one-shot process must be gone")
	}
}

func TestProfileThatIsNotLiveStartsAProcessForEachCall(t *testing.T) {
	exe, rec := liveFake(t)
	b := liveBrain(t, exe)
	b.Profile.Live = false
	ask(t, b, live(turnMsgs(1)))
	ask(t, b, live(turnMsgs(2)))
	if len(recorded(t, rec, "starts")) != 2 || b.Sessions() != 0 {
		t.Errorf("starts = %q sessions = %d", recorded(t, rec, "starts"), b.Sessions())
	}
}

func TestLiveStrayResultMakesTheNextCallRestart(t *testing.T) {
	exe, rec := liveFake(t)
	b := liveBrain(t, exe)
	ask(t, b, live(turnMsgs(1)))
	r := ask(t, b, live(round2("DOUBLE"))) // answers once, and sends a second result nobody asked for
	if r.Text != "answer 2" {
		t.Fatalf("reply = %q", r.Text)
	}
	// Wait until the stray line has arrived; a later one is a known limit (docs/brains.md).
	deadline := time.Now().Add(5 * time.Second)
	for len(b.procs["s"].lines) == 0 && time.Now().Before(deadline) {
		time.Sleep(time.Millisecond)
	}
	next := append(round2("DOUBLE"), Message{Role: Assistant, Text: "answer 2"}, Message{Role: User, Text: "results 3"})
	ask(t, b, live(next))
	if len(recorded(t, rec, "starts")) != 2 {
		t.Errorf("starts = %q: a stray result would answer the next question with the last one's, so the process is replaced", recorded(t, rec, "starts"))
	}
}

// A job the CLI left behind (a background shell job, an MCP child) must die with
// the call even when the CLI itself has already exited: the kill reaches the
// process group, not just a running leader.
func TestACallKillsTheChildrenOfACLIThatAlreadyExited(t *testing.T) {
	dir := t.TempDir()
	pidFile := filepath.Join(dir, "child.pid")
	exe := filepath.Join(dir, "fakeclaude")
	script := `#!/bin/sh
case "$1" in --version) echo "7.7.7 (fake)"; exit 0;; esac
read -r line
sleep 300 >/dev/null 2>&1 &
echo $! > ` + pidFile + `
echo '{"type":"result","subtype":"success","is_error":false,"result":"done"}'
`
	if err := os.WriteFile(exe, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	b := newFake(t, exe)
	b.Profile.Live = false
	ask(t, b, Request{Messages: []Message{{Role: User, Text: "go"}}})
	data, err := os.ReadFile(pidFile)
	if err != nil {
		t.Fatal(err)
	}
	pid := strings.TrimSpace(string(data))
	deadline := time.Now().Add(3 * time.Second)
	for alive(pid) && time.Now().Before(deadline) {
		time.Sleep(20 * time.Millisecond)
	}
	if alive(pid) {
		_ = syscall.Kill(mustPid(pid), syscall.SIGKILL)
		t.Fatalf("the child %s of the CLI outlived the call", pid)
	}
}

func mustPid(s string) int {
	n := 0
	for _, c := range s {
		n = n*10 + int(c-'0')
	}
	return n
}

// The call folders live in a private parent, not in the shared /tmp.
func TestCallFoldersAreInAPrivateParent(t *testing.T) {
	run := t.TempDir()
	t.Setenv("XDG_RUNTIME_DIR", run)
	p, err := startLive(context.Background(), []string{"/bin/sh", "-c", "sleep 30"}, "k", nil, Profile{}, nil, "")
	if err != nil {
		t.Fatal(err)
	}
	defer p.kill()
	parent := filepath.Dir(p.dir)
	if parent != filepath.Join(run, "omabrain") {
		t.Errorf("call folder %s is not under %s/omabrain", p.dir, run)
	}
	if fi, err := os.Stat(parent); err != nil || fi.Mode().Perm() != 0o700 {
		t.Errorf("parent %s: %v, %v; want mode 0700", parent, fi, err)
	}
	if fi, err := os.Stat(p.dir); err != nil || fi.Mode().Perm() != 0o700 {
		t.Errorf("call folder: %v, %v; want mode 0700", fi, err)
	}
}

func TestPrivateRootFallsBackToTheCacheFolderNotTmpAndRefusesAnother(t *testing.T) {
	t.Setenv("XDG_RUNTIME_DIR", "")
	runUserDir = filepath.Join(t.TempDir(), "nobody-%d") // no /run/user/UID here
	t.Cleanup(func() { runUserDir = "/run/user/%d" })
	cache, tmp := t.TempDir(), t.TempDir()
	t.Setenv("XDG_CACHE_HOME", cache)
	t.Setenv("TMPDIR", tmp)
	root, err := privateRoot()
	if err != nil {
		t.Fatal(err)
	}
	// A walk-up from the call folder must not reach a folder other users can write.
	if root != filepath.Join(cache, "omabrain", "run") {
		t.Errorf("root = %s, want run in omabrain's cache folder %s, not in %s", root, cache, tmp)
	}
	for _, dir := range []string{root, filepath.Dir(root)} {
		if fi, _ := os.Stat(dir); fi.Mode().Perm() != 0o700 {
			t.Errorf("%s mode = %v, want 0700", dir, fi.Mode().Perm())
		}
	}
	// A folder that is too open is made private again; a link in its place is refused.
	if err := os.Chmod(root, 0o777); err != nil {
		t.Fatal(err)
	}
	if _, err := privateRoot(); err != nil {
		t.Fatal(err)
	}
	if fi, _ := os.Stat(root); fi.Mode().Perm() != 0o700 {
		t.Errorf("an open folder was left at %v", fi.Mode().Perm())
	}
	if err := os.Remove(root); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(t.TempDir(), root); err != nil {
		t.Fatal(err)
	}
	if _, err := privateRoot(); err == nil {
		t.Error("a link in place of the private folder must be refused")
	}
}

func TestPrivateRootUsesTheUsersRunFolderWhenTheVariableIsUnset(t *testing.T) {
	t.Setenv("XDG_RUNTIME_DIR", "")
	t.Setenv("XDG_CACHE_HOME", t.TempDir())
	base := t.TempDir()
	runUserDir = filepath.Join(base, "%d")
	t.Cleanup(func() { runUserDir = "/run/user/%d" })
	if err := os.Mkdir(filepath.Join(base, strconv.Itoa(os.Getuid())), 0o700); err != nil {
		t.Fatal(err)
	}
	root, err := privateRoot()
	if want := filepath.Join(base, strconv.Itoa(os.Getuid()), "omabrain"); err != nil || root != want {
		t.Errorf("root = %q, err = %v, want %s: its parents hold nothing of the person's", root, err, want)
	}
}

func TestPrivateRootUsesTheHomeCacheWhenNoVariableIsSetAndRefusesWithNoHome(t *testing.T) {
	t.Setenv("XDG_RUNTIME_DIR", "")
	runUserDir = filepath.Join(t.TempDir(), "nobody-%d")
	t.Cleanup(func() { runUserDir = "/run/user/%d" })
	t.Setenv("XDG_CACHE_HOME", "relative/ignored")
	home := t.TempDir()
	t.Setenv("HOME", home)
	root, err := privateRoot()
	if err != nil || root != filepath.Join(home, ".cache", "omabrain", "run") {
		t.Errorf("root = %q, err = %v, want ~/.cache/omabrain/run", root, err)
	}
	t.Setenv("HOME", "")
	if root, err := privateRoot(); err == nil {
		t.Errorf("root = %q: with no runtime folder, no cache folder and no home there is no private place: refuse", root)
	}
}

// The leader's group is killed when the leader exits, before it is reaped: its
// group id cannot be reused until then, so no later signal can reach a stranger
// (kill sends none once the leader is reaped).
func TestTheGroupIsKilledWhenTheLeaderExitsBeforeItIsReaped(t *testing.T) {
	dir := t.TempDir()
	pidfile := filepath.Join(dir, "pid")
	p, err := launch([]string{"/bin/sh", "-c", "sleep 30 </dev/null >/dev/null 2>&1 & echo $! > " + pidfile + "; exit 0"}, dir, os.Environ())
	if err != nil {
		t.Fatal(err)
	}
	defer p.kill()
	select {
	case <-p.exited:
	case <-time.After(5 * time.Second):
		t.Fatal("the leader was not reaped")
	}
	data, err := os.ReadFile(pidfile)
	if err != nil {
		t.Fatal(err)
	}
	child := strings.TrimSpace(string(data))
	deadline := time.Now().Add(2 * time.Second)
	for alive(child) && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if alive(child) {
		t.Errorf("the job the leader left behind (pid %s) still runs after the leader was reaped", child)
	}
	if !p.reaped {
		t.Error("the process was not marked reaped, so a later kill would signal a pid that may be reused")
	}
}

// A repair is two messages the record does not keep. The process has taken
// them in, so the next round, which holds the valid answer and no repair,
// still extends what it saw; any other change of the past still restarts it.
func TestLiveGoesOnAfterARepairTheRecordDoesNotKeep(t *testing.T) {
	exe, rec := liveFake(t)
	b := liveBrain(t, exe)
	req := []Message{{Role: User, Text: "request"}}
	ask(t, b, live(req)) // "answer 1": the refused answer
	repair := append(slices.Clone(req), Message{Role: Assistant, Text: "answer 1", Repair: true}, Message{Role: User, Text: "refused", Repair: true})
	if r := ask(t, b, live(repair)); r.Replayed || r.Fresh != 1 {
		t.Errorf("the repair call: Replayed=%v Fresh=%d", r.Replayed, r.Fresh)
	}
	round2 := append(slices.Clone(req), Message{Role: Assistant, Text: "answer 2"}, Message{Role: User, Text: "results 2"})
	if r := ask(t, b, live(round2)); r.Replayed || r.Fresh != 1 {
		t.Errorf("the next round: Replayed=%v Fresh=%d, want the process kept", r.Replayed, r.Fresh)
	}
	if n := len(recorded(t, rec, "starts")); n != 1 {
		t.Errorf("%d processes started, want 1", n)
	}
	if last := recorded(t, rec, "lines")[2]; !strings.Contains(last, "results 2") || strings.Contains(last, "refused") || strings.Contains(last, "request") {
		t.Errorf("the next round sent %s, want only its results", last)
	}
	// An answer the process did not give is not the same past.
	other := append(slices.Clone(req), Message{Role: Assistant, Text: "answer 9"}, Message{Role: User, Text: "results 9"}, Message{Role: Assistant, Text: "x"}, Message{Role: User, Text: "y"})
	if r := ask(t, b, live(other)); !r.Replayed {
		t.Errorf("a record that is not what it saw must restart: %+v", r)
	}
}

// An empty answer is the process's own message "", and the loop stores it as
// NoAnswer (an empty assistant message is not a message): the next call, which
// carries the nudge, must still extend what the process saw.
func TestLiveGoesOnAfterAnEmptyAnswerTheLoopNudged(t *testing.T) {
	exe, rec := liveFake(t)
	b := liveBrain(t, exe)
	req := []Message{{Role: User, Text: "EMPTY request"}}
	if r := ask(t, b, live(req)); r.Text != "" {
		t.Fatalf("reply = %q, want an empty answer", r.Text)
	}
	nudge := append(slices.Clone(req), Message{Role: Assistant, Text: NoAnswer(""), Repair: true}, Message{Role: User, Text: "nudge", Repair: true})
	if r := ask(t, b, live(nudge)); r.Replayed || r.Fresh != 1 {
		t.Errorf("the nudge call: Replayed=%v Fresh=%d, want the process kept", r.Replayed, r.Fresh)
	}
	if n := len(recorded(t, rec, "starts")); n != 1 {
		t.Errorf("%d processes started, want 1", n)
	}
}
