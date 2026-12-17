package act

import "strings"

// DetailLines is how many lines of a run's output a round's text shows.
const DetailLines = 8

// Text is the round as -p prints it: what the brain said, then one line for
// each action and its result, with a run's output under its line. It has no
// final newline, and is "" for a round that said and did nothing. The terminal
// draws the same round as blocks (package look), with the same fold. What the
// brain or a tool wrote is made plain, so that it cannot colour or hide a line.
func (r Round) Text() string {
	var lines []string
	if say := strings.TrimSpace(Plain(r.Answer.Say, false)); say != "" {
		lines = append(lines, say)
	}
	for _, res := range r.Results {
		lines = append(lines, "  "+Plain(res.Line(), false))
		if detail := res.Detail(DetailLines); detail != "" {
			lines = append(lines, "    "+strings.ReplaceAll(detail, "\n", "\n    "))
		}
	}
	return strings.Join(lines, "\n")
}
