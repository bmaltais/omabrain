package act

import (
	"cmp"
	"errors"
	"path/filepath"
	"sort"

	"github.com/bmaltais/omabrain/internal/brain"
	"github.com/bmaltais/omabrain/internal/route"
)

// Pick is the brain a chooser gives the loop for the rest of a turn, or until
// it fails.
type Pick struct {
	Name          string // for the person and the log
	Brain         Brain
	Model, Effort string // what to ask for; "" for the brain's own
	Why           string // why it was chosen, for the status line
	Window        int    // the brain's context window in tokens; 0 means brain.DefaultWindow
	// PromptLimit is the most tokens one prompt of the brain holds in full; 0
	// for no limit. Past it the grok CLI shows the model an excerpt and a
	// path to a file that is gone by the next round (docs/brains.md, "Grok").
	// It bounds a prompt, not the record: a brain that holds the turn's session
	// is sent only the new messages.
	PromptLimit int
}

// Attempt is what one brain spent in a turn: the calls that went to it.
type Attempt struct {
	Secs                float64 // wall time of its calls, repairs included
	Model, Effort       string  // of its last reply
	TokensIn, TokensOut int
	CostUSD             float64
	// What its turn took of the brain, for the outcome line: the rounds it
	// answered, the corrected answers it was asked for, and the times its live
	// process was started again and sent the record.
	Rounds, Repairs, Restarts int
}

// Chooser gives the loop its brains, one at a time, and hears how each did.
// The router implements it; the loop asks, runs the round, and on a failure
// asks for the next pick (docs/routing.md, "Fallback").
type Chooser interface {
	// Choose returns the next pick. A chooser may retry a brain after failure
	// before moving on. The error says why no pick is left.
	Choose() (Pick, error)
	// Failed says the brain failed the turn: err is a *brain.DownError when it
	// was not reached, and anything else when its answer was bad.
	Failed(p Pick, a Attempt, err error) error
	// Finished says the brain took the turn to its end, and gives the turn so
	// that it can be graded.
	Finished(p Pick, a Attempt, t Turn) error
}

// PromptSizer is a Chooser that wants to know how big the prompt is: the loop
// tells it before each Choose, in tokens (the system text and the record, the
// estimate that prunes). The router leaves out a brain whose window is too
// small for it.
type PromptSizer interface{ PromptSize(tokens int) }

// Fixed is a chooser for one brain that has no one to fall back to: a test, or
// a caller that wants no routing.
type Fixed struct {
	Name          string
	Brain         Brain
	Model, Effort string
	used          bool
}

func (f *Fixed) Choose() (Pick, error) {
	if f.used {
		return Pick{}, errors.New("this turn has one brain")
	}
	f.used = true
	return Pick{Name: f.Name, Brain: f.Brain, Model: f.Model, Effort: f.Effort, Why: "fixed"}, nil
}

func (*Fixed) Failed(Pick, Attempt, error) error  { return nil }
func (*Fixed) Finished(Pick, Attempt, Turn) error { return nil }

// Evidence is what the turn did, for route.Grade: the commands it ran with
// their exit codes, the files it changed, and whether the brain said or did
// anything. A run that failed to run, such as a timeout, has exit -1.
func (t Turn) Evidence() route.Evidence {
	var ev route.Evidence
	changed := map[string]bool{}
	for _, r := range t.Rounds {
		if r.Answer.Say != "" || len(r.Answer.Actions) > 0 || r.Format == brain.FormatNative && len(r.Results) > 0 {
			ev.Answered = true
		}
		for _, res := range r.Results {
			switch a := res.Action.(type) {
			case Run:
				if res.Blocked {
					continue
				}
				ev.Commands = append(ev.Commands, route.Command{Line: a.Cmd, Exit: exitCode(res)})
			case Write:
				if res.OK() {
					changed[cmp.Or(res.Abs, a.Path)] = true
				}
			case Edit:
				if res.OK() {
					changed[cmp.Or(res.Abs, a.Path)] = true
				}
			case Subagent:
				if res.Subagent != nil {
					addChildEvidence(&ev, changed, res.Subagent)
				}
			case Native: // a call of the brain's own tools counts as the action of its kind
				switch {
				case a.Kind() == "run" && a.Call.Denied == "":
					ev.Commands = append(ev.Commands, route.Command{Line: a.Call.Input, Exit: nativeExit(a.Call, res)})
				case a.Changes():
					for _, p := range a.Call.Paths {
						if !filepath.IsAbs(p) && a.Dir != "" {
							p = filepath.Join(a.Dir, p)
						}
						changed[filepath.Clean(p)] = true // by absolute path, as the other actions are (res.Abs)
					}
				}
				if a.Call.Subagent != nil && a.Call.Subagent.Result != nil {
					addChildEvidence(&ev, changed, a.Call.Subagent.Result)
				}
			}
		}
	}
	ev.FilesChanged = len(changed)
	return ev
}

func addChildEvidence(ev *route.Evidence, changed map[string]bool, child *brain.SubagentResult) {
	for _, p := range child.ChangedPaths {
		changed[filepath.Clean(p)] = true
	}
	for _, command := range child.Commands {
		ev.Commands = append(ev.Commands, route.Command{Line: command.Line, Exit: command.Exit})
	}
}

// ChangedPaths are the files the turn's own actions or routed children changed.
func (t Turn) ChangedPaths() []string {
	changed := map[string]bool{}
	for _, r := range t.Rounds {
		for _, res := range r.Results {
			switch a := res.Action.(type) {
			case Write, Edit:
				if res.OK() {
					changed[filepath.Clean(cmp.Or(res.Abs, pathOf(a)))] = true
				}
			case Subagent:
				if res.Subagent != nil {
					for _, p := range res.Subagent.ChangedPaths {
						changed[filepath.Clean(p)] = true
					}
				}
			case Native:
				if a.Changes() {
					for _, p := range a.Call.Paths {
						if !filepath.IsAbs(p) && a.Dir != "" {
							p = filepath.Join(a.Dir, p)
						}
						changed[filepath.Clean(p)] = true
					}
				}
				if a.Call.Subagent != nil && a.Call.Subagent.Result != nil {
					for _, p := range a.Call.Subagent.Result.ChangedPaths {
						changed[filepath.Clean(p)] = true
					}
				}
			}
		}
	}
	paths := make([]string, 0, len(changed))
	for p := range changed {
		paths = append(paths, p)
	}
	sort.Strings(paths)
	return paths
}

// nativeExit is the exit code of a native run: the CLI's own code when it gave
// a non-zero one (a failed call is not OK, so its result carries none), else
// the rule of exitCode.
func nativeExit(c brain.ToolCall, r Result) int {
	if c.Exit != 0 {
		return c.Exit
	}
	return exitCode(r)
}

// exitCode is the exit code of a run that ran, else -1.
func exitCode(r Result) int {
	if code, _, ok := exitLine(r.Output); r.OK() && ok {
		return code
	}
	return -1
}
