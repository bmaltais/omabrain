package look

import (
	"fmt"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/bmaltais/omabrain/internal/act"
)

// maxDiffLines is how many lines of a diff are shown.
const maxDiffLines = 20

// diff is what an edit did: "+A −R" under "⎿", then the removed lines and the
// added ones, each with its line number. The lines that old and new share at
// the start and at the end are left out (docs/terminal-look.md, "Diff view").
func diff(e act.Edited, st Style, full bool) (count string, out []string) {
	removed, added := fileLines(e.Before), fileLines(e.After)
	first := e.At
	for len(removed) > 0 && len(added) > 0 && removed[0] == added[0] {
		removed, added, first = removed[1:], added[1:], first+1
	}
	for len(removed) > 0 && len(added) > 0 && removed[len(removed)-1] == added[len(added)-1] {
		removed, added = removed[:len(removed)-1], added[:len(added)-1]
	}
	width := len(strconv.Itoa(first + max(len(removed), len(added)) - 1))
	hidden := 0
	show := func(colour, sign string, lines []string) {
		for i, line := range lines {
			if !full && len(out) == maxDiffLines {
				hidden += len(lines) - i
				return
			}
			text := sign
			if s := visible(line); s != "" {
				text += " " + s
			}
			out = append(out, "    "+paint(st.dim, fmt.Sprintf("%*d", width, first+i))+" "+paint(colour, text))
		}
	}
	show(st.red, "-", removed)
	show(st.green, "+", added)
	if hidden > 0 {
		out = append(out, "    "+paint(st.dim, act.Hidden(hidden)+" (ctrl+o)"))
	}
	return fmt.Sprintf("+%d −%d", len(added), len(removed)), out
}

// fileLines is the lines of s, each with its newline, so that a line that gains
// or loses one differs.
func fileLines(s string) []string {
	lines := strings.SplitAfter(s, "\n")
	if lines[len(lines)-1] == "" {
		lines = lines[:len(lines)-1]
	}
	return lines
}

// visible is a line of a file as a diff shows it: without its line ending, and
// with "�" for every other control character but a tab. act.Plain would keep
// only the last state of a redrawn line and drop escape sequences, which would
// hide a part of what an edit wrote.
func visible(line string) string {
	line = strings.TrimSuffix(strings.TrimSuffix(line, "\n"), "\r")
	return untab(strings.Map(func(r rune) rune {
		if r != '\t' && unicode.IsControl(r) {
			return utf8.RuneError
		}
		return r
	}, line))
}
