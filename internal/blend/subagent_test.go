package blend

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/bmaltais/omabrain/internal/act"
	"github.com/bmaltais/omabrain/internal/brain"
	"github.com/bmaltais/omabrain/internal/outcome"
	"github.com/bmaltais/omabrain/internal/transcript"
)

func TestRoutedChildUsesFreshContextAndLocalFirstRole(t *testing.T) {
	r := newRig(t, spec("local"), spec("cloud", func(s *brain.Spec) { s.Local = false }))
	r.write("roles.toml", "[edit]\nbrain = \"cloud\"\n")
	var history []outcome.Line
	for name, passes := range map[string]int{"local": 245, "cloud": 240} {
		for i := 0; i < 250; i++ {
			result := outcome.OK
			if i >= passes {
				result = outcome.Fail
			}
			history = append(history, outcome.Line{
				Role: "subagent", Task: "edit", Brain: name, Result: result,
			})
		}
	}

	r.log(history...)
	r.set.Refresh()
	r.brains["cloud"].replies = []string{
		`{"say":"Delegating.","actions":[{"kind":"subagent","description":"create a note","prompt":"create file note.txt containing hi"}],"more":true}`,
		`{"say":"The child created note.txt."}`,
	}
	r.brains["local"].replies = []string{
		`{"say":"Writing the note.","actions":[{"kind":"write","path":"note.txt","text":"hi"}],"more":true}`,
		`{"say":"Created note.txt with hi."}`,
	}

	root := t.TempDir()
	request := "add a note; parent-only-context"
	parent, err := r.set.NewTurn(context.Background(), request, TurnOpts{Dir: root, Watch: r.set.NewWatch()})
	if err != nil {
		t.Fatal(err)
	}
	rec := r.set.BeginRecord(context.Background(), transcript.Header{Request: request, Dir: root, System: "project system"}, nil, nil)
	loop := &act.Loop{Chooser: parent, Tools: act.FS{Root: root}, Dir: root, System: "project system"}
	parent.Attach(rec, loop)
	turn, err := loop.Run(context.Background(), request)
	rec.End(context.Background(), turn, err)
	if err != nil {
		t.Fatal(err)
	}
	if turn.Brain != "cloud" {
		t.Fatalf("parent brain = %q, want its edit role's cloud pin", turn.Brain)
	}
	child := turn.Rounds[0].Results[0].Subagent
	if child == nil || child.Brain != "local" {
		t.Fatalf("child route = %+v, parent results = %+v, outcomes = %+v", child, turn.Rounds[0].Results, r.lines())
	}
	if data, err := os.ReadFile(filepath.Join(root, "note.txt")); err != nil || string(data) != "hi" {
		t.Fatalf("child file = %q, err = %v, child = %+v", data, err, child)
	}
	if child.Summary != "Created note.txt with hi." || len(child.ChangedPaths) != 1 || child.ChangedPaths[0] != filepath.Join(root, "note.txt") {
		t.Fatalf("child result = %+v", child)
	}
	if len(r.brains["local"].seen) != 2 || r.brains["local"].seen[0].Session == r.brains["cloud"].seen[0].Session {
		t.Fatalf("child did not get a fresh session: parent=%q child=%+v", r.brains["cloud"].seen[0].Session, r.brains["local"].seen)
	}
	childPrompt := r.brains["local"].seen[0]
	if strings.Contains(childPrompt.Messages[0].Text, "parent-only-context") || childPrompt.System != "project system" {
		t.Errorf("child prompt inherited parent context or lost system instructions: %+v", childPrompt)
	}
	var parentPassed, childPassed bool
	for _, line := range r.lines() {
		switch {
		case line.Role == "subagent" && line.Brain == "local":
			childPassed = line.Result == outcome.OK
		case line.Role == "edit" && line.Brain == "cloud":
			parentPassed = line.Result == outcome.OK
		}
	}
	if !childPassed || !parentPassed {
		t.Errorf("parent and child outcomes were not graded independently: %+v", r.lines())
	}
}

func TestRoutedChildCannotDelegateAgain(t *testing.T) {
	r := newRig(t, spec("local"))
	r.brains["local"].replies = []string{
		`{"say":"Delegating again.","actions":[{"kind":"subagent","prompt":"another task"}],"more":true}`,
		`{"say":"Nested delegation was refused."}`,
	}
	root := t.TempDir()
	request := "independent task"
	chooser, err := r.set.NewTurn(context.Background(), request, TurnOpts{Dir: root, Subagent: true})
	if err != nil {
		t.Fatal(err)
	}
	rec := r.set.BeginRecord(context.Background(), transcript.Header{Request: request, Dir: root}, nil, nil)
	loop := &act.Loop{Chooser: chooser, Tools: act.FS{Root: root}, Dir: root}
	chooser.Attach(rec, loop)
	turn, err := loop.Run(context.Background(), request)
	rec.End(context.Background(), turn, err)
	if err != nil {
		t.Fatal(err)
	}
	if len(turn.Rounds) != 2 {
		t.Fatalf("child rounds = %d, want the refused delegation followed by a response", len(turn.Rounds))
	}
	nested := turn.Rounds[0].Results[0]
	if nested.OK() || nested.Err != "nested child turns are disabled" {
		t.Errorf("nested request = %+v, want explicit refusal", nested)
	}
	if len(r.brains["local"].seen) != 2 {
		t.Errorf("child requests = %d, want no further routed turn", len(r.brains["local"].seen))
	}
}
