package term

// The subagent views (docs/terminal-look.md, "Subagents"). While a turn runs and
// it has a child, the list sits under the working line, one row per child. A
// click on a row opens that child's view: its rounds and actions as they
// finish, its thinking when /thinking is on, and its live words. Right-click
// in that view opens its menu (stop it, its whole transcript, back). Esc goes
// back to the list, and from the list back to the prompt. The list stays until
// the turn ends, and a click opens a child again. After the turn, /agents draws the
// last children again (keepChildren, openAgents), and Esc from the list leaves it. Nothing of a child is printed
// into the scrollback beyond the result block the action already leaves.

import (
	"cmp"
	"context"
	"errors"
	"slices"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/bmaltais/omabrain/internal/act"
	"github.com/bmaltais/omabrain/internal/brain"
	"github.com/bmaltais/omabrain/internal/look"
)

// Messages of the children. turn is the turn that started the child, so a
// message from a turn that has already ended is ignored.
type (
	childStartMsg struct {
		ev   act.ChildEvent
		turn int
	}
	childMsg struct {
		ev   act.ChildEvent
		turn int
	}
	// childStopMsg stops the child's turn when it is still running.
	childStopMsg struct{ id int }
)

// child is what is shown of one subagent.
type child struct {
	id         int
	name       string // the agent's name, "" for none
	desc       string // what it was asked, one line
	who        string // its brain and model, "" until it is chosen
	stop       func() // its own cancel: it ends the child's turn alone
	running    bool
	stopping   bool // stop was asked; the row stays "running" until the child ends
	start, end time.Time
	rounds     []act.Round
	// pending is a protocol action that is about to run. live is a native call
	// in progress. Both go when the round that holds them arrives.
	pending   []act.Action
	live      []act.Result
	ctxErr    error // set when the child ended with no result of its own
	liveSay   string
	liveThink string
	shown     int // rows up from the newest; 0 shows the newest
	result    *brain.SubagentResult
}

// childView is the children's view having the keys. nil is the prompt: the
// list is still drawn, and a click opens a child, but the arrows stay with the
// history. open is the child whose view is shown, 0 the list. menu is the
// right-click menu of the open child.
type childView struct {
	open, cursor int
	menu         bool
}

// A click lands on one drawn row of the child UI.
type hitKind int

const (
	hitNone hitKind = iota
	hitOpen         // a row of the list: id is the child
	hitBack         // the "‹ back" header
	hitMenu         // the footer: a left click opens or closes the menu
	hitItem         // a row of the menu: id is its index
)

type childHit struct {
	kind hitKind
	id   int
}

type menuEntry struct{ label, key string }

func (c *child) state() look.ChildState {
	switch {
	case c.running:
		return look.ChildRunning
	case c.stopping || errors.Is(c.ctxErr, context.Canceled) ||
		(c.result != nil && c.result.Error == context.Canceled.Error()):
		return look.ChildStopped
	case c.result != nil && c.result.Error != "":
		return look.ChildFailed
	default:
		return look.ChildDone
	}
}

// elapsed is how long the child has run, measured on the terminal's clock.
func (c *child) elapsed(now time.Time) time.Duration {
	end := c.end
	if end.IsZero() {
		end = now
	}
	d := end.Sub(c.start)
	if d < 0 {
		return 0
	}
	return d
}

func (m *model) child(id int) *child {
	if m.children == nil {
		return nil
	}
	return m.children[id]
}

func (m *model) childRows() []int {
	rows := make([]int, 0, len(m.children))
	for id := range m.children {
		rows = append(rows, id)
	}
	slices.Sort(rows)
	return rows
}

func (m *model) childIndex(id int) int { return slices.Index(m.childRows(), id) }

// childRunning counts the children that still run.
func (m *model) childRunning() int {
	n := 0
	for _, c := range m.children {
		if c.running {
			n++
		}
	}
	return n
}

// childOfThisTurn reports whether msg belongs to the turn on screen.
// A message that comes after the turn ended is ignored: the turn's children are
// kept as they were left (keepChildren).
func (m *model) childOfThisTurn(turn int) bool { return m.running && turn == m.turnNo }

// startChild takes the start of a child turn. The first child's view opens
// itself, so what it does is on screen at once.
func (m *model) startChild(ev act.ChildEvent) {
	if m.children == nil {
		m.children = map[int]*child{}
	}
	id := ev.ID
	if id <= 0 {
		id = len(m.children) + 1
	}
	if m.children[id] != nil {
		return
	}
	if m.childView == nil {
		m.childView = &childView{}
	}
	c := &child{id: id, name: ev.Name, desc: cmp.Or(ev.Desc, ev.Task), stop: ev.Cancel,
		running: true, start: m.cfg.Now()}
	if len([]rune(c.desc)) > descRunes {
		c.desc = string([]rune(c.desc)[:descRunes-1]) + "…"
	}
	m.children[id] = c
	if len(m.children) == 1 {
		m.childView.open = id
	}
}

// childEvent takes the progress of one child.
func (m *model) childEvent(ev act.ChildEvent) {
	c := m.child(ev.ID)
	if c == nil {
		return
	}
	switch ev.Kind {
	case act.ChildPick:
		c.who = strings.TrimSpace(ev.Pick.Name + " " + ev.Pick.Model)
	case act.ChildRound:
		c.rounds = append(c.rounds, ev.Round)
		c.liveSay, c.liveThink, c.pending, c.live = "", "", nil, nil
	case act.ChildSay:
		c.liveSay = ev.Text
	case act.ChildThink:
		c.liveThink += ev.Text
	case act.ChildAction:
		c.pending = append(c.pending, ev.Action)
		// The child uses the parent's tools, so a command's bytes land in the
		// same tail. Clear the previous command before this one prints.
		if m.runTail != nil {
			m.runTail.reset()
		}
	case act.ChildTool:
		if !ev.Tool.Ended() && m.runTail != nil {
			m.runTail.reset()
		}
		c.addLive(ev.Tool)
	case act.ChildDone:
		c.running, c.end, c.result = false, m.cfg.Now(), ev.Result
		c.pending, c.live = nil, nil
		c.liveSay, c.liveThink = "", ""
		if c.result == nil {
			c.ctxErr = context.Canceled
		}
	}
}

// addLive keeps the latest result of one native call until its round arrives.
func (c *child) addLive(res act.Result) {
	if id := nativeID(res); id != "" {
		for i, have := range c.live {
			if nativeID(have) == id {
				c.live[i] = res
				return
			}
		}
	}
	c.live = append(c.live, res)
}

// childRunText is the output of a command this child is running. Actions run
// one at a time on the parent's tools, so the one tail is that command's.
func (m *model) childRunText(c *child) string {
	if c == nil || m.runTail == nil || !c.commandLive() {
		return ""
	}
	return m.runTail.text()
}

func (c *child) commandLive() bool {
	for _, a := range c.pending {
		if _, ok := a.(act.Run); ok {
			return true
		}
	}
	return false
}

func nativeID(res act.Result) string {
	n, ok := res.Action.(act.Native)
	if !ok {
		return ""
	}
	return n.Call.ID
}

// noAgents is what /agents says when there is nothing to open.
const noAgents = "no subagents in the last turn that ran any"

// keepChildren ends a turn's children: one still marked running is ended, the
// list goes off the screen, and the children are kept for /agents when there
// were any, until the next turn that runs one replaces them.
func (m *model) keepChildren() {
	now := m.cfg.Now()
	for _, c := range m.children {
		if c.running {
			c.running, c.end = false, now
			if c.result == nil {
				c.ctxErr = context.Canceled
			}
		}
	}
	if len(m.children) > 0 {
		m.lastKids = m.children
	}
	m.children, m.childView = nil, nil
}

// openAgents is /agents. While a turn runs it gives the keys to the live list.
// After it, it brings the last children back on the screen, with the same rows,
// keys and clicks, and the mouse captured while they are up. It reports false
// when there is nothing to open, and the command then says so.
func (m *model) openAgents() bool {
	switch {
	case m.running && len(m.children) > 0:
	case !m.running && len(m.lastKids) > 0:
		m.children = m.lastKids
	default:
		return false
	}
	m.childView = &childView{}
	return true
}

// childOpen is the child whose view is open.
func (m *model) childOpen() *child {
	if m.childView == nil || m.childView.open == 0 {
		return nil
	}
	return m.child(m.childView.open)
}

// openChild shows the view of child id.
func (m *model) openChild(id int) {
	if m.child(id) == nil {
		return
	}
	if m.childView == nil {
		m.childView = &childView{}
	}
	m.childView.open = id
	m.childView.menu = false
	m.childView.cursor = m.childIndex(id)
}

// childBudget is how many rows the child UI may take. View sets childRoom from
// the rows left under the working line, above the input, the slash menu and
// the status line. Zero is a real answer once the height is known: there is
// no room, and the view draws nothing rather than spill past the terminal.
func (m *model) childBudget() int {
	if m.rowsHigh > 0 {
		return max(m.childRoom, 0)
	}
	if m.childRoom > 0 {
		return m.childRoom
	}
	return max(cmp.Or(m.rowsHigh, 24)-6, 3)
}

// childHold is how many rows the subagent list or view keeps while the slash
// menu is open: the header, one line and the footer, and the right-click menu
// when it is open. The menu takes what remains (menuFit). Zero when no child
// is on screen.
func (m *model) childHold() int {
	if len(m.children) == 0 {
		return 0
	}
	if c := m.childOpen(); c != nil {
		n := 3
		if m.childView != nil && m.childView.menu {
			n += len(m.menuEntries(c))
		}
		return n
	}
	if m.childView != nil {
		return 3
	}
	return 2
}

// menuEntries is the menu of the open child: what applies now.
func (m *model) menuEntries(c *child) []menuEntry {
	if c == nil {
		return nil
	}
	var items []menuEntry
	if c.running {
		items = append(items, menuEntry{"stop this subagent", "ctrl+s"})
	}
	items = append(items,
		menuEntry{"whole transcript", "ctrl+o"},
		menuEntry{"back to the list", "esc"},
	)
	return items
}

// childMenu is the footer under a child's view or the list.
func (m *model) childMenu(c *child) []string {
	if c == nil {
		return []string{"↑↓ move", "enter open", "esc back"}
	}
	keys := []string{"↑↓ scroll", "right-click menu", "esc back"}
	if c.running {
		keys = []string{"↑↓ scroll", "ctrl+s stop", "right-click menu", "esc back"}
	}
	return keys
}

// pageChild writes the open child's rounds whole, unfolded, to a file and runs
// $PAGER on it, as Ctrl+O does for the turn (pager.go).
func (m *model) pageChild(c *child) tea.Cmd {
	if c == nil || len(c.rounds) == 0 {
		return m.notice(look.Warn, "ctrl+o: the subagent has no round yet")
	}
	var lines []string
	for _, r := range c.rounds {
		lines = append(lines, look.Whole(r, m.cols, m.style.Unlinked())...)
	}
	return m.pageLines(lines)
}

// stopChild asks the child's own cancel. The row stays "running" until the
// child reports that it ended.
func (m *model) stopChild(c *child) tea.Cmd {
	if c == nil || !c.running {
		return nil
	}
	return m.seq(m.notice(look.Note, "stopping "+cmp.Or(c.name, "subagent")), func() tea.Msg {
		return childStopMsg{c.id}
	})
}

func (m *model) runMenuItem(c *child, i int) tea.Cmd {
	items := m.menuEntries(c)
	if c == nil || i < 0 || i >= len(items) {
		return nil
	}
	if m.childView != nil {
		m.childView.menu = false
	}
	switch items[i].key {
	case "ctrl+s":
		return m.stopChild(c)
	case "ctrl+o":
		return m.pageChild(c)
	default:
		if m.childView != nil {
			m.childView.open = 0
		}
		return nil
	}
}

// childViewRows draws the view of one child.
func (m *model) childViewRows(c *child) ([]string, []childHit) {
	n, total := m.childIndex(c.id)+1, len(m.children)
	now := m.cfg.Now()
	header := look.ChildHeader(look.Child{Name: c.name, Who: c.who, State: c.state(),
		Elapsed: c.elapsed(now), Rounds: len(c.rounds)}, n, total, m.cols, m.style)
	var body []string
	if c.running && c.who == "" {
		body = append(body, dimLine("choosing a brain…", m.cols, m.style))
	}
	for _, r := range c.rounds {
		// The view is drawn again each frame, so a native call is not already
		// on screen the way the parent's scrollback keeps it.
		body = append(body, look.RoundShown(r, m.cols, m.style)...)
	}
	for _, a := range c.pending {
		body = append(body, look.Pending(a, m.cols, m.style)...)
	}
	for _, res := range c.live {
		body = append(body, look.Tool(res, m.cols, m.style)...)
	}
	if text := m.childRunText(c); text != "" {
		body = append(body, look.RunStream(text, m.cols, maxLiveRows, m.style)...)
	}
	if c.running && (c.liveThink != "" || c.liveSay != "") {
		think := ""
		if m.thinking {
			think = c.liveThink
		}
		body = append(body, look.Stream(think, c.liveSay, m.cols, maxLiveRows, m.style)...)
	}
	if c.result != nil && c.result.Summary != "" {
		body = append(body, look.Text(c.result.Summary, max(m.cols-2, 1), true, m.style)...)
	}
	if c.result != nil && c.result.Error != "" && c.state() != look.ChildStopped {
		body = append(body, look.Notice(look.Fail, c.result.Error, m.cols, m.style)...)
	}
	if len(body) == 0 {
		body = append(body, dimLine("nothing yet", m.cols, m.style))
	}
	budget := m.childBudget()
	if budget < 1 {
		return nil, nil
	}
	// The header stays, then the right-click menu, then the footer. The body
	// takes what is left, and is left out when the terminal is that short.
	rest := budget - 1
	menuOn := m.childView != nil && m.childView.menu
	items := m.menuEntries(c)
	menuN := 0
	if menuOn {
		menuN = min(len(items), rest)
		rest -= menuN
	}
	footer := rest > 0
	if footer {
		rest--
	}
	if rest > 0 {
		body, c.shown = fitWindow(body, rest, c.shown)
	} else {
		body = nil
	}

	lines := make([]string, 0, 2+len(body)+menuN)
	hits := make([]childHit, 0, cap(lines))
	lines = append(lines, header)
	hits = append(hits, childHit{kind: hitBack})
	for _, line := range body {
		lines = append(lines, line)
		hits = append(hits, childHit{})
	}
	if menuN > 0 {
		for i := 0; i < menuN; i++ {
			lines = append(lines, look.ChildMenuRow(items[i].label, items[i].key, m.cols, m.style))
			hits = append(hits, childHit{kind: hitItem, id: i})
		}
	}
	if footer {
		lines = append(lines, look.ChildFooter(m.childMenu(c), m.cols, m.style))
		hits = append(hits, childHit{kind: hitMenu})
	}
	return lines, hits
}

const descRunes = 60

func dimLine(text string, cols int, st look.Style) string {
	lines := look.Text(text, max(cols-2, 1), true, st)
	if len(lines) == 0 {
		return "  " + text
	}
	return "  " + lines[0]
}

// childListRows draws the list. It is on screen whenever the turn has
// children; focused is it having the keys.
func (m *model) childListRows() ([]string, []childHit) {
	focused := m.childView != nil && m.childView.open == 0
	cursor := -1
	if focused {
		cursor = m.childView.cursor
	}
	budget := m.childBudget()
	if budget < 1 {
		return nil, nil
	}
	now := m.cfg.Now()
	lines := []string{look.ChildTitle(focused, m.childRunning(), m.cols, m.style)}
	hits := []childHit{{}}
	rows := m.childRows()
	// The key footer is only drawn while the list has the keys. After Esc the
	// arrows and Esc belong to the prompt again, and the title says to click.
	// A short terminal drops the rows before the title.
	rest := budget - 1
	footer := focused && rest > 0
	if footer {
		rest--
	}
	start, end := 0, 0
	if rest > 0 {
		if cursor >= rest {
			start = cursor - rest + 1
		}
		if start > len(rows)-rest {
			start = max(len(rows)-rest, 0)
		}
		end = min(start+rest, len(rows))
	}
	for i := start; i < end; i++ {
		id := rows[i]
		c := m.children[id]
		lines = append(lines, look.ChildRow(look.Child{Name: c.name, Desc: c.desc, Who: c.who, State: c.state(),
			Elapsed: c.elapsed(now), Rounds: len(c.rounds)}, i+1, cursor == i, m.cols, m.style))
		hits = append(hits, childHit{kind: hitOpen, id: id})
	}
	if footer {
		lines = append(lines, look.ChildFooter(m.childMenu(nil), m.cols, m.style))
		hits = append(hits, childHit{})
	}
	return lines, hits
}

// childrenRows draws the list, or the open child's view, and records which
// row a click lands on.
func (m *model) childrenRows() []string {
	var lines []string
	if c := m.childOpen(); c != nil {
		lines, m.hits = m.childViewRows(c)
	} else {
		lines, m.hits = m.childListRows()
	}
	return lines
}

// fitWindow keeps high lines of lines, shown rows up from the newest.
func fitWindow(lines []string, high, shown int) ([]string, int) {
	if high < 1 {
		high = 1
	}
	if len(lines) <= high {
		return lines, 0
	}
	maxShown := len(lines) - high
	if shown > maxShown {
		shown = maxShown
	}
	if shown < 0 {
		shown = 0
	}
	start := len(lines) - high - shown
	return lines[start : start+high], shown
}

// childScroll moves the open child's view. Positive n shows older rows.
func (m *model) childScroll(c *child, n int) {
	c.shown = max(c.shown+n, 0)
}

// childKey handles a key while one child's view is up. A key it does not use
// goes on to the prompt.
func (m *model) childKey(c *child, msg tea.KeyPressMsg) (tea.Cmd, bool) {
	switch msg.String() {
	case "esc":
		if m.childView.menu {
			m.childView.menu = false
			return nil, true
		}
		m.childView.open = 0
		return nil, true
	case "up":
		m.childScroll(c, 1)
		return nil, true
	case "down":
		m.childScroll(c, -1)
		return nil, true
	case "pgup":
		m.childScroll(c, m.childBudget()/2)
		return nil, true
	case "pgdown":
		m.childScroll(c, -m.childBudget()/2)
		return nil, true
	case "home":
		c.shown = 1 << 20
		return nil, true
	case "end":
		c.shown = 0
		return nil, true
	case "ctrl+o":
		return m.pageChild(c), true
	case "ctrl+s":
		if c.running {
			return m.stopChild(c), true
		}
	}
	return nil, false
}

// childListKey handles a key while the list has the keys. Any other key goes
// to the prompt.
func (m *model) childListKey(msg tea.KeyPressMsg) (tea.Cmd, bool) {
	if m.childView == nil {
		return nil, false
	}
	rows := m.childRows()
	switch msg.String() {
	case "esc":
		m.childView = nil
		if !m.running {
			m.children = nil // /agents reopened the list; Esc leaves it and the mouse is let go
		}
	case "up":
		if m.childView.cursor > 0 {
			m.childView.cursor--
		}
	case "down":
		if m.childView.cursor < len(rows)-1 {
			m.childView.cursor++
		}
	case "enter":
		if c := m.childAt(rows, m.childView.cursor); c != nil {
			m.openChild(c.id)
		}
	default:
		return nil, false
	}
	return nil, true
}

func (m *model) childAt(rows []int, i int) *child {
	if i < 0 || i >= len(rows) {
		return nil
	}
	return m.child(rows[i])
}

// childClickAt is the child of the row a click named, or 0 when that row is
// not a child. y is a row of the drawn view; rows is the child UI.
func (m *model) childClickAt(rows []string, y int) int {
	i := y - m.clickTop
	if i < 0 || i >= len(rows) || i >= len(m.hits) {
		return 0
	}
	if m.hits[i].kind != hitOpen {
		return 0
	}
	return m.hits[i].id
}

// viewRow is the row of a screen click inside the view. The cursor is drawn
// at cursorViewY and the terminal reports it at cursorScreenY, so the view's
// top row on the screen is cursorScreenY - cursorViewY.
func viewRow(screenY, cursorScreenY, cursorViewY int) int {
	return screenY - (cursorScreenY - cursorViewY)
}

func leftButton(b tea.MouseButton) bool {
	return b == tea.MouseLeft || b == tea.MouseNone
}
