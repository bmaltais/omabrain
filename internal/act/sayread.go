package act

import (
	"unicode/utf16"
	"unicode/utf8"

	"github.com/bmaltais/omabrain/internal/brain"
)

// SayReader reads the "say" string of the answer object while the reply
// arrives in pieces, so that the words can be shown before the answer is whole
// (docs/tool-loop.md, "Streaming"). It is not a JSON parser: it follows the
// top-level members of the first object, skips the values it does not want,
// and decodes the escapes of the say string. Text before the object (a fence)
// is ignored, and a reply that is no object gives nothing. The answer itself is
// still parsed from the whole reply.
type SayReader struct {
	state   sayState
	depth   int // brackets open inside a skipped value
	key     []byte
	isSay   bool // the key just read is "say"
	seen    bool // the say string has been entered: a second one is skipped
	inStr   bool // in a skipped value: inside a string
	escaped bool // the byte before was a backslash
	say     []byte
	uLeft   int // hex digits of a \u escape still to read
	hex     uint32
	high    rune // a high surrogate waiting for its low one
}

type sayState int

const (
	sayBefore sayState = iota // until the object's "{"
	sayKey                    // between members: the next key, or the end
	sayKeyStr                 // inside a key
	sayColon                  // after a key
	sayValue                  // before a value
	sayInSay                  // inside the say string
	sayInSkip                 // inside the value of another member
	sayDone
)

// Feed takes the next piece of the reply and returns the say text so far,
// whole runes only, and whether it grew.
func (r *SayReader) Feed(chunk string) (say string, grew bool) {
	before := len(r.say)
	for i := 0; i < len(chunk); i++ {
		r.step(chunk[i])
	}
	if len(r.say) == before {
		return "", false
	}
	return wholeRunes(r.say), true
}

// wholeRunes is b as a string, less a rune that is cut at its end.
func wholeRunes(b []byte) string {
	start := len(b) - 1
	for start > 0 && !utf8.RuneStart(b[start]) && len(b)-start < utf8.UTFMax {
		start--
	}
	if start >= 0 && !utf8.FullRune(b[start:]) {
		b = b[:start]
	}
	return string(b)
}

func (r *SayReader) step(c byte) {
	switch r.state {
	case sayBefore:
		if c == '{' {
			r.state = sayKey
		}
	case sayKey:
		switch c {
		case '"':
			r.state, r.key, r.escaped = sayKeyStr, r.key[:0], false
		case '}':
			r.state = sayDone
		}
	case sayKeyStr:
		switch {
		case r.escaped:
			r.key, r.escaped = append(r.key, c), false
		case c == '\\':
			r.escaped = true
		case c == '"':
			r.isSay, r.state = string(r.key) == "say", sayColon
		default:
			r.key = append(r.key, c)
		}
	case sayColon:
		if c == ':' {
			r.state = sayValue
		}
	case sayValue:
		switch {
		case c == ' ' || c == '\n' || c == '\t' || c == '\r':
		case r.isSay && !r.seen && c == '"':
			r.state, r.seen, r.escaped, r.uLeft, r.high = sayInSay, true, false, 0, 0
		default:
			r.state, r.depth, r.inStr, r.escaped = sayInSkip, 0, false, false
			r.skip(c)
		}
	case sayInSay:
		r.sayByte(c)
	case sayInSkip:
		r.skip(c)
	}
}

// skip follows a value that is not wanted to its end: a comma or the closing
// brace of the object, outside every string and bracket.
func (r *SayReader) skip(c byte) {
	if r.inStr {
		switch {
		case r.escaped:
			r.escaped = false
		case c == '\\':
			r.escaped = true
		case c == '"':
			r.inStr = false
		}
		return
	}
	switch c {
	case '"':
		r.inStr = true
	case '{', '[':
		r.depth++
	case ']':
		r.depth = max(r.depth-1, 0)
	case '}':
		if r.depth == 0 {
			r.state = sayDone
		} else {
			r.depth--
		}
	case ',':
		if r.depth == 0 {
			r.state = sayKey
		}
	}
}

// sayByte reads one byte inside the say string.
func (r *SayReader) sayByte(c byte) {
	switch {
	case r.uLeft > 0:
		r.hex = r.hex<<4 | uint32(unhex(c))
		if r.uLeft--; r.uLeft == 0 {
			r.rune(rune(r.hex))
		}
	case r.escaped:
		r.escaped = false
		switch c {
		case 'n':
			r.say = append(r.say, '\n')
		case 't':
			r.say = append(r.say, '\t')
		case 'r':
		case 'b', 'f':
			r.say = append(r.say, ' ')
		case 'u':
			r.uLeft, r.hex = 4, 0
		default:
			r.say = append(r.say, c)
		}
	case c == '\\':
		r.escaped = true
	case c == '"':
		r.state, r.depth, r.inStr = sayInSkip, 0, false
	default:
		r.say = append(r.say, c)
	}
}

// rune adds a rune given by a \u escape: a pair of surrogates is one rune.
func (r *SayReader) rune(x rune) {
	switch {
	case x >= 0xd800 && x < 0xdc00:
		r.high = x
	case x >= 0xdc00 && x < 0xe000 && r.high != 0:
		r.say = utf8.AppendRune(r.say, utf16.DecodeRune(r.high, x))
		r.high = 0
	default:
		r.high = 0
		r.say = utf8.AppendRune(r.say, x)
	}
}

func unhex(c byte) byte {
	switch {
	case c >= '0' && c <= '9':
		return c - '0'
	case c >= 'a' && c <= 'f':
		return c - 'a' + 10
	case c >= 'A' && c <= 'F':
		return c - 'A' + 10
	}
	return 0
}

// streamHook is the OnText of one call of a brain: the reply's pieces go
// through a SayReader to OnSay, and the thinking's to OnThinking. It is nil
// when the loop has neither, so that a brain does no streaming work for
// nothing (-p).
func (l *Loop) streamHook() func(brain.TextKind, string) {
	if l.OnSay == nil && l.OnThinking == nil {
		return nil
	}
	var r SayReader
	return func(kind brain.TextKind, chunk string) {
		switch kind {
		case brain.TextThinking:
			if l.OnThinking != nil {
				l.OnThinking(chunk)
			}
		case brain.TextReply:
			if l.OnSay != nil {
				if say, grew := r.Feed(chunk); grew {
					l.OnSay(say)
				}
			}
		}
	}
}
