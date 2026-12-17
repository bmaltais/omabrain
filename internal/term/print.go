package term

import (
	"strings"

	"github.com/charmbracelet/x/ansi"

	"github.com/bmaltais/omabrain/internal/act"
)

// printable is s as it is safe to print above the view. Bubble Tea works out
// how many rows a printed line takes from its width alone, and when the
// terminal uses more, the view is drawn over the wrong rows
// (docs/open-questions.md). So the text is plain, with no escape sequence or
// control character that could move the cursor, tabs are spaces, and the
// column that a wide character cannot use at the right edge holds a space.
func printable(s string, cols int) string {
	lines := strings.Split(act.Plain(s, false), "\n")
	for i, line := range lines {
		lines[i] = evenRows(line, cols)
	}
	return strings.Join(lines, "\n")
}

// evenRows writes the tabs of a line as spaces, to stops of 8, and fills the
// last column of a row before a wide character that moves to the next one.
func evenRows(line string, cols int) string {
	var b strings.Builder
	at := 0 // the cells written so far
	pad := func(n int) {
		b.WriteString(strings.Repeat(" ", n))
		at += n
	}
	for _, r := range line {
		if r == '\t' {
			pad(8 - at%8)
			continue
		}
		w := ansi.WcWidth.StringWidth(string(r))
		if w > 1 && cols >= w && at%cols+w > cols {
			pad(cols - at%cols)
		}
		b.WriteRune(r)
		at += w
	}
	return b.String()
}
