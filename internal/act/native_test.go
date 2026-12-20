package act

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/bmaltais/omabrain/internal/brain"
)

// nativeBrain is a fake native brain: it returns its replies in order, calling
// OnTool for each call of a reply as the CLI would, and counts Release.
type nativeBrain struct {
	replies  []brain.Reply
	seen     []brain.Request
	released int
	failWith error // returned with the last reply's calls after they ran: a failed or cancelled ask
}

func (b *nativeBrain) Native() bool { return true }

func (b *nativeBrain) Release(string) { b.released++ }

func (b *nativeBrain) Ask(_ context.Context, req brain.Request) (brain.Reply, error) {
	b.seen = append(b.seen, req)
	n := len(b.seen) - 1
	if n >= len(b.replies) {
		return brain.Reply{}, errors.New("the script ran out")
	}
	r := b.replies[n]
	r.Format, r.Model = brain.FormatNative, "fake-native"
	if req.OnTool != nil {
		for _, c := range r.Tools {
			pending := c
			pending.Status, pending.Output = "pending", ""
			req.OnTool(pending)
			req.OnTool(c)
		}
	}
	if b.failWith != nil && n == len(b.replies)-1 {
		return brain.Reply{Tools: r.Tools}, b.failWith // as AgentCLI returns the calls that ran with its error
	}
	return r, nil
}

func call(kind, title, input, output string, paths ...string) brain.ToolCall {
	return brain.ToolCall{ID: title, Kind: kind, Title: title, Input: input, Output: output, Paths: paths, Status: "completed"}
}

func nativeLoop(t *testing.T, b Brain) (*Loop, string) {
	t.Helper()
	loop, root := newLoop(t, b)
	loop.Chooser = &Fixed{Name: "copilot-native", Brain: b, Model: "gpt-6-luna"}
	return loop, root
}

func TestANativeRoundIsItsWordsAndItsCalls(t *testing.T) {
	b := &nativeBrain{replies: []brain.Reply{{
		Text: "hello.txt holds hi.",
		Tools: []brain.ToolCall{
			call("edit", "apply_patch", "*** Begin Patch", "Added 1 file(s)", "hello.txt"),
			call("execute", "cat hello.txt", "cat hello.txt", "hi"),
			call("read", "Viewing hello.txt", "", "hi\n", "hello.txt"),
			call("other", "Save memory note", "{}", "ok"),
		},
		TokensIn: 60000, Context: 15000, Window: 272000, CostUSD: 0.01,
	}}}
	loop, root := nativeLoop(t, b)
	loop.Changes = true
	var streamed []string
	loop.OnTool = func(r Result) {
		if r.Ended() {
			streamed = append(streamed, r.Line())
		}
	}
	task := &Task{}
	loop.Task = task
	loop.NativeSystem = "NATIVE SYSTEM"
	turn, err := loop.Run(context.Background(), "make hello.txt")
	if err != nil {
		t.Fatal(err)
	}
	if turn.Stop != StopDone || len(turn.Rounds) != 1 {
		t.Fatalf("stop %v, rounds %d", turn.Stop, len(turn.Rounds))
	}
	round := turn.Rounds[0]
	wantLines := []string{"edit hello.txt: ok", "run cat hello.txt: exit 0", "read hello.txt: 1 line", "tool Save memory note: ok"}
	var lines []string
	for _, res := range round.Results {
		lines = append(lines, res.Line())
	}
	if strings.Join(lines, "|") != strings.Join(wantLines, "|") || strings.Join(streamed, "|") != strings.Join(wantLines, "|") {
		t.Errorf("results %q, streamed %q", lines, streamed)
	}
	if round.Answer.Say != "hello.txt holds hi." || round.Answer.More || round.ContextIn != 15000 || round.Window != brain.DefaultWindow || round.Format != brain.FormatNative {
		t.Errorf("round = %+v", round)
	}
	// The request: the native system text, the working folder, and a hook for the calls.
	req := b.seen[0]
	if req.System != "NATIVE SYSTEM" || req.Dir != root || req.OnTool == nil {
		t.Errorf("request = system %q, dir %q, hook %v", req.System, req.Dir, req.OnTool != nil)
	}
	// The calls are the turn's evidence, and the round's print leaves them to OnTool.
	ev := turn.Evidence()
	if len(ev.Commands) != 1 || ev.Commands[0].Line != "cat hello.txt" || ev.Commands[0].Exit != 0 || ev.FilesChanged != 1 || !ev.Answered {
		t.Errorf("evidence = %+v", ev)
	}
	if got := round.Text(); got != "hello.txt holds hi." {
		t.Errorf("the round's print = %q, want its words only", got)
	}
	if !strings.Contains(task.text(), "edit hello.txt: ok") || !strings.Contains(task.text(), "run cat hello.txt: exit 0") {
		t.Errorf("the task record lacks the calls:\n%s", task.text())
	}
	if loop.system() == "NATIVE SYSTEM" || loop.systemFor(b) != "NATIVE SYSTEM" {
		t.Error("only a native brain gets the native text")
	}
	if (&Loop{}).systemFor(b) != NativeBase || strings.Contains(NativeBase, "JSON") {
		t.Error("the native base is plain words, with no JSON protocol")
	}
}

func TestSubagentActionReturnsChildSummaryAndEvidence(t *testing.T) {
	b := &scripted{replies: []string{
		`{"say":"Delegating.","actions":[{"kind":"subagent","description":"inspect parser","prompt":"trace parser errors"}],"more":true}`,
		`{"say":"The parser rejects unknown action fields."}`,
		`{"say":"The parser rejects unknown action fields."}`, // after the child's summary, if the first came before it
	}}
	loop, _ := newLoop(t, b)
	var request brain.SubagentRequest
	loop.OnSubagent = func(_ context.Context, got brain.SubagentRequest) brain.SubagentResult {
		request = got
		return brain.SubagentResult{
			Brain: "local", Model: "qwen", Summary: "Found the unknown-field check.",
			ChangedPaths: []string{"/work/parser.go"},
			Commands:     []brain.SubagentCommand{{Line: "go test ./internal/act", Exit: 0}},
		}
	}
	turn, err := loop.Run(context.Background(), "explain the parser")
	if err != nil {
		t.Fatal(err)
	}
	if request.Description != "inspect parser" || request.Prompt != "trace parser errors" {
		t.Errorf("request = %+v", request)
	}
	var res Result
	for _, r := range turn.Rounds {
		for _, x := range r.Results {
			if x.Subagent != nil {
				res = x
			}
		}
	}
	if !res.OK() || res.Subagent == nil || !strings.Contains(res.Feed(), "Found the unknown-field check.") {
		t.Errorf("result = %+v, feed %q", res, res.Feed())
	}
	ev := turn.Evidence()
	if ev.FilesChanged != 1 || len(ev.Commands) != 1 || ev.Commands[0].Line != "go test ./internal/act" || ev.Commands[0].Exit != 0 {
		t.Errorf("parent evidence = %+v", ev)
	}
}

func TestNativeSubagentContinuationCarriesTheRoutedSummary(t *testing.T) {
	call := brain.ToolCall{
		Kind: "other", Title: "spawn_subagent", Status: "failed", Denied: "routed by omabrain",
		Subagent: &brain.RoutedSubagent{Result: &brain.SubagentResult{
			Brain: "local", Summary: "The child completed the review.", BackgroundRequested: true,
		}},
	}
	text := nativeText([]Result{ResultOf(call, "/work")})
	for _, want := range []string{"routed by omabrain", "background", "ran it inline", "The child completed the review."} {
		if !strings.Contains(text, want) {
			t.Errorf("continuation %q does not contain %q", text, want)
		}
	}
	if strings.Contains(text, "A call that was refused is not to be tried again") {
		t.Errorf("a successful routed child was presented as an unusable refusal: %q", text)
	}
}

func TestAnUnfinishedNativeRoundContinuesAndRefusedCallsAreToldNotToBeRetried(t *testing.T) {
	denied := call("edit", "apply_patch", "*** Add File: /etc/x", "", "/etc/x")
	denied.Status, denied.Denied = "failed", "outside the working folder: /etc/x"
	b := &nativeBrain{replies: []brain.Reply{
		{Text: "I will write /etc/x.", Tools: []brain.ToolCall{call("read", "Viewing a", "", "a", "a"), denied}, Unfinished: true},
		{Text: "Did the rest."},
	}}
	loop, _ := nativeLoop(t, b)
	turn, err := loop.Run(context.Background(), "do it")
	if err != nil || len(turn.Rounds) != 2 || turn.Stop != StopDone {
		t.Fatalf("turn %+v, err %v", turn, err)
	}
	second := b.seen[1].Messages
	if len(second) != 3 || second[1].Role != brain.Assistant || second[1].Text != "I will write /etc/x." {
		t.Fatalf("second request = %+v", second)
	}
	for _, want := range []string{"1. read a: 1 line", "2. edit /etc/x: failed: refused: outside the working folder: /etc/x", "refused is not to be tried again", "Continue the work"} {
		if !strings.Contains(second[2].Text, want) {
			t.Errorf("the message after the round lacks %q:\n%s", want, second[2].Text)
		}
	}
	if res := turn.Rounds[0].Results[1]; res.OK() || res.Output != "" {
		t.Errorf("a refused call is a failed result: %+v", res)
	}
	// An empty reply of calls (no words) is kept as a message that cannot be empty.
	b2 := &nativeBrain{replies: []brain.Reply{{Tools: []brain.ToolCall{denied}, Unfinished: true}, {Text: "ok"}}}
	loop2, _ := nativeLoop(t, b2)
	if _, err := loop2.Run(context.Background(), "do it"); err != nil || b2.seen[1].Messages[1].Text != brain.NoAnswer("") {
		t.Errorf("err %v, messages %+v", err, b2.seen[1].Messages)
	}
}

func TestABuildTurnThatEndsWithNoFileChangedIsNudgedOnceInPlainWords(t *testing.T) {
	b := &nativeBrain{replies: []brain.Reply{
		{Text: "Looks fine.", Tools: []brain.ToolCall{call("read", "Viewing a", "", "a", "a")}},
		{Text: "Now changed.", Tools: []brain.ToolCall{call("edit", "apply_patch", "p", "ok", "a")}},
	}}
	loop, _ := nativeLoop(t, b)
	loop.Changes = true
	turn, err := loop.Run(context.Background(), "fix a")
	if err != nil || len(turn.Rounds) != 1 {
		t.Fatalf("turn %+v, err %v", turn, err)
	}
	nudge := b.seen[1].Messages
	if last := nudge[len(nudge)-1]; !last.Repair || last.Text != idleNudgeNative {
		t.Errorf("nudge = %+v", last)
	}
	// Both calls are the round's: the read before the nudge and the edit after.
	if got := len(turn.Rounds[0].Results); got != 2 {
		t.Errorf("results = %d, want the calls of both asks", got)
	}
	// A call that changed a file is no reason to nudge.
	b = &nativeBrain{replies: []brain.Reply{{Text: "Done.", Tools: []brain.ToolCall{call("edit", "apply_patch", "p", "ok", "a")}}}}
	loop, _ = nativeLoop(t, b)
	loop.Changes = true
	if _, err := loop.Run(context.Background(), "fix a"); err != nil || len(b.seen) != 1 {
		t.Errorf("err %v, asks %d", err, len(b.seen))
	}
}

func TestANativeBrainWhoseContextFillsIsHandedOffToANewProcess(t *testing.T) {
	round := func(context int) brain.Reply {
		return brain.Reply{Text: "going", Unfinished: true, Context: context, Window: 20000,
			Tools: []brain.ToolCall{call("execute", "go build", "go build"+string(rune('a'+context%7)), "")}}
	}
	// 84% of the window: the process goes on. 90%: it is ended, and the next ask replays the record.
	b := &nativeBrain{replies: []brain.Reply{round(16800), round(18000), {Text: "done"}}}
	loop, _ := nativeLoop(t, b)
	var notes []string
	loop.OnNotice = func(s string) { notes = append(notes, s) }
	turn, err := loop.Run(context.Background(), "build")
	if err != nil || len(turn.Rounds) != 3 {
		t.Fatalf("turn %+v, err %v", turn, err)
	}
	// Released once for the handoff, once at the end of the turn.
	if b.released != 2 {
		t.Errorf("released %d times, want the handoff and the end of the turn", b.released)
	}
	handoffs := 0
	for _, n := range notes {
		if strings.Contains(n, "restarts with the record") {
			handoffs++
		}
	}
	if handoffs != 1 {
		t.Errorf("notices = %q, want one handoff", notes)
	}
	// What the new process is told is the record: the request, each round's words and its calls, one line each.
	if len(b.seen[2].Messages) != 5 || !strings.Contains(b.seen[2].Messages[4].Text, "1. run go build") {
		t.Errorf("third request = %+v", b.seen[2].Messages)
	}
}

func TestANativeBrainThatSpinsIsStoppedByTheRepeatGuard(t *testing.T) {
	same := brain.Reply{Text: "again", Unfinished: true, Tools: []brain.ToolCall{call("execute", "go test", "go test ./...", "")}}
	same.Tools[0].ID = "a"
	b := &nativeBrain{replies: []brain.Reply{same, same, same, same}}
	loop, _ := nativeLoop(t, b)
	_, err := loop.Run(context.Background(), "x")
	if !errors.Is(err, ErrLoop) {
		t.Errorf("err = %v, want the repeat guard", err)
	}
}

func TestANativeBrainIsNotUsedInAConfinedTurn(t *testing.T) {
	b := &nativeBrain{replies: []brain.Reply{{Text: "done"}}}
	loop, root := nativeLoop(t, b)
	loop.Tools = FS{Root: root, Confine: &Confine{}}
	var notes []string
	loop.OnNotice = func(s string) { notes = append(notes, s) }
	_, err := loop.Run(context.Background(), "x")
	if !errors.Is(err, ErrNativeConfined) || len(b.seen) != 0 {
		t.Errorf("err = %v, asks %d: its tools would run outside what --root holds", err, len(b.seen))
	}
}

func TestResultOfACall(t *testing.T) {
	failed := call("execute", "make", "make", "boom")
	failed.Exit = 2
	notDone := call("read", "Viewing a", "", "", "a")
	notDone.Status = "in_progress"
	rejected := call("edit", "apply_patch", "p", "The user rejected this tool call.", "/etc/x")
	rejected.Status, rejected.Denied = "failed", "outside the working folder: /etc/x"
	crashed := call("fetch", "Fetching x", "", "no route to host")
	crashed.Status = "failed"
	for _, c := range []struct {
		name         string
		call         brain.ToolCall
		line, detail string
		ok, ended    bool
	}{
		{"a command that exits 2", failed, "run make: exit 2", "boom", true, true},
		{"a read inside the folder", call("read", "Viewing", "", "a\nb\n", "/repo/sub/a.go"), "read sub/a.go: 2 lines", "", true, true},
		{"a call that has not ended", notDone, "read a: failed: did not finish", "", false, false},
		{"a call omabrain refused", rejected, "edit /etc/x: failed: refused: outside the working folder: /etc/x", "", false, true},
		{"a fetch that failed", crashed, "fetch Fetching x: failed: failed: no route to host", "", false, true},
		{"a command that is not run (a sub-agent)", call("other", "Count files", "{}", "1"), "tool Count files: ok", "", true, true},
	} {
		res := ResultOf(c.call, "/repo")
		if res.Line() != c.line || res.Detail(8) != c.detail || res.OK() != c.ok || res.Ended() != c.ended || !res.Streamed() {
			t.Errorf("%s: line %q, detail %q, ok %v, ended %v", c.name, res.Line(), res.Detail(8), res.OK(), res.Ended())
		}
	}
	if res := ResultOf(call("edit", "p", "", "ok", "sub/a.go"), "/repo"); res.Abs != "/repo/sub/a.go" {
		t.Errorf("abs = %q", res.Abs)
	}
}

func TestTheCallsOfAFailedNativeAskAreTheRoundsAndTheNextBrainIsToldOfThem(t *testing.T) {
	edit := call("edit", "apply_patch", "p", "ok", "a.txt")
	native := &nativeBrain{replies: []brain.Reply{{Tools: []brain.ToolCall{edit}}}, failWith: &brain.DownError{Brain: "copilot-native", Reason: "no output for 10m0s"}}
	next := &scripted{replies: []string{`{"say":"carried on"}`}}
	c := &chain{picks: []Pick{named("copilot-native", native), named("claude", next)}}
	loop := newChainLoop(t, c)
	loop.Changes = true
	task := &Task{}
	loop.Task = task
	turn, err := loop.Run(context.Background(), "edit a")
	if err != nil || len(turn.Rounds) != 1 || turn.Stop != StopDone {
		t.Fatalf("turn %+v, err %v", turn, err)
	}
	if res := turn.Rounds[0].Results; len(res) != 1 || res[0].Line() != "edit a.txt: ok" {
		t.Errorf("results = %+v: the edit ran, and is the round's", res)
	}
	if ev := turn.Evidence(); ev.FilesChanged != 1 {
		t.Errorf("evidence = %+v", ev)
	}
	sent := next.seen[0].Messages
	if last := sent[len(sent)-1]; !strings.Contains(last.Text, "1. edit a.txt: ok") || !strings.Contains(last.Text, "do not repeat them") || !last.Repair {
		t.Errorf("the fallback brain was told: %+v", sent)
	}
	if !strings.Contains(task.text(), "edit a.txt: ok") {
		t.Errorf("the task record lacks the edit:\n%s", task.text())
	}
	// A build turn whose only edit ran in the failed ask is not idle: no nudge.
	if len(next.seen) != 1 {
		t.Errorf("the fallback brain was asked %d times", len(next.seen))
	}
}

func TestTheCallsOfACancelledNativeAskStayInTheTurnAndTheRecord(t *testing.T) {
	edit := call("edit", "apply_patch", "p", "ok", "a.txt")
	b := &nativeBrain{replies: []brain.Reply{{Tools: []brain.ToolCall{edit}}}, failWith: context.Canceled}
	loop, _ := nativeLoop(t, b)
	task := &Task{}
	loop.Task = task
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	turn, err := loop.Run(ctx, "edit a")
	if !errors.Is(err, context.Canceled) || len(turn.Rounds) != 1 || len(turn.Rounds[0].Results) != 1 {
		t.Fatalf("turn %+v, err %v", turn, err)
	}
	if got := task.text(); !strings.Contains(got, "edit a.txt: ok") || !strings.Contains(got, "ended early") {
		t.Errorf("the task record = %s", got)
	}
	if turn.Evidence().FilesChanged != 1 {
		t.Errorf("evidence = %+v", turn.Evidence())
	}
}

func TestANativeRefusalGetsAPlainWordsNudge(t *testing.T) {
	b := &nativeBrain{replies: []brain.Reply{{Text: "I cannot help with that.", Refused: true}, {Text: "Done."}}}
	loop, _ := nativeLoop(t, b)
	if _, err := loop.Run(context.Background(), "x"); err != nil {
		t.Fatal(err)
	}
	sent := b.seen[1].Messages
	last := sent[len(sent)-1]
	if last.Text != nudgeNative || strings.Contains(last.Text, "JSON") {
		t.Errorf("nudge = %q", last.Text)
	}
}

func TestFilesChangedCountsAFileOnceWhateverWayItIsNamed(t *testing.T) {
	dir := "/work/repo"
	native := func(path string) Result {
		c := call("edit", "apply_patch", "p", "ok", path)
		return ResultOf(c, dir)
	}
	tools := FS{Root: dir}
	jsonEdit := Result{Action: Edit{Path: "a.txt"}, Abs: tools.Abs("a.txt")}
	turn := Turn{Rounds: []Round{
		{Results: []Result{jsonEdit, native("a.txt"), native("/work/repo/a.txt"), native("./sub/../b.txt")}},
	}}
	if got := turn.Evidence().FilesChanged; got != 2 {
		t.Errorf("FilesChanged = %d, want a.txt and b.txt", got)
	}
}

func TestTheLoopTellsTheBrainOfItsAgentDefinitions(t *testing.T) {
	b := &nativeBrain{replies: []brain.Reply{{Text: "done"}}}
	loop, _ := nativeLoop(t, b)
	loop.Agents = []brain.AgentDef{{Name: "runner", Description: "Runs commands.", Prompt: "Run it."}}
	if _, err := loop.Run(context.Background(), "do it"); err != nil {
		t.Fatal(err)
	}
	if got := b.seen[0].Agents; len(got) != 1 || got[0].Name != "runner" {
		t.Errorf("the request carried agents %+v", got)
	}
}
