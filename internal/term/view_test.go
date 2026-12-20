package term

import (
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/bmaltais/omabrain/internal/act"
	"github.com/bmaltais/omabrain/internal/brain"
	"github.com/bmaltais/omabrain/internal/look"
)

var update = flag.Bool("update", false, "rewrite the goldens")

// The input in its box with the status line under it, for each mark and for a
// line that takes two rows.
func TestTheFramedInput(t *testing.T) {
	var b strings.Builder
	for _, cols := range []int{30, 60, 100} {
		for _, st := range []struct {
			name  string
			style look.Style
		}{{"colour", look.Colour}, {"plain", look.Plain}} {
			r := newRig(t, &fakeBrain{})
			r.m.cfg.Home, r.m.style = r.dir, st.style
			r.update(tea.WindowSizeMsg{Width: cols, Height: 30})
			fmt.Fprintf(&b, "== %d columns, %s ==\n", cols, st.name)
			for _, line := range []string{"", "ls -l", "fix the failing slash test", "/cost"} {
				r.m.ta.SetValue(line)
				b.WriteString(strings.ReplaceAll(r.m.View().Content, "\x1b", `\e`) + "\n")
			}
		}
	}
	path := filepath.Join("..", "..", "testdata", "look", "input.golden")
	if *update {
		if err := os.WriteFile(path, []byte(b.String()), 0o644); err != nil {
			t.Fatal(err)
		}
		return
	}
	want, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if got := b.String(); got != string(want) {
		t.Errorf("input differs (-update rewrites it):\n%s", got)
	}
}

func TestTheViewFitsTheTerminalAndKeepsTheCursor(t *testing.T) {
	for _, cols := range []int{12, 29, 30, 60, 100} {
		r := newRig(t, &fakeBrain{})
		r.update(tea.WindowSizeMsg{Width: cols, Height: 30})
		r.typ(strings.Repeat("ab ", 30) + "zz")
		v := r.m.View()
		rows := strings.Split(ansi.Strip(v.Content), "\n")
		for _, row := range rows {
			if w := lipgloss.Width(row); w > cols {
				t.Errorf("at %d columns a row is %d wide: %q", cols, w, row)
			}
		}
		if c := v.Cursor; c == nil || string([]rune(rows[c.Y])[c.X-1]) != "z" {
			t.Errorf("at %d columns the cursor is not after the last key: %+v\n%s", cols, c, v.Content)
		}
		if boxed := strings.Contains(v.Content, "╭"); boxed != (cols >= look.NarrowCols) {
			t.Errorf("at %d columns boxed = %v", cols, boxed)
		}
	}
}

func TestTheStatusLineFollowsTheLineAndTheTurn(t *testing.T) {
	r := newRig(t, &fakeBrain{})
	r.m.cfg.Home = r.dir
	r.update(tea.WindowSizeMsg{Width: 100, Height: 30})
	rows := func() []string { return strings.Split(ansi.Strip(r.m.View().Content), "\n") }
	status := func(wants ...string) {
		t.Helper()
		got := rows()[len(rows())-1]
		for _, want := range wants {
			if !strings.Contains(got, want) {
				t.Errorf("status %q lacks %q", got, want)
			}
		}
	}
	status("✻ omabrain · ~ · > ready · auto · effort low · ctx - · session $0.0000", "ctrl+r history")
	for line, want := range map[string]string{"ls": "$ shell · auto", "please": "? brain · auto", "/cost ": "/ command · auto", "/claude hi": "/ command · claude", "exit": "$ exit omabrain · auto"} {
		r.m.ta.SetValue(line)
		status(want)
	}
	r.m.ta.Reset()

	r.enter("please go") // started, not run
	status("… running", "esc to stop")
	r.update(pickMsg{act.Pick{Name: "claude", Model: "haiku", Window: 100}})
	r.update(actionMsg{act.Run{Cmd: "go test ./..."}})
	if top := rows()[0]; !strings.Contains(top, "claude haiku · round 1 · Run go test ./... · 0s") {
		t.Errorf("working line %q", top)
	}
	r.update(roundMsg{act.Round{ContextIn: 23, TokensIn: 23, TokensOut: 1500, CostUSD: 0.5}})
	if top := rows()[0]; !strings.Contains(top, "round 2 · 0s · ↓ 1.5k") {
		t.Errorf("working line %q", top)
	}
	status("ctx 23%", "session $0.5000")
	r.typ("more please")
	status("? queue next")
	for line, want := range map[string]string{"/claude hi": "/ queue next · claude", "/cost ": "/ command", "/clear ": "/ busy"} {
		r.m.ta.SetValue(line)
		status(want)
	}
}

func TestRunningCommandShowsAndResetsItsLiveOutput(t *testing.T) {
	r := newRig(t, &fakeBrain{})
	r.update(tea.WindowSizeMsg{Width: 80, Height: 30})
	r.m.running = true
	r.m.started = r.m.cfg.Now()
	r.m.runTail = &runTail{}
	r.m.action = act.Run{Cmd: "go test ./..."}
	r.m.runTail.append([]byte("building\nFAIL internal/example\n"))

	view := ansi.Strip(r.m.View().Content)
	if !strings.Contains(view, "⎿ running") || !strings.Contains(view, "FAIL internal/example") {
		t.Errorf("live command output is missing:\n%s", view)
	}

	// Action-start callbacks clear the tail before they publish the message.
	r.m.runTail.reset()
	r.update(actionMsg{act.Run{Cmd: "go test ./internal/term"}})
	view = ansi.Strip(r.m.View().Content)
	if strings.Contains(view, "FAIL internal/example") {
		t.Errorf("previous command output leaked into the next action:\n%s", view)
	}
}

func TestRunningCommandRecognizesNativeExecute(t *testing.T) {
	if !runningCommand(act.Native{Call: brain.ToolCall{Kind: "execute"}}) {
		t.Error("native execute should show the live command output")
	}
	if runningCommand(act.Native{Call: brain.ToolCall{Kind: "edit"}}) {
		t.Error("native edit should not show the live command output")
	}
}

// The view pads with spaces. A tab in it, to reach the hint at the right edge,
// lands wherever the terminal's stops are.
func TestTheViewHoldsNoTab(t *testing.T) {
	for _, cols := range []int{40, 80, 100, 160} {
		r := newRig(t, &fakeBrain{})
		r.update(tea.WindowSizeMsg{Width: cols, Height: 30})
		check := func(when string) {
			t.Helper()
			if v := r.m.View().Content; strings.Contains(v, "\t") {
				t.Errorf("at %d columns, %s, the view holds a tab:\n%q", cols, when, v)
			}
		}
		check("idle")
		r.enter("please go")
		check("a turn starts")
		r.update(pickMsg{act.Pick{Name: "claude", Model: "haiku", Window: 100}})
		r.update(actionMsg{act.Run{Cmd: "go test ./..."}})
		check("an action runs")
		r.update(roundMsg{act.Round{ContextIn: 23, TokensIn: 23, TokensOut: 1500, CostUSD: 0.0632}})
		check("a round is done")
	}
}

// Bubble Tea writes nothing for an unchanged view, so after a print the view
// must differ, without looking different.
func TestAPrintHasTheViewDrawnAgain(t *testing.T) {
	r := newRig(t, &fakeBrain{})
	before := r.m.View().Content
	r.update(printedMsg{})
	if after := r.m.View().Content; after == before || ansi.Strip(after) != ansi.Strip(before) {
		t.Errorf("before %q, after %q", before, after)
	}
}

func TestEscStopsATurn(t *testing.T) {
	b := &fakeBrain{block: make(chan struct{})}
	r := newRig(t, b)
	cmd := r.enter("think hard")
	done := make(chan tea.Msg, 1)
	go func() { done <- cmd() }()
	<-b.block
	r.press(tea.KeyEscape, 0)
	r.update(<-done)
	if r.m.running || !strings.Contains(r.text(), "⎿ stopped (esc)") {
		t.Errorf("running=%v printed=%q", r.m.running, r.printed)
	}
}

func TestTheBannerIsPrintedOnce(t *testing.T) {
	r := newRig(t, &fakeBrain{})
	r.m.cfg.Version, r.m.cfg.Commit = "v1.0.0", "abc1234"
	r.update(tea.WindowSizeMsg{Width: 60, Height: 20})
	r.update(tea.WindowSizeMsg{Width: 50, Height: 20})
	if len(r.printed) != 1 {
		t.Fatalf("printed %q", r.printed)
	}
	for _, want := range []string{"╭", "✻ omabrain v1.0.0 · abc1234", "claude"} {
		if !strings.Contains(r.printed[0], want) {
			t.Errorf("the banner lacks %q:\n%s", want, r.printed[0])
		}
	}
}

// A line sent before the brains are found comes after the banner.
func TestTheBannerComesBeforeTheFirstLine(t *testing.T) {
	r := newRig(t, &fakeBrain{})
	r.m.sized, r.m.bannerDue = true, true
	r.enter("ls")
	if len(r.printed) != 2 || !strings.Contains(r.printed[0], "✻ omabrain") || !strings.Contains(r.printed[1], "› ") {
		t.Errorf("printed %q", r.printed)
	}
	if r.update(bannerMsg{}); len(r.printed) != 2 {
		t.Errorf("the banner is printed twice: %q", r.printed)
	}
}

// The share of the context is the input of the call that answered, not the sum
// of the round's calls: repairs and a fallback would push it over 100%.
func TestTheContextShareIsTheCallThatAnswered(t *testing.T) {
	r := newRig(t, &fakeBrain{})
	r.m.cfg.Home = r.dir
	r.update(tea.WindowSizeMsg{Width: 100, Height: 30})
	r.update(pickMsg{act.Pick{Name: "claude", Model: "haiku", Window: 100}})
	r.update(roundMsg{act.Round{TokensIn: 500, ContextIn: 23}})
	if v := ansi.Strip(r.m.View().Content); !strings.Contains(v, "ctx 23%") {
		t.Errorf("the status line must show the last call's share:\n%s", v)
	}
}

// The live view stays inside the terminal: a taller one loses its top rows.
func TestTheViewFitsAShortTerminal(t *testing.T) {
	for _, height := range []int{6, 8, 12, 30} {
		r := newRig(t, &fakeBrain{})
		r.update(tea.WindowSizeMsg{Width: 100, Height: height})
		r.m.running = true
		for range 14 {
			r.typ("line")
			r.press(tea.KeyEnter, tea.ModAlt)
		}
		v := r.m.View()
		rows := strings.Count(v.Content, "\n") + 1
		if rows > height {
			t.Errorf("at height %d the view has %d rows", height, rows)
		}
		if v.Cursor == nil || v.Cursor.Y >= rows {
			t.Errorf("at height %d the cursor is outside the view: %+v", height, v.Cursor)
		}
	}
}

// Bubble Tea writes nothing for a view that has not changed, so the view must
// differ after any number of prints, however many came between two frames.
func TestTheViewDiffersAfterEveryNumberOfPrints(t *testing.T) {
	r := newRig(t, &fakeBrain{})
	r.update(tea.WindowSizeMsg{Width: 100, Height: 30})
	seen := map[string]int{}
	for n := range 300 {
		r.m.prints = n
		c := r.m.View().Content
		if p, ok := seen[c]; ok {
			t.Fatalf("the view after %d prints is the one after %d", n, p)
		}
		seen[c] = n
	}
}

// The input grows up to the terminal's height and then scrolls inside. Its
// number of lines is not limited by it: a newline past the height was dropped
// and the lines ran together.
func TestTheLinesPastTheHeightAreKept(t *testing.T) {
	for _, height := range []int{8, 12, 30} {
		r := newRig(t, &fakeBrain{})
		r.update(tea.WindowSizeMsg{Width: 80, Height: height})
		var words []string
		for i := range 15 {
			word := "line " + string(rune('a'+i))
			if i > 0 {
				r.press(tea.KeyEnter, tea.ModAlt)
			}
			r.typ(word)
			words = append(words, word)
			if got, want := r.m.ta.Value(), strings.Join(words, "\n"); got != want {
				t.Fatalf("at height %d, after %d lines the input is %q, want %q", height, i+1, got, want)
			}
			if rows := strings.Split(r.m.View().Content, "\n"); len(rows) > height {
				t.Fatalf("at height %d, after %d lines the view is %d rows", height, i+1, len(rows))
			}
		}
	}
}

// The box shows "›" for every route, so that a typed "?x" does not read "? ?x";
// the status line spells the route out.
func TestTheBoxMarkIsAlwaysTheArrow(t *testing.T) {
	r := newRig(t, &fakeBrain{})
	r.update(tea.WindowSizeMsg{Width: 100, Height: 30})
	for _, line := range []string{"?x", "ls", "/cost", "please", ""} {
		r.m.ta.SetValue(line)
		view := ansi.Strip(r.m.View().Content)
		if !strings.Contains(view, "› "+line) {
			t.Errorf("for %q the view lacks the arrow before the line:\n%s", line, view)
		}
		for _, bad := range []string{"? ?x", "$ ls", "/ /cost", "? please"} {
			if strings.Contains(view, bad) {
				t.Errorf("for %q the view holds %q:\n%s", line, bad, view)
			}
		}
	}
	r.enter("please go")
	if view := ansi.Strip(r.m.View().Content); !strings.Contains(view, "› ") {
		t.Errorf("while a turn runs the box mark is not the arrow:\n%s", view)
	}
}

// Narrowing reflows the full-width border above the cursor before the redraw.
// A second size before that redraw still climbs the frame on screen.
func TestThePromptBoxClimbsWhenTheWindowNarrows(t *testing.T) {
	r := newRig(t, &fakeBrain{})
	r.m.refit = &refit{}
	r.update(tea.WindowSizeMsg{Width: 80, Height: 24})
	r.m.View()
	r.update(tea.WindowSizeMsg{Width: 60, Height: 24})
	if got := r.m.refit.pending(); got != 1 {
		t.Fatalf("climb %d, want 1", got)
	}
	r.m.View()
	r.update(tea.WindowSizeMsg{Width: 30, Height: 24})
	if got := r.m.refit.pending(); got != 2 {
		t.Fatalf("a second size before the redraw climbed %d, want 2", got)
	}
	r.update(tea.WindowSizeMsg{Width: 120, Height: 24})
	if got := r.m.refit.pending(); got != 0 {
		t.Fatalf("a wider window climbed %d", got)
	}
}

func TestAFrameTallerThanTheTerminalIsCutToIt(t *testing.T) {
	rows := []string{"a", "b", "c", "d"}
	got, c := fitRows(rows, &tea.Cursor{X: 2, Y: 1}, 2)
	if len(got) != 2 || got[0] != "b" || c.Y != 0 {
		t.Fatalf("got %v, cursor %+v: want the window to start at the cursor row", got, c)
	}
	got, c = fitRows(rows, &tea.Cursor{Y: 3}, 2)
	if got[0] != "c" || c.Y != 1 {
		t.Fatalf("got %v, cursor %+v: want the last rows", got, c)
	}
	if got, _ := fitRows(rows, nil, 0); len(got) != 4 {
		t.Fatalf("an unknown height must leave the frame alone, got %v", got)
	}
}

func TestNoBoxInATerminalTooShortForIt(t *testing.T) {
	m := &model{cols: 80, rowsHigh: 3}
	if m.boxed() {
		t.Fatal("a 3-row terminal cannot hold the box")
	}
	m.rowsHigh = 24
	if !m.boxed() {
		t.Fatal("a 24-row terminal holds the box")
	}
}
