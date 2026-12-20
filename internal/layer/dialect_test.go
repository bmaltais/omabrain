package layer

import (
	"strings"
	"testing"
)

// fakeLookup knows two commands and a few programs, so the table does not
// depend on the machine's PATH.
type fakeLookup struct{}

func (fakeLookup) IsCommand(name string) bool { return name == "clear" || name == "cost" }
func (fakeLookup) IsProgram(word string) bool {
	switch word {
	case "ls", "cd", "git", "make", "go", "read", "grep", "find", "echo", "cat", "kill", "test", "time", "which", "env",
		"/usr/bin/ls", "./run.sh", "/init":
		return true
	}
	return false
}
func (fakeLookup) IsPath(word string) bool {
	switch word {
	case "/tmp", "/init", "/usr/bin/ls":
		return true
	}
	return false
}

const pasteFixture = `read this and make the AnythingLLM work in a new ~/github repo:

**Plan (short)**
- Install it with [the guide](https://example.com/guide) (it needs Docker).
- Set STORAGE_DIR=/data and open "Settings".
- Run: docker run -p 3001:3001 image
`

func TestClassify(t *testing.T) {
	tests := []struct {
		line string
		want Decision
	}{
		{"ls -la", Decision{Kind: Shell, Text: "ls -la"}},
		{"  git status  ", Decision{Kind: Shell, Text: "git status"}},
		{"cd /tmp", Decision{Kind: Shell, Text: "cd /tmp"}},
		{"/usr/bin/ls /etc", Decision{Kind: Shell, Text: "/usr/bin/ls /etc"}},
		{"./run.sh", Decision{Kind: Shell, Text: "./run.sh"}},
		{"add a --verbose flag", Decision{Kind: Brain, Text: "add a --verbose flag"}},
		{"what does ls do", Decision{Kind: Brain, Text: "what does ls do"}},
		// Shell: strong syntax, or no sign of a request.
		{"git status", Decision{Kind: Shell, Text: "git status"}},
		{"make test", Decision{Kind: Shell, Text: "make test"}},
		{"make install", Decision{Kind: Shell, Text: "make install"}},
		{"go test ./...", Decision{Kind: Shell, Text: "go test ./..."}},
		{"grep -r the .", Decision{Kind: Shell, Text: "grep -r the ."}},
		{"find . -name '*.go'", Decision{Kind: Shell, Text: "find . -name '*.go'"}},
		{`echo "it works"`, Decision{Kind: Shell, Text: `echo "it works"`}},
		{"cat ./src/main.go", Decision{Kind: Shell, Text: "cat ./src/main.go"}},
		{"kill %1", Decision{Kind: Shell, Text: "kill %1"}},
		{"ls | wc -l", Decision{Kind: Shell, Text: "ls | wc -l"}},
		{"echo a;b", Decision{Kind: Shell, Text: "echo a;b"}},
		{"echo $HOME", Decision{Kind: Shell, Text: "echo $HOME"}},
		{"ls > out", Decision{Kind: Shell, Text: "ls > out"}},
		{"make CC=gcc", Decision{Kind: Shell, Text: "make CC=gcc"}},
		{"echo the end | cat", Decision{Kind: Shell, Text: "echo the end | cat"}},
		{"echo hi, bob", Decision{Kind: Shell, Text: "echo hi, bob"}},
		{"make", Decision{Kind: Shell, Text: "make"}},
		{"echo don't", Decision{Kind: Shell, Text: "echo don't"}},
		{"grep 'foo bar' .", Decision{Kind: Shell, Text: "grep 'foo bar' ."}},
		{"ls -", Decision{Kind: Shell, Text: "ls -"}},
		{`git commit -m "fix it"`, Decision{Kind: Shell, Text: `git commit -m "fix it"`}},
		{"which", Decision{Kind: Shell, Text: "which"}},
		// An operator ends the program's name as a space does.
		{"ls|wc -l", Decision{Kind: Shell, Text: "ls|wc -l"}},
		{"env; pwd", Decision{Kind: Shell, Text: "env; pwd"}},
		{"make&&make test", Decision{Kind: Shell, Text: "make&&make test"}},
		{"cd ..;ls", Decision{Kind: Shell, Text: "cd ..;ls"}},
		{"ls&", Decision{Kind: Shell, Text: "ls&"}},
		{"env;", Decision{Kind: Shell, Text: "env;"}},
		{"nope|wc -l", Decision{Kind: Brain, Text: "nope|wc -l"}},
		{"lsx; pwd", Decision{Kind: Brain, Text: "lsx; pwd"}},
		{"|wc", Decision{Kind: Brain, Text: "|wc"}},
		{";ls", Decision{Kind: Brain, Text: ";ls"}},
		{"explain ls|wc -l", Decision{Kind: Brain, Text: "explain ls|wc -l"}},
		{"why does env; pwd fail?", Decision{Kind: Brain, Text: "why does env; pwd fail?"}},
		{"please run make&&make test", Decision{Kind: Brain, Text: "please run make&&make test"}},
		{"fix the build; then commit", Decision{Kind: Brain, Text: "fix the build; then commit"}},
		{"/cost|wc", Decision{Kind: Brain, Text: "/cost|wc"}},
		// A paste is a request, unless "!" says shell.
		{pasteFixture, Decision{Kind: Brain, Text: strings.TrimSpace(pasteFixture)}},
		{"ls\nwc -l", Decision{Kind: Brain, Text: "ls\nwc -l"}},
		{"echo hi\nls -l", Decision{Kind: Brain, Text: "echo hi\nls -l"}},
		{"! echo hi\nls -l", Decision{Kind: Shell, Text: "echo hi\nls -l"}},
		// A long sentence is a request despite its syntax; a short line is not.
		{"read the notes and make the thing work in a new folder (see the list) now = please", Decision{Kind: Brain, Text: "read the notes and make the thing work in a new folder (see the list) now = please"}},
		{"git commit -m \"fix the bug in the build\"", Decision{Kind: Shell, Text: "git commit -m \"fix the bug in the build\""}},
		{"git commit -m \"fix the bug in the parser so it does not crash\"", Decision{Kind: Shell, Text: "git commit -m \"fix the bug in the parser so it does not crash\""}},
		{"echo \"remember that the build is slow on the old box and that it is fine\" >> notes.txt", Decision{Kind: Shell, Text: "echo \"remember that the build is slow on the old box and that it is fine\" >> notes.txt"}},
		{"read -r x < file", Decision{Kind: Shell, Text: "read -r x < file"}},
		{"ls | wc -l", Decision{Kind: Shell, Text: "ls | wc -l"}},
		// Brain: a program's name that starts a request.
		{"make a plan", Decision{Kind: Brain, Text: "make a plan"}},
		{"find what's wrong", Decision{Kind: Brain, Text: "find what's wrong"}},
		{"make a plan - now", Decision{Kind: Brain, Text: "make a plan - now"}},
		{"find the bug in ./src", Decision{Kind: Brain, Text: "find the bug in ./src"}},
		{"test that it works", Decision{Kind: Brain, Text: "test that it works"}},
		{"kill the server", Decision{Kind: Brain, Text: "kill the server"}},
		{"time to refactor", Decision{Kind: Brain, Text: "time to refactor"}},
		{"which python?", Decision{Kind: Brain, Text: "which python?"}},
		{"echo it works", Decision{Kind: Brain, Text: "echo it works"}},
		{"make The Plan.", Decision{Kind: Brain, Text: "make The Plan."}},
		{"make plan?", Decision{Kind: Brain, Text: "make plan?"}},
		{"echo hello bob!", Decision{Kind: Shell, Text: "echo hello bob!"}},
		{"echo hello there!", Decision{Kind: Brain, Text: "echo hello there!"}},
		{"! echo it works", Decision{Kind: Shell, Text: "echo it works"}},
		{"/clear", Decision{Kind: Command, Name: "clear"}},
		{"/cost  today", Decision{Kind: Command, Name: "cost", Text: "today"}},
		// A /word that is no command, role, brain or skill is a mistake, not a request.
		{"/unknown", Decision{Kind: Unknown, Name: "unknown", Text: "/unknown"}},
		{"/model-x  more words", Decision{Kind: Unknown, Name: "model-x", Text: "/model-x  more words"}},
		{"/pstack:setup", Decision{Kind: Unknown, Name: "pstack:setup", Text: "/pstack:setup"}},
		// A path is not: a file or folder that exists, a longer path, a program by its path.
		{"/tmp is full", Decision{Kind: Brain, Text: "/tmp is full"}},
		{"/etc/hosts has a typo", Decision{Kind: Brain, Text: "/etc/hosts has a typo"}},
		{"/init", Decision{Kind: Shell, Text: "/init"}},
		{"/init the thing", Decision{Kind: Brain, Text: "/init the thing"}},
		{"/usr/bin/nope", Decision{Kind: Brain, Text: "/usr/bin/nope"}},
		{"/clear/more", Decision{Kind: Brain, Text: "/clear/more"}},
		{"/", Decision{Kind: Brain, Text: "/"}},
		// Parentheses and other shell metacharacters in an argument.
		{"find my claude cli session files (create a new project)", Decision{Kind: Shell, Text: "find my claude cli session files (create a new project)"}},
		{"echo (hello)", Decision{Kind: Shell, Text: "echo (hello)"}},
		{"ls (files)", Decision{Kind: Shell, Text: "ls (files)"}},
		{`git commit -m "(fix)"`, Decision{Kind: Shell, Text: `git commit -m "(fix)"`}},
		{"(echo hi)", Decision{Kind: Brain, Text: "(echo hi)"}},
		{"make (test)", Decision{Kind: Shell, Text: "make (test)"}},
		{"? ls", Decision{Kind: Brain, Text: "ls"}},
		{"?ls the files", Decision{Kind: Brain, Text: "ls the files"}},
		{"! fix the build", Decision{Kind: Shell, Text: "fix the build"}},
		{"!/clear", Decision{Kind: Shell, Text: "/clear"}},
		{"?/clear", Decision{Kind: Brain, Text: "/clear"}},
		{"", Decision{Kind: Brain, Text: ""}},
	}
	for _, tc := range tests {
		if got := Classify(tc.line, fakeLookup{}); got != tc.want {
			t.Errorf("Classify(%q) = %+v, want %+v", tc.line, got, tc.want)
		}
	}
}

func TestSystemLookup(t *testing.T) {
	s := System{Commands: []string{"clear"}}
	if !s.IsCommand("clear") || s.IsCommand("ls") {
		t.Error("IsCommand")
	}
	for _, w := range []string{"cd", "ls", "/usr/bin/env"} {
		if !s.IsProgram(w) {
			t.Errorf("IsProgram(%q) = false", w)
		}
	}
	for path, want := range map[string]bool{"/usr": true, "/usr/bin/env": true, "/no-such-path-xyz": false, "no-such-path-xyz": false} {
		if s.IsPath(path) != want {
			t.Errorf("IsPath(%q) = %v", path, !want)
		}
	}
	if s.IsProgram("no-such-program-xyz") {
		t.Error("IsProgram of a missing word")
	}
}
