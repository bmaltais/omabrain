// Package layer holds the layers of docs/layers.md that are pure: functions
// from data to data. The first is the dialect, which tells a shell line from
// a request for a brain from a command for omabrain itself.
package layer

import (
	"os"
	"os/exec"
	"strings"
	"unicode"
)

// Kind says who gets a line.
type Kind int

const (
	Brain   Kind = iota // a request for a brain
	Shell               // a shell command, run with no brain
	Command             // a command for omabrain, such as /clear
	Unknown             // a "/word" that is none of those: a mistake, sent nowhere
)

func (k Kind) String() string {
	return [...]string{"brain", "shell", "command", "unknown"}[k]
}

// Lookup answers the questions the dialect asks of its surroundings.
type Lookup interface {
	// IsCommand reports whether name is a command of omabrain (without the "/").
	IsCommand(name string) bool
	// IsProgram reports whether word is a shell builtin or a program on PATH.
	IsProgram(word string) bool
	// IsPath reports whether an absolute word names a file or folder that exists.
	IsPath(word string) bool
}

// Decision is what Classify made of a line.
type Decision struct {
	Kind Kind
	// Text is the line to act on: for a brain or a shell line, the line with
	// its "?" or "!" prefix removed; for a command, the text after its name.
	Text string
	// Name is the command's name, without the "/", for a Command or an
	// Unknown; for an Unknown, Text is the whole line.
	Name string
}

// Classify applies the dialect rules of docs/layers.md and docs/standards.md.
//
//   - A line that starts with "?" always goes to a brain, and one that starts
//     with "!" always runs as a shell command.
//   - A line whose first word is "/name", with no other "/" and a known name,
//     is a command.
//   - A line whose first word is a shell builtin or a program on PATH is a
//     shell command when that is certainly what was meant, and a request
//     otherwise (see runsAsShell). That word ends at a space, ";", "|" or
//     "&". "/usr/bin/ls" is a program.
//   - A line whose first word is "/name" (letters, digits and . _ - :), with no
//     other "/", that is no command and no existing file or folder, is Unknown:
//     a mistyped command, which no brain should be asked. "/tmp is full" is a
//     request, as is "/etc/hosts has a typo": a path is one that exists or has
//     more than one part.
//   - A line with a newline (a paste) is never shell unless it starts with "!".
//   - A first word that ends as a picture file does ("shot.png explain this")
//     is no program: the line is a request, unless it starts with "!".
//   - Every other line goes to a brain.
func Classify(line string, lk Lookup) Decision {
	line = strings.TrimSpace(line)
	switch {
	case strings.HasPrefix(line, "?"):
		return Decision{Kind: Brain, Text: strings.TrimSpace(line[1:])}
	case strings.HasPrefix(line, "!"):
		return Decision{Kind: Shell, Text: strings.TrimSpace(line[1:])}
	}
	first, rest, _ := strings.Cut(line, " ")
	if name, ok := strings.CutPrefix(first, "/"); ok && name != "" && !strings.Contains(name, "/") && lk.IsCommand(name) {
		return Decision{Kind: Command, Name: name, Text: strings.TrimSpace(rest)}
	}
	// A program's name also ends at an operator: "ls|wc -l" runs ls.
	if i := strings.IndexAny(line, " ;|&"); i >= 0 {
		first, rest = line[:i], line[i:]
	}
	// A paste is a request: a line with a newline is never one shell command a
	// person typed, so only "!" runs it as shell.
	if first != "" && !strings.Contains(line, "\n") && !IsImageName(first) && lk.IsProgram(first) && runsAsShell(rest) {
		return Decision{Kind: Shell, Text: line}
	}
	if name, ok := mistypedCommand(line, lk); ok {
		return Decision{Kind: Unknown, Name: name, Text: line}
	}
	return Decision{Kind: Brain, Text: line}
}

// mistypedCommand reports whether the first word of line, up to a space, is
// "/name" and not a path: name is made of the characters of a command, brain,
// role and skill names, and no file or folder of that name exists.
func mistypedCommand(line string, lk Lookup) (name string, ok bool) {
	word, _, _ := strings.Cut(line, " ")
	name, ok = strings.CutPrefix(word, "/")
	if !ok || name == "" || strings.IndexFunc(name, func(r rune) bool { return !isNameRune(r) }) >= 0 || lk.IsPath(word) {
		return "", false
	}
	return name, true
}

func isNameRune(r rune) bool {
	return r < unicode.MaxASCII && (unicode.IsLetter(r) || unicode.IsDigit(r) || strings.ContainsRune("._-:", r))
}

// runsAsShell decides a line whose first word is a program, from the rest of
// the line: run it as shell only when that is certainly what the person meant,
// and give it to a brain when unsure.
//
//	   In a long sentence (isProse) only flags and | & ; < > $ ` count: quotes,
//	   brackets and "=" are common in prose.
//	1. Strong shell syntax in an argument means shell: a word that is "-" or
//	   "--" followed by more characters (a flag; a lone "-" is not one), any of
//	   | & ; < > $ ` = anywhere, a word that starts with ( { or [ (a subshell,
//	   a brace group or a command group), or a ' or " that is the first or last
//	   character of a word (paired quotes surround words; "what's" has an
//	   apostrophe inside a word and is not syntax). Paths and plain words are
//	   not strong syntax.
//	2. Otherwise a line that ends with "?", or has an English function word
//	   (functionWords), is a request.
//	3. Otherwise it is shell. A first word alone is shell too.
func runsAsShell(rest string) bool {
	words := strings.Fields(rest)
	if len(words) == 0 {
		return true
	}
	// Operators and flags are shell in prose too: a long "git commit -m "..."" or
	// `echo "..." >> f` runs. Quotes, brackets and "=" are weak there.
	prose := isProse(words)
	if strings.ContainsAny(rest, "|&;<>$`") {
		return true
	}
	for _, w := range words {
		if len(w) > 1 && w[0] == '-' {
			return true
		}
		if prose {
			continue
		}
		// A word that starts with ( { or [ is shell syntax: a subshell,
		// a brace group or a command group ("(echo hi)", "{ ls; }", "[[ -f x ]]").
		if strings.ContainsAny(w[:1], "'\"([{") || strings.ContainsAny(w[len(w)-1:], "'\"") || strings.Contains(w, "=") {
			return true
		}
	}
	if strings.HasSuffix(rest, "?") {
		return false
	}
	for _, w := range words {
		if isFunctionWord(w) {
			return false
		}
	}
	return true
}

// isFunctionWord reports whether w, cut at its first apostrophe ("what's" is
// "what") and without trailing .,!?:, is in functionWords.
func isFunctionWord(w string) bool {
	w, _, _ = strings.Cut(w, "'")
	return functionWords[strings.TrimRight(strings.ToLower(w), ".,!?:")]
}

// Prose is a long line with many function words: a sentence has quotes,
// parentheses and "=" too, so strong syntax is no evidence in it. A short line
// with the same marks is still shell ("git commit -m "fix the bug"").
const (
	proseWords     = 12 // argument words at least
	proseFunctions = 3  // function words at least
)

func isProse(words []string) bool {
	if len(words) < proseWords {
		return false
	}
	n := 0
	for _, w := range words {
		if isFunctionWord(w) {
			n++
		}
	}
	return n >= proseFunctions
}

// functionWords are the English words that a shell argument almost never is
// and a request almost always has. The one place the list lives; tune it
// here (docs/open-questions.md).
var functionWords = func() map[string]bool {
	m := map[string]bool{}
	for _, w := range strings.Fields(`a an the this that these those it its i me my you your we our they them
		their to of in on at for with from by about into onto and or but not no is are was were be been being
		do does did can could should would will shall may might must please what why how which who whom when
		where there here some any all each every than then so if`) {
		m[w] = true
	}
	return m
}()

// System is the Lookup of the real machine: PATH, bash's builtins and the
// commands the caller names.
type System struct {
	Commands []string
}

func (s System) IsCommand(name string) bool {
	for _, c := range s.Commands {
		if c == name {
			return true
		}
	}
	return false
}

func (System) IsPath(word string) bool {
	_, err := os.Stat(word)
	return err == nil
}

func (System) IsProgram(word string) bool {
	if builtins[word] {
		return true
	}
	_, err := exec.LookPath(word)
	return err == nil
}

// builtins are the words bash runs itself, which are on no PATH. Keywords
// such as "if" and "for" are left out: a line that starts with one is not a
// line a person types to a prompt that also takes requests.
var builtins = func() map[string]bool {
	m := map[string]bool{}
	for _, w := range strings.Fields(`alias bg bind builtin caller cd command compgen complete declare dirs disown
		echo enable eval exec exit export fc fg getopts hash help history jobs kill let local logout mapfile popd
		printf pushd pwd read readarray readonly set shift shopt source suspend test trap type typeset ulimit umask
		unalias unset wait . :`) {
		m[w] = true
	}
	return m
}()
