package look

// The frame that says this is omabrain (docs/terminal-look.md, "The frame"):
// the start banner, the box of the input, the echo of a line, and the edge at
// the left of what is said.

import (
	"fmt"
	"path/filepath"
	"strings"

	"github.com/charmbracelet/x/ansi"

	"github.com/bmaltais/omabrain/internal/act"
)

// NarrowCols is the width under which nothing is boxed.
const NarrowCols = 30

// BannerMaxCols is the widest the start banner is. It stays in the scrollback,
// where a narrower window rewraps it into stacked rules (#98); capped, a window
// of this width or more never does.
const BannerMaxCols = 60

// name heads the banner and the status line.
const name = "✻ omabrain"

// Box is rows inside a rounded box of the accent colour, cols wide. A row that
// is wider than the inside is cut.
func Box(rows []string, cols int, st Style) []string {
	inner := max(cols-4, 1)
	rule := strings.Repeat("─", inner+2)
	side := paint(st.accent, "│")
	out := []string{paint(st.accent, "╭"+rule+"╮")}
	for _, row := range rows {
		row = ansi.Truncate(row, inner, "…")
		out = append(out, side+" "+row+strings.Repeat(" ", max(inner-ansi.StringWidth(row), 0))+" "+side)
	}
	return append(out, paint(st.accent, "╰"+rule+"╯"))
}

// Start is what the banner tells.
type Start struct {
	Version, Commit string // "" leaves one out
	Dir             string
	Brains          []string
	Looking         bool // the brains are not all found yet: the banner leaves them out
}

// Banner is the box printed once at the start. It is as wide as its longest
// line, and no wider than the terminal or BannerMaxCols; a field that does not fit is left out.
// Under NarrowCols it is one line.
func Banner(s Start, cols int, st Style) []string {
	if cols < NarrowCols {
		return []string{paint(st.accent, ansi.Truncate(name, cols, ""))}
	}
	cols = min(cols, BannerMaxCols)
	inner := cols - 4
	var fields []string
	for _, f := range []string{s.Version, s.Commit} {
		if f != "" {
			fields = append(fields, flat(f))
		}
	}
	for len(fields) > 0 && ansi.StringWidth(name+" "+strings.Join(fields, " · ")) > inner {
		fields = fields[:len(fields)-1]
	}
	head := paint(st.accent, name)
	if len(fields) > 0 {
		head += " " + paint(st.dim, strings.Join(fields, " · "))
	}
	dir := flat(s.Dir)
	if ansi.StringWidth(dir) > inner {
		dir = ansi.Truncate("…/"+filepath.Base(dir), inner, "…")
	}
	rows := []string{head, dir}
	if !s.Looking { // not known yet: no placeholder stays in the scrollback
		rows = append(rows, paint(st.dim, brainNames(s, inner)))
	}
	widest := 0
	for _, row := range rows {
		widest = max(widest, ansi.StringWidth(row))
	}
	return Box(rows, min(widest+4, cols), st)
}

// brainNames is the brains of the banner in one line of at most width cells:
// those that do not fit are counted.
func brainNames(s Start, width int) string {
	if len(s.Brains) == 0 {
		return "no brains found"
	}
	for n := len(s.Brains); n > 0; n-- {
		line := flat(strings.Join(s.Brains[:n], " · "))
		if rest := len(s.Brains) - n; rest > 0 {
			line += fmt.Sprintf(" +%d", rest)
		}
		if ansi.StringWidth(line) <= width {
			return line
		}
	}
	return act.Counted(len(s.Brains), false, "brain", "brains")
}

// Prompt is what stands before a line: the folder, then the mark of its route
// in the route's colour.
func Prompt(dir, mark string, st Style) string {
	return paint(st.dim, flat(dir)) + Route(mark, st)
}

// Route is all the input box shows before a line: the route mark in the colour
// of its route, then a space. The folder is on the status line.
func Route(mark string, st Style) string {
	return paint(routeColour(mark, st), mark) + " "
}

// BoxMark is what the input box shows before a line: "›" for every route, in
// the colour of the route of mark. The status line spells the route out, so the
// box does not repeat it (a typed "?x" would read "? ?x").
func BoxMark(mark string, st Style) string {
	return paint(routeColour(mark, st), "›") + " "
}

// routeColour is the colour of a route's mark: shell green, brain accent,
// command cyan, and none for the empty or the running prompt.
func routeColour(mark string, st Style) string {
	switch mark {
	case "$":
		return st.green
	case "?":
		return st.accent
	case "/":
		return st.cyan
	}
	return ""
}

// Echo is a line as it stays in the scrollback, after an empty line: "›", then
// for a shell line (mark "$") its prompt and the line, and for any other the
// line in bold.
func Echo(dir, mark, line string, cols int, st Style) []string {
	head, under, weight := paint(st.accent, "›")+" ", 2, st.bold
	if mark == "$" {
		p := Prompt(dir, mark, st)
		head, under, weight = head+p, under+ansi.StringWidth(p), ""
	}
	// A line wider than the screen is broken at spaces and hangs under its text,
	// as command output does (wrapAt), a word wider than its line cut by cells.
	hang := min(under, cols/2)
	out := []string{""}
	for i, text := range strings.Split(untab(act.Plain(line, false)), "\n") {
		prefix := head
		if i > 0 {
			prefix = strings.Repeat(" ", hang)
		}
		first := cols - ansi.StringWidth(prefix)
		if first < 1 || cols-hang < 1 { // no room: leave the line to the terminal
			out = append(out, prefix+paint(weight, text))
			continue
		}
		for j, l := range wrapAt(first, cols-hang, true, span{weight, text, ""}) {
			if j == 0 {
				l = prefix + l
			} else {
				l = strings.Repeat(" ", hang) + l
			}
			out = append(out, l)
		}
	}
	return out
}

// Side puts the side of the frame at the left of lines of omabrain's own, such
// as the output of a command.
func Side(lines []string, st Style) []string { return edged("│", lines, st) }

// edged puts glyph, in the dim accent, at the left of each line.
func edged(glyph string, lines []string, st Style) []string {
	for i, line := range lines {
		bar := paint(st.edge, glyph)
		if line != "" {
			bar += " "
		}
		lines[i] = bar + line
	}
	return lines
}
