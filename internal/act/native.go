package act

import (
	"fmt"
	"path/filepath"
	"strings"

	"github.com/bmaltais/omabrain/internal/brain"
)

// Native is the action of a result that a native brain ran itself, with its own
// tool (brain.ToolCall): it was never asked of omabrain, so it is never
// executed here, only shown, recorded and counted like an action that ran.
type Native struct {
	Call brain.ToolCall
	Dir  string // the working folder, so that a path inside it is shown short
}

// Kind is the call's kind in the words of the action protocol: its ACP kind,
// with execute as run and anything the protocol has no word for as tool.
func (n Native) Kind() string {
	switch n.Call.Kind {
	case "read", "edit", "delete", "move", "search", "fetch", "think":
		return n.Call.Kind
	case "execute":
		return "run"
	}
	return "tool"
}

// Changes reports whether the call changed files: an edit, a delete or a move
// that ran.
func (n Native) Changes() bool {
	if n.Call.Subagent != nil && n.Call.Subagent.Result != nil && len(n.Call.Subagent.Result.ChangedPaths) > 0 {
		return true
	}
	switch n.Call.Kind {
	case "edit", "delete", "move":
		return n.Call.Status == "completed" && n.Call.Denied == ""
	}
	return false
}

// target is what the call acted on: its command, its first path (short when it
// is in the working folder), else its title.
func (n Native) target() string {
	switch {
	case n.Kind() == "run":
		return oneLine(n.Call.Input, 60)
	case len(n.Call.Paths) > 0:
		p := n.Call.Paths[0]
		if rel, err := filepath.Rel(n.Dir, p); n.Dir != "" && filepath.IsAbs(p) && err == nil && !strings.HasPrefix(rel, "..") {
			p = rel
		}
		if more := len(n.Call.Paths) - 1; more > 0 {
			p += fmt.Sprintf(" and %d more", more)
		}
		return p
	}
	return oneLine(n.Call.Title, 60)
}

// ResultOf is the result of a call a native brain ran. A call that omabrain
// refused, or that failed or never ended, has an error; a command's output
// starts with its "exit N" line, as a run's does.
func ResultOf(c brain.ToolCall, dir string) Result {
	n := Native{Call: c, Dir: dir}
	res := Result{Action: n, Output: c.Output, Elapsed: c.Took}
	if c.Subagent != nil {
		res.Subagent = c.Subagent.Result
	}
	if n.Kind() == "run" {
		res.Output = fmt.Sprintf("exit %d\n%s", c.Exit, c.Output)
	}
	switch {
	case c.Denied != "":
		res.Err = "refused: " + c.Denied
	case c.Status == "failed":
		res.Err = "failed: " + oneLine(strings.SplitN(c.Output+"\n", "\n", 2)[0], 100)
	case !c.Ended():
		res.Err = "did not finish"
	}
	if res.Err != "" {
		res.Output = ""
	}
	if len(c.Paths) > 0 && res.OK() {
		if p := c.Paths[0]; filepath.IsAbs(p) {
			res.Abs = p
		} else if dir != "" {
			res.Abs = filepath.Join(dir, p)
		}
	}
	return res
}

// resultsOf are the results of the calls of one round of a native brain.
func resultsOf(calls []brain.ToolCall, dir string) []Result {
	out := make([]Result, len(calls))
	for i, c := range calls {
		out[i] = ResultOf(c, dir)
	}
	return out
}

// Streamed reports whether the result was shown as it happened (Loop.OnTool),
// so that the round's own print leaves it out.
func (r Result) Streamed() bool { _, ok := r.Action.(Native); return ok }

// Ended reports whether the result is over: always, but for a call of a native
// brain that is still running.
func (r Result) Ended() bool {
	n, ok := r.Action.(Native)
	return !ok || n.Call.Ended()
}

// runs reports whether the result is a command's: a run, or a native call of
// the shell.
func (r Result) runs() bool {
	switch a := r.Action.(type) {
	case Run:
		return true
	case Native:
		return a.Kind() == "run"
	}
	return false
}

// Note is what a native call that ran says of itself after its head: a
// command's exit code, a read's lines, else ok.
func (r Result) Note() string {
	switch r.Action.Kind() {
	case "run":
		code, _, _ := strings.Cut(r.Output, "\n")
		return code
	case "read", "search":
		return Counted(LineCount(r.Output), false, "line", "lines")
	}
	return "ok"
}

// nativeText is the message that answers a native round that is not the last:
// one line for each call, no output (the CLI holds them), and what to do next.
// It is also what a process that starts in the middle of the task is told of
// the rounds before (the replay), so it is the handoff.
func nativeText(results []Result) string {
	var b strings.Builder
	denied := false
	if len(results) == 0 {
		b.WriteString("No tool ran.\n")
	} else {
		b.WriteString("Your tool calls so far in that round, one line each (their output is left out):\n")
		for i, res := range results {
			fmt.Fprintf(&b, "%d. %s\n", i+1, told(res))
			if n, ok := res.Action.(Native); ok && n.Call.Subagent != nil && n.Call.Subagent.Result != nil {
				b.WriteString(childFeed("Child", n.Call.Subagent.Result))
				b.WriteByte('\n')
				if len(n.Call.Subagent.Result.Commands) > 0 {
					for _, command := range n.Call.Subagent.Result.Commands {
						fmt.Fprintf(&b, "Child command %s: exit %d\n", command.Line, command.Exit)
					}
				}
				if n.Call.Subagent.Result.Error != "" {
					denied = true
				}
			} else if n, ok := res.Action.(Native); ok && n.Call.Denied != "" {
				denied = true
			}
		}
	}
	if denied {
		b.WriteString("\nA call that was refused is not to be tried again. Do the rest of the work another way, or say what is blocked.\n")
	}
	b.WriteString("\nContinue the work. When it is done, answer with a short summary of what you did, and claim only what a result showed.\n")
	return b.String()
}

// told is the line that tells a brain of a call: the line the person sees, but
// with the whole reason of a refused call. A CLI whose refusal carries no words
// (ACP) reads the reason here, and a hook's reason can say what to do instead.
func told(res Result) string {
	if n, ok := res.Action.(Native); ok && n.Call.Denied != "" && (n.Call.Subagent == nil || n.Call.Subagent.Result == nil) {
		return res.Action.Kind() + " " + Target(res.Action) + ": failed: " + res.Err
	}
	return res.Line()
}

// carriedText is what a brain that takes over a round is told of the calls a
// failed native brain ran in it: one line each, no output. They happened, so
// the brain is not to do them again.
func carriedText(results []Result) string {
	var b strings.Builder
	b.WriteString("The brain that began this round failed, after it ran these tool calls (one line each, their output is left out):\n")
	for i, res := range results {
		fmt.Fprintf(&b, "%d. %s\n", i+1, told(res))
		if n, ok := res.Action.(Native); ok && n.Call.Subagent != nil && n.Call.Subagent.Result != nil {
			b.WriteString(childFeed("Child", n.Call.Subagent.Result))
			b.WriteByte('\n')
		}
	}
	b.WriteString("\nThey are done: do not repeat them. Read what you need to check the files they changed, and carry on with the request.\n")
	return b.String()
}
