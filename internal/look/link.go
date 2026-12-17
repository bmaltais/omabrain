package look

import (
	"path/filepath"
	"strings"

	"github.com/bmaltais/omabrain/internal/act"
)

// Links (docs/terminal-look.md, "Links"): the terminal's own hyperlink, OSC 8,
// round the path of a Read, Edit, Write or Search block, round the path of the
// transcript and round the http and https URLs of an answer. They are drawn
// only by a style that has them (Colour), so never in -p and never in the plain
// style. The URI of a link is built here from what a brain or a path gave, and
// is percent-encoded, so that no ESC, BEL or other control character can end
// the sequence early. A URI that does not pass act.LinkPrefix, the shape that
// the terminal's print seam keeps, is no link.

// file is the URI of the file at abs, an absolute path, or "" for no link.
func (st Style) file(abs string) string {
	if !st.links || !filepath.IsAbs(abs) {
		return ""
	}
	return bounded("file://" + escape(filepath.Clean(abs), false))
}

// web is the URI for the http or https URL raw, or "" for no link.
func (st Style) web(raw string) string {
	if !st.links {
		return ""
	}
	scheme, rest, ok := strings.Cut(raw, "://")
	scheme = strings.ToLower(scheme)
	if !ok || (scheme != "http" && scheme != "https") || rest == "" || strings.IndexByte("/?#", rest[0]) >= 0 {
		return ""
	}
	return bounded(scheme + "://" + escape(rest, true))
}

// bounded is uri when the print seam keeps it, and "" when it is too long or
// of a shape it would drop.
func bounded(uri string) string {
	if len(uri) > act.MaxLinkURI || act.LinkPrefix(act.LinkStart(uri)) == "" {
		return ""
	}
	return uri
}

const upperHex = "0123456789ABCDEF"

// escape percent-encodes every byte of s but the letters, digits and "-._~/"
// (and, with reserved, the characters that a URL uses as marks, and a "%" that
// starts an escape already). A control character, a space, a quote, a backslash
// and every byte of a non-ASCII character are written as %XX.
func escape(s string, reserved bool) string {
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case c >= 'a' && c <= 'z', c >= 'A' && c <= 'Z', c >= '0' && c <= '9', strings.IndexByte("-._~/", c) >= 0,
			reserved && strings.IndexByte(":?#[]@!$&'()*+,;=", c) >= 0,
			reserved && c == '%' && i+2 < len(s) && isHex(s[i+1]) && isHex(s[i+2]):
			b.WriteByte(c)
		default:
			b.WriteByte('%')
			b.WriteByte(upperHex[c>>4])
			b.WriteByte(upperHex[c&15])
		}
	}
	return b.String()
}

func isHex(c byte) bool {
	return c >= '0' && c <= '9' || c >= 'a' && c <= 'f' || c >= 'A' && c <= 'F'
}

// linked is s inside the link to uri; s alone for no link.
func linked(uri, s string) string {
	if uri == "" || s == "" {
		return s
	}
	return act.LinkStart(uri) + s + act.LinkEnd
}

// File is a path as text, made plain, and a link to the file when the style has
// links and the path is absolute. The transcript's path is printed with it.
func File(path string, st Style) string {
	return linked(st.file(path), act.Plain(path, false))
}
