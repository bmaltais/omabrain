package blend

import (
	"reflect"
	"testing"
)

func TestWatchStateRoundTripsAndDropsWhatIsTooBig(t *testing.T) {
	big := map[string]string{}
	for i := range maxStateFiles + 1 {
		big[string(rune('a'+i%26))+string(rune('A'+i/26))] = "h"
	}
	w := &Watch{pending: []*followed{
		{id: "t1", dir: "/d", before: map[string]string{"/d/a.go": "h1"}, built: true},
		{id: "t2", dir: "/d", before: big},
		{id: "t3", dir: "/d"},
	}}
	s := w.State()
	if len(s.Pending) != 1 || s.Pending[0].ID != "t1" || !s.Pending[0].Built || s.Pending[0].Checked {
		t.Fatalf("State = %+v", s)
	}
	got := &Watch{last: "claude"}
	got.Restore(s)
	if got.last != "" || len(got.pending) != 1 {
		t.Fatalf("Restore left last=%q, %d pending", got.last, len(got.pending))
	}
	if !reflect.DeepEqual(got.State(), s) {
		t.Errorf("state changed through a restore:\n%+v\n%+v", got.State(), s)
	}
	var none *Watch
	none.Restore(s)
	if len(none.State().Pending) != 0 {
		t.Error("a nil watch has state")
	}
}
