package act

import (
	"fmt"
	"slices"
	"strings"
)

// Limits that keep the task record compact (docs/data-model.md).
const (
	maxTaskEntries = 20  // earlier requests kept; the oldest are dropped
	maxEntryLines  = 30  // action lines kept for one request: the newest
	maxSayChars    = 300 // characters kept of one say
)

// Task is the record that lasts across turns, so a follow-up request knows the
// earlier ones. It keeps, for each earlier request, the request, the model that
// answered it, what that model said and one line for each of the newest
// actions with its result, but not the actions' full output: a brain that
// needs a file reads it again. The model is named because the next turn may be
// on another one, which must not take the earlier work for its own. It is not
// safe for concurrent use; the terminal runs one turn at a time.
type Task struct {
	// Shell is what the person ran since the last turn. A turn never touches
	// it: the caller takes it for the turn (Loop.Shell), so lines can be added
	// while a turn runs.
	Shell   ShellLog
	entries []taskEntry
	dropped int
}

type taskEntry struct {
	request string
	by      string // the model of the turn's last answer, else its brain; "" when none answered
	says    []string
	actions []string
	note    string // how the turn ended, when it did not end done
}

// Reset starts a new record.
func (t *Task) Reset() { *t = Task{} }

// TaskRecord is a Task as it is saved to disk for session resume
// (docs/terminal.md, "Session resume"): the same compact record that a brain is
// sent, as data. The shell lines are not part of it: they are for the next
// turn, not for the task.
type TaskRecord struct {
	Dropped int           `json:"dropped,omitempty"`
	Entries []EntryRecord `json:"entries"`
}

// EntryRecord is one earlier request of a TaskRecord.
type EntryRecord struct {
	Request string   `json:"request"`
	By      string   `json:"by,omitempty"`
	Says    []string `json:"says,omitempty"`
	Actions []string `json:"actions,omitempty"`
	Note    string   `json:"note,omitempty"`
}

// Requests is the number of requests the record covers, those left out too.
func (r TaskRecord) Requests() int { return r.Dropped + len(r.Entries) }

// First is the oldest request the record keeps; "" when it is empty.
func (r TaskRecord) First() string {
	if len(r.Entries) == 0 {
		return ""
	}
	return r.Entries[0].Request
}

// Record is the saved form of the task.
func (t *Task) Record() TaskRecord {
	r := TaskRecord{Dropped: t.dropped, Entries: make([]EntryRecord, 0, len(t.entries))}
	for _, e := range t.entries {
		r.Entries = append(r.Entries, EntryRecord{Request: e.request, By: e.by, Says: slices.Clone(e.says), Actions: slices.Clone(e.actions), Note: e.note})
	}
	return r
}

// Restore replaces the earlier requests with those of r, as they were saved.
// The file is the person's own, but it is read back into a prompt, so the
// limits of a live record hold again. Shell is left as it is.
func (t *Task) Restore(r TaskRecord) {
	t.entries, t.dropped = nil, r.Dropped
	for _, e := range r.Entries {
		te := taskEntry{request: oneLine(e.Request, 600), by: oneLine(e.By, 100), note: oneLine(e.Note, 140)}
		for _, s := range e.Says {
			te.says = append(te.says, oneLine(s, maxSayChars))
		}
		for _, a := range e.Actions[max(len(e.Actions)-maxEntryLines-1, 0):] {
			te.actions = append(te.actions, oneLine(a, 400))
		}
		t.entries = append(t.entries, te)
	}
	if n := len(t.entries) - maxTaskEntries; n > 0 {
		t.dropped += n
		t.entries = t.entries[n:]
	}
}

// Len is the number of requests the record holds.
func (t *Task) Len() int { return len(t.entries) }

// add records a turn that has ended. A round that was cancelled midway is not
// in turn.Rounds, unless a native brain's calls ran in it: those are, so the
// record shows the edits.
func (t *Task) add(request string, turn Turn, err error) {
	e := taskEntry{request: oneLine(request, 600), by: turn.Model}
	if e.by == "" {
		e.by = turn.Brain
	}
	for _, r := range turn.Rounds {
		if say := oneLine(r.Answer.Say, maxSayChars); say != "" {
			e.says = append(e.says, say)
		}
		for _, res := range r.Results {
			e.actions = append(e.actions, res.Line())
		}
	}
	if n := len(e.actions) - maxEntryLines; n > 0 {
		// The end of a turn (its commits, docs and last checks) is what a
		// follow-up needs; its first reads are the least.
		e.actions = append([]string{fmt.Sprintf("[%d earlier actions left out]", n)}, e.actions[n:]...)
	}
	switch {
	case err != nil:
		e.note = "the turn ended early: " + oneLine(err.Error(), 100)
	case turn.Stop == StopRounds:
		e.note = "the turn hit the limit of rounds"
	}
	t.entries = append(t.entries, e)
	if len(t.entries) > maxTaskEntries {
		t.dropped += len(t.entries) - maxTaskEntries
		t.entries = t.entries[len(t.entries)-maxTaskEntries:]
	}
}

// text is the record as a prompt shows it; "" when it is empty.
func (t *Task) text() string {
	if len(t.entries) == 0 {
		return ""
	}
	var b strings.Builder
	b.WriteString("omabrain's short record of the earlier requests. Another model may have answered them, and the files may have changed since: read a file again before you rely on it.\n")
	if t.dropped > 0 {
		fmt.Fprintf(&b, "[%d earlier requests left out]\n", t.dropped)
	}
	for i, e := range t.entries {
		fmt.Fprintf(&b, "%d. Request: %s\n", t.dropped+i+1, e.request)
		if e.by != "" {
			fmt.Fprintf(&b, "   Answered by %s.\n", e.by)
		}
		for _, s := range e.says {
			fmt.Fprintf(&b, "   Said: %s\n", s)
		}
		for _, a := range e.actions {
			fmt.Fprintf(&b, "   - %s\n", a)
		}
		if e.note != "" {
			fmt.Fprintf(&b, "   (%s)\n", e.note)
		}
	}
	return strings.TrimRight(b.String(), "\n")
}
