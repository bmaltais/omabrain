// Package brain reaches a model. A Spec describes a brain; New builds the brain
// of its kind: agent-cli, openai or command.
package brain

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"syscall"
	"time"
)

// Request is one call: the system text, the prompt, and what to run it on.
type Request struct {
	System string
	Prompt string
	Model  string // "" for the CLI's own default
	Effort string // a name of the effort scale; "" for the CLI's own default
}

// AgentCLI is a brain that runs an agent CLI as a model transport with every
// tool off. One process runs per call; a live process kept open for a whole
// task is a later slice.
type AgentCLI struct {
	Name    string
	Profile Profile
	Exe     string        // overrides the profile's exe: the path the call runs
	Timeout time.Duration // longest wait for one answer; 0 means DefaultTimeout
}

// DefaultTimeout is the longest wait for one answer when a brain sets none.
const DefaultTimeout = 180 * time.Second

// NewAgentCLI returns the brain of a shipped profile.
func NewAgentCLI(profile string) (*AgentCLI, error) {
	p, err := LoadProfile(profile)
	if err != nil {
		return nil, err
	}
	return &AgentCLI{Name: profile, Profile: p}, nil
}

// Ask runs the CLI once in an empty temporary folder and returns its answer.
// A transport failure is a *DownError; a bad answer is an *AnswerError. A
// cancelled ctx returns ctx's error.
func (b *AgentCLI) Ask(ctx context.Context, req Request) (Reply, error) {
	exe := b.Exe
	if exe == "" {
		exe = b.Profile.Exe
	}
	path, err := exec.LookPath(exe)
	if err != nil {
		return Reply{}, &DownError{b.Name, fmt.Sprintf("cannot find %q on PATH", exe)}
	}
	argv, err := b.Profile.Command(path, req.System, req.Model, req.Effort)
	if err != nil {
		return Reply{}, &AnswerError{Brain: b.Name, Reason: err.Error()}
	}
	line, err := userLine(req.Prompt)
	if err != nil {
		return Reply{}, err
	}
	dir, err := os.MkdirTemp("", "omabrain-brain-")
	if err != nil {
		return Reply{}, &DownError{b.Name, err.Error()}
	}
	defer os.RemoveAll(dir)

	timeout := b.Timeout
	if timeout == 0 {
		timeout = DefaultTimeout
	}
	callCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	var out, stderr bytes.Buffer
	cmd := exec.CommandContext(callCtx, argv[0], argv[1:]...)
	cmd.Dir = dir
	cmd.Stdin = strings.NewReader(line)
	cmd.Stdout, cmd.Stderr = &out, &stderr
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) }
	cmd.WaitDelay = 2 * time.Second
	runErr := cmd.Run()

	if ctx.Err() != nil {
		return Reply{}, ctx.Err()
	}
	if errors.Is(callCtx.Err(), context.DeadlineExceeded) {
		return Reply{}, &DownError{b.Name, fmt.Sprintf("timed out after %s", timeout)}
	}
	reply, perr := parsers[b.Profile.Parser](out.Bytes())
	switch {
	case perr == nil:
		return reply, nil
	case errors.Is(perr, ErrToolUse):
		return Reply{}, &AnswerError{Brain: b.Name, Reason: perr.Error(), Cause: ErrToolUse}
	case runErr != nil && errors.Is(perr, ErrNoResult):
		return Reply{}, &DownError{b.Name, fmt.Sprintf("%v: %s", runErr, truncate(stderr.String(), 200))}
	}
	return Reply{}, &AnswerError{Brain: b.Name, Reason: perr.Error()}
}

// userLine is the one stream-json user message the CLI reads on stdin.
func userLine(prompt string) (string, error) {
	msg := map[string]any{"type": "user", "message": map[string]any{
		"role":    "user",
		"content": []any{map[string]any{"type": "text", "text": prompt}},
	}}
	data, err := json.Marshal(msg)
	if err != nil {
		return "", err
	}
	return string(data) + "\n", nil
}
