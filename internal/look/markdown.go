package look

import (
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"
)

// The markdown of a brain's words (docs/terminal-look.md, "Answer"): headings,
// bold, code, fences, lists, quotes and links. What it does not know is printed
// as it came, and so is a mark that may be something else, such as the stars of
// "src/**/*.go".

var (
	fenceOpen = regexp.MustCompile("^(```+|~~~+)")
	// An ordered marker has 1 to 3 digits: CommonMark allows 9, but "14833. Placing"
	// is a sentence that starts with a number, and drawn as a list item it hangs
	// under its words, 7 cells deeper than an answer does.
	listItem   = regexp.MustCompile(`^([-*+]|[0-9]{1,3}[.)])( +|$)`)
	heading    = regexp.MustCompile(`^#{1,6} +`)
	headingEnd = regexp.MustCompile(`( +#+)? *$`)
	thematic   = regexp.MustCompile(`^(\*( *\*){2,}|-( *-){2,}|_( *_){2,}) *$`)
)

// maxQuotes is how deep quotes are drawn; a ">" past it is text. Each level is
// a call of markdown, so a line of ">" must not set their number.
const maxQuotes = 8

// markdown draws lines of markdown, wrapped at width cells. A list item and a
// line that is indented hang under their text. base is the colour of all of it:
// none, or dim inside a quote. quotes is how many quotes the lines are inside.
func markdown(lines []string, width int, base string, quotes int, st Style) []string {
	var out []string
	col := 0 // where the text of the list item begins, 0 outside a list
	for i := 0; i < len(lines); i++ {
		text := strings.TrimLeft(lines[i], " ")
		indent := lines[i][:len(lines[i])-len(text)]
		if text == "" {
			out = append(out, "")
			continue
		}
		if indent == "" {
			col = 0
		}
		item := listItem.FindString(text)
		rule := thematic.MatchString(text)
		indentedCode := len(indent) >= col+4 && (item == "" || col == 0)
		if indentedCode || rule || strings.HasPrefix(text, "|") { // a table too
			out = append(out, paint(base, lines[i]))
			continue
		}
		if strings.HasPrefix(text, ">") && quotes < maxQuotes {
			var quoted []string
			for ; i < len(lines); i++ {
				q, ok := strings.CutPrefix(strings.TrimLeft(lines[i], " "), ">")
				if !ok {
					break
				}
				quoted = append(quoted, strings.TrimPrefix(q, " "))
			}
			i--
			for _, line := range markdown(quoted, width-len(indent)-2, st.dim, quotes+1, st) {
				out = append(out, indent+marked(paint(st.dim, ">"), line))
			}
			continue
		}

		lead := indent + item
		text = text[len(item):]
		if item != "" {
			col = len(lead)
		}
		first, rest := paint(base, lead), strings.Repeat(" ", len(lead))
		var block []string
		if fence := opens(text); fence != "" {
			// The lines stay whole, so that they can be copied. A fence that
			// is never closed runs to the end.
			for i++; i < len(lines) && !closes(lines[i], fence, len(lead)); i++ {
				block = append(block, marked(paint(st.dim, "│"), paint(base, dedent(lines[i], len(lead)))))
			}
			if len(block) == 0 {
				block = []string{paint(st.dim, "│")}
			}
		} else {
			colour := base
			if h := heading.FindString(text); h != "" && h != text {
				text, colour = headingEnd.ReplaceAllString(text[len(h):], ""), both(base, st.bold)
			}
			block = wrap(width-len(lead), inline(text, colour, false, st)...)
		}
		for j, line := range block {
			if j == 0 {
				out = append(out, first+line)
			} else {
				out = append(out, rest+line)
			}
		}
	}
	return out
}

// marked is a line after its mark, and the mark alone for an empty line.
func marked(mark, line string) string {
	if line == "" {
		return mark
	}
	return mark + " " + line
}

// opens is the fence that text opens a code block with, or "". A line of code
// between backticks is not one.
func opens(text string) string {
	fence := fenceOpen.FindString(text)
	if strings.HasPrefix(fence, "`") && strings.Contains(text[len(fence):], "`") {
		return ""
	}
	return fence
}

// closes reports whether line ends the code block of fence, which is indented
// by indent cells.
func closes(line, fence string, indent int) bool {
	text := strings.TrimLeft(line, " ")
	return len(line)-len(text) <= indent+3 && strings.HasPrefix(text, fence) &&
		strings.TrimRight(strings.TrimLeft(text, fence[:1]), " ") == ""
}

// dedent takes up to n spaces from the start of line.
func dedent(line string, n int) string {
	for ; n > 0 && strings.HasPrefix(line, " "); n-- {
		line = line[1:]
	}
	return line
}

// inline is the text of a line as spans: code, bold and links without their
// marks. In the text of a link (linked) there are no more links.
//
// A line may be hostile, so no mark is searched for twice: that would make the
// time grow with the square of its length.
func inline(s, base string, linked bool, st Style) []span {
	var out []span
	var shut map[int]int // the brackets of s, found at the first "["
	open := false        // whether bold text had no end, so none after it has
	from := 0
	for i := 0; i < len(s); {
		var found []span
		n, skip := 0, 1
		switch s[i] {
		case '`':
			var code string
			if code, n = codeSpan(s[i:]); n > 0 {
				found = []span{{both(base, st.cyan), code, ""}}
			}
			skip = run(s[i:])
		case '*':
			skip = run(s[i:])
			if !open && opensBold(s, i) {
				if end := boldEnd(s, i+2); end >= 0 {
					found, n = inline(s[i+2:end], both(base, st.bold), linked, st), end+2-i
				} else {
					open = true
				}
			}
		case 'h', 'H':
			if !linked {
				if url := bareURL(s, i); url != "" {
					found, n = []span{{base, url, st.web(url)}}, len(url)
				}
			}
		case '[':
			if !linked {
				if shut == nil {
					shut = brackets(s)
				}
				found, n = link(s, i, shut, base, st)
			}
		}
		if n == 0 {
			i += skip
			continue
		}
		out = append(append(out, span{base, s[from:i], ""}), found...)
		i += n
		from = i
	}
	return append(out, span{base, s[from:], ""})
}

// run is how many times the first byte of s repeats at its start.
func run(s string) int {
	return len(s) - len(strings.TrimLeft(s, s[:1]))
}

// codeSpan is the code that s starts with, between two runs of backticks of one
// length, and the bytes it takes; 0 when its run has no second one.
func codeSpan(s string) (code string, n int) {
	ticks := run(s)
	for i := ticks; i < len(s); {
		if s[i] != '`' {
			i++
			continue
		}
		if run(s[i:]) == ticks {
			code = s[ticks:i]
			// One space inside each end sets a backtick of the code apart.
			if strings.HasPrefix(code, " ") && strings.HasSuffix(code, " ") && strings.TrimSpace(code) != "" {
				code = code[1 : len(code)-1]
			}
			return code, i + ticks
		}
		i += run(s[i:])
	}
	return "", 0
}

// opensBold reports whether the stars at i can open bold text: two of them,
// after nothing, a space, a bracket or a quote, and before a word. The stars of
// a path or a power ("a/**", "2**10") cannot.
func opensBold(s string, i int) bool {
	if run(s[i:]) != 2 || i+2 == len(s) || s[i+2] == ' ' || s[i+2] == '/' {
		return false
	}
	before, _ := utf8.DecodeLastRuneInString(s[:i])
	return i == 0 || unicode.IsSpace(before) || strings.ContainsRune(`([{"'“‘«—`, before)
}

// boldEnd is where the stars that close the bold text from from are, or -1.
// Stars inside code do not count.
func boldEnd(s string, from int) int {
	for i := from; i < len(s); {
		switch s[i] {
		case '`':
			if _, n := codeSpan(s[i:]); n > 0 {
				i += n
			} else {
				i += run(s[i:])
			}
		case '*':
			n := run(s[i:])
			if n == 2 && i > from && s[i-1] != ' ' && s[i-1] != '/' {
				after, _ := utf8.DecodeRuneInString(s[i+2:])
				if after != '/' && after != '_' && !unicode.IsLetter(after) && !unicode.IsDigit(after) {
					return i
				}
			}
			i += n
		default:
			i++
		}
	}
	return -1
}

// link is "[text](url)" at i as its text and then the URL dim, and the bytes it
// takes; 0 when it is none: an image, or an index such as "m[k](x)". shut is
// brackets(s).
func link(s string, i int, shut map[int]int, base string, st Style) ([]span, int) {
	if before, _ := utf8.DecodeLastRuneInString(s[:i]); i > 0 &&
		(strings.ContainsRune("!_])", before) || unicode.IsLetter(before) || unicode.IsDigit(before)) {
		return nil, 0
	}
	mid, ok := shut[i]
	if !ok || !strings.HasPrefix(s[mid+1:], "(") {
		return nil, 0
	}
	end, ok := shut[mid+1]
	if !ok {
		return nil, 0
	}
	text, url := s[i+1:mid], s[mid+2:end]
	if url == "" {
		return nil, 0
	}
	uri := st.web(url)
	if text == "" || text == url {
		return []span{{base, url, uri}}, end + 1 - i
	}
	words := inline(text, base, true, st)
	for k := range words {
		words[k].link = uri
	}
	return append(words, span{base, " ", ""}, span{both(base, st.dim), url, uri}), end + 1 - i
}

// bareURL is the http or https URL that s has at i, written as in a sentence,
// or "". It starts a word, and runs to a space, a control character or one of
// <, >, \" and a backtick, less the punctuation that ends a sentence and a
// closing bracket that has no opening one in it. It is found in one pass: the
// brackets are counted once and then given back as they are cut.
func bareURL(s string, i int) string {
	rest := s[i:]
	scheme := 0
	for _, p := range []string{"https://", "http://"} {
		if len(rest) >= len(p) && strings.EqualFold(rest[:len(p)], p) {
			scheme = len(p)
			break
		}
	}
	if scheme == 0 {
		return ""
	}
	if before, _ := utf8.DecodeLastRuneInString(s[:i]); i > 0 && (unicode.IsLetter(before) || unicode.IsDigit(before) || before == '_') {
		return ""
	}
	end := strings.IndexFunc(rest, func(r rune) bool {
		return unicode.IsSpace(r) || unicode.IsControl(r) || strings.ContainsRune("<>\"`", r)
	})
	if end < 0 {
		end = len(rest)
	}
	url := rest[:end]
	const closers, openers = ")]}", "([{"
	var open, shut [3]int
	for k := 0; k < len(url); k++ {
		if n := strings.IndexByte(openers, url[k]); n >= 0 {
			open[n]++
		} else if n := strings.IndexByte(closers, url[k]); n >= 0 {
			shut[n]++
		}
	}
	for len(url) > scheme {
		last := url[len(url)-1]
		if n := strings.IndexByte(closers, last); n >= 0 {
			if shut[n] <= open[n] {
				break
			}
			shut[n]--
		} else if strings.IndexByte(".,;:!?'*", last) < 0 {
			break
		}
		url = url[:len(url)-1]
	}
	if len(url) == scheme {
		return ""
	}
	return url
}

// brackets is where each "[" and "(" of s is closed, found in one pass. A "("
// with a space before its ")" is left out, as no URL holds one.
func brackets(s string) map[int]int {
	shut := map[int]int{}
	var square, round []int // those still open
	for i := 0; i < len(s); i++ {
		switch s[i] {
		case '[':
			square = append(square, i)
		case ']':
			if n := len(square); n > 0 {
				shut[square[n-1]], square = i, square[:n-1]
			}
		case '(':
			round = append(round, i)
		case ')':
			if n := len(round); n > 0 {
				shut[round[n-1]], round = i, round[:n-1]
			}
		case ' ':
			round = round[:0]
		}
	}
	return shut
}

// both is the SGR parameters of two names of the palette at once.
func both(a, b string) string {
	switch {
	case a == "" || a == b:
		return b
	case b == "":
		return a
	}
	return a + ";" + b
}
