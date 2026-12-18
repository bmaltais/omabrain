package act

import (
	"fmt"
	"reflect"
	"testing"
)

func TestTaskRestoreKeepsTheLimitsAndRoundTrips(t *testing.T) {
	var r TaskRecord
	for i := range maxTaskEntries + 5 {
		r.Entries = append(r.Entries, EntryRecord{Request: fmt.Sprint("request ", i), By: "claude", Says: []string{"said"}, Actions: []string{"Read a.go: 3 lines"}})
	}
	var task Task
	task.Restore(r)
	if task.Len() != maxTaskEntries {
		t.Fatalf("Len = %d, want %d", task.Len(), maxTaskEntries)
	}
	got := task.Record()
	if got.Dropped != 5 || got.Requests() != maxTaskEntries+5 || got.First() != "request 5" {
		t.Fatalf("record = dropped %d, requests %d, first %q", got.Dropped, got.Requests(), got.First())
	}
	var again Task
	again.Restore(got)
	if !reflect.DeepEqual(again.Record(), got) {
		t.Errorf("a record restored and saved again changed:\n%+v\n%+v", again.Record(), got)
	}
	if again.text() != task.text() {
		t.Errorf("the prompt text of a restored task differs")
	}
}
