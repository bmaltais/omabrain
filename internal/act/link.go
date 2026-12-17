package act

import "strings"

// The hyperlink of a terminal is an OSC 8 sequence: ESC ] 8 ; ; URI ESC \
// before the text, and the same with no URI after it. Only the one shape that
// omabrain writes passes (LinkPrefix), so that text from outside cannot name a
// link, end a sequence early or smuggle a control character in (docs/terminal-look.md,
// "Links").
const (
	linkIntro = "\x1b]8;;"
	linkTerm  = "\x1b\\"

	// LinkEnd closes a link.
	LinkEnd = linkIntro + linkTerm

	// MaxLinkURI is the longest URI of a link: terminals and multiplexers drop
	// or cut longer ones.
	MaxLinkURI = 2000
)

// LinkStart opens a link to uri, which must be one that LinkPrefix lets pass.
func LinkStart(uri string) string { return linkIntro + uri + linkTerm }

// LinkPrefix is the link sequence that s starts with, or "". An opening one has
// no parameters, ends in ESC and a backslash (not BEL), is at most MaxLinkURI
// long, holds only the printable ASCII characters but the space, and is a
// file, http or https URI. Anything else is no link.
func LinkPrefix(s string) string {
	rest, ok := strings.CutPrefix(s, linkIntro)
	if !ok {
		return ""
	}
	if strings.HasPrefix(rest, linkTerm) {
		return LinkEnd
	}
	n := 0
	for n < len(rest) && n <= MaxLinkURI && rest[n] > ' ' && rest[n] < 0x7f {
		n++
	}
	uri := rest[:n]
	if n > MaxLinkURI || !strings.HasPrefix(rest[n:], linkTerm) || !linkable(uri) {
		return ""
	}
	return LinkStart(uri)
}

// linkable reports whether uri is one that a link may name.
func linkable(uri string) bool {
	for _, scheme := range []string{"file:///", "http://", "https://"} {
		if strings.HasPrefix(uri, scheme) && (len(uri) > len(scheme) || scheme == "file:///") {
			return true
		}
	}
	return false
}

// IsLinkStart reports whether seq, a LinkPrefix result, opens a link.
func IsLinkStart(seq string) bool { return len(seq) > len(LinkEnd) }

// SeqPrefix is the sequence that s starts with and that stays in text printed
// above the view: an SGR one or a link. Or "".
func SeqPrefix(s string) string {
	if seq := SGRPrefix(s); seq != "" {
		return seq
	}
	return LinkPrefix(s)
}
