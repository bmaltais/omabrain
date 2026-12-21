// Package retro reads the transcripts of the last days into a short digest, asks
// for proposals in a fixed shape, and checks the answer against the digest
// (docs/retro.md). It is pure: the caller opens the files and asks the brain.
//
// Everything a transcript holds is untrusted text. Nothing here runs any of it.
package retro

import (
	"bufio"
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/bmaltais/omabrain/internal/act"
	"github.com/bmaltais/omabrain/internal/blend"
	"github.com/bmaltais/omabrain/internal/brain"
)

// Turn is what the digest keeps of one transcript.
type Turn struct {
	ID, Dir, Request string
	Time             time.Time
	Stop             string
	By               []string // brain/model, each once, in the order they answered
	Rounds           int
	Repairs, Nudges  int
	Fallbacks        int
	NoFallback       bool // it failed with fallback off (--no-fallback)
	Confined         bool // it ran with --root (docs/safety.md, "A confined run")
	Secs, Cost       float64
	Tools            map[string]int // actions and native calls, by kind ("run" is a command)
	Steps            []string       // each action shortened, in order: "$go test" for a command, else the kind
	Commands         []string       // the command lines, whole but on one line
	Failed           []string       // commands that exited non-zero, and actions that failed
	Denied           []string       // actions that were refused
	Errors           []string       // why calls, or the turn, failed
}

// line is the fields of a transcript line that the digest needs.
type line struct {
	Type, Dir, Root, Request, Kind, Brain, Model, Format, Raw, Error, Stop string
	Time                                                                   time.Time
	Round, Rounds                                                          int
	Secs, Cost                                                             float64
	Sent                                                                   []struct{ Role, Text string }
	Tools                                                                  []struct {
		Kind, Title, Input, Status, Denied, Output string
		Paths                                      []string
		Exit                                       int
	}
}

// round is the actions of a protocol brain's answer, waiting for the message
// that holds their results.
type round struct {
	n       int
	actions []act.Action
}

// ReadTurn reads a transcript (docs/data-model.md, "Transcript") line by line:
// a file can be far larger than what is kept of it, since a brain that holds no
// session is sent the record again at every call. A line that cannot be read, as
// one cut short by a crash, is skipped.
func ReadTurn(r io.Reader, id string) (Turn, error) {
	t := Turn{ID: id, Tools: map[string]int{}}
	var pending round
	br := bufio.NewReader(r)
	for {
		data, err := br.ReadBytes('\n')
		var l line
		if len(data) > 0 && json.Unmarshal(data, &l) == nil {
			switch l.Type {
			case "start":
				t.Time, t.Dir, t.Request = l.Time, l.Dir, oneLine(l.Request)
				t.Confined = l.Root != ""
			case "call":
				if len(pending.actions) > 0 && l.Round != pending.n {
					t.actions(pending.actions, resultsIn(l))
					pending = round{}
				}
				t.call(l)
				// The answer whose actions ran is the last one of its round that reads.
				if l.Error == "" && l.Format != brain.FormatNative {
					if ans, perr := act.ParseAnswer(l.Raw); perr == nil {
						pending = round{l.Round, ans.Actions}
					}
				}
			case "end":
				t.Stop = oneLine(l.Stop)
				t.Cost = l.Cost
				t.Rounds = max(t.Rounds, l.Rounds)
				t.error(l.Error)
			}
		}
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return t, err
		}
	}
	t.actions(pending.actions, "") // the turn ended before their results were sent
	return t, nil
}

// call takes in what a call says of itself and, for a native brain, its calls.
func (t *Turn) call(l line) {
	// A call that failed may name no model: the brain alone adds nothing.
	name, model := oneLine(l.Brain), oneLine(l.Model)
	listed := slices.ContainsFunc(t.By, func(by string) bool { return model == "" && strings.HasPrefix(by, name+"/") })
	if by := strings.Trim(name+"/"+model, "/"); by != "" && !listed && !slices.Contains(t.By, by) {
		t.By = append(t.By, by)
	}
	t.Rounds = max(t.Rounds, l.Round)
	t.Secs += l.Secs
	t.Cost += l.Cost // until the end line gives the turn's own
	switch act.CallKind(l.Kind) {
	case act.CallRepair:
		t.Repairs++
	case act.CallNudge:
		t.Nudges++
	case act.CallFallback:
		t.Fallbacks++
	}
	t.error(l.Error)
	for _, c := range l.Tools {
		kind, input := oneLine(c.Kind), oneLine(c.Input)
		if kind == "execute" {
			kind = "run"
		}
		t.step(kind, input)
		what := input
		if kind != "run" || what == "" {
			what = oneLine(c.Title)
			if len(c.Paths) > 0 {
				what += " " + oneLine(filepath.Base(c.Paths[0]))
			}
		}
		switch {
		case c.Denied != "":
			t.Denied = append(t.Denied, what+": "+oneLine(c.Denied))
		case kind == "run" && c.Exit != 0:
			t.Failed = append(t.Failed, fmt.Sprintf("%s (exit %d)", what, c.Exit))
		case c.Status == "failed":
			why, _, _ := strings.Cut(c.Output, "\n")
			t.Failed = append(t.Failed, what+": "+cmp.Or(oneLine(why), "failed"))
		}
	}
}

// step counts an action and notes it for the sequences.
func (t *Turn) step(kind, command string) {
	t.Tools[kind]++
	if kind != "run" {
		t.Steps = append(t.Steps, kind)
		return
	}
	t.Commands = append(t.Commands, command)
	if s := program(command); s != "" {
		t.Steps = append(t.Steps, "$"+s)
	}
}

// resultsIn is the newest results message a call was sent; "" when none was.
func resultsIn(l line) string {
	for i := len(l.Sent) - 1; i >= 0; i-- {
		if strings.HasPrefix(l.Sent[i].Text, "Results:\n") {
			return l.Sent[i].Text
		}
	}
	return ""
}

// actions takes in the actions of one round, with what results says of them. A
// result starts "N. KIND TARGET" (act.Result.Feed), and is looked for after the
// one before it, so a numbered line of some output is not taken for it.
func (t *Turn) actions(actions []act.Action, results string) {
	rest := "\n" + results
	for i, a := range actions {
		kind, command := a.Kind(), ""
		if run, ok := a.(act.Run); ok {
			command = oneLine(run.Cmd)
		}
		t.step(kind, command)
		head := fmt.Sprintf("\n%d. %s %s", i+1, kind, act.Target(a))
		_, after, found := strings.Cut(rest, head)
		if !found {
			continue
		}
		rest = after
		what := kind + " " + oneLine(act.Target(a))
		if command != "" {
			what = command
		}
		if msg, failed := strings.CutPrefix(after, " FAILED: "); failed {
			msg, _, _ = strings.Cut(msg, "\n")
			if strings.Contains(msg, "refused") {
				t.Denied = append(t.Denied, what+": "+oneLine(msg))
			} else {
				t.Failed = append(t.Failed, what+": "+oneLine(msg))
			}
		} else if exit, ran := strings.CutPrefix(after, ":\nexit "); ran && kind == "run" {
			if exit, _, _ = strings.Cut(exit, "\n"); exit != "0" {
				t.Failed = append(t.Failed, fmt.Sprintf("%s (exit %s)", what, exit))
			}
		}
	}
}

func (t *Turn) error(msg string) {
	t.NoFallback = t.NoFallback || strings.Contains(msg, blend.ErrNoFallback.Error())
	msg, _, _ = strings.Cut(msg, "\n")
	if msg = oneLine(msg); msg != "" && !slices.Contains(t.Errors, msg) {
		t.Errors = append(t.Errors, msg)
	}
}
