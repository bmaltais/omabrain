package layer

import "testing"

// fakeLookup knows two commands and a few programs, so the table does not
// depend on the machine's PATH.
type fakeLookup struct{}

func (fakeLookup) IsCommand(name string) bool { return name == "clear" || name == "cost" }
func (fakeLookup) IsProgram(word string) bool {
	switch word {
	case "ls", "cd", "git", "/usr/bin/ls", "./run.sh":
		return true
	}
	return false
}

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
		{"/clear", Decision{Kind: Command, Name: "clear"}},
		{"/cost  today", Decision{Kind: Command, Name: "cost", Text: "today"}},
		{"/unknown", Decision{Kind: Brain, Text: "/unknown"}},
		{"/usr/bin/nope", Decision{Kind: Brain, Text: "/usr/bin/nope"}},
		{"/clear/more", Decision{Kind: Brain, Text: "/clear/more"}},
		{"/", Decision{Kind: Brain, Text: "/"}},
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
	if s.IsProgram("no-such-program-xyz") {
		t.Error("IsProgram of a missing word")
	}
}
