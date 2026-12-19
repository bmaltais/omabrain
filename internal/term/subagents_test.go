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
