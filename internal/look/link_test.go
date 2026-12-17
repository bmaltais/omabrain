package look

import (
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/charmbracelet/x/ansi"

	"github.com/bmaltais/omabrain/internal/act"
)

var (
	sgrOrLink = regexp.MustCompile(`\x1b\[[0-9;:]*m|\x1b\]8;;[!-~]*\x1b\\`)
	linkSeq   = regexp.MustCompile(`\x1b\]8;;([!-~]*)\x1b\\`)
)

// checkOurs checks that each line holds no escape sequence but SGR and links,
// no control character, and that its links open and close in turn.
func checkOurs(t *testing.T, lines []string) {
	t.Helper()
	for _, line := range lines {
		rest := sgrOrLink.ReplaceAllString(line, "")
		if strings.IndexFunc(rest, func(r rune) bool { return r < ' ' || r >= 0x7f && r <= 0x9f }) >= 0 {
			t.Errorf("line %q holds a control character that is not SGR or a link", line)
		}
		open := 0
		for _, m := range linkSeq.FindAllStringSubmatch(line, -1) {
			if m[1] == "" {
				open--
			} else {
				open++
			}
			if open < 0 || open > 1 {
				t.Errorf("line %q: its links do not open and close in turn", line)
				break
			}
		}
		if open != 0 {
			t.Errorf("line %q leaves a link open", line)
		}
	}
}

const linkedSay = "Docs: https://example.com/docs/look, (https://example.com/a_(b)), and " +
	"[the terminal look spec, a link text long enough to wrap at forty columns](https://example.com/look).\n" +
	"Not links: ftp://example.com, https:// alone, and `https://example.com/in-code`."

	// linkedResults is one of each action that has a path, one that failed and a run.
func linkedResults(t *testing.T) []act.Result {
	edit := edits(t)[1]
	edit.Abs = "/work/omabrain/middle.txt"
	return []act.Result{
		{Action: act.Read{Path: "internal/term/model.go"}, Abs: "/work/omabrain/internal/term/model.go", Output: "x\n"},
		edit,
		{Action: act.Write{Path: "docs/new file.md", Text: "x\n"}, Abs: "/work/omabrain/docs/new file.md", Output: "wrote 2 bytes to docs/new file.md"},
		{Action: act.Search{Pattern: "link", Path: "internal/look/"}, Abs: "/work/omabrain/internal/look", Output: "a:1:x"},
		{Action: act.Read{Path: "/very/long/path/that/is/wider/than/a/forty/column/screen/file.go"}, Abs: "/very/long/path/that/is/wider/than/a/forty/column/screen/file.go", Output: "x"},
		{Action: act.Read{Path: "gone.go"}, Abs: "/work/omabrain/gone.go", Err: "no such file"},
		{Action: act.Run{Cmd: "curl https://example.com/api"}, Abs: "/work/omabrain/never", Output: "exit 0\nsee https://example.com/out\n", Elapsed: time.Second},
	}
}

func TestLinksAreDrawnByTheColourStyleOnly(t *testing.T) {
	round := act.Round{Answer: act.Answer{Say: linkedSay}, Results: linkedResults(t)}
	colour := Round(round, 100, Colour)
	checkOurs(t, colour)
	out := strings.Join(colour, "\n")
	for _, uri := range []string{
		"file:///work/omabrain/internal/term/model.go", "file:///work/omabrain/middle.txt",
		"file:///work/omabrain/docs/new%20file.md", "file:///work/omabrain/internal/look",
		"https://example.com/docs/look", "https://example.com/a_(b)", "https://example.com/look",
	} {
		if !strings.Contains(out, act.LinkStart(uri)) {
			t.Errorf("no link to %s:\n%s", uri, out)
		}
	}
	// A failed action, a command and its output, code and a scheme that is not
	// http have none.
	for _, uri := range []string{
		"file:///work/omabrain/gone.go", "file:///work/omabrain/never", "https://example.com/api",
		"https://example.com/out", "https://example.com/in-code", "ftp://example.com", "https://",
	} {
		if strings.Contains(out, act.LinkStart(uri)) {
			t.Errorf("a link to %s, which has none:\n%s", uri, out)
		}
	}

	plain := Round(round, 100, Plain)
	if strings.Contains(strings.Join(plain, "\n"), "\x1b") {
		t.Errorf("the plain style has an escape sequence:\n%q", plain)
	}
	// Links add no cell and no character: what is seen is the same.
	for _, cols := range []int{40, 100} {
		c, p := Round(round, cols, Colour), Round(round, cols, Plain)
		for i := range c {
			if ansi.Strip(c[i]) != p[i] {
				t.Fatalf("%d columns: line %d shows %q, plain shows %q", cols, i, ansi.Strip(c[i]), p[i])
			}
		}
		if len(c) != len(p) {
			t.Fatalf("%d columns: %d lines, plain has %d", cols, len(c), len(p))
		}
	}
}

func TestAHostilePathCannotEndALinkEarly(t *testing.T) {
	hostile := "a\x1b]8;;https://evil.example\x07b\x1b\\\u009b.go"
	res := act.Result{Action: act.Read{Path: hostile}, Abs: "/work/" + hostile, Output: "x\n"}
	lines := Round(act.Round{Results: []act.Result{res}}, 80, Colour)
	checkOurs(t, lines)
	out := strings.Join(lines, "\n")
	want := act.LinkStart("file:///work/a%1B%5D8%3B%3Bhttps%3A/evil.example%07b%1B%5C%C2%9B.go")
	if !strings.Contains(out, want) {
		t.Errorf("the link is not the encoded path:\n%q", out)
	}
	if n := strings.Count(out, "\x1b]8;;"); n != 2 || strings.Contains(out, "evil.example\x07") {
		t.Errorf("%d link sequences, want the opening and the closing one:\n%q", n, out)
	}
	if Colour.file("relative/x") != "" || Plain.file("/abs") != "" {
		t.Error("a relative path or the plain style has a link")
	}
}

func TestFileAndWebURIs(t *testing.T) {
	for in, want := range map[string]string{
		"/work/a b.go":   "file:///work/a%20b.go",
		"/work/../etc/x": "file:///etc/x",
		"/work/é;?#%.go": "file:///work/%C3%A9%3B%3F%23%25.go",
		"relative/x":     "",
		"":               "",
		"/" + strings.Repeat("a", act.MaxLinkURI): "",
	} {
		if got := Colour.file(in); got != want {
			t.Errorf("file(%q) = %q, want %q", in, got, want)
		}
	}
	for in, want := range map[string]string{
		"https://example.com/a?b=c&d=e#f":          "https://example.com/a?b=c&d=e#f",
		"HTTP://Example.com/x":                     "http://Example.com/x",
		"https://example.com/a b\nc":               "https://example.com/a%20b%0Ac",
		"https://example.com/a\x1b\\b\x07c\u009bd": "https://example.com/a%1B%5Cb%07c%C2%9Bd",
		"https://example.com/100%/%41%zz":          "https://example.com/100%25/%41%25zz",
		"https://example.com/\"<>`{}|^":            "https://example.com/%22%3C%3E%60%7B%7D%7C%5E",
		"https://exämple.com":                      "https://ex%C3%A4mple.com",
		"https://[::1]:8080/x":                     "https://[::1]:8080/x",
		"javascript:alert(1)":                      "",
		"ftp://example.com":                        "",
		"https://":                                 "",
		"https:///x":                               "",
		"//example.com":                            "",
		"example.com":                              "",
		"https://example.com/" + strings.Repeat("a", act.MaxLinkURI): "",
	} {
		got := Colour.web(in)
		if got != want {
			t.Errorf("web(%q) = %q, want %q", in, got, want)
		}
		if got != "" && act.LinkPrefix(act.LinkStart(got)) == "" {
			t.Errorf("web(%q) = %q, which the print seam would drop", in, got)
		}
		if Plain.web(in) != "" {
			t.Errorf("the plain style links %q", in)
		}
	}
}

func TestBareURLs(t *testing.T) {
	for in, want := range map[string]string{
		"https://example.com/a.":                    "https://example.com/a",
		"http://a.b/c?d=e,f)":                       "http://a.b/c?d=e,f",
		"https://en.wikipedia.org/wiki/Go_(game)":   "https://en.wikipedia.org/wiki/Go_(game)",
		"https://en.wikipedia.org/wiki/Go_(game)).": "https://en.wikipedia.org/wiki/Go_(game)",
		"https://example.com/x**":                   "https://example.com/x",
		"HTTPS://EXAMPLE.COM":                       "HTTPS://EXAMPLE.COM",
		"https://x<y":                               "https://x",
		"https://x\"y":                              "https://x",
		"https://x`y":                               "https://x",
		"https://x y":                               "https://x",
		"https://":                                  "",
		"http://.":                                  "",
		"http:/x":                                   "",
		"ftp://x":                                   "",
	} {
		if got := bareURL(in, 0); got != want {
			t.Errorf("bareURL(%q) = %q, want %q", in, got, want)
		}
	}
	if bareURL("xhttps://a.b", 1) != "" || bareURL("9https://a.b", 1) != "" {
		t.Error("a URL that ends a word is none")
	}
	if got := bareURL("(https://a.b)", 1); got != "https://a.b" {
		t.Errorf("a URL in brackets is %q", got)
	}
}

// A link cut by wrapping is closed before the end of its line and opened again
// on the next one.
func TestALinkCutByWrappingIsClosedAndReopened(t *testing.T) {
	const uri = "https://example.com/look"
	say := "[the terminal look spec, a link text long enough to wrap at forty columns](" + uri + ")"
	lines := Round(act.Round{Answer: act.Answer{Say: say}}, 40, Colour)
	checkOurs(t, lines)
	n := 0
	for _, l := range lines {
		if strings.Contains(l, act.LinkStart(uri)) {
			n++
		}
		if w := ansi.StringWidth(l); w > 40 {
			t.Errorf("line %q is %d wide", l, w)
		}
	}
	if n < 2 {
		t.Errorf("the link is on %d lines, want it opened again on each:\n%q", n, lines)
	}
}

// A brain's words are not to be trusted: URLs found in 200 KB of text must not
// hold up the terminal.
func TestPathologicalURLsAreDrawnQuickly(t *testing.T) {
	const size = 200_000
	fill := func(s string) string { return strings.Repeat(s, size/len(s)) }
	for name, say := range map[string]string{
		"scheme alone, many":     fill("http://. "),
		"one long token":         fill("http://"),
		"closers":                "https://a" + fill(")"),
		"letters":                fill("h"),
		"schemes with a point":   fill("http://."),
		"urls in bold, no end":   fill("**https://a/b "),
		"urls in links, no text": fill("[https://a](https://a) "),
	} {
		t.Run(name, func(t *testing.T) {
			start := time.Now()
			answer(say, 80, Colour)
			if took := time.Since(start); took > 2*time.Second {
				t.Errorf("drawing %d bytes took %v", len(say), took)
			}
		})
	}
}
