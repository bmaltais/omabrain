package term

import (
	"math/rand/v2"
	"regexp"
	"slices"
	"strings"
	"testing"
	"unicode"
	"unicode/utf8"

	"github.com/charmbracelet/x/ansi"
)

func TestFit(t *testing.T) {
	for _, c := range []struct {
		name, in, want string // want has no final reset on its lines
		cols           int
	}{
		{"plain text stays", "a b\n  c 漢", "a b\n  c 漢", 80},
		{"tabs go to stops of 8", "\tx\nabc\td\n漢漢\tx", "        x\nabc     d\n漢漢    x", 80},
		{"colour is kept", "\x1b[31mred\x1b[0m \x1b[1;38:5:2mx", "\x1b[31mred\x1b[0m \x1b[1;38:5:2mx", 80},
		{"no other escape sequence", "a\x1b[2Jb\x1b[10;5Hc\x1b]0;title\x07d\x1b[?25le\x1b[>4;2mf\x1bMg", "abcdefg", 80},
		{"no control character", "a\x0bb\x0cc\x07\u009bd", "abcd", 80},
		{"of a redrawn line the last state", "10%\r100%\r\ndone", "100%\ndone", 80},
		{"a colour after the last carriage return loses no text", "abc\r\x1b[0m\ndone", "abc\x1b[0m\ndone", 80},
		{"a redrawn line keeps the colour set before it", "\x1b[31mabc\rde", "\x1b[31mde", 80},
		{"backspace takes a character, not a colour", "ab\x1b[1m\bc", "a\x1b[1mc", 80},
		{"trailing spaces go, coloured ones too", "a  \x1b[31m  \x1b[0m \t\n   ", "a\n", 80},
		{"spaces before text stay, with their colour", "a \x1b[31m b", "a \x1b[31m b", 80},
		{"wide character at the edge", "abc漢漢", "abc 漢漢", 4},
		{"wide character that fits", "ab漢漢", "ab漢漢", 4},
		{"unknown width", "abc漢", "abc漢", 0},
		{"emoji sequences are written as their parts", "\u26a0\ufe0f \U0001f468\u200d\U0001f469 \U0001f44d\U0001f3fd", "\u26a0 \U0001f468\U0001f469 \U0001f44d", 80},
		{"a joiner between letters stays", "\u0915\u094d\u200d\u0937", "\u0915\u094d\u200d\u0937", 80},
		{"a joiner before a coloured symbol goes", "\U0001f468\u200d\x1b[31m\U0001f469", "\U0001f468\x1b[31m\U0001f469", 80},
		{"a soft hyphen takes no row", strings.Repeat("a", 80) + "\u00ad", strings.Repeat("a", 80), 80},
		{"other characters drawn but not counted", "a\u0600\u06dd\u070f\u08e2\u0cf3\ufff9\U000110bd\U00013430\U0001d165b", "ab", 80},
		{"line and paragraph separators are spaces", "a\u2028b\u2029c", "a b c", 80},
		{"Hangul letters are one syllable", "\u1112\u1161\u11ab\u1100\u1173\u11af \u1100\u1161", "\ud55c\uae00 \uac00", 80},
		{"Hangul fillers go", "a\u3164b\uffa0c", "abc", 80},
		{"a disputed width breaks the line", "abc\u261d", "abc\n\u261d", 4},
		{"a disputed width that fits", "ab\u261d", "ab\u261d", 4},
		{"colour goes on after a break", "\x1b[31mabcd \u261d", "\x1b[31mabcd\n\x1b[31m\u261d", 4},
	} {
		want := strings.ReplaceAll(c.want, "\n", reset+"\n") + reset
		if got := fit(c.in, c.cols); got != want {
			t.Errorf("%s: fit(%q, %d) = %q, want %q", c.name, c.in, c.cols, got, want)
		}
	}
}

// The alphabet of the property test: each character with the cells a terminal
// gives it, written down here so that the model below does not ask the library
// that fit asks.
var cellsOf = map[rune]int{
	'a': 1, 'b': 1, 'm': 1, '3': 1, '1': 1, ';': 1, '[': 1, ']': 1, 'H': 1, 'J': 1, '-': 1, ' ': 1, 'é': 1,
	'\u0301': 0, // a combining accent
	'漢':      2, '字': 2, '😀': 2,
	'\u200d': 0, // a joiner that stays
	'☝':      2, // as tmux draws it; Bubble Tea counts 1
}

// shown is what is left to see of the characters of a line: not the variation
// selector, the skin tone, the soft hyphen, or a joiner before a symbol.
func shown(line []rune) string {
	left := slices.DeleteFunc(slices.Clone(line), func(r rune) bool {
		return r == '\ufe0f' || r == '\u00ad' || r >= 0x1f3fb && r <= 0x1f3ff
	})
	var b strings.Builder
	for i, r := range left {
		if r != '\u200d' || i+1 == len(left) || left[i+1] < 0x2000 {
			b.WriteRune(r)
		}
	}
	return b.String()
}

// cells is the width of a character; one that is not in cellsOf is a piece of a
// broken sequence, which is plain ASCII.
func cells(r rune) int {
	if w, ok := cellsOf[r]; ok {
		return w
	}
	return 1
}

// wrapRows is how many rows a terminal of cols columns uses for a line that
// holds only characters and SGR: it walks the cells, and a character that does
// not fit in what is left of a row starts the next one.
func wrapRows(line string, cols int) int {
	rows, col := 1, 0
	for _, r := range ansi.Strip(line) {
		if col+cells(r) > cols {
			rows, col = rows+1, 0
		}
		col += cells(r)
	}
	return rows
}

// teaRows is the count Bubble Tea makes of the same line (insertAbove).
func teaRows(line string, cols int) int {
	if w := ansi.WcWidth.StringWidth(line); w > cols {
		return 1 + (w-1)/cols
	}
	return 1
}

// wantVisible reports whether out is the text of in, with each tab written as
// spaces to the next stop of 8 and a space in a last column that a wide
// character left, and no trailing spaces.
func wantVisible(in, out string, cols int) bool {
	at := 0
	take := func(n int) bool {
		if !strings.HasPrefix(out, strings.Repeat(" ", n)) {
			return false
		}
		out, at = out[n:], at+n
		return true
	}
	for _, r := range strings.TrimRight(in, " \t") {
		if r == '\t' {
			if !take(8 - at%8) {
				return false
			}
			continue
		}
		if cellsOf[r] == 2 && at%cols == cols-1 && !take(1) {
			return false
		}
		got, n := utf8.DecodeRuneInString(out)
		if got != r {
			return false
		}
		out, at = out[n:], at+cellsOf[r]
	}
	return out == ""
}

// onlySGR matches the escape sequences that fit leaves: SGR, and the links of
// the shape that act.LinkPrefix passes.
var onlySGR = regexp.MustCompile(`\x1b\[[0-9;:]*m|\x1b\]8;;[!-~]*\x1b\\`)

var linkSeq = regexp.MustCompile(`\x1b\]8;;([!-~]*)\x1b\\`)

// linkLeftOpen reports whether the last link sequence of line opens a link.
func linkLeftOpen(line string) bool {
	m := linkSeq.FindAllStringSubmatch(line, -1)
	return len(m) > 0 && m[len(m)-1][1] != ""
}

// checkLine checks what holds for every line fit gives, whatever it was given.
func checkLine(t *testing.T, in, line string, cols int) {
	t.Helper()
	rest := onlySGR.ReplaceAllString(line, "")
	switch {
	case !strings.HasSuffix(line, reset):
		t.Fatalf("fit(%q, %d): line %q does not end in a reset", in, cols, line)
	case linkLeftOpen(line):
		t.Fatalf("fit(%q, %d): line %q leaves a link open", in, cols, line)
	case !utf8.ValidString(line) || strings.ContainsFunc(rest, unicode.IsControl):
		t.Fatalf("fit(%q, %d): line %q has a tab, a control character or an escape that is not SGR", in, cols, line)
	case strings.HasSuffix(rest, " "):
		t.Fatalf("fit(%q, %d): line %q ends in a space", in, cols, line)
	case teaRows(line, cols) != wrapRows(line, cols):
		t.Fatalf("fit(%q, %d): line %q takes %d rows, Bubble Tea counts %d", in, cols, line, wrapRows(line, cols), teaRows(line, cols))
	}
}

// A block of package look starts with an empty line, which must reach the screen.
func TestFitKeepsTheEmptyLinesThatSetBlocksApart(t *testing.T) {
	if got, want := fit("\n● a\n\nb\n", 80), reset+"\n● a"+reset+"\n"+reset+"\nb"+reset+"\n"+reset; got != want {
		t.Errorf("fit = %q, want %q", got, want)
	}
}

func TestFitKeepsTheRowCountRight(t *testing.T) {
	text := []string{"a", "b", "m", "3", "1", ";", "[", "]", "H", "J", "-", " ", " ", "é", "\u0301", "漢", "字", "😀", "\t",
		// Variation selector, skin tone, soft hyphen, and joiners: before a
		// symbol, before a letter, before a coloured symbol, and alone.
		"\ufe0f", "\U0001f3fd", "\u00ad", "\u200d😀", "\u200da", "\u200d\x1b[31m字", "\u200d"}
	colour := []string{"\x1b[31m", "\x1b[1m", "\x1b[m", "\x1b[0m", "\x1b[38;5;252m",
		// A link and its end: they take no cell, and each line closes its own.
		"\x1b]8;;http://a/b\x1b\\", "\x1b]8;;file:///a%20b\x1b\\", "\x1b]8;;\x1b\\"}
	// Whole sequences that move, erase or name something.
	other := []string{"\x1b[2J", "\x1b[10;5H", "\x1b[3A", "\x1b[K", "\x1b[?25l", "\x1b7", "\x1bM", "\x1b]0;a title\x07", "\x07",
		// Links of a shape that omabrain does not write.
		"\x1b]8;;javascript:alert(1)\x1b\\", "\x1b]8;;http://a\x07", "\x1b]8;id=1;http://a\x1b\\", "\x1b]8;;http://a b\x1b\\",
		"\x1b]8;;file:///a\u00e9\x1b\\", "\x00", "\x0b", "\x7f"}
	// Pieces of sequences and bytes that are no text, and what redraws a line.
	// The symbol of disputed width is here because it breaks its line.
	junk := []string{"\x1b", "\x1b[", "\x1b]", "\x1bP", "\u009b", "\xf0", "☝", "\x1b[?1049h", "\x1b[?1049l"}
	rng := rand.New(rand.NewPCG(1, 2))
	pick := func(from []string) string { return from[rng.IntN(len(from))] }
	for i := range 6000 {
		cols := 1 + rng.IntN(120)
		if i%3 == 0 {
			cols = 1 + rng.IntN(12) // many wraps
		}
		dirty := i%2 == 1
		var in strings.Builder
		var visible []string // the text of each line, what fit must keep
		var line []rune      // the characters of the line so far
		redrawn := false     // after a CR, the next character starts the line afresh
		// A terminal one column wide cannot show a wide character.
		fits := func(s string) string {
			if cols == 1 && strings.ContainsFunc(s, func(r rune) bool { return cellsOf[r] == 2 }) {
				return "a"
			}
			return s
		}
		for range rng.IntN(200) {
			switch n := rng.IntN(20); {
			case n == 0:
				in.WriteString("\n")
				visible = append(visible, shown(line))
				line, redrawn = nil, false
			case n < 3:
				in.WriteString(pick(colour))
			case n < 5:
				in.WriteString(pick(other))
			case n < 7 && dirty:
				in.WriteString(fits(pick(junk)))
			case n == 7:
				in.WriteString("\r")
				redrawn = true
			case n == 8:
				in.WriteString("\b")
				if !redrawn && len(line) > 0 {
					line = line[:len(line)-1]
				}
			default:
				s := fits(pick(text))
				in.WriteString(s)
				if redrawn {
					line, redrawn = nil, false
				}
				line = append(line, []rune(ansi.Strip(s))...)
			}
		}
		visible = append(visible, shown(line))
		out := strings.Split(fit(in.String(), cols), "\n")
		for _, l := range out {
			checkLine(t, in.String(), l, cols)
		}
		if dirty {
			continue // junk may eat the text around it, as in a terminal
		}
		want, got := trimEmpty(visible), trimEmpty(out)
		if len(got) != len(want) {
			t.Fatalf("fit(%q, %d) shows %q, want the lines %q", in.String(), cols, got, want)
		}
		for j := range want {
			if !wantVisible(want[j], got[j], cols) {
				t.Fatalf("fit(%q, %d): line %d of %q does not show %q", in.String(), cols, j, got, want[j])
			}
		}
	}
}

// trimEmpty takes the colour and the trailing blanks off each line, then the
// empty lines off both ends; TestFitKeepsTheEmptyLinesThatSetBlocksApart checks
// those.
func trimEmpty(lines []string) []string {
	var out []string
	for _, l := range lines {
		out = append(out, strings.TrimRight(ansi.Strip(l), " \t"))
	}
	for len(out) > 0 && out[0] == "" {
		out = out[1:]
	}
	for len(out) > 0 && out[len(out)-1] == "" {
		out = out[:len(out)-1]
	}
	return out
}
