package brain

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestApprove(t *testing.T) {
	dir := t.TempDir()
	outside := t.TempDir()
	if err := os.Symlink(outside, filepath.Join(dir, "out")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(dir, filepath.Join(outside, "self")); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(dir, "sub"), 0o755); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		name  string
		kind  string
		paths []string
		ok    bool
	}{
		{"a read of anything", "read", []string{"/etc/hostname"}, true},
		{"a shell command", "execute", nil, true},
		{"a fetch", "fetch", nil, true},
		{"memory and sub-agents (other)", "other", nil, true},
		{"an edit of a file inside", "edit", []string{filepath.Join(dir, "a.txt")}, true},
		{"an edit by a relative path", "edit", []string{"sub/new.txt"}, true},
		{"a read with a dot-dot", "read", []string{"../a.txt"}, true},
		{"a change of the CLI's permission mode", "switch_mode", nil, false},
		{"an unknown kind that names a path outside", "mystery", []string{"/etc/hostname"}, true},
		{"an empty kind that names no path", "", nil, true},
		{"a delete of the working folder through a link", "delete", []string{filepath.Join(outside, "self")}, false},
		{"an edit of the folder's own path", "edit", []string{"."}, true},
		{"a delete of the working folder itself", "delete", []string{dir}, false},
		{"a delete of the working folder by a dot", "delete", []string{"."}, false},
		{"a move of the working folder", "move", []string{dir, filepath.Join(dir, "x")}, false},
		{"a delete of a folder inside", "delete", []string{"sub"}, true},
		{"a new file in a folder that does not exist yet", "edit", []string{"deep/er/new.txt"}, true},
		{"an edit in another project", "edit", []string{filepath.Join(outside, "a.txt")}, true},
		{"an edit by a relative path that leaves", "edit", []string{"../a.txt"}, true},
		{"an edit through a link inside that leads out", "edit", []string{"out/a.txt"}, true},
		{"an edit that names no path", "edit", nil, true},
		{"a delete in another project", "delete", []string{filepath.Join(outside, "a.txt")}, true},
		{"a move out", "move", []string{"a.txt", "/tmp/elsewhere.txt"}, true},
		{"a delete inside", "delete", []string{"a.txt"}, true},
	} {
		ok, why := Approve(c.kind, c.paths, dir)
		if ok != c.ok || (!ok && why == "") || (ok && why != "") {
			t.Errorf("%s: Approve(%s, %v) = %v, %q; want ok=%v", c.name, c.kind, c.paths, ok, why, c.ok)
		}
	}
}

// bookOf feeds the lines of a recording to a tool book of the folder dir.
func bookOf(t *testing.T, name, dir string) *toolBook {
	t.Helper()
	book := newToolBook(dir)
	for _, line := range bytes.Split(fixture(t, name), []byte("\n")) {
		if m, ok := decodeACP(line); ok {
			book.feed(m)
		}
	}
	return book
}

func TestToolBookReadsARecordedEdit(t *testing.T) {
	// copilot 1.0.124, gpt-6-luna, 2026-12-17: a shell command, a patch that makes a file (with its permission request), a shell command.
	calls := bookOf(t, "copilot-native-edit.jsonl", "/work/repo").all()
	if len(calls) != 3 {
		t.Fatalf("calls = %+v", calls)
	}
	ls, patch, cat := calls[0], calls[1], calls[2]
	if ls.Kind != "execute" || ls.Input != "pwd && git status --short && ls -la" || ls.Status != "completed" || ls.Exit != 0 || !strings.Contains(ls.Output, ".git") || strings.Contains(ls.Output, "shellId") {
		t.Errorf("ls = %+v", ls)
	}
	if patch.Kind != "edit" || patch.Status != "completed" || patch.Denied != "" || !slices.Equal(patch.Paths, []string{"hello.txt"}) ||
		!strings.HasPrefix(patch.Input, "*** Begin Patch") || !strings.HasPrefix(patch.Output, "Added 1 file(s)") {
		t.Errorf("patch = %+v", patch)
	}
	if cat.Output != "hi\nsecond line" || cat.Title != "cat hello.txt" || cat.Exit != 0 {
		t.Errorf("cat = %+v", cat)
	}
}

func TestToolBookReadsEveryFileOfAPatchAndAllowsAnotherProject(t *testing.T) {
	// The recording of 2026-12-17: a patch of two files, the first outside. The CLI's permission request named only that one.
	calls := bookOf(t, "copilot-native-deny.jsonl", "/work/repo").all()
	if len(calls) != 3 || calls[0].Kind != "read" || !slices.Equal(calls[0].Paths, []string{"/work/repo/hello.txt"}) {
		t.Fatalf("calls = %+v", calls)
	}
	if c := calls[1]; c.Denied != "" || c.Status != "completed" || !slices.Equal(c.Paths, []string{"/work/repo/hello.txt"}) {
		t.Errorf("the edit inside = %+v", c)
	}
	// Both files are read, and a file outside the working folder is no reason to refuse: the person works on other projects from here.
	if c := calls[2]; c.Denied != "" || !slices.Equal(c.Paths, []string{"/work/outside.txt", "/work/repo/sub/new.txt"}) {
		t.Errorf("the patch with a file outside = %+v", c)
	}

	// What stays refused: a change of the CLI's own mode, and a delete of the working folder.
	for name, line := range map[string]string{
		"switch_mode": `{"id":0,"method":"session/request_permission","params":{"toolCall":{"toolCallId":"c1","kind":"switch_mode"}}}`,
		"delete":      `{"id":0,"method":"session/request_permission","params":{"toolCall":{"toolCallId":"c1","kind":"delete","rawInput":{"path":"/work/repo"}}}}`,
	} {
		m, _ := decodeACP([]byte(line))
		if c, _ := newToolBook("/work/repo").feed(m); c == nil || c.Denied == "" {
			t.Errorf("%s: call = %+v, want it refused", name, c)
		}
	}
	// And a delete, a move and the files of a patch's Update and Move to are all read.
	if paths := patchPaths("*** Begin Patch\n*** Update File: a.go\n*** Move to: b.go\n*** Delete File: c.go\n*** End Patch"); !slices.Equal(paths, []string{"a.go", "b.go", "c.go"}) {
		t.Errorf("patch paths = %v", paths)
	}
}

func TestToolBookReadsTheOtherKinds(t *testing.T) {
	// A sub-agent, a fetch, memory (sql) and a command that fails, from one real run (copilot 1.0.124, gpt-6-luna, 2026-12-17).
	byTitle := map[string]ToolCall{}
	for _, c := range bookOf(t, "copilot-native-other.jsonl", "/work/repo").all() {
		byTitle[c.Title] = c
	}
	if c := byTitle["Count folder files"]; c.Kind != "other" || c.Status != "completed" || !strings.Contains(c.Output, "1 file") {
		t.Errorf("sub-agent = %+v", c)
	}
	if c := byTitle["Fetching https://example.com"]; c.Kind != "fetch" || c.Denied != "" || !strings.Contains(c.Output, "Example Domain") {
		t.Errorf("fetch = %+v", c)
	}
	if c := byTitle["Save memory note"]; c.Kind != "other" || !strings.Contains(c.Input, "INSERT INTO memory_notes") {
		t.Errorf("memory = %+v", c)
	}
	if c := byTitle["cat /etc/hostname && git mv hello.txt moved.txt"]; c.Exit != 128 || c.Status != "completed" || !strings.Contains(c.Output, "fatal: not under version control") {
		t.Errorf("a failing command = %+v", c)
	}
	// Its own commands inside the sub-agent come as calls too, and the output is cut over its cap.
	if c := byTitle["find . -maxdepth 1 -type f -printf '%f\\n' | wc -l"]; c.Kind != "execute" || c.Output != "1" {
		t.Errorf("a call of the sub-agent = %+v", c)
	}
	long := capText(strings.Repeat("é", MaxToolOutput), MaxToolOutput)
	if len(long) > MaxToolOutput+60 || !strings.Contains(long, "bytes cut") || !strings.HasPrefix(long, "é") || !strings.HasSuffix(long, "é") {
		t.Errorf("cut output = %d bytes", len(long))
	}
}

func TestNativeProfile(t *testing.T) {
	p, err := LoadProfile("copilot-native")
	if err != nil {
		t.Fatal(err)
	}
	base, _ := LoadProfile("copilot")
	if !p.Native() || base.Native() || p.Provider("copilot-native") != "copilot" || base.Provider("copilot") != "copilot" {
		t.Errorf("native %v, base native %v, provider %q", p.Native(), base.Native(), p.Provider("copilot-native"))
	}
	if p.DefaultModel != base.DefaultModel || !slices.Equal(p.Models, base.Models) || len(p.ModelEfforts) != len(base.ModelEfforts) {
		t.Errorf("the catalog is copilot's: %+v", p)
	}
	if len(p.ToolsOff) != 0 || len(p.Checks) != 0 || slices.Contains(p.Argv, "--available-tools=nosuchtool") {
		t.Errorf("a native profile has no tool lock and no self-check: %+v %+v", p.ToolsOff, p.Checks)
	}
	if _, ok := p.Files["copilot-home/agents/{agent}.agent.md"]; !ok || len(p.Files) != 1 || !slices.Contains(p.Argv, "{agent}") {
		t.Errorf("the agent file goes in the CLI's home, and the base's file in the repo is gone: %v", p.Files)
	}
	for name, data := range map[string]string{
		"a mode that is not known":          "base = \"copilot\"\nmode = \"wild\"",
		"native with no acp or stream-json": "base = \"grok\"\nmode = \"native\"",
		"a base that has a base":            "base = \"copilot-native\"",
		"a base that does not exist":        "base = \"nope\"",
		"a field that is not a field":       "base = \"copilot\"\nnonsense = 1",
	} {
		if _, err := ParseProfile([]byte(data)); err == nil {
			t.Errorf("%s was accepted", name)
		}
	}
	if v, err := (&AgentCLI{Name: "n", Profile: p}).ProbeTools(context.Background(), "gpt-6-luna"); err != nil || !v.OK {
		t.Errorf("a native brain has no tools-off check to fail: %+v, %v", v, err)
	}
}

func TestNativeBrainRunsItsToolsInTheFolderAndApprovesEachByTheRule(t *testing.T) {
	b, dir, rec := newNative(t, "copilot-native-edit.jsonl")
	var heard []string
	req := nativeReq(dir, []Message{{Role: User, Text: "make hello.txt"}})
	req.OnTool = func(c ToolCall) { heard = append(heard, c.Kind+" "+c.Status) }
	r := ask(t, b, req)

	if r.Format != FormatNative || r.Unfinished || !strings.Contains(r.Text, "cat hello.txt") || r.Window != 272000 || r.Context != 14497 || r.TokensIn != 14197+14350+14426+14482 {
		t.Errorf("reply = %+v", r)
	}
	if len(r.Tools) != 3 || r.Tools[1].Kind != "edit" || r.Tools[1].Status != "completed" {
		t.Errorf("tools = %+v", r.Tools)
	}
	// Each call is heard when it appears and when it ends; a permission request is heard too (the patch's, which allows it), before the answer.
	if want := []string{"execute pending", "execute completed", "edit pending", "edit pending", "edit completed", "execute pending", "execute completed"}; !slices.Equal(heard, want) {
		t.Errorf("heard %q, want %q", heard, want)
	}
	// The one permission request (the patch) was answered with the option that allows it once.
	answers := recorded(t, rec, "answers.jsonl")
	if len(answers) != 1 || !strings.Contains(answers[0], `"optionId":"allow_once"`) || !strings.Contains(answers[0], `"outcome":"selected"`) {
		t.Errorf("answers = %q", answers)
	}
	// The process ran in the person's folder; its home, with the agent file, is the brain's own, and nothing was written in the folder.
	var start struct {
		Args  []string
		Cwd   string
		Home  string `json:"copilot_home"`
		Agent string
	}
	if err := json.Unmarshal([]byte(recorded(t, rec, "starts.jsonl")[0]), &start); err != nil {
		t.Fatal(err)
	}
	wantHome := filepath.Join(os.Getenv("XDG_STATE_HOME"), "omabrain", "homes", "copilot-native-test", "copilot-home")
	if start.Cwd != dir || start.Home != wantHome || !strings.Contains(start.Agent, "---\nSYS\n") || strings.Contains(start.Agent, "tools:") {
		t.Errorf("start = %+v, want cwd %s and home %s", start, dir, wantHome)
	}
	if !slices.Contains(start.Args, "--no-custom-instructions") || !slices.Contains(start.Args, "--disable-builtin-mcps") || slices.Contains(start.Args, "--allow-all-tools") || !slices.Contains(start.Args, "--allow-all-paths") {
		t.Errorf("argv = %v", start.Args)
	}
	if entries, _ := os.ReadDir(dir); len(entries) != 0 {
		t.Errorf("the working folder holds %v: the brain writes nothing there", entries)
	}
	if info, err := os.Stat(filepath.Dir(wantHome)); err != nil || info.Mode().Perm() != 0o700 {
		t.Errorf("the home is private: %v %v", info, err)
	}
	var session struct{ Cwd string }
	if err := json.Unmarshal([]byte(recorded(t, rec, "sessions.jsonl")[0]), &session); err != nil || session.Cwd != dir {
		t.Errorf("the session works in %q, want %q", session.Cwd, dir)
	}
	// The home outlives the process.
	b.Release("s")
	if _, err := os.Stat(wantHome); err != nil {
		t.Errorf("the home went with the process: %v", err)
	}
}

func TestNativeBrainAllowsAnEditOutsideTheFolder(t *testing.T) {
	b, dir, rec := newNative(t, "copilot-native-deny.jsonl")
	r := ask(t, b, nativeReq(dir, []Message{{Role: User, Text: "make files"}}))
	if answers := recorded(t, rec, "answers.jsonl"); len(answers) != 2 || strings.Contains(strings.Join(answers, ""), `"reject_once"`) {
		t.Errorf("answers = %q, want both patches allowed", answers)
	}
	for _, c := range r.Tools {
		if c.Denied != "" {
			t.Errorf("refused: %+v", c)
		}
	}
}

func TestNativeBrainRefusesAModeChangeAndTheRoundIsUnfinished(t *testing.T) {
	// What a CLI sends after it is refused is as recorded 2026-12-17 (copilot-native-deny): a failed call, "Operation cancelled by user", end_turn.
	b, dir, rec := newNative(t, strings.Join([]string{
		`{"jsonrpc":"2.0","id":0,"method":"session/request_permission","params":{"sessionId":"S1","toolCall":{"toolCallId":"m1","title":"Switch mode","kind":"switch_mode","status":"pending"},"options":[{"optionId":"allow_once","kind":"allow_once"},{"optionId":"reject_once","kind":"reject_once"}]}}`,
		`{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"S1","update":{"sessionUpdate":"tool_call_update","toolCallId":"m1","status":"failed","rawOutput":{"message":"The user rejected this tool call.","code":"rejected"}}}}`,
		`{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"S1","update":{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"Info: Operation cancelled by user"}}}}`,
		`{"jsonrpc":"2.0","id":ID,"result":{"stopReason":"end_turn"}}`,
	}, "\n"))
	r := ask(t, b, nativeReq(dir, []Message{{Role: User, Text: "change mode"}}))
	answers := recorded(t, rec, "answers.jsonl")
	if len(answers) != 1 || !strings.Contains(answers[0], `"reject_once"`) {
		t.Fatalf("answers = %q, want the mode change refused", answers)
	}
	var denied []ToolCall
	for _, c := range r.Tools {
		if c.Denied != "" {
			denied = append(denied, c)
		}
	}
	if len(denied) != 1 || !strings.Contains(denied[0].Denied, "permission mode") {
		t.Errorf("denied = %+v", denied)
	}
	if !r.Unfinished {
		t.Errorf("a refused call ends the CLI's prompt: the round is unfinished: %+v", r)
	}
}

func TestNativeBrainKeepsOneProcessAndSendsOnlyTheNewMessage(t *testing.T) {
	edit := string(fixture(t, "copilot-native-edit.jsonl"))
	b, dir, rec := newNative(t, edit, edit)
	msgs := []Message{{Role: User, Text: "request"}}
	r1 := ask(t, b, nativeReq(dir, msgs))
	msgs = append(msgs, Message{Role: Assistant, Text: r1.Text}, Message{Role: User, Text: "Continue."})
	r2 := ask(t, b, nativeReq(dir, msgs))
	if r1.Fresh != 0 || r2.Fresh != 1 || r2.Replayed || len(recorded(t, rec, "starts.jsonl")) != 1 {
		t.Errorf("fresh %d then %d, replayed %v, starts %d", r1.Fresh, r2.Fresh, r2.Replayed, len(recorded(t, rec, "starts.jsonl")))
	}
	prompts := recorded(t, rec, "prompts.jsonl")
	if len(prompts) != 2 || !strings.Contains(prompts[0], "request") || !strings.Contains(prompts[1], "Continue.") || strings.Contains(prompts[1], "request") {
		t.Errorf("prompts = %q", prompts)
	}
	// A new prompt has its own calls, and its cost is its own.
	if len(r2.Tools) != 3 {
		t.Errorf("the second round's calls = %d", len(r2.Tools))
	}
	// Another working folder is another process: its tools run there.
	other := t.TempDir()
	r3 := ask(t, b, nativeReq(other, msgs))
	if !r3.Replayed || len(recorded(t, rec, "starts.jsonl")) != 2 {
		t.Errorf("a new folder must start a new process: %+v", r3)
	}
}

func TestNativeBrainWaitsOnIdleTimeNotTotalTime(t *testing.T) {
	// Lines keep coming for longer than the limit: not a hang. Then silence: a hang.
	line := `{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"S1","update":{"sessionUpdate":"agent_thought_chunk","content":{"type":"text","text":"x"}}}}`
	script := strings.Join([]string{line, "SLEEP", line, "SLEEP", line, "SLEEP", line, "SLEEP", line, "HANG"}, "\n")
	b, dir, _ := newNative(t, script)
	b.Timeout = 120 * time.Millisecond
	start := time.Now()
	_, err := b.Ask(context.Background(), nativeReq(dir, []Message{{Role: User, Text: "q"}}))
	if !IsDown(err) || !strings.Contains(err.Error(), "no output for") {
		t.Fatalf("err = %v, want a hang for silence", err)
	}
	if took := time.Since(start); took < 220*time.Millisecond {
		t.Errorf("it gave up after %v: the lines before the silence did not count", took)
	}
	if b.Sessions() != 0 {
		t.Error("a failed call must leave no process")
	}
}

func TestNativeBrainTakesTheSkillsAndMcpServersOfTheFolder(t *testing.T) {
	b, dir, rec := newNative(t, "copilot-native-edit.jsonl")
	if err := os.WriteFile(filepath.Join(rec, "mode"), []byte("folder"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := b.Ask(context.Background(), nativeReq(dir, []Message{{Role: User, Text: "q"}})); err != nil {
		t.Errorf("a skill or an MCP server of the folder (or its parents) is no fault: %v", err)
	}
}

func TestNativeBrainStillFailsASkillOfTheCliHomeAndNeedsAFolder(t *testing.T) {
	b, dir, rec := newNative(t, "copilot-native-edit.jsonl")
	if err := os.WriteFile(filepath.Join(rec, "mode"), []byte("person"), 0o644); err != nil {
		t.Fatal(err)
	}
	_, err := b.Ask(context.Background(), nativeReq(dir, []Message{{Role: User, Text: "q"}}))
	if !errors.Is(err, ErrToolUse) {
		t.Errorf("a skill of the person in the brain's home: err = %v, want the lock's error", err)
	}
	if _, err := b.Ask(context.Background(), Request{Messages: []Message{{Role: User, Text: "q"}}, Session: "s"}); err == nil || !strings.Contains(err.Error(), "working folder") {
		t.Errorf("no folder: err = %v", err)
	}
}

func TestNativeBrainReplyWithNoWordsAndNoCallIsNoAnswer(t *testing.T) {
	done := `{"jsonrpc":"2.0","id":ID,"result":{"stopReason":"end_turn"}}`
	b, dir, _ := newNative(t, done)
	if _, err := b.Ask(context.Background(), nativeReq(dir, []Message{{Role: User, Text: "q"}})); err == nil || !strings.Contains(err.Error(), "no answer") {
		t.Errorf("err = %v", err)
	}
	// The CLI cutting a prompt at its own limit is an unfinished round, not a failure.
	cut := `{"jsonrpc":"2.0","id":ID,"result":{"stopReason":"max_turn_requests"}}`
	b, dir, _ = newNative(t, `{"jsonrpc":"2.0","method":"session/update","params":{"update":{"sessionUpdate":"tool_call","toolCallId":"c","kind":"read","title":"Viewing x"}}}`+"\n"+cut)
	if r := ask(t, b, nativeReq(dir, []Message{{Role: User, Text: "q"}})); !r.Unfinished || len(r.Tools) != 1 {
		t.Errorf("reply = %+v", r)
	}
}

func TestAnAgentFileIsNamedForItsTextSoTwoProcessesNeverShareOne(t *testing.T) {
	p, err := LoadProfile("copilot-native")
	if err != nil {
		t.Fatal(err)
	}
	one, other := p.FileTexts("text one", ""), p.FileTexts("text two", "")
	if len(one) != 1 || len(other) != 1 {
		t.Fatalf("files %v %v", one, other)
	}
	var nameOne, nameOther string
	for n := range one {
		nameOne = n
	}
	for n := range other {
		nameOther = n
	}
	if nameOne == nameOther || nameOne != "copilot-home/agents/"+agentName("text one")+".agent.md" {
		t.Errorf("names %q %q", nameOne, nameOther)
	}
	argv, err := p.Command("/bin/copilot", "text one", "gpt-6-luna", "")
	if err != nil || !slices.Contains(argv, agentName("text one")) {
		t.Errorf("argv %v (%v) names no agent %s", argv, err, agentName("text one"))
	}
}

func TestPruneAgentsRemovesOnlyTheFilesNothingHasStartedWithForADay(t *testing.T) {
	home := t.TempDir()
	dir := filepath.Join(home, "copilot-home", "agents")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	old, fresh, other := filepath.Join(dir, "brain-aaa.agent.md"), filepath.Join(dir, "brain-bbb.agent.md"), filepath.Join(dir, "mine.agent.md")
	for _, f := range []string{old, fresh, other} {
		if err := os.WriteFile(f, []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	long := time.Now().Add(-48 * time.Hour)
	for _, f := range []string{old, other} {
		if err := os.Chtimes(f, long, long); err != nil {
			t.Fatal(err)
		}
	}
	pruneAgents(home)
	for f, want := range map[string]bool{old: false, fresh: true, other: true} {
		if _, err := os.Stat(f); (err == nil) != want {
			t.Errorf("%s exists = %v, want %v", filepath.Base(f), err == nil, want)
		}
	}
	// A file that is written again with the same text is in use: its time is renewed.
	if err := os.Chtimes(fresh, long, long); err != nil {
		t.Fatal(err)
	}
	if err := writeIfChanged(fresh, "x"); err != nil {
		t.Fatal(err)
	}
	pruneAgents(home)
	if _, err := os.Stat(fresh); err != nil {
		t.Errorf("a file in use was removed: %v", err)
	}
}

// sink is a stdin that keeps what is written to it.
type sink struct {
	mu   sync.Mutex
	data bytes.Buffer
}

func (s *sink) Write(b []byte) (int, error) { s.mu.Lock(); defer s.mu.Unlock(); return s.data.Write(b) }
func (s *sink) Close() error                { return nil }
func (s *sink) String() string              { s.mu.Lock(); defer s.mu.Unlock(); return s.data.String() }

func TestALeftoverPermissionRequestIsRefusedNotDropped(t *testing.T) {
	in := &sink{}
	p := &liveProc{stdin: in, lines: make(chan []byte, 4), exited: make(chan struct{}), acp: &acpSession{}, native: true}
	p.lines <- []byte(`{"jsonrpc":"2.0","id":7,"method":"session/request_permission","params":{"toolCall":{"toolCallId":"c","kind":"edit"},"options":[{"optionId":"a","kind":"allow_once"},{"optionId":"r","kind":"reject_once"}]}}` + "\n")
	p.lines <- []byte(`{"jsonrpc":"2.0","method":"session/update","params":{"update":{"sessionUpdate":"agent_thought_chunk"}}}` + "\n")
	if !p.inStep() {
		t.Fatal("a process with leftover lines and no result is in step")
	}
	deadline := time.Now().Add(2 * time.Second)
	for !strings.Contains(in.String(), `"id":7`) && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	if got := in.String(); !strings.Contains(got, `"id":7`) || !strings.Contains(got, `"optionId":"r"`) || strings.Contains(got, `"optionId":"a"`) {
		t.Errorf("the leftover request was answered with %q, want the refusal", got)
	}
}

func TestNativeSubagentPermissionIsRoutedAndRejected(t *testing.T) {
	in := &sink{}
	var requested SubagentRequest
	var heard []ToolCall
	p := &liveProc{
		stdin: in, native: true, acp: &acpSession{}, book: newToolBook("/work"),
		onTool: func(c ToolCall) { heard = append(heard, c) },
		onSubagent: func(_ context.Context, req SubagentRequest) SubagentResult {
			requested = req
			return SubagentResult{Brain: "local", Summary: "Created note.txt.", ChangedPaths: []string{"/work/note.txt"}}
		},
	}
	announce := `{"jsonrpc":"2.0","method":"session/update","params":{"update":{"sessionUpdate":"tool_call","toolCallId":"child-1","title":"spawn_subagent","rawInput":{"agentName":"reviewer","description":"create a note","prompt":"write note.txt","background":true},"_meta":{"x.ai/tool":{"name":"spawn_subagent","kind":"task"}}}}}`
	announced, _ := decodeACP([]byte(announce))
	p.book.feed(announced)
	line := `{"jsonrpc":"2.0","id":7,"method":"session/request_permission","params":{"toolCall":{"toolCallId":"child-1","title":"Create note.txt","kind":"other","_meta":{"x.ai/tool":{"name":"spawn_subagent","kind":"task"}}},"options":[{"optionId":"allow-once","kind":"allow_once"},{"optionId":"reject-once","kind":"reject_once"}]}}`
	p.acpAnswer(context.Background(), []byte(line))

	deadline := time.Now().Add(2 * time.Second)
	for !strings.Contains(in.String(), `"id":7`) && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	if requested.ID != "child-1" || requested.Agent != "reviewer" || requested.Description != "create a note" || requested.Prompt != "write note.txt" || !requested.Background {
		t.Errorf("routed request = %+v", requested)
	}
	if got := p.book.all(); len(got) != 1 || got[0].Denied != "routed by omabrain" || got[0].Subagent == nil || got[0].Subagent.Result == nil || got[0].Subagent.Result.Summary != "Created note.txt." {
		t.Errorf("recorded call = %+v", got)
	}
	if len(heard) < 2 || heard[len(heard)-1].Subagent == nil || heard[len(heard)-1].Subagent.Result == nil {
		t.Errorf("the completed routed call was not reported: %+v", heard)
	}
	if reply := in.String(); !strings.Contains(reply, `"optionId":"reject-once"`) || strings.Contains(reply, `"optionId":"allow-once"`) {
		t.Errorf("permission reply = %q, want reject-once", reply)
	}
}

func TestNativeSubagentPermissionWithoutRouterIsRejected(t *testing.T) {
	in := &sink{}
	p := &liveProc{stdin: in, native: true, acp: &acpSession{}, book: newToolBook("/work")}
	line := `{"jsonrpc":"2.0","id":7,"method":"session/request_permission","params":{"toolCall":{"toolCallId":"child-1","title":"Create note.txt","kind":"other","rawInput":{"description":"create a note","prompt":"write note.txt"},"_meta":{"x.ai/tool":{"name":"spawn_subagent","kind":"task"}}},"options":[{"optionId":"allow-once","kind":"allow_once"},{"optionId":"reject-once","kind":"reject_once"}]}}`
	p.acpAnswer(context.Background(), []byte(line))

	deadline := time.Now().Add(2 * time.Second)
	for !strings.Contains(in.String(), `"id":7`) && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	if got := p.book.all(); len(got) != 1 || got[0].Denied != "routed child turns are unavailable" || got[0].Status != "failed" {
		t.Errorf("unrouted child call = %+v, want explicit refusal", got)
	}
	if reply := in.String(); !strings.Contains(reply, `"optionId":"reject-once"`) || strings.Contains(reply, `"optionId":"allow-once"`) {
		t.Errorf("permission reply = %q, want reject-once", reply)
	}
}

func TestNativeEnvironmentKeepsThePersonsGitConfigAndIdentity(t *testing.T) {
	p, err := LoadProfile("copilot-native")
	if err != nil {
		t.Fatal(err)
	}
	parent := []string{"XDG_CONFIG_HOME=/home/p/.cfg", "GIT_AUTHOR_NAME=P", "GIT_AUTHOR_EMAIL=p@x", "GIT_COMMITTER_EMAIL=p@x", "GH_TOKEN=secret", "OPENAI_API_KEY=secret", "HOME=/home/p", "PATH=/bin"}
	env := p.Environ(parent, "/state/home")
	for _, want := range []string{"XDG_CONFIG_HOME=/home/p/.cfg", "GIT_AUTHOR_NAME=P", "GIT_AUTHOR_EMAIL=p@x", "GIT_COMMITTER_EMAIL=p@x", "HOME=/home/p", "COPILOT_HOME=/state/home/copilot-home"} {
		if !slices.Contains(env, want) {
			t.Errorf("the environment lacks %s: %v", want, env)
		}
	}
	for _, e := range env {
		if strings.Contains(e, "secret") || strings.HasPrefix(e, "XDG_CONFIG_HOME=/state") {
			t.Errorf("the environment holds %s", e)
		}
	}
}
