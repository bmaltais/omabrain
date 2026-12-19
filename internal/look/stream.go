package look

// The text of a round while it arrives (docs/terminal-look.md, "Streaming"):
// the brain's thinking, dim, and its words, in the answer's style.

import (
	"strings"

	"github.com/charmbracelet/x/ansi"

	"github.com/bmaltais/omabrain/internal/act"
)

// Thinking is the lines of a brain's thinking, dim, behind the gutter of the
// brain's words, wrapped to cols. It is what a round keeps above it when
// thinking is shown, and what Stream draws first.
func Thinking(text string, cols int, st Style) []string {
	text = strings.Trim(act.Plain(text, false), "\n")
	if strings.TrimSpace(text) == "" {
		return nil
	}
	var out []string
	for _, line := range strings.Split(untab(text), "\n") {
		line = strings.TrimRight(line, " ")
		if line == "" {
			out = append(out, "")
			continue
		}
		out = append(out, wrap(max(cols-2, 1), span{st.dim, line, ""})...)
	}
	return edged("▎", out, st)
}

// Stream is the rows of the live area for the text that is arriving: the
// thinking, then the say, the last room rows of them (the fit rule). It is
// nil when there is no text yet or no room.
func Stream(thinking, say string, cols, room int, st Style) []string {
	if room < 1 {
		return nil
	}
	lines := Thinking(thinking, cols, st)
	say = blankStart.ReplaceAllString(strings.TrimRight(act.Plain(say, false), " \t\n"), "")
	if say != "" {
		lines = append(lines, edged("▎", answer(say, cols-2, st), st)...)
	}
	if len(lines) > room {
		lines = lines[len(lines)-room:]
	}
	return lines
}

// RunStream is the bounded tail of a command's output while it runs, in the
// live area. The finished action still prints its result to the scrollback.
func RunStream(output string, cols, room int, st Style) []string {
	if room < 1 {
		return nil
	}
	output = strings.TrimRight(act.Plain(output, false), "\n")
	if output == "" {
		return nil
	}
	lines := strings.Split(untab(output), "\n")
	header := room > 1
	keep := room
	if header {
		keep--
	}
	if len(lines) > keep {
		lines = lines[len(lines)-keep:]
	}
	rows := make([]string, 0, len(lines)+1)
	if header {
		rows = append(rows, "  "+paint(st.dim, "⎿ running"))
	}
	indent := min(4, max(cols-3, 0))
	width := max(cols-2-indent, 1)
	for _, line := range lines {
		rows = append(rows, strings.Repeat(" ", indent)+paint(st.dim, ansi.Truncate(line, width, "…")))
	}
	if len(rows) > room {
		rows = rows[len(rows)-room:]
	}
	return edged("▎", rows, st)
}
