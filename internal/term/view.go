package term

// What the terminal shows of itself (docs/terminal-look.md, "The frame" and
// "The live area"): the banner at the start, and under the scrollback the line
// of a running turn, the input in its box and the status line.

import (
	"cmp"
	"context"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/bmaltais/omabrain/internal/act"
	"github.com/bmaltais/omabrain/internal/layer"
	"github.com/bmaltais/omabrain/internal/look"
)

// bannerWait is how long the banner waits for the first discovery, so that it
// can name the brains. A line sent before then prints it at once.
const bannerWait = 5 * time.Second

type bannerMsg struct{}

// firstSize prints the banner, at once or when the brains are found.
func (m *model) firstSize() tea.Cmd {
	set, parent := m.cfg.Brains, m.cfg.Ctx
	if set.Ready() {
		return m.greet()
	}
	m.bannerDue = true
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(parent, bannerWait)
		defer cancel()
		_ = set.Wait(ctx) // the banner says when they are not all found
		return bannerMsg{}
	}
}

// greet prints the banner, then the problems found at the start.
func (m *model) greet() tea.Cmd {
	m.bannerDue = false
	lines := look.Banner(look.Start{Version: m.cfg.Version, Commit: m.cfg.Commit, Dir: m.homePath(),
		Brains: m.cfg.Brains.Brains(), Looking: !m.cfg.Brains.Ready()}, m.cols, m.style)
	if len(m.startup) > 0 {
		lines = append(lines, look.Notice(look.Warn, "omabrain: "+strings.Join(m.startup, "\nomabrain: "), m.cols, m.style)...)
		m.startup = nil
	}
	if m.resumeNote != "" {
		lines = append(lines, look.Side(look.Text(m.resumeNote, max(m.cols-2, 1), false, m.style), m.style)...)
		m.resumeNote = ""
	}
	return m.block(lines)
}

// minBoxRows is the rows a boxed prompt needs: the two borders, one input row,
// the status line, and one spare.
const minBoxRows = 5

// boxed reports whether the input has its box: a narrow or a short terminal
// has none. A frame taller than the terminal scrolls into history at every
// redraw and leaves a copy of its top rows each time (a pane dragged to a row
// or two, then grown back).
func (m *model) boxed() bool {
	return m.cols >= look.NarrowCols && (m.rowsHigh <= 0 || m.rowsHigh >= minBoxRows)
}

// inner is the width of the input: the terminal's, less the sides of the box.
func (m *model) inner() int {
	if m.boxed() {
		return m.cols - 4
	}
	return m.cols
}

// maxLiveRows is the most rows of arriving text the live area shows.
const maxLiveRows = 8

// working is the line of the turn that runs.
func (m *model) working() look.Working {
	elapsed := m.cfg.Now().Sub(m.started)
	frames := []rune(spinFrames)
	w := look.Working{Spin: string(frames[int(elapsed/spinStep)%len(frames)]), Round: m.rounds + 1,
		Action: m.action, Elapsed: elapsed, TokensOut: m.turnOut}
	if m.brain.Name != "" {
		w.Brain, w.Model, w.Why = m.brain.Name, cmp.Or(m.curMod, orDefault(m.brain.Model)), m.brain.Why
	}
	if m.childView != nil && len(m.children) > 0 {
		w.Stop = look.ChildHint(m.childOpen() != nil)
	}
	return w
}

// statusNow is what the line under the input tells now.
func (m *model) statusNow() look.Status {
	s := look.Status{Dir: m.shortDir(), Enter: m.enterDoes(), Brain: m.brainField(), Effort: orDefault(m.cfg.Effort),
		TokensIn: m.ctxIn, Window: m.ctxWindow, Cost: m.cost, Hint: "ctrl+r history"}
	s.Thinking = m.thinking
	if m.running {
		s.Effort, s.Hint = orDefault(cmp.Or(m.brain.Effort, m.turnEffort)), "esc to stop"
		if m.childView != nil && len(m.children) > 0 {
			s.Hint = look.ChildHint(m.childOpen() != nil)
		}
		s.Cost += m.spent
	}
	if !m.running && m.childView != nil && len(m.children) > 0 {
		s.Hint = look.ChildHint(m.childOpen() != nil) // /agents reopened the list
	}
	switch {
	case m.picking != nil || m.resuming != nil:
		s.Dir = "" // the keys of the picker need the room
	case m.menuHinting():
		s.Dir = "" // so are the keys of the menu
	case m.searching:
		s.Hint = "esc to leave"
	case m.offer != "" && !m.running:
		s.Hint = "esc drops the offer"
	}
	return s
}

// enterDoes is what Enter will do with the line, its mark spelled out.
func (m *model) enterDoes() string {
	if m.searching {
		return "take the match"
	}
	if m.picking != nil {
		return "↑↓ move · enter pin · esc cancel"
	}
	if m.resuming != nil {
		return "↑↓ move · enter resume · esc cancel"
	}
	if m.menuHinting() {
		return menuHint
	}
	line := m.ta.Value()
	if line == "" && m.offer != "" {
		line = "? " + m.offer
	}
	mark := m.mark(line)
	switch {
	case strings.TrimSpace(line) == "exit":
		return mark + " exit omabrain"
	case strings.TrimSpace(line) == "" && m.running:
		if len(m.queue) > 0 {
			return fmt.Sprintf("running · %d queued", len(m.queue))
		}
		return mark + " running"
	case strings.TrimSpace(line) == "":
		return mark + " ready"
	case mark == "$":
		return "$ shell"
	case m.running && m.queueable(line):
		if len(m.queue) > 0 {
			return fmt.Sprintf("%s queue next · %d waiting", mark, len(m.queue))
		}
		return mark + " queue next"
	case mark == "/" && m.running && waits(m.classify(line)):
		return "/ busy"
	case m.classify(line).Kind == layer.Unknown:
		return "/ unknown"
	case mark == "/":
		return "/ command"
	case m.running:
		return "? busy"
	}
	return "? brain"
}

// brainField is the pin of the line being typed or of the turn that runs, and
// "auto" when the router picks.
func (m *model) brainField() string {
	if rest, ok := strings.CutPrefix(strings.TrimSpace(m.ta.Value()), "/"); ok {
		name, _, _ := strings.Cut(rest, " ")
		if !slices.Contains(CommandNames, name) && slices.Contains(m.cfg.Brains.SlashNames(), name) {
			return name
		}
	}
	if m.running {
		return m.pin
	}
	return m.choice.Label()
}

// View is the live area. Bubble Tea blanks it while a shell line has the
// terminal.
func (m *model) View() tea.View {
	if m.quitting {
		return tea.NewView("")
	}
	input, cursor := m.liveInput()
	var rows []string
	if m.running {
		rows = append(rows, look.WorkingLine(m.working(), m.cols, m.style))
	}
	// The children's list, or one child's view, sits under the working line.
	// The prompt stays, so a line can still be typed (subagents.go). The slash
	// menu is drawn under the input. Both take only the rows left in the
	// terminal: Bubble Tea drops the top of a taller view and leaves the cursor.
	menu := m.menuView()
	showKids := len(m.children) > 0
	if showKids {
		reserve := len(input) + 1 + len(menu)
		if m.boxed() {
			reserve += 2
		}
		m.childRoom = cmp.Or(m.rowsHigh, 24) - len(rows) - reserve
		if m.childRoom < 0 {
			m.childRoom = 0
		}
		m.clickRows = m.childrenRows()
		rows = append(rows, m.clickRows...)
		m.clickTop = len(rows) - len(m.clickRows)
	} else {
		m.clickRows, m.hits, m.clickTop = nil, nil, 0
		if m.running {
			// The words that arrive sit under the working line, the last rows that fit.
			room := cmp.Or(m.rowsHigh, 24) - len(rows) - len(input) - 1 - len(menu)
			if m.boxed() {
				room -= 2
			}
			room = min(max(room, 0), maxLiveRows)
			if m.runTail != nil && runningCommand(m.action) {
				rows = append(rows, look.RunStream(m.runTail.text(), m.cols, room, m.style)...)
			} else {
				rows = append(rows, look.Stream(m.liveThink, m.liveSay, m.cols, room, m.style)...)
			}
		}
	}
	if cursor != nil {
		cursor.Y += len(rows)
	}
	if m.boxed() {
		if cursor != nil {
			cursor.X, cursor.Y = cursor.X+2, cursor.Y+1
		}
		input = look.Box(input, m.cols, m.style)
	}
	rows = append(append(rows, input...), menu...)
	rows = append(rows, look.StatusLine(m.statusNow(), m.cols, m.style))
	rows, cursor = fitRows(rows, cursor, m.rowsHigh)
	// A print leaves the cursor at the top of the view, and Bubble Tea writes
	// nothing for a view that has not changed, so it would stay on the box. The
	// count of prints, as resets that show nothing, makes the view differ after
	// any number of prints, and the cursor is put back in the input.
	v := tea.NewView(strings.Join(rows, "\n") + unseen(m.prints))
	v.Cursor = cursor
	m.anchorY = 0
	if cursor != nil {
		m.anchorY = cursor.Y
	}
	if showKids {
		// Clicks select a subagent. The capture lasts only while the list is up,
		// so selection stays the terminal's own the rest of the time.
		v.MouseMode = tea.MouseModeCellMotion
		if v.Cursor == nil {
			v.Cursor = tea.NewCursor(0, 0)
		}
	}
	// The next resize reflows these rows before Bubble Tea erases them.
	widths := make([]int, len(rows))
	for i, row := range rows {
		widths[i] = ansi.StringWidth(row)
	}
	x, y := 0, 0
	if v.Cursor != nil {
		x, y = v.Cursor.X, v.Cursor.Y
	}
	m.refit.stage(widths, x, y)
	return v
}

// liveInput is the prompt, the picker, or the search line, and its cursor.
// The cursor's row is within the input; View adds the rows above it.
func (m *model) liveInput() (input []string, cursor *tea.Cursor) {
	switch {
	case m.picking != nil:
		return m.pickerView(), nil
	case m.resuming != nil:
		return m.resumeView(), nil
	case m.searching:
		label := "reverse-i-search"
		if m.query != "" && m.match == "" {
			label = "failed reverse-i-search"
		}
		line := fmt.Sprintf("(%s)`%s': %s", label, m.query, m.match)
		line = strings.NewReplacer("\n", " ", "\t", " ").Replace(line)
		return []string{ansi.Truncate(line, m.inner(), "…")}, nil
	default:
		// The offer is the placeholder of the empty prompt, on one row.
		m.ta.Placeholder = ""
		if m.offer != "" {
			flat := strings.NewReplacer("\n", " ", "\t", " ").Replace(m.offer)
			m.ta.Placeholder = ansi.Truncate("? "+flat, m.ta.Width(), "...")
		}
		return strings.Split(m.ta.View(), "\n"), m.ta.Cursor()
	}
}

func runningCommand(action act.Action) bool {
	switch action := action.(type) {
	case act.Run:
		return true
	case act.Native:
		return action.Kind() == "run"
	default:
		return false
	}
}

// unseen is n written in binary as two spellings of the same reset, "\x1b[m"
// for 0 and "\x1b[0m" for 1: nothing shows, and no two counts give the same
// text.
func unseen(n int) string {
	if n <= 0 {
		return ""
	}
	var b strings.Builder
	for _, bit := range strconv.FormatInt(int64(n), 2) {
		if bit == '1' {
			b.WriteString("\x1b[0m")
		} else {
			b.WriteString("\x1b[m")
		}
	}
	return b.String()
}

// fitRows keeps the last high rows of a frame that is taller than the
// terminal, moving the cursor with them. When the cursor row would fall off
// the top, the window starts at the cursor instead. high <= 0 is an unknown
// height and leaves the frame alone.
func fitRows(rows []string, cursor *tea.Cursor, high int) ([]string, *tea.Cursor) {
	if high <= 0 || len(rows) <= high {
		return rows, cursor
	}
	start := len(rows) - high
	if cursor != nil {
		start = min(start, cursor.Y)
		c := *cursor
		c.Y -= start
		cursor = &c
	}
	return rows[start : start+high], cursor
}
