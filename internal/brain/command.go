package brain

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"syscall"
	"time"
)

// Command is a brain that runs a program: the system text and the prompt go
// to its stdin, its stdout is the answer. The words {model} and {effort} in
// the argv are replaced (docs/brains.md).
type Command struct {
	name    string
	argv    []string
	efforts []string
	cost    Cost
	timeout time.Duration
}

func buildCommand(s Spec) (Brain, error) {
	return &Command{name: s.Name, argv: s.Command, efforts: s.Efforts, cost: s.Cost, timeout: s.Timeout}, nil
}

// Ask runs the program once in an empty temporary folder. A program that is
// missing, crashes with no output, or times out is a *DownError; an empty
// answer is an *AnswerError.
func (b *Command) Ask(ctx context.Context, req Request) (Reply, error) {
	if err := req.validate(b.name); err != nil {
		return Reply{}, err
	}
	effort, err := ResolveEffort(b.efforts, req.Effort)
	if err != nil {
		return Reply{}, &AnswerError{Brain: b.name, Reason: err.Error()}
	}
	holes := strings.NewReplacer("{model}", req.Model, "{effort}", effort)
	argv := make([]string, len(b.argv))
	for i, w := range b.argv {
		argv[i] = holes.Replace(w)
	}
	path, err := exec.LookPath(argv[0])
	if err != nil {
		return Reply{}, &DownError{b.name, fmt.Sprintf("cannot find %q on PATH", argv[0])}
	}
	dir, err := makeCallDir()
	if err != nil {
		return Reply{}, &DownError{b.name, err.Error()}
	}
	defer os.RemoveAll(dir)

	timeout := b.timeout
	if timeout == 0 {
		timeout = DefaultTimeout
	}
	callCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	input := Transcript(req.Messages)
	if req.System != "" {
		input = req.System + "\n\n" + input
	}
	var out, stderr bytes.Buffer
	cmd := exec.CommandContext(callCtx, path, argv[1:]...)
	cmd.Dir, cmd.Stdin, cmd.Stdout, cmd.Stderr = dir, strings.NewReader(input), &out, &stderr
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) }
	cmd.WaitDelay = waitDelay
	runErr := cmd.Run()

	if ctx.Err() != nil {
		return Reply{}, ctx.Err()
	}
	// It exited with 0; something it started still held the pipe. Judged before
	// the time limit, which may have passed during that wait.
	if errors.Is(runErr, exec.ErrWaitDelay) {
		runErr = nil
	} else if errors.Is(callCtx.Err(), context.DeadlineExceeded) {
		return Reply{}, &DownError{b.name, fmt.Sprintf("timed out after %s", timeout)}
	}
	text := strings.TrimSpace(out.String())
	switch {
	case runErr != nil:
		return Reply{}, &DownError{b.name, fmt.Sprintf("%v: %s", runErr, truncate(stderr.String(), 200))}
	case text == "":
		return Reply{}, &AnswerError{Brain: b.name, Reason: "empty answer"}
	}
	reply := Reply{Text: text, Model: req.Model, CostUSD: b.cost.For(req.Model)}
	if effort != "" {
		reply.Effort = effort
	}
	return reply, nil
}
