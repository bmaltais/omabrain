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
var autoRow = blend.Choice{Label: "auto", State: "omabrain picks per request"}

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

// scrollPicker keeps the cursor row in view.
func (m *model) scrollPicker() {
	p, fit := m.picking, m.pickerFit()
	p.top = min(max(p.top, p.cur-fit+1), p.cur)
	p.top = max(min(p.top, len(p.rows)-fit), 0)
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
		m.choice = p.rows[p.cur].Selection
		return m.own([]string{m.chosen()})
	}
	if m.picking != nil {
		m.scrollPicker()
	}
	return nil
}

// pickerView is the picker's rows for the live area, which boxes them.
func (m *model) pickerView() []string {
	p, fit := m.picking, m.pickerFit()
	title := "pick a model: up/down move, enter pins it, esc leaves it"
	if !m.cfg.Brains.Ready() {
		title += " (discovery is still running)"
	}
	lines := rowLines(p.rows, m.choice, p.cur)
	rows := []string{look.PickerTitle(title, m.style)}
	rows = append(rows, look.PickerRows(lines[p.top:min(p.top+fit, len(lines))], p.cur-p.top, m.style)...)
	return rows
}

// rowLines lays rows out in columns: the brain, the model, the state, the
// rating and the headroom (last, as it is the longest and the least needed). The row under cursor starts with "▸" (a
// cursor below 0 has none) and the row of the selection in force with "✓".
func rowLines(rows []blend.Choice, current blend.Selection, cursor int) []string {
	cols := [][]string{make([]string, len(rows)), make([]string, len(rows)), make([]string, len(rows)), make([]string, len(rows)), make([]string, len(rows))}
	for i, r := range rows {
		brain := r.Pin
		if i == 0 {
			brain = r.Label
		}
		model, state := r.Label, r.State
		if i == 0 {
			model = ""
		}
		head := ""
		if r.Headroom != "" && r.Headroom != "-" {
			head = r.Headroom
		}
		cols[0][i], cols[1][i], cols[2][i], cols[3][i], cols[4][i] = brain, model, state, r.Rating, head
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

// chosen tells what the session's pin is now.
func (m *model) chosen() string {
	if m.choice == (blend.Selection{}) {
		return "model: auto (omabrain picks the brain for each request)"
	}
	return "model: " + m.choice.Label() + " pinned for this session (/model auto clears it)"
}

// selectModel is `/model NAME`: NAME is auto, a role, a brain, or a model that
// a brain lists. It returns what to tell, or the problem.
func (m *model) selectModel(name string) (string, error) {
	if name == "auto" {
		m.choice = blend.Selection{}
		return m.chosen(), nil
	}
	sel, err := m.cfg.Brains.Select(name)
	if err != nil {
		return "", err
	}
	m.choice = sel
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
	return out + "\n/model NAME pins a brain, a role or a model for a terminal session; /model auto clears it"
}
