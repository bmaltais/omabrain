package retro

import (
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/bmaltais/omabrain/internal/act"
)

// oneLine is s as plain text on one line: no escape sequence, and no line break
// that could make some of it read as a heading or another turn.
func oneLine(s string) string { return strings.Join(strings.Fields(act.Plain(s, false)), " ") }

// cut is s of at most n runes, with "…" when some are gone.
func cut(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n-1]) + "…"
}

var (
	separators = regexp.MustCompile(`&&|\|\||[;|]`)
	assignment = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*=`)
	subcommand = regexp.MustCompile(`^[a-z][a-z0-9_-]*$`)
	// skipped are the words that open a part of a command line that does not
	// say what the line is for.
	skipped = []string{"cd", "set", "export", "echo", "true", "pushd", "source"}
	// verbs are the programs whose second word says what they do.
	verbs = []string{"go", "git", "gh", "npm", "pnpm", "yarn", "cargo", "docker", "systemctl", "omarchy", "herdr", "hc", "pip", "uv", "kubectl", "make", "omabrain"}
)

// program is what a command line mostly does, in a few words: the program of its
// first part that is not a cd or the like, with the subcommand of a program that
// has them ("go test", "gh pr view"). "" when there is none.
func program(line string) string {
	for _, part := range separators.Split(line, -1) {
		words := strings.Fields(part)
		for len(words) > 0 && (assignment.MatchString(words[0]) || words[0] == "nice" || words[0] == "timeout") {
			words = words[1:]
			for len(words) > 0 && strings.Trim(words[0], "0123456789smh") == "" { // timeout 60s
				words = words[1:]
			}
		}
		if len(words) == 0 || slices.Contains(skipped, words[0]) {
			continue
		}
		name := filepath.Base(words[0])
		out := []string{name}
		if slices.Contains(verbs, name) {
			depth := 1
			if name == "gh" {
				depth = 2
			}
			for _, w := range words[1:min(len(words), depth+1)] {
				if !subcommand.MatchString(w) {
					break
				}
				out = append(out, w)
			}
		}
		return strings.Join(out, " ")
	}
	return ""
}
