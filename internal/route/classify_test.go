package route

import (
	"os"
	"path/filepath"
	"testing"
)

func TestClassify(t *testing.T) {
	tests := []struct {
		text string
		want Task
	}{
		// build
		{"run the tests", TaskBuild},
		{"fix the failing test in loop.go", TaskBuild},
		{"does it compile? run go build", TaskBuild}, // a question, then an order
		{"go test ./... and tell me what broke", TaskBuild},
		{"make sure the build passes", TaskBuild},
		{"Please run scripts/check.sh", TaskBuild},
		{"lint the repo", TaskBuild},
		{"can you rebuild it", TaskBuild},
		{"add a test for Pick", TaskBuild},
		// a reading or question word first, then an order: the order wins
		{"Review the plan. Fix the typos in it", TaskEdit},
		{"explain the loop. Then rename Foo to Bar", TaskEdit},
		{"what does Pick do? Add a comment to it", TaskEdit},
		{"show me the diff:\n1. commit it", TaskEdit},
		{"what happened?\nfix it", TaskEdit},
		// pasted tool output after a question is no order
		{"What does this mean?\nmake: *** [all] Error 2", TaskChat},
		{"What does this mean?\nmake[1]: *** [all] Error 2", TaskChat},
		{"Why?\ntest_x FAILED", TaskChat},
		{"Why did it fail?\ntest x FAILED [ 50%]", TaskChat},
		{"why is this slow?\nrun: command not found", TaskChat},
		{"why does it fail? make *** stop", TaskChat},
		{"what is this?\nbuild.go:12: undefined: x\nFAIL", TaskChat},
		{"Why did it fail? Fix the FAILED parser", TaskEdit}, // a capital word in a real order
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
		// a verb inside a question or a reading request is no order
		{"how do I add a brain? thanks", TaskChat},
		{"explain how to add and remove brains", TaskChat},
		{"review this code and tell me what you think", TaskChat},
		{"what does main.go do. it is long", TaskChat},
		{"show notes.txt then", TaskChat},
		{"explain what the test does. it is odd", TaskChat},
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

// readRequest is one of the two requests of the dogfood run, as the person
// typed it (testdata, copied from the workbench without the prompt's "? ").
func readRequest(t *testing.T, name string) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("testdata", name))
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

// A fix request that opens with "Review" is not chat, whatever it also asks.
func TestAReviewThatOrdersAFixIsNotChat(t *testing.T) {
	if got := Classify("Review notes on part one. Fix these on the same branch"); got == TaskChat {
		t.Errorf("Classify = %s, want build or edit", got)
	}
}

// The second request of the dogfood run opens with "Review", and it went to
// chat, so the owner's build pin did not apply (dogfood-friction.md, 8).
func TestTheDogfoodRequests(t *testing.T) {
	for _, name := range []string{"dogfood-req1.txt", "dogfood-req2.txt"} {
		if got := Classify(readRequest(t, name)); got != TaskBuild {
			t.Errorf("Classify(%s) = %s, want build", name, got)
		}
	}
}
