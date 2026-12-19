package look

// The subagent list under the working line, and the header and footer of the
// view of one subagent (docs/terminal-look.md, "Subagents"). Each is one row;
// what does not fit is cut at the right.

import (
	"fmt"
	"strings"
	"time"

	"github.com/charmbracelet/x/ansi"
)

// ChildState is where a subagent is.
type ChildState int

const (
	ChildRunning ChildState = iota
	ChildDone
	ChildFailed
	ChildStopped
)

// Child is what one row of the list tells of a subagent.
type Child struct {
	Name, Desc, Who string // the agent's name ("" for none), what it was asked, its brain and model
	State           ChildState
	Elapsed         time.Duration
	Rounds          int
}

func (c Child) name() string {
	if c.Name == "" {
		return "subagent"
	}
	return flat(c.Name)
}

func (c Child) glyph(st Style) string {
	switch c.State {
	case ChildDone:
		return paint(st.green, "✓")
	case ChildFailed:
		return paint(st.red, "✗")
	case ChildStopped:
		return paint(st.yellow, "■")
	}
	return paint(st.accent, "●")
}

func (c Child) status() string {
	word := [...]string{"running", "done", "failed", "stopped"}[c.State]
	return word + " " + Seconds(c.Elapsed)
}

func (c Child) rounds() string {
	if c.Rounds == 1 {
		return "1 round"
	}
	return fmt.Sprintf("%d rounds", c.Rounds)
}

// ChildTitle is the row above the list. focus is the list having the keys:
// Esc goes back to the prompt, and the arrows move.
func ChildTitle(focus bool, running, cols int, st Style) string {
	text := fmt.Sprintf("subagents · %d running · click a row", running)
	if focus {
		text = fmt.Sprintf("subagents · %d running · ↑↓ move · enter open · esc back", running)
	}
	return ansi.Truncate("  "+paint(st.dim, text), cols, "…")
}

// ChildRow is the row of a subagent in the list; n counts from 1.
func ChildRow(c Child, n int, selected bool, cols int, st Style) string {
	mark := "  "
	if selected {
		mark = paint(st.accent, "▸") + " "
	}
	spans := []span{{"", mark + c.glyph(st) + " ", ""}}
	spans = append(spans, span{st.bold, fmt.Sprintf("%d %s", n, c.name()), ""})
	for _, f := range []string{flat(c.Desc), flat(c.Who), c.status(), c.rounds()} {
		if strings.TrimSpace(f) != "" {
			spans = append(spans, span{st.dim, " · " + f, ""})
		}
	}
	return ansi.Truncate(join(spans), cols, "…")
}

// ChildHeader is the first row of the view of one subagent: the way back, and
// which one it is of how many.
func ChildHeader(c Child, n, total, cols int, st Style) string {
	spans := []span{
		{st.accent, "‹ back", ""},
		{st.dim, fmt.Sprintf("  ·  %d/%d ", n, total), ""},
		{st.bold, c.name(), ""},
		{"", " " + c.glyph(st), ""},
	}
	for _, f := range []string{flat(c.Who), c.status(), c.rounds()} {
		if strings.TrimSpace(f) != "" {
			spans = append(spans, span{st.dim, " · " + f, ""})
		}
	}
	return ansi.Truncate(join(spans), cols, "…")
}

// ChildHint is what the status line says while the list or one subagent's view
// has the keys. Esc goes back one level, rather than stopping the turn.
func ChildHint(open bool) string {
	if open {
		return "esc back"
	}
	return "enter open · esc back"
}

// ChildMenuRow is one row of the menu under a subagent's view: the action, and
// the key that does the same.
func ChildMenuRow(label, key string, cols int, st Style) string {
	text := label
	if key != "" {
		text += "  " + key
	}
	return ansi.Truncate("  "+paint(st.accent, text), cols, "…")
}

// ChildFooter is the menu under the view of one subagent: the keys that work
// now, given as "key action" pairs, at the left; what does not fit is left out.
func ChildFooter(keys []string, cols int, st Style) string {
	for len(keys) > 0 && 2+ansi.StringWidth(strings.Join(keys, " · ")) > cols {
		keys = keys[:len(keys)-1]
	}
	return "  " + paint(st.dim, strings.Join(keys, " · "))
}
