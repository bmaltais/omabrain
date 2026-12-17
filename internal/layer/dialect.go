// Package layer holds the layers of docs/layers.md that are pure: functions
// from data to data. The first is the dialect, which tells a shell line from
// a request for a brain from a command for omabrain itself.
package layer

import (
	"os/exec"
	"strings"
)

// Kind says who gets a line.
type Kind int

const (
	Brain   Kind = iota // a request for a brain
	Shell               // a shell command, run with no brain
	Command             // a command for omabrain, such as /clear
)

func (k Kind) String() string {
	return [...]string{"brain", "shell", "command"}[k]
}

// Lookup answers the two questions the dialect asks of its surroundings.
type Lookup interface {
	// IsCommand reports whether name is a command of omabrain (without the "/").
	IsCommand(name string) bool
	// IsProgram reports whether word is a shell builtin or a program on PATH.
	IsProgram(word string) bool
}

// Decision is what Classify made of a line.
type Decision struct {
	Kind Kind
	// Text is the line to act on: for a brain or a shell line, the line with
	// its "?" or "!" prefix removed; for a command, the text after its name.
	Text string
	// Name is the command's name, without the "/", for a Command.
	Name string
}

// Classify applies the dialect rules of docs/layers.md and docs/standards.md.
//
//   - A line that starts with "?" always goes to a brain, and one that starts
//     with "!" always runs as a shell command.
//   - A line whose first word is "/name", with no other "/" and a known name,
//     is a command.
//   - A line whose first word is a shell builtin or a program on PATH is a
//     shell command. "/usr/bin/ls" is one.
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
	if first != "" && lk.IsProgram(first) {
		return Decision{Kind: Shell, Text: line}
	}
	return Decision{Kind: Brain, Text: line}
}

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
