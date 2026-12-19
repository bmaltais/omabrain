package term

import (
	"strings"
	"testing"
)

func TestRunTailKeepsOnlyTheRecentBytes(t *testing.T) {
	tail := &runTail{}
	tail.append([]byte(strings.Repeat("x", maxLiveRunBytes)))
	tail.append([]byte("tail"))

	got := tail.text()
	if len(got) != maxLiveRunBytes || !strings.HasSuffix(got, "tail") {
		t.Errorf("run tail has %d bytes and suffix %q", len(got), got[max(0, len(got)-4):])
	}
}
