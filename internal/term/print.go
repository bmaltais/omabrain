package term

import (
	"strings"
	"unicode"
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
// SGR and the links of the shape act.LinkPrefix lets pass (they take no cell,
// and each line closes its own), tabs are spaces, the column that a wide character cannot use at the right
// edge holds a space, and each line ends with a reset, without trailing spaces.
// Long lines are not broken, so that the terminal wraps them and can reflow
// them; the one exception is a line with a character of widthDisputed.
func fit(s string, cols int) string {
	lines := strings.Split(act.PlainSGR(s), "\n")
	for i, line := range lines {
		lines[i] = fitLine(line, cols)
	}
	return strings.Join(lines, "\n")
}

// The characters that Bubble Tea and a terminal count differently, measured over
// every code point in tmux 3.8a.
var (
	// drawnUncounted count 0 cells and are drawn in 1: the soft hyphen, the
	// number signs of Arabic and other scripts, and more format characters.
	drawnUncounted = &unicode.RangeTable{
		R16: []unicode.Range16{{0x00ad, 0x00ad, 1}, {0x0600, 0x0605, 1}, {0x06dd, 0x06dd, 1}, {0x070f, 0x070f, 1},
			{0x0890, 0x0891, 1}, {0x08e2, 0x08e2, 1}, {0x0cf3, 0x0cf3, 1}, {0xfff9, 0xfffb, 1}, {0xfffe, 0xffff, 1}},
		R32: []unicode.Range32{{0x110bd, 0x110bd, 1}, {0x110cd, 0x110cd, 1}, {0x13430, 0x1343f, 1},
			{0x1d165, 0x1d166, 1}, {0x1d16d, 0x1d172, 1}},
		LatinOffset: 1,
	}
	// widthDisputed count 1 cell; tmux draws them in 2, and glibc says 1 for
	// most of them, so no one width is right in every terminal.
	widthDisputed = &unicode.RangeTable{
		R16: []unicode.Range16{{0x261d, 0x261d, 1}, {0x26f9, 0x26f9, 1}, {0x270c, 0x270d, 1}, {0x3248, 0x324f, 1}},
		R32: []unicode.Range32{{0x1f3cb, 0x1f3cc, 1}, {0x1f574, 0x1f575, 1}, {0x1f590, 0x1f590, 1}},
	}
)

func disputed(r rune) bool { return unicode.Is(widthDisputed, r) }

// asWritten is what fit writes for r, and -1 leaves r out. Besides
// drawnUncounted it leaves out the emoji variation selector and the skin tones:
// Bubble Tea counts an emoji sequence by its parts and a terminal draws it 2
// cells wide, so only the parts are written. The line and paragraph separators,
// drawn in 1 cell and counted as none, are spaces.
func asWritten(r rune) rune {
	switch {
	case r == '\u2028' || r == '\u2029':
		return ' '
	case r == '\ufe0f', r >= 0x1f3fb && r <= 0x1f3ff, unicode.Is(drawnUncounted, r):
		return -1
	case r == '\u3164' || r == '\uffa0': // Hangul fillers: counted, not drawn
		return -1
	}
	return r
}

// composeHangul writes a syllable that is given as its letters (as macOS writes
// file names) as the one character it is: Bubble Tea counts a vowel or a final
// letter as 1 cell, and a terminal draws it inside the syllable's 2.
func composeHangul(s string) string {
	var out []rune
	for _, r := range s {
		if n := len(out); n > 0 {
			switch p := out[n-1]; {
			case p >= 0x1100 && p <= 0x1112 && r >= 0x1161 && r <= 0x1175:
				out[n-1] = 0xac00 + ((p-0x1100)*21+r-0x1161)*28
				continue
			case p >= 0xac00 && p <= 0xd7a3 && (p-0xac00)%28 == 0 && r >= 0x11a8 && r <= 0x11c2:
				out[n-1] = p + r - 0x11a7
				continue
			}
		}
		out = append(out, r)
	}
	return string(out)
}

// joinsSymbol reports whether a joiner before rest makes one emoji of the
// symbols around it, so that fit leaves it out. A joiner between letters (Indic
// scripts) stays. A colour between the two does not part them on screen.
func joinsSymbol(rest string) bool {
	for seq := act.SeqPrefix(rest); seq != ""; seq = act.SeqPrefix(rest) {
		rest = rest[len(seq):]
	}
	next, _ := utf8.DecodeRuneInString(rest)
	return next >= 0x2000 && next != utf8.RuneError
}

// closing ends the link that is open when open is not empty.
func closing(open string) string {
	if open == "" {
		return ""
	}
	return act.LinkEnd
}

// fitLine is fit for one line that holds no control character but tabs, and no
// escape sequence but SGR and links. A link that the line leaves open is closed
// at its end, so that none runs into the next line or the scrollback; one that a
// break of the line cuts is closed before the break and opened again after it.
func fitLine(line string, cols int) string {
	line = composeHangul(strings.Map(asWritten, line))
	// A line with a disputed character is broken before it fills the width at
	// the wider count, so that it takes one row in every terminal.
	split := strings.ContainsFunc(line, disputed)
	var b, held strings.Builder // held: spaces, and what colour follows them, not yet known to be inside the line
	var colour strings.Builder  // every SGR so far, to take up again after a break
	var link, inB string        // the link the input is in, and the one that b is in: "" or its opening sequence
	at := 0                     // the cells used so far
	pad := func(n int) {
		held.WriteString(strings.Repeat(" ", n))
		at += n
	}
	for len(line) > 0 {
		if seq := act.SeqPrefix(line); seq != "" {
			line = line[len(seq):]
			if strings.HasPrefix(seq, "\x1b]") {
				link = ""
				if act.IsLinkStart(seq) {
					link = seq
				}
			} else {
				colour.WriteString(seq)
			}
			if held.Len() > 0 {
				held.WriteString(seq)
			} else {
				b.WriteString(seq)
				inB = link
			}
			continue
		}
		r, n := utf8.DecodeRuneInString(line)
		line = line[n:]
		if r == '\u200d' && joinsSymbol(line) {
			continue
		}
		switch r {
		case ' ':
			pad(1)
		case '\t':
			pad(8 - at%8) // tab stops of 8
		default:
			w := ansi.WcWidth.StringWidth(string(r))
			if split && disputed(r) {
				w = 2
			}
			switch {
			case split && cols >= w && at+w > cols:
				b.WriteString(closing(inB) + reset + "\n" + colour.String() + link)
				held.Reset()
				at, inB = 0, link
			case w > 1 && cols >= w && at%cols+w > cols:
				pad(cols - at%cols)
			}
			b.WriteString(held.String())
			held.Reset()
			inB = link
			b.WriteRune(r)
			at += w
		}
	}
	return b.String() + closing(inB) + reset
}
