// Package act is the action protocol of docs/tool-loop.md: what a brain may
// ask for, how an answer is read, how the actions run, and the round loop.
package act

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"sort"
	"strings"

	"github.com/bmaltais/omabrain/internal/brain"
)

// Answer is what a brain says in one round.
type Answer struct {
	Say     string
	Actions []Action
	More    bool
}

// Action is one thing a brain asks omabrain to do. The concrete types below
// are the whole set; the kind table decodes them.
type Action interface {
	Kind() string
}

type Read struct {
	Path  string `json:"path"`
	From  int    `json:"from"`  // first line, counted from 1; 0 means 1
	Lines int    `json:"lines"` // how many lines; 0 means the default
}

type Edit struct {
	Path string `json:"path"`
	Old  string `json:"old"`
	New  string `json:"new"`
}

type Write struct {
	Path string `json:"path"`
	Text string `json:"text"`
}

type Search struct {
	Pattern string `json:"pattern"`
	Path    string `json:"path"` // "" means the working folder
}

type Run struct {
	Cmd     string `json:"cmd"`
	Cwd     string `json:"cwd"`     // "" means the working folder
	Timeout int    `json:"timeout"` // seconds; 0 means the default
}

type Subagent struct {
	Agent       string `json:"agent"`
	Prompt      string `json:"prompt"`
	Description string `json:"description"`
}

func (Read) Kind() string     { return "read" }
func (Edit) Kind() string     { return "edit" }
func (Write) Kind() string    { return "write" }
func (Search) Kind() string   { return "search" }
func (Run) Kind() string      { return "run" }
func (Subagent) Kind() string { return "subagent" }

// kindSpec is one row of the kind table: the fields an action of that kind
// must have, the ones it may have, and how to decode it.
type kindSpec struct {
	required []string
	optional []string
	decode   func(data []byte) (Action, error)
	desc     string            // what the action does, for a server that takes the kinds as functions
	integers []string          // the fields that are whole numbers; every other field is text
	notes    map[string]string // a line of help for a field, for the same
}

func decodeAs[T Action](data []byte) (Action, error) {
	var a T
	if err := json.Unmarshal(data, &a); err != nil {
		return nil, err
	}
	return a, nil
}

var kinds = map[string]kindSpec{
	"read": {[]string{"path"}, []string{"from", "lines"}, decodeAs[Read],
		"Return the lines of a file.", []string{"from", "lines"}, map[string]string{"from": "first line, counted from 1", "lines": "how many lines"}},
	"edit": {[]string{"path", "old", "new"}, nil, decodeAs[Edit],
		"Replace the one exact match of old with new in a file. It fails when old matches zero times or more than once, so give enough text to be unique. Use write for a new file.", nil, nil},
	"write": {[]string{"path", "text"}, nil, decodeAs[Write],
		"Write the whole file, and make its folders.", nil, map[string]string{"text": "the whole file"}},
	"search": {[]string{"pattern"}, []string{"path"}, decodeAs[Search],
		"Run rg and return the matches.", nil, map[string]string{"pattern": "a regex", "path": "a folder or file; the working folder when absent"}},
	"run": {[]string{"cmd"}, []string{"cwd", "timeout"}, decodeAs[Run],
		"Run bash -c cmd and return the exit code and the output.", []string{"timeout"}, map[string]string{"cwd": "a folder; the working folder when absent", "timeout": "seconds"}},
	"subagent": {[]string{"prompt"}, []string{"agent", "description"}, decodeAs[Subagent],
		"Route an independent task to a fresh child turn. The child uses the normal router, preferring a local brain when utility is close, and returns a summary.", nil, map[string]string{"agent": "optional named agent definition to use", "description": "short name for the task", "prompt": "the complete independent task"}},
}

func kindNames() string {
	names := make([]string, 0, len(kinds))
	for k := range kinds {
		names = append(names, k)
	}
	sort.Strings(names)
	return strings.Join(names, ", ")
}

// ParseAnswer reads the text of a brain's answer: the one JSON object it holds
// (brain.AnswerJSON), with a code fence or some words around it tolerated. A
// text that holds no answer object, or two, is read whole, and is an error
// when it is not exactly one JSON object. An
// unknown field, an unknown kind or a missing field fails with a message that
// names it, so the brain can correct it. Nothing is dropped silently.
func ParseAnswer(text string) (Answer, error) {
	text = brain.StripFence(text)
	if obj, ok := brain.AnswerJSON(text); ok {
		text = obj
	}
	fields, err := decodeObject([]byte(text))
	if err != nil {
		return Answer{}, fmt.Errorf("the answer is not one JSON object: %w", err)
	}
	if err := checkFields(fields, nil, []string{"say", "actions", "more"}); err != nil {
		return Answer{}, fmt.Errorf("the answer: %w", err)
	}
	var ans Answer
	if raw, ok := fields["say"]; ok {
		if err := json.Unmarshal(raw, &ans.Say); err != nil {
			return Answer{}, fmt.Errorf(`"say" must be a string`)
		}
	}
	if raw, ok := fields["more"]; ok {
		if err := json.Unmarshal(raw, &ans.More); err != nil {
			return Answer{}, fmt.Errorf(`"more" must be true or false`)
		}
	}
	if raw, ok := fields["actions"]; ok {
		var list []json.RawMessage
		if err := json.Unmarshal(raw, &list); err != nil {
			return Answer{}, fmt.Errorf(`"actions" must be a list of objects`)
		}
		for i, item := range list {
			a, err := parseAction(item)
			if err != nil {
				return Answer{}, fmt.Errorf("action %d: %w", i+1, err)
			}
			ans.Actions = append(ans.Actions, a)
		}
	}
	return ans, nil
}

func parseAction(data []byte) (Action, error) {
	fields, err := decodeObject(data)
	if err != nil {
		return nil, fmt.Errorf("not an object: %w", err)
	}
	var kind string
	if err := json.Unmarshal(fields["kind"], &kind); err != nil || kind == "" {
		return nil, fmt.Errorf(`missing field "kind" (a string; one of %s)`, kindNames())
	}
	spec, ok := kinds[kind]
	if !ok {
		return nil, fmt.Errorf("unknown kind %q (want one of %s)", kind, kindNames())
	}
	delete(fields, "kind")
	if err := checkFields(fields, spec.required, spec.optional); err != nil {
		return nil, fmt.Errorf("%s: %w", kind, err)
	}
	body, _ := json.Marshal(fields)
	a, err := spec.decode(body)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", kind, err)
	}
	return a, nil
}

// decodeObject decodes data as exactly one JSON object and nothing after it.
func decodeObject(data []byte) (map[string]json.RawMessage, error) {
	dec := json.NewDecoder(bytes.NewReader(data))
	var fields map[string]json.RawMessage
	if err := dec.Decode(&fields); err != nil {
		return nil, err
	}
	if fields == nil {
		return nil, errors.New("got null")
	}
	if _, err := dec.Token(); !errors.Is(err, io.EOF) {
		return nil, errors.New("text after the object")
	}
	return fields, nil
}

// checkFields names the first missing required field or unknown field.
func checkFields(fields map[string]json.RawMessage, required, optional []string) error {
	known := map[string]bool{}
	for _, f := range required {
		known[f] = true
		if _, ok := fields[f]; !ok {
			return fmt.Errorf("missing field %q", f)
		}
	}
	for _, f := range optional {
		known[f] = true
	}
	var unknown []string
	for f := range fields {
		if !known[f] {
			unknown = append(unknown, f)
		}
	}
	if len(unknown) > 0 {
		sort.Strings(unknown)
		return fmt.Errorf("unknown field %q", unknown[0])
	}
	return nil
}
