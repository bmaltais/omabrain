package act

import (
	"fmt"
	"strings"
)

// Limits that keep the task record compact (docs/data-model.md).
const (
	maxTaskEntries = 20  // earlier requests kept; the oldest are dropped
	maxEntryLines  = 30  // action lines kept for one request
	maxSayChars    = 300 // characters kept of one say
)

// Task is the record that lasts across turns, so a follow-up request knows the
// earlier ones. It keeps, for each earlier request, the request, what the
// brain said and one line for each action with its result, but not the
// actions' full output: a brain that needs a file reads it again. It is not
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
	says    []string
	actions []string
	note    string // how the turn ended, when it did not end done
}

// Reset starts a new record.
func (t *Task) Reset() { *t = Task{} }

// Len is the number of requests the record holds.
func (t *Task) Len() int { return len(t.entries) }

// add records a turn that has ended. A round that was cancelled midway is not
// in turn.Rounds, so it leaves no entry.
func (t *Task) add(request string, turn Turn, err error) {
	e := taskEntry{request: oneLine(request, 600)}
	for _, r := range turn.Rounds {
		if say := oneLine(r.Answer.Say, maxSayChars); say != "" {
			e.says = append(e.says, say)
		}
		for _, res := range r.Results {
			e.actions = append(e.actions, res.Line())
		}
	}
	if len(e.actions) > maxEntryLines {
		e.actions = append(e.actions[:maxEntryLines], fmt.Sprintf("[%d more actions]", len(e.actions)-maxEntryLines))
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
	if t.dropped > 0 {
		fmt.Fprintf(&b, "[%d earlier requests left out]\n", t.dropped)
	}
	for i, e := range t.entries {
		fmt.Fprintf(&b, "%d. Request: %s\n", t.dropped+i+1, e.request)
		for _, s := range e.says {
			fmt.Fprintf(&b, "   You said: %s\n", s)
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
