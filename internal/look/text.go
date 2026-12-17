package look

import (
	"strings"

	"github.com/charmbracelet/x/ansi"

	"github.com/bmaltais/omabrain/internal/act"
)

// Text is the output of a command of omabrain, in lines that fit cols: each
// line of text is broken at spaces, and the lines that follow the first hang
// (docs/terminal-look.md, "Command output"). A line that has a gap of two
// spaces or more after its first words, as "/cost     this session's
// spending" has, hangs under what follows the gap; any other line hangs 2
// cells in from its own indent. A word wider than the room is cut into pieces that fill
// whole lines, each hanging. dim draws every line dim.
func Text(text string, cols int, dim bool, st Style) []string {
	colour := ""
	if dim {
		colour = st.dim
	}
	if text == "" {
		return nil
	}
	var out []string
	for _, line := range strings.Split(untab(act.Plain(text, false)), "\n") {
		out = append(out, hanging(strings.TrimRight(line, " "), cols, colour)...)
	}
	return out
}

// hanging breaks one line, as Text says. The prefix is what stays on the first
// line before the text that is broken: the indent, and the words before a gap.
func hanging(line string, cols int, colour string) []string {
	body := strings.TrimLeft(line, " ")
	prefix := line[:len(line)-len(body)]
	hang := len(prefix) + 2
	if i := strings.Index(body, "  "); i > 0 {
		rest := strings.TrimLeft(body[i:], " ")
		// On a narrow screen the text under the gap would have no room.
		if rest != "" && ansi.StringWidth(prefix)+i < cols/2 {
			prefix = line[:len(line)-len(rest)]
			body, hang = rest, ansi.StringWidth(prefix)
		}
	}
	if body == "" {
		return []string{""}
	}
	width := ansi.StringWidth(prefix)
	if width >= cols { // no room for the prefix: leave the line to the terminal
		return []string{paint(colour, line)}
	}
	hang = min(hang, cols/2)
	var out []string
	for i, l := range wrapAt(cols-width, cols-hang, true, span{colour, body, ""}) {
		if i == 0 {
			out = append(out, paint(colour, prefix)+l)
		} else {
			out = append(out, strings.Repeat(" ", hang)+l)
		}
	}
	return out
}

// Table is a table of text that has columns already, cut to cols: a line wider
// than the screen ends in "…", so that no row is broken in two.
func Table(text string, cols int) []string {
	if text == "" {
		return nil
	}
	var out []string
	for _, line := range strings.Split(untab(act.Plain(text, false)), "\n") {
		line = strings.TrimRight(line, " ")
		if ansi.StringWidth(line) > cols {
			line = ansi.Truncate(line, cols, "…")
		}
		out = append(out, line)
	}
	return out
}
