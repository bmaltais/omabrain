package blend

import "testing"

func TestIsFixRequest(t *testing.T) {
	for _, c := range []struct {
		request string
		want    bool
	}{
		{"fix the parser", true},
		{"Please FIX it", true},
		{"that is wrong", true},
		{"the build is broken", true},
		{"there is a bug in the loop", true},
		{"the test fails", true},
		{"it failed again", true},
		{"it doesn't compile", true},
		{"it doesn’t compile", true}, // a typographic apostrophe
		{"it does not compile", true},
		{"you didn't add the flag", true},
		{"you did not add the flag", true},
		{"it is still slow", true},
		{"use a map instead", true},
		{"undo that", true},
		{"revert the change.", true},
		{"this is not what I asked", true},
		{"add a fix-it command", true}, // a known false positive: only the files an earlier turn changed make it count
		{"now add the export flag", false},
		{"rename the helper", false},
		{"write the tests for it", false},
		{"add a prefix to each name", false}, // "fix" inside a word
		{"what is not shown here", false},
		{"add error handling to the loader", false},
		{"", false},
	} {
		if got := isFixRequest(c.request); got != c.want {
			t.Errorf("isFixRequest(%q) = %v, want %v", c.request, got, c.want)
		}
	}
}
