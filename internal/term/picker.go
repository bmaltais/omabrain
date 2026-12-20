package term

// The /model picker and the session's pin (docs/terminal.md, "/model").

import (
	"cmp"
	"fmt"
	"strings"

	tea "charm.land/bubbletea/v2"

	"github.com/bmaltais/omabrain/internal/blend"
	"github.com/bmaltais/omabrain/internal/look"
)

// picker is the list of /model, open in the live area in place of the input,
// as Ctrl+R's search is.
type picker struct {
	rows     []blend.Choice // the first is auto
	cur, top int
}

// autoRow is the first row of the picker: the router picks.
var autoRow = blend.Choice{Label: "auto", State: "choose next request; then pin if supported"}

// pickerRows are the rows of the picker: auto, then each brain and model.
func (m *model) pickerRows() []blend.Choice {
	return append([]blend.Choice{autoRow}, m.cfg.Brains.Choices()...)
}

// openPicker shows the picker with the current pick under the cursor.
func (m *model) openPicker() {
	p := &picker{rows: m.pickerRows()}
	for i, r := range p.rows {
		if r.Selection == m.choice {
			p.cur = i
		}
	}
	m.picking = p
	m.scrollPicker()
}

// pickerFit is how many rows of the picker show: the view must fit the
// terminal (see the WindowSizeMsg), and the picker takes the box, a title and
// the status line besides the rows.
func (m *model) pickerFit() int {
	fit := max(cmp.Or(m.rowsHigh, 24)-6, 3)
	if m.running {
		fit-- // the working line
	}
	return fit
}

// window is the rows of n that show, for a list with room for fit rows and a
// first row top: the rows hidden above are told in the first row ("up" is
// then 1) and those below in the last ("down"), and the rest of the room holds
// slots rows from top. The cursor row cur is among them.
func window(n, fit, top, cur int) (first, slots, up, down int) {
	for range 8 { // each pass only moves top to what the last one found
		up, down = 0, 0
		if top > 0 {
			up = 1
		}
		slots = fit - up
		if top+slots < n {
			down = 1
			slots--
		}
		switch {
		case cur < top:
			top = cur
		case cur >= top+slots:
			top = cur - slots + 1
		case down == 0 && top > 0 && top+slots > n: // the end shows: use the room for rows above
			top = max(n-slots, 0)
		default:
			return top, min(slots, n-top), up, down
		}
	}
	return top, min(slots, n-top), up, down
}

// scrollPicker keeps the cursor row in view.
func (m *model) scrollPicker() {
	p := m.picking
	p.top, _, _, _ = window(len(p.rows), m.pickerFit(), p.top, p.cur)
}

// pickerKey handles a key while the picker is open.
func (m *model) pickerKey(msg tea.KeyPressMsg) tea.Cmd {
	p := m.picking
	switch msg.String() {
	case "esc", "ctrl+c", "ctrl+g":
		m.picking = nil
	case "up", "ctrl+p":
		p.cur = max(p.cur-1, 0)
	case "down", "ctrl+n":
		p.cur = min(p.cur+1, len(p.rows)-1)
	case "enter":
		m.picking = nil
		choice := p.rows[p.cur].Selection
		if m.choice != choice {
			m.resetBrainSession()
			m.choice = choice
		}
		m.autoPin = false
		return m.own([]string{m.chosen()})
	}
	if m.picking != nil {
		m.scrollPicker()
	}
	return nil
}

// pickerView is the picker's rows for the live area, which boxes them. A
// list that does not fit has "↑ N more" first and "↓ N more" last, dim.
func (m *model) pickerView() []string {
	p := m.picking
	// The price column is per turn, not per call: the log's costs are of a turn,
	// and a turn is what the pick buys.
	title := "pick a model for this session (prices are per turn)"
	if !m.cfg.Brains.Ready() {
		title += " (discovery is still running)"
	}
	lines := rowLines(p.rows, m.choice, p.cur)
	top, slots, up, down := window(len(lines), m.pickerFit(), p.top, p.cur)
	rows := []string{look.PickerTitle(title, m.style)}
	if up > 0 {
		rows = append(rows, look.PickerTitle(fmt.Sprintf("↑ %d more", top), m.style))
	}
	rows = append(rows, look.PickerRows(lines[top:top+slots], p.cur-top, m.style)...)
	if down > 0 {
		rows = append(rows, look.PickerTitle(fmt.Sprintf("↓ %d more", len(lines)-top-slots), m.style))
	}
	return rows
}

// rowLines lays rows out in columns: the brain, the model, its class, its catalog price,
// the state, the headroom and the rating (last, so that a narrow terminal cuts it first). The
// row under cursor starts with "▸" (a cursor below 0 has none) and the row of the selection in force with "✓".
func rowLines(rows []blend.Choice, current blend.Selection, cursor int) []string {
	cols := make([][]string, 7)
	for c := range cols {
		cols[c] = make([]string, len(rows))
	}
	for i, r := range rows {
		brain := truncate(r.Brain, maxBrainCol)
		model, state := r.Label, r.State
		if i == 0 {
			model = ""
		}
		cols[0][i], cols[1][i], cols[2][i], cols[3][i], cols[4][i], cols[5][i], cols[6][i] = brain, model, r.Class, r.Price, state, r.Headroom, r.Rating
	}
	width := make([]int, len(cols))
	for c := range cols {
		for _, v := range cols[c][1:] {
			width[c] = max(width[c], len([]rune(v)))
		}
	}
	lines := make([]string, len(rows))
	for i, r := range rows {
		mark := "  "
		switch {
		case i == cursor && r.Selection == current:
			mark = "▸✓"
		case i == cursor:
			mark = "▸ "
		case r.Selection == current:
			mark = " ✓"
		}
		if i == 0 {
			lines[i] = mark + " " + r.Label + "  " + r.State // the auto row has no columns
			continue
		}
		var b strings.Builder
		b.WriteString(mark + " ")
		for c := range cols {
			if width[c] == 0 {
				continue // no row has it: no column
			}
			b.WriteString(fmt.Sprintf("%-*s  ", width[c], cols[c][i]))
		}
		lines[i] = strings.TrimRight(b.String(), " ")
	}
	return lines
}

// maxBrainCol is the most cells the brain column takes.
const maxBrainCol = 12

// truncate cuts s to n cells with a "…".
func truncate(s string, n int) string {
	if r := []rune(s); len(r) > n {
		return string(r[:n-1]) + "…"
	}
	return s
}

// chosen tells what the session's pin is now.
func (m *model) chosen() string {
	if m.choice == (blend.Selection{}) {
		return "model: auto (choose on the next request; then pin if the brain supports sessions)"
	}
	return "model: " + m.choice.Label() + " pinned for this session (/model auto clears it)"
}

// selectModel is `/model NAME`: NAME is auto, a role, a brain, or a model that
// a brain lists. It returns what to tell, or the problem.
func (m *model) selectModel(name string) (string, error) {
	if name == "auto" {
		if m.choice != (blend.Selection{}) {
			m.resetBrainSession()
			m.choice = blend.Selection{}
		}
		m.autoPin = false
		return m.chosen(), nil
	}
	sel, err := m.cfg.Brains.Select(name)
	if err != nil {
		return "", err
	}
	if m.choice != sel {
		m.resetBrainSession()
		m.choice = sel
	}
	m.autoPin = false
	return m.chosen(), nil
}

// modelListing is /model without a picker, for -p: the current pick and every
// row the picker would show.
func (m *model) modelListing() string {
	rows := m.pickerRows()
	cur := "auto"
	if m.cfg.Model != "" {
		cur += ", asking " + m.cfg.Model + " of a brain that lists it (--model)"
	}
	out := "model: " + cur + "\n" + strings.Join(rowLines(rows, m.choice, -1), "\n")
	return out + "\n/model NAME pins a brain, a role or a model, or a class (small, medium, large, top) or local to pick among, for a terminal session; /model auto clears it"
}
