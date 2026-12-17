package term

import (
	"strings"
	"unicode/utf8"

	"github.com/charmbracelet/x/ansi"

	"github.com/bmaltais/omabrain/internal/act"
)

// reset ends every line that is printed, so that no colour runs into the next
// one or into the scrollback.
const reset = "\x1b[m"

// fit is s as it is safe to print above the view: every byte printed there goes
// through it. Bubble Tea works out how many rows a printed line takes from its
// width alone, and when the terminal uses more, the view is drawn over the
// wrong rows (docs/open-questions.md). So the only escape sequences left are
// SGR, tabs are spaces, the column that a wide character cannot use at the right
// edge holds a space, and each line ends with a reset, without trailing spaces.
// Long lines are not broken: the terminal wraps them and can reflow them.
func fit(s string, cols int) string {
	lines := strings.Split(act.PlainSGR(s), "\n")
	for i, line := range lines {
		lines[i] = fitLine(line, cols)
	}
	return strings.Join(lines, "\n")
}

// joinsEmoji reports whether r, followed by rest, only changes how the emoji
// around it are drawn: the emoji variation selector, a skin tone, or a joiner
// before another symbol. Bubble Tea counts an emoji sequence by its parts and a
// terminal draws it 2 cells wide, so fit leaves r out and the parts are drawn
// as counted. A joiner between letters (Indic scripts) stays.
func joinsEmoji(r rune, rest string) bool {
	switch {
	case r == '\ufe0f', r >= 0x1f3fb && r <= 0x1f3ff:
		return true
	case r == '\u200d':
		next, _ := utf8.DecodeRuneInString(rest)
		return next >= 0x2000 && next != utf8.RuneError
	}
	return false
}

// fitLine is fit for one line that holds no control character but tabs, and no
// escape sequence but SGR.
func fitLine(line string, cols int) string {
	var b, held strings.Builder // held: spaces, and what colour follows them, not yet known to be inside the line
	at := 0                     // the cells used so far
	pad := func(n int) {
		held.WriteString(strings.Repeat(" ", n))
		at += n
	}
	for len(line) > 0 {
		if seq := act.SGRPrefix(line); seq != "" {
			line = line[len(seq):]
			if held.Len() > 0 {
				held.WriteString(seq)
			} else {
				b.WriteString(seq)
			}
			continue
		}
		r, n := utf8.DecodeRuneInString(line)
		line = line[n:]
		if joinsEmoji(r, line) {
			continue
		}
		switch r {
		case ' ':
			pad(1)
		case '\t':
			pad(8 - at%8) // tab stops of 8
		default:
			w := ansi.WcWidth.StringWidth(string(r))
			if w > 1 && cols >= w && at%cols+w > cols {
				pad(cols - at%cols)
			}
			b.WriteString(held.String())
			held.Reset()
			b.WriteRune(r)
			at += w
		}
	}
	return b.String() + reset
}
