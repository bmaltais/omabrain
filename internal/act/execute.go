package act

import (
	"context"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/bmaltais/omabrain/internal/brain"
)

// Result is what one action gave back.
type Result struct {
	Action   Action
	Output   string        // what the tool returned; for a failed action, ""
	Err      string        // why it failed; "" when it ran
	Elapsed  time.Duration // how long the tool took
	Edited   Edited        // what an edit that ran changed
	Abs      string        // the absolute path that a read, edit, write or search named, when the tools can tell; "" otherwise
	Subagent *brain.SubagentResult
}

// Locator is what tools that know their working folder add: the absolute path
// that a path of an action names.
type Locator interface{ Abs(path string) string }

// pathOf is the path that a read, edit, write or search names, and "" for the
// rest and for a search of the working folder.
func pathOf(a Action) string {
	switch a := a.(type) {
	case Read:
		return a.Path
	case Edit:
		return a.Path
	case Write:
		return a.Path
	case Search:
		return a.Path
	}
	return ""
}

func (r Result) OK() bool { return r.Err == "" }

// Execute runs one action on tools.
func Execute(ctx context.Context, tools Tools, a Action) Result {
	var (
		out    string
		edited Edited
		err    error
	)
	start := time.Now()
	switch a := a.(type) {
	case Read:
		out, err = tools.Read(a.Path, a.From, a.Lines)
	case Edit:
		edited, err = tools.Edit(a.Path, a.Old, a.New)
		out = "edited " + a.Path
	case Write:
		out, err = tools.Write(a.Path, a.Text)
	case Search:
		out, err = tools.Search(ctx, a.Pattern, a.Path)
	case Run:
		out, err = tools.Run(ctx, a.Cmd, a.Cwd, time.Duration(a.Timeout)*time.Second)
	default:
		err = fmt.Errorf("no tool for kind %q", a.Kind())
	}
	res := Result{Action: a, Output: out, Elapsed: time.Since(start), Edited: edited}
	if at, ok := tools.(Locator); ok {
		if p := pathOf(a); p != "" {
			res.Abs = at.Abs(p)
		}
	}
	if err != nil {
		res.Output, res.Err = "", err.Error()
	}
	return res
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
	case Subagent:
		if a.Description != "" {
			return oneLine(a.Description, 60)
		}
		return oneLine(a.Prompt, 60)
	case Native:
		return a.target()
	}
	return ""
}

// Line is the one short line that shows an action and its result to the
// person in -p. A run also shows its output, which the person asked to see.
func (r Result) Line() string {
	head := r.Action.Kind() + " " + Target(r.Action)
	if child, ok := r.subagentAction(); ok {
		if child.Error != "" {
			return head + ": failed: " + oneLine(child.Error, 100)
		}
		route := child.Brain
		if child.Model != "" {
			route += "/" + child.Model
		}
		if route == "" {
			return head + ": completed"
		}
		return head + ": completed by " + route
	}
	if n, ok := r.Action.(Native); ok && n.Call.Subagent != nil && n.Call.Subagent.Result != nil {
		child := n.Call.Subagent.Result
		if child.Error != "" {
			return head + ": child failed: " + oneLine(child.Error, 100)
		}
		route := child.Brain
		if child.Model != "" {
			route += "/" + child.Model
		}
		return head + ": routed by omabrain to " + route
	}
	if !r.OK() {
		return head + ": failed: " + r.Failure()
	}
	switch r.Action.(type) {
	case Native:
		return head + ": " + r.Note()
	case Read:
		n, cut := r.Count()
		return head + ": " + Counted(n, cut, "line", "lines")
	case Search:
		if r.Output == NoMatches {
			return head + ": " + NoMatches
		}
		n, cut := r.Count()
		return head + ": " + Counted(n, cut, "match", "matches")
	case Run:
		code, _, _ := strings.Cut(r.Output, "\n")
		return head + ": " + code
	case Write:
		// A write over an existing file shows both sizes and the share removed,
		// as the brain is told: the person must see that a file was replaced.
		if rest, ok := r.replacement(); ok {
			return head + ": replaced " + rest
		}
	}
	return head + ": ok"
}

// Counted is a count with its noun, "1 line" or "2 matches", with "+" after
// the number when there are more than were counted, as in a cut output.
func Counted(n int, more bool, one, many string) string {
	switch {
	case more:
		return fmt.Sprintf("%d+ %s", n, many)
	case n == 1:
		return "1 " + one
	}
	return fmt.Sprintf("%d %s", n, many)
}

// Failure is why a failed action failed, on one short line.
func (r Result) Failure() string { return oneLine(r.Err, 100) }

// NoMatches is what a search that found nothing returns.
const NoMatches = "no matches"

// The notes a tool puts in its output, which are not lines of the file or
// matches of the search.
var (
	readNote = regexp.MustCompile(`\n\[\d+ more lines; read from \d+\]$`)
	bytesCut = regexp.MustCompile(`(?m)^\[\.\.\. \d+ bytes cut \.\.\.\]$`)
)

// Count is how many lines a read returned, or how many matches a search did.
// cut says that the middle of the output is gone, so that there are more.
func (r Result) Count() (n int, cut bool) {
	out := r.Output
	if _, ok := r.Action.(Read); ok {
		out = readNote.ReplaceAllString(out, "")
	}
	n = LineCount(out)
	if bytesCut.MatchString(out) {
		return n - 1, true
	}
	return n, false
}

// replacement is the sizes of a write that replaced a file, and the share
// removed: "18,240 bytes -> 570 bytes, 96% removed".
func (r Result) replacement() (string, bool) {
	rest, ok := strings.CutPrefix(r.Output, writeReplacedPrefix+Target(r.Action)+": ")
	return strings.TrimSuffix(rest, writeAdvice), ok
}

// Replaced is what a write that replaced a file says of the old one: its size,
// and the share removed when the file shrank. ok is false for a new file.
func (r Result) Replaced() (was string, ok bool) {
	facts, ok := r.replacement()
	if _, write := r.Action.(Write); !write || !ok {
		return "", false
	}
	was, now, _ := strings.Cut(facts, " -> ")
	if _, share, shrank := strings.Cut(now, ", "); shrank {
		was += ", " + share
	}
	return was, true
}

// Exit is the exit code of a run that ran, and what it printed.
func (r Result) Exit() (code int, output string) {
	code, output, _ = exitLine(r.Output)
	return code, output
}

// exitLine reads the "exit N" line that a run result starts with, and returns
// what follows it. ok is false when the line is not there.
func exitLine(out string) (code int, rest string, ok bool) {
	first, rest, _ := strings.Cut(out, "\n")
	number, found := strings.CutPrefix(first, "exit ")
	code, err := strconv.Atoi(number)
	if !found || err != nil {
		return 0, rest, false
	}
	return code, rest, true
}

// Tail is what is shown of a run's output, by -p and the terminal alike: the
// output made plain, and of it the last max lines, because the error and the
// summary come last. hidden counts the lines before them, without the note of
// cut bytes, which is no line of the output.
func (r Result) Tail(max int) (shown []string, hidden int) {
	_, output := r.Exit()
	output = Plain(output, false)
	if output == "" {
		return nil, 0
	}
	lines := strings.Split(output, "\n")
	over := len(lines) - max
	if over <= 0 {
		return lines, 0
	}
	for _, line := range lines[:over] {
		if !bytesCut.MatchString(line) {
			hidden++
		}
	}
	return lines[over:], hidden
}

// Hidden is the line that stands for the hidden lines of a fold.
func Hidden(n int) string {
	if n == 1 {
		return "… +1 line"
	}
	return fmt.Sprintf("… +%d lines", n)
}

// Detail is the output a run action shows under its line: the output after
// the exit line, folded to max lines. Other actions have none.
func (r Result) Detail(max int) string {
	if !r.runs() || !r.OK() {
		return ""
	}
	shown, hidden := r.Tail(max)
	if hidden > 0 {
		shown = append([]string{Hidden(hidden)}, shown...)
	}
	return strings.Join(shown, "\n")
}

// Feed is the full result as the brain sees it in the next round.
func (r Result) Feed() string {
	head := r.Action.Kind() + " " + Target(r.Action)
	if child, ok := r.subagentAction(); ok {
		return childFeed(head, child)
	}
	if n, ok := r.Action.(Native); ok && n.Call.Subagent != nil && n.Call.Subagent.Result != nil {
		return childFeed(head, n.Call.Subagent.Result)
	}
	if !r.OK() {
		return head + " FAILED: " + r.Err
	}
	return head + ":\n" + r.Output
}

func (r Result) subagentAction() (*brain.SubagentResult, bool) {
	if _, ok := r.Action.(Subagent); ok && r.Subagent != nil {
		return r.Subagent, true
	}
	return nil, false
}

func childFeed(head string, child *brain.SubagentResult) string {
	var b strings.Builder
	route := child.Brain
	if route == "" {
		route = "no brain"
	}
	fmt.Fprintf(&b, "%s routed to %s", head, route)
	if child.Model != "" {
		fmt.Fprintf(&b, "/%s", child.Model)
	}
	if child.BackgroundRequested {
		b.WriteString(" (background requested; omabrain ran it inline to return the summary)")
	}
	if child.Error != "" {
		fmt.Fprintf(&b, " and failed: %s", child.Error)
	}
	if child.Summary != "" {
		b.WriteString("\nSummary:\n")
		b.WriteString(child.Summary)
	}
	if len(child.ChangedPaths) > 0 {
		b.WriteString("\nChanged files:\n")
		b.WriteString(strings.Join(child.ChangedPaths, "\n"))
	}
	if len(child.Commands) > 0 {
		b.WriteString("\nCommands:\n")
		for _, command := range child.Commands {
			fmt.Fprintf(&b, "%s: exit %d\n", command.Line, command.Exit)
		}
	}
	return b.String()
}

// LineCount is the number of lines of s.
func LineCount(s string) int {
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
		s = s[:cut] + "…"
	}
	return s
}
