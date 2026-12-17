package route

import "testing"

func TestClassify(t *testing.T) {
	tests := []struct {
		text string
		want Task
	}{
		// build
		{"run the tests", TaskBuild},
		{"fix the failing test in loop.go", TaskBuild},
		{"does it compile? run go build", TaskChat}, // opens with a question word
		{"go test ./... and tell me what broke", TaskBuild},
		{"make sure the build passes", TaskBuild},
		{"Please run scripts/check.sh", TaskBuild},
		{"lint the repo", TaskBuild},
		{"can you rebuild it", TaskBuild},
		{"add a test for Pick", TaskBuild},
		// edit
		{"rename Foo to Bar", TaskEdit},
		{"add a --json flag to the status command", TaskEdit},
		{"could you please fix the typo in README.md", TaskEdit},
		{"build me a small CLI tool", TaskEdit}, // creates, does not run a build
		{"build a new feature flag", TaskEdit},
		{"Write a script that prints the date", TaskEdit},
		{"refactor internal/route", TaskEdit},
		// chat
		{"what does Pick do?", TaskChat},
		{"how do I add a brain", TaskChat},
		{"explain why the build is slow", TaskChat},
		{"can you explain the tests", TaskChat},
		{"why did the test fail", TaskChat},
		{"hello", TaskChat},
		{"", TaskChat},
		{"   ", TaskChat},
		{"thanks, that looks right", TaskChat},
		{"the weather is nice", TaskChat},
		// case and words that only contain a keyword
		{"RUN THE TESTS", TaskBuild},
		{"the contest was fun", TaskChat},
		{"a prefix is not a fix", TaskEdit}, // "fix" is a word here; a guess, and cheap to be wrong
		{"prefixes are fine", TaskChat},
	}
	for _, tc := range tests {
		if got := Classify(tc.text); got != tc.want {
			t.Errorf("Classify(%q) = %s, want %s", tc.text, got, tc.want)
		}
	}
}
