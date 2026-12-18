package blend

import (
	"strings"
	"unicode"
)

// fixPhrases are the words and phrases that make a request read as a fix of
// the turn before it (docs/routing.md, "Later evidence"). Lower case, whole
// words: a phrase is words in a row. Add one when a correction went unseen;
// the file hashes cannot tell a fix from an extension of the same files, so
// the request is the only signal that needs no model.
var fixPhrases = []string{
	"fix", "fixes", "fixed", "fixing",
	"wrong", "broken", "broke", "bug", "bugs",
	"fail", "fails", "failing", "failed",
	"error", "errors",
	"doesn't", "does not", "didn't", "did not",
	"still", "again", "instead",
	"undo", "redo", "revert",
	"not what",
}

// isFixRequest is true when the request reads as a fix: it holds one of
// fixPhrases as whole words, in any case. It is a guess from the text, and a
// wrong one costs one pass of one arm.
func isFixRequest(request string) bool {
	words := strings.FieldsFunc(strings.ReplaceAll(strings.ToLower(request), "’", "'"), func(r rune) bool {
		return r != '\'' && !unicode.IsLetter(r) && !unicode.IsDigit(r)
	})
	for i, w := range words {
		words[i] = strings.Trim(w, "'")
	}
	text := " " + strings.Join(words, " ") + " "
	for _, p := range fixPhrases {
		if strings.Contains(text, " "+p+" ") {
			return true
		}
	}
	return false
}
