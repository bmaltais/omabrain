package act

import "testing"

// The environment block sits after the working folder and before the request.
func TestEnvironmentFollowsTheFolder(t *testing.T) {
	got := newRecord("/w", "# Environment\n- OS: linux", "", "", "", "do it").messages()[0].Text
	want := "Working folder: /w\n\n# Environment\n- OS: linux\n\n# Request\ndo it\n"
	if got != want {
		t.Fatalf("first message %q, want %q", got, want)
	}
}

// A turn with no environment has no block, and its first message is as before.
func TestNoEnvironmentNoBlock(t *testing.T) {
	got := newRecord("/w", "", "", "", "", "do it").messages()[0].Text
	want := "Working folder: /w\n\n# Request\ndo it\n"
	if got != want {
		t.Fatalf("first message %q, want %q", got, want)
	}
}
