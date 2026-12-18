package look

// The text of a round while it arrives (docs/terminal-look.md, "Streaming"):
// the brain's thinking, dim, and its words, in the answer's style.

import (
	"strings"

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
