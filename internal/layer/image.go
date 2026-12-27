package layer

import (
	"path/filepath"
	"regexp"
	"slices"
	"strings"
)

// imageExts are the endings of the picture files a brain can be shown.
var imageExts = []string{".png", ".jpg", ".jpeg", ".webp", ".gif"}

// IsImageName reports whether word ends as the name of a picture file does.
func IsImageName(word string) bool {
	return slices.Contains(imageExts, strings.ToLower(filepath.Ext(word)))
}

// quoted is a part of a text in quotes that open where a word starts, so that
// the apostrophe of "what's" opens none.
var quoted = regexp.MustCompile("(?:^|[\\s(\\[{=:])(?:\"([^\"\n]+)\"|'([^'\n]+)'|`([^`\n]+)`)")

// ImageRefs returns what in text may name a picture file: each quoted part and
// each word that ends as one does, without the punctuation around it. Whether
// there is such a file is the caller's to ask.
func ImageRefs(text string) []string {
	var refs []string
	add := func(s string) {
		if IsImageName(s) && !slices.Contains(refs, s) {
			refs = append(refs, s)
		}
	}
	for _, m := range quoted.FindAllStringSubmatch(text, -1) {
		add(m[1] + m[2] + m[3]) // one of the three matched
	}
	for _, w := range strings.Fields(text) {
		add(strings.TrimRight(strings.TrimLeft(w, "([{<\"'`“‘"), ".,;:!?)]}>\"'`”’"))
	}
	return refs
}
