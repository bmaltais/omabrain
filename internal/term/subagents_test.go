package term

import (
	"fmt"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"

	"github.com/bmaltais/omabrain/internal/act"
	"github.com/bmaltais/omabrain/internal/brain"
	"github.com/bmaltais/omabrain/internal/look"
)

// start feeds the start of a child to the model, as the turn's goroutine would.
func (r *rig) start(id int, name, desc string, cancel func()) {
	if r.m.started.IsZero() {
		r.m.started = r.now
	}
	r.update(childStartMsg{ev: act.ChildEvent{Kind: act.ChildStart, ID: id, Name: name, Desc: desc, Cancel: cancel}, turn: r.m.turnNo})
}

func TestAChildOpensItsViewAndEscGoesBack(t *testing.T) {
	r := newRig(t, &fakeBrain{replies: helloReplies})
	r.m.cols, r.m.rowsHigh = 100, 30
	r.m.running = true // the children's views are the live area of a running turn
	r.start(1, "reviewer", "review the diff", nil)
	view := r.m.View().Content
	for _, want := range []string{"‹ back", "reviewer", "choosing a brain", "esc back"} {
		if !strings.Contains(view, want) {
			t.Fatalf("the child's view lacks %q:\n%s", want, view)
		}
	}
	r.update(childMsg{ev: act.ChildEvent{Kind: act.ChildPick, ID: 1, Pick: act.Pick{Name: "claude", Model: "haiku"}}})
	r.update(childMsg{ev: act.ChildEvent{Kind: act.ChildRound, ID: 1, Round: act.Round{Brain: "claude", Model: "haiku",
		Answer: act.Answer{Say: "The diff is clean."}, Raw: `{"say":"The diff is clean."}`}}})
	view = r.m.View().Content
	if !strings.Contains(view, "claude haiku") || !strings.Contains(view, "The diff is clean.") {
		t.Errorf("the child's round is not shown:\n%s", view)
	}
	r.update(childMsg{ev: act.ChildEvent{Kind: act.ChildDone, ID: 1, Result: &brain.SubagentResult{Summary: "done"}}})
	if r.m.childRunning() != 0 {
		t.Error("the child still runs")
	}
	// Esc goes back to the list, where the child's row is.
	r.run(r.press(tea.KeyEscape, 0))
	list := r.m.View().Content
	for _, want := range []string{"subagents", "1 reviewer", "↑↓ move"} {
		if !strings.Contains(list, want) {
			t.Errorf("the list lacks %q:\n%s", want, list)
		}
	}
	// Esc again gives the keys back to the prompt. The list stays until the turn ends,
	// and Esc once more stops the turn, so the list no longer claims those keys.
	r.run(r.press(tea.KeyEscape, 0))
	if r.m.childView != nil {
		t.Errorf("the children's views stay: %+v", r.m.childView)
	}
	idle := r.m.View().Content
	if strings.Contains(idle, "↑↓ move") || !strings.Contains(idle, "esc to stop") {
		t.Errorf("the list still owns the keys:\n%s", idle)
	}
}

func TestAChildListRowTakesTheClick(t *testing.T) {
	r := newRig(t, &fakeBrain{replies: helloReplies})
	r.m.cols, r.m.rowsHigh = 100, 30
	r.m.running = true
	r.start(1, "writer", "write a note", nil)
	r.start(2, "scout", "find the file", nil)
	r.run(r.press(tea.KeyEscape, 0)) // the list of the two children
	if !strings.Contains(r.m.View().Content, "subagents · 2 running · ") {
		t.Fatalf("the list is not shown:\n%s", r.m.View().Content)
	}
	// clickTop is the title. The next row is the first child; the title is not.
	r.update(clickMsg{x: 5, y: r.m.clickTop + 1})
	if r.m.childView.open != 1 {
		t.Errorf("the click did not open the first child: %+v\nrows:\n%s", r.m.childView, strings.Join(r.m.clickRows, "\n"))
	}
	if got := r.m.childClickAt(r.m.clickRows, r.m.clickTop); got != 0 {
		t.Errorf("the title row named child %d", got)
	}
}

func TestRightClickOpensTheSubagentMenu(t *testing.T) {
	r := newRig(t, &fakeBrain{replies: helloReplies})
	r.m.cols, r.m.rowsHigh = 100, 30
	r.m.running = true
	r.start(1, "writer", "write a note", nil)
	_ = r.m.View()
	r.update(clickMsg{x: 2, y: r.m.clickTop, button: tea.MouseRight})
	if !r.m.childView.menu {
		t.Fatal("the right click did not open the menu")
	}
	view := r.m.View().Content
	for _, want := range []string{"stop this subagent", "whole transcript", "back to the list"} {
		if !strings.Contains(view, want) {
			t.Errorf("the menu lacks %q:\n%s", want, view)
		}
	}
	y := -1
	for i, row := range r.m.clickRows {
		if strings.Contains(row, "back to the list") {
			y = r.m.clickTop + i
		}
	}
	if y < 0 {
		t.Fatal("no menu row")
	}
	r.update(clickMsg{x: 2, y: y})
	if r.m.childView == nil || r.m.childView.open != 0 || r.m.childView.menu {
		t.Errorf("back did not return to the list: %+v", r.m.childView)
	}
}

func TestViewRowFollowsTheCursor(t *testing.T) {
	// The cursor is on view row 3 and the terminal reports it on screen row 20,
	// so the view starts at screen row 17. A click on screen row 19 is view row 2.
	if got := viewRow(19, 20, 3); got != 2 {
		t.Fatalf("view row = %d, want 2", got)
	}
}

func TestCtrlSStopsOneChild(t *testing.T) {
	r := newRig(t, &fakeBrain{replies: helloReplies})
	r.m.cols, r.m.rowsHigh = 100, 30
	r.m.running = true
	var stopped int
	r.start(1, "writer", "write a note", func() { stopped++ })
	r.run(r.press('s', tea.ModCtrl))
	if stopped != 1 {
		t.Errorf("the child was stopped %d times", stopped)
	}
	r.update(childMsg{ev: act.ChildEvent{Kind: act.ChildDone, ID: 1, Result: &brain.SubagentResult{Error: "write: interrupted"}}})
	if r.m.child(1).state() != look.ChildStopped {
		t.Errorf("a child that was stopped reads as %v", r.m.child(1).state())
	}
}

func TestAFinishedNativeCallStaysInTheChildView(t *testing.T) {
	r := newRig(t, &fakeBrain{replies: helloReplies})
	r.m.cols, r.m.rowsHigh = 100, 30
	r.m.running = true
	r.start(1, "writer", "write a note", nil)
	call := brain.ToolCall{ID: "1", Kind: "execute", Input: "go test ./internal/term", Output: "ok", Status: "completed"}
	res := act.ResultOf(call, r.dir)
	r.update(childMsg{ev: act.ChildEvent{Kind: act.ChildTool, ID: 1, Tool: res}, turn: r.m.turnNo})
	r.update(childMsg{ev: act.ChildEvent{Kind: act.ChildRound, ID: 1, Round: act.Round{
		Answer: act.Answer{Say: "tests passed"}, Results: []act.Result{res}, Format: brain.FormatNative,
	}}, turn: r.m.turnNo})
	view := r.m.View().Content
	if !strings.Contains(view, "go test ./internal/term") || !strings.Contains(view, "tests passed") {
		t.Errorf("the finished call left the view:\n%s", view)
	}
}

func TestAPendingRunDoesNotReadAsSuccess(t *testing.T) {
	r := newRig(t, &fakeBrain{replies: helloReplies})
	r.m.cols, r.m.rowsHigh = 100, 30
	r.m.running = true
	r.start(1, "writer", "write a note", nil)
	r.update(childMsg{ev: act.ChildEvent{Kind: act.ChildPick, ID: 1, Pick: act.Pick{Name: "claude", Model: "haiku"}}, turn: r.m.turnNo})
	r.update(childMsg{ev: act.ChildEvent{Kind: act.ChildAction, ID: 1, Action: act.Run{Cmd: "go test ./..."}}, turn: r.m.turnNo})
	view := r.m.View().Content
	if !strings.Contains(view, "go test ./...") || !strings.Contains(view, "running") || strings.Contains(view, "exit 0") {
		t.Errorf("a running command reads as finished:\n%s", view)
	}
}

func TestAChildCommandShowsItsTail(t *testing.T) {
	r := newRig(t, &fakeBrain{replies: helloReplies})
	r.m.cols, r.m.rowsHigh = 100, 30
	r.m.running = true
	r.m.runTail = &runTail{}
	r.m.runTail.append([]byte("stale\n"))
	r.start(1, "writer", "write a note", nil)
	r.update(childMsg{ev: act.ChildEvent{Kind: act.ChildPick, ID: 1, Pick: act.Pick{Name: "claude", Model: "haiku"}}, turn: r.m.turnNo})
	r.update(childMsg{ev: act.ChildEvent{Kind: act.ChildAction, ID: 1, Action: act.Run{Cmd: "go test ./..."}}, turn: r.m.turnNo})
	if strings.Contains(r.m.View().Content, "stale") {
		t.Fatal("the previous command's output stayed")
	}
	r.m.runTail.append([]byte("building\nFAIL internal/term\n"))
	view := r.m.View().Content
	if !strings.Contains(view, "building") || !strings.Contains(view, "FAIL internal/term") {
		t.Errorf("the running command's output is hidden:\n%s", view)
	}
}

func TestTheSlashMenuFitsBesideAChild(t *testing.T) {
	for _, high := range []int{8, 10, 14, 24} {
		r := menuRig(t, high)
		r.m.running = true
		r.start(1, "writer", "write a note", nil)
		for i := 0; i < 40; i++ {
			r.update(childMsg{ev: act.ChildEvent{Kind: act.ChildRound, ID: 1, Round: act.Round{
				Answer: act.Answer{Say: fmt.Sprintf("line %d of the child transcript, long enough to fill the live area", i)},
			}}, turn: r.m.turnNo})
		}
		r.m.ta.SetValue("/")
		view := r.m.View().Content
		if n := strings.Count(view, "\n") + 1; n > high {
			t.Errorf("height %d: view is %d rows:\n%s", high, n, view)
		}
		if high >= 24 {
			items, open := r.m.menuItems()
			if !open || len(items) == 0 || !strings.Contains(view, items[0].name) || !strings.Contains(view, "‹ back") {
				t.Errorf("the menu or the header is missing:\n%s", view)
			}
		}
		// The right-click menu and the slash menu share the same screen.
		_ = r.m.View()
		r.update(clickMsg{x: 2, y: r.m.clickTop, button: tea.MouseRight})
		view = r.m.View().Content
		if n := strings.Count(view, "\n") + 1; n > high {
			t.Errorf("height %d with the menu open: view is %d rows:\n%s", high, n, view)
		}
		// Esc back to the list, still with "/" typed.
		r.run(r.press(tea.KeyEscape, 0))
		r.run(r.press(tea.KeyEscape, 0))
		view = r.m.View().Content
		if n := strings.Count(view, "\n") + 1; n > high {
			t.Errorf("height %d on the list: view is %d rows:\n%s", high, n, view)
		}
	}
}

func TestTheChildrenAreGoneWithTheNextTurn(t *testing.T) {
	r := newRig(t, &fakeBrain{replies: helloReplies})
	r.m.cols, r.m.rowsHigh = 100, 30
	r.m.running = true
	r.m.cancel = func() {}
	r.start(1, "writer", "write a note", nil)
	if len(r.m.children) != 1 {
		t.Fatalf("the child is missing: %+v", r.m.children)
	}
	r.update(turnDoneMsg{})
	if len(r.m.children) != 0 || r.m.childView != nil {
		t.Errorf("the children stay after the turn: %+v", r.m.children)
	}
}

// endTurn runs a turn that had children to its end, as the turn's goroutine does.
func (r *rig) endTurn() {
	r.m.cancel = func() {}
	r.update(turnDoneMsg{})
}

// afterTurnWithKids makes a rig whose last turn ran two subagents and has ended.
func afterTurnWithKids(t *testing.T) *rig {
	r := newRig(t, &fakeBrain{replies: helloReplies})
	r.m.cols, r.m.rowsHigh = 100, 30
	r.m.running = true
	r.start(1, "writer", "write a note", nil)
	r.start(2, "scout", "find the file", nil)
	r.update(childMsg{ev: act.ChildEvent{Kind: act.ChildPick, ID: 1, Pick: act.Pick{Name: "claude", Model: "haiku"}}, turn: r.m.turnNo})
	r.update(childMsg{ev: act.ChildEvent{Kind: act.ChildRound, ID: 1, Round: act.Round{Brain: "claude", Model: "haiku",
		Answer: act.Answer{Say: "The note is written."}, Raw: `{"say":"The note is written."}`}}, turn: r.m.turnNo})
	r.update(childMsg{ev: act.ChildEvent{Kind: act.ChildDone, ID: 1, Result: &brain.SubagentResult{Summary: "note done"}}, turn: r.m.turnNo})
	// Child 2 is still marked running when the turn ends.
	r.endTurn()
	return r
}

func TestAgentsReopensTheLastTurnsChildren(t *testing.T) {
	r := afterTurnWithKids(t)
	if r.m.childView != nil || len(r.m.children) != 0 {
		t.Fatalf("the list stays on screen after the turn: %+v", r.m.childView)
	}
	if r.m.View().MouseMode == tea.MouseModeCellMotion {
		t.Error("the mouse is captured with no list on screen")
	}
	r.run(r.enter("/agents"))
	view := r.m.View()
	for _, want := range []string{"subagents · 0 running", "1 writer", "2 scout", "↑↓ move", "enter open"} {
		if !strings.Contains(view.Content, want) {
			t.Errorf("the reopened list lacks %q:\n%s", want, view.Content)
		}
	}
	if view.MouseMode != tea.MouseModeCellMotion {
		t.Error("the list is up and the mouse is not captured")
	}
	if r.m.child(2).running || r.m.child(2).state() != look.ChildStopped {
		t.Errorf("a child left running by the turn reads as %v", r.m.child(2).state())
	}
	// Down and Enter open the second; its view has the menu, and Ctrl+S is a no-op.
	r.run(r.press(tea.KeyDown, 0))
	r.run(r.press(tea.KeyEnter, 0))
	if r.m.childView.open != 2 {
		t.Fatalf("enter opened child %d, want 2", r.m.childView.open)
	}
	before := r.m.child(2).stopping
	r.run(r.press('s', tea.ModCtrl))
	if r.m.child(2).stopping != before || r.m.menuEntries(r.m.child(2))[0].key == "ctrl+s" {
		t.Error("a finished subagent offers a stop")
	}
	r.run(r.press(tea.KeyEscape, 0))
	// A click on the first row opens it, with its round.
	_ = r.m.View()
	r.update(clickMsg{x: 5, y: r.m.clickTop + 1})
	if r.m.childView.open != 1 {
		t.Fatalf("the click did not open the first child: %+v", r.m.childView)
	}
	if view := r.m.View().Content; !strings.Contains(view, "The note is written.") || !strings.Contains(view, "claude haiku") {
		t.Errorf("the finished child's round is not shown:\n%s", view)
	}
	// Ctrl+O pages the child's rounds.
	if cmd, handled := r.m.childKey(r.m.child(1), tea.KeyPressMsg{Code: 'o', Mod: tea.ModCtrl}); !handled || cmd == nil {
		t.Error("ctrl+o does not open the transcript of the finished child")
	}
}

func TestEscLeavesTheReopenedListAndReleasesTheMouse(t *testing.T) {
	r := afterTurnWithKids(t)
	r.run(r.enter("/agents"))
	r.run(r.press(tea.KeyEscape, 0)) // the list, back to the prompt
	if len(r.m.children) != 0 || r.m.childView != nil {
		t.Errorf("the list stays after Esc: %+v", r.m.childView)
	}
	view := r.m.View()
	if view.MouseMode == tea.MouseModeCellMotion || strings.Contains(view.Content, "↑↓ move") {
		t.Errorf("the list or the mouse capture stays:\n%s", view.Content)
	}
	// The children are kept for the next /agents.
	r.run(r.enter("/agents"))
	if len(r.m.children) != 2 {
		t.Errorf("/agents again found %d children", len(r.m.children))
	}
	// A click on a row of a finished child, then Esc twice.
	r.run(r.press(tea.KeyEnter, 0))
	r.run(r.press(tea.KeyEscape, 0))
	r.run(r.press(tea.KeyEscape, 0))
	if r.m.View().MouseMode == tea.MouseModeCellMotion {
		t.Error("the mouse is still captured")
	}
}

func TestAgentsWithNoneSaysSo(t *testing.T) {
	r := newRig(t, &fakeBrain{replies: helloReplies})
	r.run(r.enter("/agents"))
	if !strings.Contains(r.text(), noAgents) {
		t.Errorf("the empty case is not told:\n%s", r.text())
	}
	if len(r.m.children) != 0 || r.m.childView != nil {
		t.Errorf("a list opened with no children: %+v", r.m.childView)
	}
	out, err := Output(r.m.cfg, "agents", "")
	if err != nil || out != noAgents {
		t.Errorf("-p /agents = %q, %v", out, err)
	}
}

func TestAgentsKeepsTheLastTurnThatRanAnyUntilTheNextReplacesIt(t *testing.T) {
	r := afterTurnWithKids(t)
	// A turn with no children leaves the earlier ones available.
	r.m.running, r.m.turnNo = true, r.m.turnNo+1
	r.m.children, r.m.childView = map[int]*child{}, nil
	r.endTurn()
	r.run(r.enter("/agents"))
	if len(r.m.children) != 2 {
		t.Fatalf("a turn with no child dropped the earlier children: %d", len(r.m.children))
	}
	r.run(r.press(tea.KeyEscape, 0))
	// The next turn that runs one replaces them.
	r.m.running, r.m.turnNo = true, r.m.turnNo+1
	r.m.children, r.m.childView = map[int]*child{}, nil
	r.start(1, "reviewer", "review the diff", nil)
	r.endTurn()
	r.run(r.enter("/agents"))
	view := r.m.View().Content
	if len(r.m.children) != 1 || !strings.Contains(view, "1 reviewer") || strings.Contains(view, "writer") {
		t.Errorf("the next turn's children did not replace the last:\n%s", view)
	}
}

func TestAgentsWhileATurnRunsFocusesTheLiveList(t *testing.T) {
	r := newRig(t, &fakeBrain{replies: helloReplies})
	r.m.cols, r.m.rowsHigh = 100, 30
	r.m.running = true
	r.start(1, "writer", "write a note", nil)
	r.run(r.press(tea.KeyEscape, 0)) // the prompt has the keys again
	if !r.m.openAgents() || r.m.childView == nil || r.m.childView.open != 0 {
		t.Errorf("/agents did not bring the live list back: %+v", r.m.childView)
	}
	// A late message of a turn that ended does not start a list on an idle prompt.
	r.m.running = false
	r.m.children, r.m.childView = nil, nil
	r.update(childStartMsg{ev: act.ChildEvent{Kind: act.ChildStart, ID: 9}, turn: r.m.turnNo})
	if len(r.m.children) != 0 {
		t.Error("a late child start made a list")
	}
}
