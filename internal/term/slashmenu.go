package term

// The menu that "/" opens under the input (docs/terminal.md, "The / menu"):
// the commands of omabrain and every skill, filtered by what follows the "/".

import (
	"cmp"
	"fmt"
	"slices"
	"strings"
	"unicode/utf8"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/bmaltais/omabrain/internal/act"
	"github.com/bmaltais/omabrain/internal/look"
)

// maxMenuRows is the most rows the menu takes, its "more" rows included.
const maxMenuRows = 8

// menuHint is what the status line says while the menu has rows.
const menuHint = "↑↓ move · tab complete · esc close"

// commandDesc is the line the menu shows after each command of omabrain.
var commandDesc = map[string]string{
	"clear":      "forget the task so far",
	"resume":     "go on with a saved task of this folder",
	"cost":       "this session's spending",
	"usage":      "what each brain did, from the outcome log",
	"brains":     "the brains and their state",
	"context":    "instruction files, skills and the size of the system text",
	"transcript": "the file that holds every call of the last request",
	"effort":     "set the effort for the session, or for the request after it",
	"thinking":   "show or hide the brain's thinking while it comes",
	"agents":     "open the subagents of the last request that ran any",
	"model":      "pick the brain and model for the session",
	"help":       "the lines and keys, then the skills",
	"exit":       "leave omabrain",
	"quit":       "leave omabrain",
}

// slashItem is a row of the menu: what /NAME reaches.
type slashItem struct {
	name, desc string
	kind       look.Kind
}

// takesText reports whether a command wants more after its name, so that Enter
// on a part of its name completes it instead of running it.
func (it slashItem) takesText() bool { return it.kind == look.KindCommand && it.name == "effort" }

// slashItems is everything /NAME reaches: the commands, every skill (the
// user-only ones too, the same list as /help), the brains and the roles. A name
// that two kinds share is listed once, for the kind that wins (a command, then
// a role or brain, then a skill: docs/terminal.md, "Commands").
func (m *model) slashItems() []slashItem {
	var items []slashItem
	seen := map[string]bool{}
	add := func(name, desc string, kind look.Kind) {
		if !seen[name] {
			seen[name] = true
			items = append(items, slashItem{name, desc, kind})
		}
	}
	for _, n := range CommandNames {
		add(n, commandDesc[n], look.KindCommand)
	}
	for _, n := range m.cfg.Brains.Roles() {
		add(n, "run one request on this role", look.KindRole)
	}
	for _, n := range m.cfg.Brains.Brains() {
		add(n, "run one request on this brain", look.KindBrain)
	}
	if p := m.cfg.Prompt.Current(); p != nil {
		for _, sk := range p.Catalog.Skills {
			add(sk.Name, sk.Description, look.KindSkill)
		}
	}
	return items
}

// rankSlash keeps the items that match query and puts the best first: the name
// starts with it; a word of the name does (words end at - _ : .); it is the
// start of the initials of the words; it is made of the starts of some of the
// words, in order; its letters are in the name in order. Ties go to a command,
// then a skill, a brain, a role, then the shorter name, then the alphabet.
// Case does not count.
func rankSlash(query string, items []slashItem) []slashItem {
	q := strings.ToLower(query)
	type scored struct {
		it   slashItem
		tier int
	}
	var kept []scored
	for _, it := range items {
		if tier := slashTier(q, strings.ToLower(it.name)); tier >= 0 {
			kept = append(kept, scored{it, tier})
		}
	}
	slices.SortStableFunc(kept, func(a, b scored) int {
		return cmp.Or(cmp.Compare(a.tier, b.tier), cmp.Compare(a.it.kind, b.it.kind),
			cmp.Compare(utf8.RuneCountInString(a.it.name), utf8.RuneCountInString(b.it.name)), cmp.Compare(a.it.name, b.it.name))
	})
	out := make([]slashItem, len(kept))
	for i, k := range kept {
		out[i] = k.it
	}
	return out
}

// slashTier is how well q matches name (both lower case): 0 is best, -1 none.
func slashTier(q, name string) int {
	if strings.HasPrefix(name, q) {
		return 0
	}
	words := strings.FieldsFunc(name, func(r rune) bool { return strings.ContainsRune("-_:.", r) })
	if slices.ContainsFunc(words, func(w string) bool { return strings.HasPrefix(w, q) }) {
		return 1
	}
	var initials strings.Builder
	for _, w := range words {
		initials.WriteString(w[:1]) // a word is never empty
	}
	switch {
	case strings.HasPrefix(initials.String(), q):
		return 2
	case wordStarts(q, words):
		return 3
	case isSubsequence(q, name):
		return 4
	}
	return -1
}

// wordStarts reports whether q is cut into pieces that are the starts of some
// of the words, in order ("pmo" is "p" of pstack and "mo" of mode).
func wordStarts(q string, words []string) bool {
	if q == "" {
		return true
	}
	for i, w := range words {
		for n := min(len(q), len(w)); n >= 1; n-- {
			if strings.HasPrefix(w, q[:n]) && wordStarts(q[n:], words[i+1:]) {
				return true
			}
		}
	}
	return false
}

// isSubsequence reports whether the letters of q are in s, in order.
func isSubsequence(q, s string) bool {
	for _, r := range s {
		if q == "" {
			break
		}
		if rest, ok := strings.CutPrefix(q, string(r)); ok {
			q = rest
		}
	}
	return q == ""
}

// menuFit is how many rows the menu may take: the view must fit the terminal
// (see the WindowSizeMsg), and the menu shares it with the working line, the
// input in its box and the status line; one row is spare. While subagents are
// on screen it also leaves them childHold rows, so "/" does not take the
// header's place.
func (m *model) menuFit() int {
	room := cmp.Or(m.rowsHigh, 24) - 2 - m.ta.Height()
	if m.boxed() {
		room -= 2
	}
	if m.running {
		room--
	}
	room -= m.childHold()
	return min(room, maxMenuRows)
}

// menuItems are the rows of the menu, best first, and whether it is open. It
// is open while the input is "/" and a name being typed, nothing else is open
// over the input, and there is room for three rows. A "/" past the first makes
// the word a path, and any white space ends the name.
func (m *model) menuItems() ([]slashItem, bool) {
	v := m.ta.Value()
	rest, ok := strings.CutPrefix(v, "/")
	if !ok || m.picking != nil || m.resuming != nil || m.searching || v == m.menuShut || strings.ContainsAny(rest, " \t\n/") || m.menuFit() < 3 {
		return nil, false
	}
	return rankSlash(rest, m.slashItems()), true
}

// menuHinting reports whether the menu has rows to take with Tab or Enter.
func (m *model) menuHinting() bool {
	items, open := m.menuItems()
	return open && len(items) > 0
}

// menuKey handles a key while the menu is open. A key it does not own goes on
// to the input.
func (m *model) menuKey(msg tea.KeyPressMsg) (tea.Cmd, bool) {
	items, open := m.menuItems()
	if !open {
		return nil, false
	}
	key := msg.String()
	if key == "esc" {
		m.menuShut = m.ta.Value()
		return nil, true
	}
	if len(items) == 0 {
		return nil, key == "tab" // no row: Enter submits the line, as it would
	}
	m.menuCur = min(m.menuCur, len(items)-1)
	switch key {
	case "up", "ctrl+p":
		m.menuCur = max(m.menuCur-1, 0)
	case "down", "ctrl+n":
		m.menuCur = min(m.menuCur+1, len(items)-1)
	case "tab":
		m.complete(items[m.menuCur])
	case "enter":
		it := items[m.menuCur]
		switch {
		case m.ta.Value() == "/"+it.name:
			return nil, false // the whole name is typed: the line is submitted as it stands
		case it.kind == look.KindCommand && !it.takesText():
			m.ta.SetValue("/" + it.name)
			return m.submit(), true
		}
		m.complete(it)
	default:
		return nil, false
	}
	m.menuTop, _, _, _ = window(len(items), m.menuFit(), m.menuTop, m.menuCur)
	return nil, true
}

// complete puts the name of it and a space in the input, which closes the menu.
func (m *model) complete(it slashItem) {
	m.ta.SetValue("/" + it.name + " ")
	m.ta.MoveToEnd()
}

// menuView is the menu's rows for the live area, under the input's box: a row
// for each item, the one at the cursor marked and bold, its description dim;
// "↑ N more" and "↓ N more" when the list is cut.
func (m *model) menuView() []string {
	items, open := m.menuItems()
	if !open {
		return nil
	}
	if len(items) == 0 {
		return []string{"  " + look.PickerTitle("no match", m.style)}
	}
	cur := min(m.menuCur, len(items)-1)
	top, slots, up, down := window(len(items), m.menuFit(), m.menuTop, cur)
	nameW := 0
	for _, it := range items {
		nameW = max(nameW, 1+ansi.StringWidth(oneLine(it.name)))
	}
	nameW = min(nameW, max(m.cols/3, 8))
	var rows []string
	if up > 0 {
		rows = append(rows, "  "+look.PickerTitle(fmt.Sprintf("↑ %d more", top), m.style))
	}
	for i := top; i < top+slots; i++ {
		rows = append(rows, look.MenuRow(items[i].kind, oneLine(items[i].name), oneLine(items[i].desc), i == cur, nameW, m.cols, m.style))
	}
	if down > 0 {
		rows = append(rows, "  "+look.PickerTitle(fmt.Sprintf("↓ %d more", len(items)-top-slots), m.style))
	}
	return rows
}

// oneLine is text from a file made plain and flat: it is not omabrain's own.
func oneLine(s string) string { return strings.Join(strings.Fields(act.Plain(s, false)), " ") }
