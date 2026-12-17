package act

import (
	"context"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"
)

// Result is what one action gave back.
type Result struct {
	Action Action
	Output string // what the tool returned; for a failed action, ""
	Err    string // why it failed; "" when it ran
}

func (r Result) OK() bool { return r.Err == "" }

// Execute runs one action on tools.
func Execute(ctx context.Context, tools Tools, a Action) Result {
	var (
		out string
		err error
	)
	switch a := a.(type) {
	case Read:
		out, err = tools.Read(a.Path, a.From, a.Lines)
	case Edit:
		out, err = tools.Edit(a.Path, a.Old, a.New)
	case Write:
		out, err = tools.Write(a.Path, a.Text)
	case Search:
		out, err = tools.Search(ctx, a.Pattern, a.Path)
	case Run:
		out, err = tools.Run(ctx, a.Cmd, a.Cwd, time.Duration(a.Timeout)*time.Second)
	default:
		err = fmt.Errorf("no tool for kind %q", a.Kind())
	}
	if err != nil {
		return Result{Action: a, Err: err.Error()}
	}
	return Result{Action: a, Output: out}
}

// Target is the short subject of an action: a path, a pattern or a command.
func Target(a Action) string {
	switch a := a.(type) {
	case Read:
		return a.Path
	case Edit:
		return a.Path
	case Write:
		return a.Path
	case Search:
		return a.Pattern
	case Run:
		return oneLine(a.Cmd, 60)
	}
	return ""
}

// Line is the one short line that shows an action and its result to the
// person. A run also shows its output, which the person asked to see.
func (r Result) Line() string {
	head := r.Action.Kind() + " " + Target(r.Action)
	if !r.OK() {
		return head + ": failed: " + oneLine(r.Err, 100)
	}
	switch r.Action.(type) {
	case Read:
		return fmt.Sprintf("%s: %d lines", head, lineCount(r.Output))
	case Search:
		if r.Output == "no matches" {
			return head + ": no matches"
		}
		return fmt.Sprintf("%s: %d matches", head, lineCount(r.Output))
	case Run:
		code, _, _ := strings.Cut(r.Output, "\n")
		return head + ": " + code
	case Write:
		// A write over an existing file shows both sizes and the share removed,
		// as the brain is told: the person must see that a file was replaced.
		if rest, ok := strings.CutPrefix(r.Output, writeReplacedPrefix+Target(r.Action)+": "); ok {
			return head + ": replaced " + strings.TrimSuffix(rest, writeAdvice)
		}
	}
	return head + ": ok"
}

// Detail is the output a run action shows under its line: the output after
// the exit line, cut to max lines. Other actions have none.
func (r Result) Detail(max int) string {
	if _, ok := r.Action.(Run); !ok || !r.OK() {
		return ""
	}
	_, body, _ := strings.Cut(r.Output, "\n")
	lines := strings.Split(strings.TrimRight(body, "\n"), "\n")
	if len(lines) == 1 && lines[0] == "" {
		return ""
	}
	if len(lines) > max {
		lines = append(lines[:max], fmt.Sprintf("[%d more lines]", len(lines)-max))
	}
	return strings.Join(lines, "\n")
}

// Feed is the full result as the brain sees it in the next round.
func (r Result) Feed() string {
	head := r.Action.Kind() + " " + Target(r.Action)
	if !r.OK() {
		return head + " FAILED: " + r.Err
	}
	return head + ":\n" + r.Output
}

func lineCount(s string) int {
	if s == "" {
		return 0
	}
	return strings.Count(strings.TrimSuffix(s, "\n"), "\n") + 1
}

func oneLine(s string, max int) string {
	s = strings.Join(strings.Fields(s), " ")
	if len(s) > max {
		cut := max
		for cut > 0 && !utf8.RuneStart(s[cut]) {
			cut-- // never cut inside a character
		}
		s = s[:cut] + "..."
	}
	return s
}
