package term

import "testing"

func TestPrintable(t *testing.T) {
	for _, c := range []struct {
		name, in, want string
		cols           int
	}{
		{"plain text stays", "a b\n  c 漢", "a b\n  c 漢", 80},
		{"tabs go to stops of 8", "\tx\nabc\td", "        x\nabc     d", 80},
		{"no escape sequence", "\x1b[31mred\x1b[0m \x1b[2Jgone", "red gone", 80},
		{"no control character", "a\x0bb\x0cc\x07", "abc", 80},
		{"of a redrawn line the last state", "10%\r100%\r\ndone", "100%\ndone", 80},
		{"wide character at the edge", "abc漢漢", "abc 漢漢", 4},
		{"wide character that fits", "ab漢漢", "ab漢漢", 4},
		{"unknown width", "abc漢", "abc漢", 0},
	} {
		if got := printable(c.in, c.cols); got != c.want {
			t.Errorf("%s: printable(%q, %d) = %q, want %q", c.name, c.in, c.cols, got, c.want)
		}
	}
}
