package act

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestLinkPrefixPassesOnlyTheShapeOmabrainWrites(t *testing.T) {
	for _, good := range []string{
		"\x1b]8;;https://example.com/a?b=c&d#e\x1b\\",
		"\x1b]8;;http://a\x1b\\",
		"\x1b]8;;file:///work/a%20b.go\x1b\\",
		"\x1b]8;;file:///\x1b\\",
		LinkEnd,
	} {
		if got := LinkPrefix(good + "text"); got != good {
			t.Errorf("LinkPrefix(%q) = %q, want it whole", good, got)
		}
	}
	for _, bad := range []string{
		"\x1b]8;;javascript:alert(1)\x1b\\",                            // a scheme that is not ours
		"\x1b]8;;ftp://a\x1b\\",                                        // likewise
		"\x1b]8;;HTTP://a\x1b\\",                                       // omabrain writes the scheme in lower case
		"\x1b]8;;http://a\x07",                                         // ended by BEL
		"\x1b]8;id=1;http://a\x1b\\",                                   // with parameters
		"\x1b]8;;http://a b\x1b\\",                                     // a space
		"\x1b]8;;http://a\x1bb\x1b\\",                                  // an ESC inside
		"\x1b]8;;http://a\x01b\x1b\\",                                  // a control character inside
		"\x1b]8;;http://a\x7fb\x1b\\",                                  // DEL inside
		"\x1b]8;;http://\u00e9\x1b\\",                                  // not ASCII
		"\x1b]8;;http://\x1b\\",                                        // no host
		"\x1b]8;;file://host/x\x1b\\",                                  // not a local file
		"\x1b]8;;http://a",                                             // never ended
		"\x1b]8;;http://" + strings.Repeat("a", MaxLinkURI) + "\x1b\\", // too long
		"\x1b]0;title\x07",
	} {
		if got := LinkPrefix(bad); got != "" {
			t.Errorf("LinkPrefix(%q) = %q, want no link", bad, got)
		}
	}
	if !IsLinkStart(LinkStart("http://a")) || IsLinkStart(LinkEnd) {
		t.Error("IsLinkStart tells an opening sequence from the closing one")
	}
}

func TestPlainSGRKeepsLinksOfThatShapeOnly(t *testing.T) {
	open := LinkStart("https://example.com/p")
	in := "a" + open + "b" + LinkEnd + "\x1b]8;;javascript:x\x1b\\c\x1b]0;t\x07d"
	if got, want := PlainSGR(in), "a"+open+"b"+LinkEnd+"cd"; got != want {
		t.Errorf("PlainSGR = %q, want %q", got, want)
	}
	if got := Plain(in, false); got != "abcd" {
		t.Errorf("Plain = %q: it keeps no escape sequence", got)
	}
}

func TestExecuteNamesTheFileOfAPathAction(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "a.txt"), []byte("x\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	tools := FS{Root: root}
	abs := filepath.Join(root, "a.txt")
	for name, c := range map[string]struct {
		action Action
		want   string
	}{
		"a relative read":   {Read{Path: "a.txt"}, abs},
		"an absolute read":  {Read{Path: abs}, abs},
		"a write":           {Write{Path: "new/b.txt", Text: "y\n"}, filepath.Join(root, "new", "b.txt")},
		"a search of a dir": {Search{Pattern: "x", Path: "."}, root},
		"a search of all":   {Search{Pattern: "x"}, ""},
		"a run":             {Run{Cmd: "true"}, ""},
	} {
		if got := Execute(context.Background(), tools, c.action).Abs; got != c.want {
			t.Errorf("%s: Abs = %q, want %q", name, got, c.want)
		}
	}
}
