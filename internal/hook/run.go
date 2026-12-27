package hook

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"reflect"
	"strings"
	"syscall"
	"time"
	"unicode/utf8"
)

// DefaultTimeout is how long a hook may run when its settings name no timeout.
const DefaultTimeout = 600 * time.Second

const (
	maxOutput = 64 << 10 // the most of a hook's stdout or stderr that is read
	maxReason = 10000    // the most of a reason that is told
)

// waitDelay is how long a hook's output is waited for once it ended, while
// something it started still holds the pipe. A test shortens it.
var waitDelay = 2 * time.Second

// outcome is what one hook said of a call.
type outcome struct {
	blocked string // why the call may not run; "" when this hook lets it
	notices []string
}

// run runs one hook in dir with the payload on its stdin, in a process group of
// its own that is killed on a timeout or a cancel.
func (h handler) run(ctx context.Context, dir string, payload []byte) outcome {
	timeout := DefaultTimeout
	if h.Timeout > 0 {
		timeout = time.Duration(h.Timeout * float64(time.Second))
	}
	runCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	name, args := "sh", []string{"-c", h.Command}
	if h.Args != nil {
		expand := func(s string) string { return strings.ReplaceAll(s, "${CLAUDE_PROJECT_DIR}", dir) }
		name, args = expand(h.Command), make([]string, len(h.Args))
		for i, a := range h.Args {
			args[i] = expand(a)
		}
	}
	cmd := exec.CommandContext(runCtx, name, args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "CLAUDE_PROJECT_DIR="+dir)
	cmd.Stdin = bytes.NewReader(payload)
	stdout, stderr := &capped{}, &capped{}
	cmd.Stdout, cmd.Stderr = stdout, stderr
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) }
	cmd.WaitDelay = waitDelay
	err := cmd.Run()

	code := -1 // it did not start, or a signal ended it
	if cmd.ProcessState != nil {
		code = cmd.ProcessState.ExitCode()
	}
	errText := strings.TrimSpace(stderr.String())
	switch {
	case ctx.Err() != nil:
		return outcome{} // Check blocks a cancelled call
	case code == -1 && errors.Is(runCtx.Err(), context.DeadlineExceeded):
		return h.failed(fmt.Sprintf("timed out after %s", timeout))
	case code == -1:
		return h.failed(fmt.Sprintf("did not run to its end: %v", err))
	case code == 2:
		if errText == "" {
			errText = "the hook " + short(h.Command) + " exited 2 and gave no reason"
		}
		return outcome{blocked: capText(errText, maxReason)}
	}
	// An answer in JSON decides, whatever the exit code. One that is cut short is
	// a failure, never a yes.
	var o outcome
	if out := bytes.TrimSpace(stdout.Bytes()); bytes.HasPrefix(out, []byte("{")) {
		var decided bool
		if o, decided = h.answer(out, payload); decided {
			return o
		}
	}
	if code != 0 {
		first, _, _ := strings.Cut(errText, "\n")
		f := h.failed(strings.TrimSuffix(fmt.Sprintf("exited %d: %s", code, capText(first, 200)), ": "))
		f.notices = append(o.notices, f.notices...)
		return f
	}
	return o
}

// answer reads a hook's JSON output. A decision omabrain cannot carry out as
// the hook means it (ask, defer, a changed input) blocks the call. decided is
// false when the output says nothing of the call, so the exit code still counts.
func (h handler) answer(out, payload []byte) (o outcome, decided bool) {
	var a struct {
		Decision string `json:"decision"` // the older form: "block" or "approve"
		Reason   string `json:"reason"`
		Message  string `json:"systemMessage"`
		Specific struct {
			Decision string          `json:"permissionDecision"`
			Reason   string          `json:"permissionDecisionReason"`
			Input    json.RawMessage `json:"updatedInput"`
		} `json:"hookSpecificOutput"`
	}
	if err := json.Unmarshal(out, &a); err != nil {
		return h.failed("printed output that is not valid JSON: " + err.Error()), true
	}
	if a.Message != "" {
		o.notices = append(o.notices, "PreToolUse hook "+short(h.Command)+": "+capText(a.Message, maxReason))
	}
	block := func(what, reason string) {
		if reason != "" {
			what += ": " + reason
		}
		o.blocked = capText(what, maxReason)
	}
	s := a.Specific
	switch {
	case s.Decision == "deny":
		if s.Reason == "" {
			s.Reason = "the hook " + short(h.Command) + " denied it and gave no reason"
		}
		o.blocked = capText(s.Reason, maxReason)
	case s.Decision == "ask":
		block("the hook asks for the person's approval, and omabrain has no prompt to ask with", s.Reason)
	case s.Decision == "defer":
		block("the hook defers the call, which omabrain cannot do", s.Reason)
	case s.Decision == "" && a.Decision == "block":
		if a.Reason == "" {
			a.Reason = "the hook " + short(h.Command) + " blocked it and gave no reason"
		}
		o.blocked = capText(a.Reason, maxReason)
	case len(s.Input) > 0 && string(s.Input) != "null" && changes(s.Input, payload):
		reason := "the hook changes the input of the call (updatedInput), which omabrain does not do, so it was not run"
		if s.Reason != "" {
			reason += ": " + s.Reason
		}
		block(reason+"\nThe input the hook wants", string(s.Input))
	}
	return o, o.blocked != "" || s.Decision != "" || a.Decision != ""
}

// changes reports whether updated differs from the tool_input of the payload.
func changes(updated json.RawMessage, payload []byte) bool {
	var want any
	var had struct {
		Input any `json:"tool_input"`
	}
	if json.Unmarshal(updated, &want) != nil || json.Unmarshal(payload, &had) != nil {
		return true
	}
	return !reflect.DeepEqual(want, had.Input)
}

// failed is a hook that gave no answer: the call runs and the person is told,
// unless the hook is set to block on failure.
func (h handler) failed(what string) outcome {
	what = "PreToolUse hook " + short(h.Command) + " " + what
	if h.OnFailure == "block" {
		return outcome{blocked: capText(what+" (it is set to block on failure)", maxReason)}
	}
	return outcome{notices: []string{what + "; the call was not checked by it"}}
}

// short is a command as a message names it.
func short(command string) string {
	command = strings.Join(strings.Fields(command), " ")
	if len(command) > 80 {
		command = capText(command, 80)
	}
	return "`" + command + "`"
}

// capText is the start of s, at most max bytes, never inside a character.
func capText(s string, max int) string {
	if len(s) <= max {
		return s
	}
	for max > 0 && !utf8.RuneStart(s[max]) {
		max--
	}
	return s[:max] + "…"
}

// capped keeps the first maxOutput bytes written to it and drops the rest.
type capped struct{ buf bytes.Buffer }

func (c *capped) Write(p []byte) (int, error) {
	if room := maxOutput - c.buf.Len(); room > 0 {
		c.buf.Write(p[:min(room, len(p))])
	}
	return len(p), nil
}

func (c *capped) Bytes() []byte  { return c.buf.Bytes() }
func (c *capped) String() string { return c.buf.String() }
