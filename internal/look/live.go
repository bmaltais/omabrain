package look

// The two lines of the live area around the input box (docs/terminal-look.md,
// "The live area"). Both are one row: what does not fit is left out.

import (
	"fmt"
	"strings"
	"time"

	"github.com/charmbracelet/x/ansi"

	"github.com/bmaltais/omabrain/internal/act"
)

// Status is what the line under the input box tells.
type Status struct {
	Dir      string // the working folder, shortened; "" leaves it out
	Enter    string // what Enter will do, such as "? brain"
	Brain    string // "auto", or the pin
	Effort   string
	TokensIn int // of the last round
	Window   int // the context window of its brain; 0 means no round yet
	Cost     float64
	Thinking bool   // /thinking is on
	Hint     string // a key that fits the moment
}

// StatusLine is the line under the input box: the name, the fields, and the
// hint at the right edge. The hint goes first when the width is short, then
// the fields from the right.
func StatusLine(s Status, cols int, st Style) string {
	share := "-"
	if s.Window > 0 && s.TokensIn > 0 {
		share = fmt.Sprintf("%d%%", s.TokensIn*100/s.Window)
	}
	fields := []string{s.Enter, s.Brain, "effort " + s.Effort, "ctx " + share, fmt.Sprintf("session $%.4f", s.Cost)}
	if s.Thinking {
		fields = append(fields[:2:2], append([]string{"thinking"}, fields[2:]...)...)
	}
	if s.Dir != "" {
		fields = append([]string{flat(s.Dir)}, fields...)
	}
	rest := func() string { return strings.Join(append([]string{""}, fields...), " · ") }
	used := func() int { return 2 + ansi.StringWidth(name+rest()) }
	hint := s.Hint
	if used()+2+ansi.StringWidth(hint)+1 > cols {
		hint = ""
	}
	for len(fields) > 0 && used() > cols {
		fields = fields[:len(fields)-1]
	}
	line := "  " + paint(st.accent, name) + paint(st.dim, rest())
	if hint != "" {
		line += strings.Repeat(" ", cols-1-used()-ansi.StringWidth(hint)) + paint(st.dim, hint)
	}
	return ansi.Truncate(line, cols, "")
}

// Working is what the line above the input box tells while a turn runs.
type Working struct {
	Spin       string
	Brain      string // "" while the brain is chosen
	Model, Why string
	Round      int
	Action     act.Action // the one that runs; nil while the brain is asked
	Elapsed    time.Duration
	TokensOut  int    // of the finished rounds
	Stop       string // the key hint; empty is "esc to stop"
}

// WorkingLine is the line above the input box. What does not fit is left out in
// this order: the router's reason, the key, the tokens; then the action is
// cut.
func WorkingLine(w Working, cols int, st Style) string {
	who, why := "choosing a brain", ""
	if w.Brain != "" {
		who = flat(w.Brain + " " + w.Model)
		if w.Why != "" {
			why = " (" + flat(w.Why) + ")"
		}
	}
	action := ""
	if w.Action != nil {
		verb, target := head(act.Result{Action: w.Action}, Plain)
		action = flat(verb + " " + join(target))
	}
	stop := w.Stop
	if stop == "" {
		stop = "esc to stop"
	}
	tail := []string{Seconds(w.Elapsed), "↓ " + thousands(w.TokensOut), stop}
	fields := func() []string {
		out := []string{who + why, fmt.Sprintf("round %d", w.Round)}
		if action != "" {
			out = append(out, action)
		}
		return append(out, tail...)
	}
	wide := func() int { return ansi.StringWidth(w.Spin+" "+strings.Join(fields(), " · ")) - cols }
	if wide() > 0 {
		why = ""
	}
	for len(tail) > 1 && wide() > 0 {
		tail = tail[:len(tail)-1]
	}
	if over := wide(); over > 0 && action != "" {
		if room := ansi.StringWidth(action) - over; room >= 8 {
			action = ansi.Truncate(action, room, "…")
		} else {
			action = ""
		}
	}
	spans := []span{{st.accent, w.Spin, ""}, {"", " ", ""}}
	for i, f := range fields() {
		if i > 0 {
			spans = append(spans, span{st.dim, " · ", ""})
		}
		colour := st.dim
		if f == action {
			colour = ""
		}
		spans = append(spans, span{colour, f, ""})
	}
	return ansi.Truncate(join(spans), cols, "…")
}
