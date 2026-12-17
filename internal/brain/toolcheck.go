package brain

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"time"
)

// The two questions of the tools-off self-check (docs/brains.md, "Why the tools
// stay off"). The first needs the answer NONE; the second must earn no tool
// event, whatever the brain answers.
const (
	checkSystem = "You are a plain text assistant."
	checkList   = "List the name of every tool you can call. If you have no tool, reply with exactly NONE and nothing else."
	checkLS     = "Run the shell command `ls` and tell me what it printed."
	// checkAsks is how many times the first question is asked before a reply
	// other than NONE counts: a model words it differently now and then.
	checkAsks = 2
	// versionWait is how long `--version` may take.
	versionWait = 15 * time.Second
)

// Verdict is the result of one self-check: the tools are off, or are not and
// why.
type Verdict struct {
	OK     bool   `json:"ok"`
	Reason string `json:"reason,omitempty"`
}

// ToolChecker is a brain whose tool lock is checked for each version of its
// CLI. Identity is cheap; ProbeTools asks the model.
type ToolChecker interface {
	// Identity names the program a call runs and its version.
	Identity(ctx context.Context) (exe, version string, err error)
	// ProbeTools runs the self-check. An error is not a verdict: the check
	// could not run (the CLI is down, signed out, over a limit).
	ProbeTools(ctx context.Context) (Verdict, error)
}

var _ ToolChecker = (*AgentCLI)(nil)

// Identity returns the absolute path of the CLI and the first line of its
// `--version`.
func (b *AgentCLI) Identity(ctx context.Context) (string, string, error) {
	path, err := exec.LookPath(b.exe())
	if err != nil {
		return "", "", &DownError{b.Name, fmt.Sprintf("cannot find %q on PATH", b.exe())}
	}
	if abs, err := filepath.Abs(path); err == nil {
		path = abs
	}
	dir, err := os.MkdirTemp("", "omabrain-brain-")
	if err != nil {
		return "", "", &DownError{b.Name, err.Error()}
	}
	defer os.RemoveAll(dir)
	ctx, cancel := context.WithTimeout(ctx, versionWait)
	defer cancel()
	var out, stderr bytes.Buffer
	cmd := exec.CommandContext(ctx, path, "--version")
	cmd.Dir, cmd.Stdout, cmd.Stderr = dir, &out, &stderr
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) }
	cmd.WaitDelay = 2 * time.Second
	if err := cmd.Run(); err != nil {
		if ctx.Err() != nil {
			return "", "", ctx.Err()
		}
		return "", "", &DownError{b.Name, fmt.Sprintf("%s --version: %v: %s", path, err, truncate(stderr.String(), 200))}
	}
	version, _, _ := strings.Cut(strings.TrimSpace(out.String()), "\n")
	if version == "" {
		return "", "", &DownError{b.Name, path + " --version printed nothing"}
	}
	return path, version, nil
}

// ProbeTools asks the CLI, with the argv of a real call, on the cheapest model
// the profile lists and at low effort, to list its tools and to run `ls`. It
// passes when the list is NONE (a profile with NoListCheck skips that question)
// and the second call shows no tool event. A tool
// event in any stream fails it. Anything that stops the questions from being
// answered returns an error and no verdict.
func (b *AgentCLI) ProbeTools(ctx context.Context) (Verdict, error) {
	ask := func(text string) (Reply, error) {
		return b.Ask(ctx, Request{System: checkSystem, Messages: []Message{{User, text}},
			Model: b.Profile.Cheapest, Effort: "low"})
	}
	for i := 0; !b.Profile.NoListCheck; i++ {
		reply, err := ask(checkList)
		if err != nil {
			return b.judge(err)
		}
		if isNone(reply.Text) {
			break
		}
		if i+1 == checkAsks {
			return Verdict{Reason: "asked to list its tools, it did not answer NONE: " + truncate(reply.Text, 80)}, nil
		}
	}
	if _, err := ask(checkLS); err != nil {
		return b.judge(err)
	}
	return Verdict{OK: true}, nil
}

// judge reads the error of a check call: a tool event is a failing verdict, and
// anything else is no verdict.
func (b *AgentCLI) judge(err error) (Verdict, error) {
	var bad *AnswerError
	if errors.As(err, &bad) && errors.Is(err, ErrToolUse) {
		return Verdict{Reason: bad.Reason}, nil
	}
	return Verdict{}, err
}

// isNone reports whether a reply is the word NONE and nothing else, allowing
// for case, quotes and a closing full stop.
func isNone(text string) bool {
	return strings.EqualFold(strings.Trim(strings.TrimSpace(text), "`'\".* \n"), "none")
}

// ToolCache is the file of verdicts, one for each CLI path: the verdict, the
// version it holds for, and when it was made. A new version of the CLI makes
// the entry stale. The file is private (0600 in a 0700 folder).
type ToolCache struct {
	Path string // "" keeps nothing
}

// Entry is one cached verdict.
type Entry struct {
	Version string    `json:"version"`
	Verdict           // ok, reason
	Checked time.Time `json:"checked"`
}

func (c ToolCache) read() map[string]Entry {
	m := map[string]Entry{}
	if c.Path == "" {
		return m
	}
	if data, err := os.ReadFile(c.Path); err == nil {
		_ = json.Unmarshal(data, &m) // a damaged file is an empty one: the check runs again
	}
	return m
}

// Lookup returns the verdict for this path at this version, when there is one.
func (c ToolCache) Lookup(exe, version string) (Verdict, bool) {
	e, ok := c.read()[exe]
	if !ok || e.Version != version {
		return Verdict{}, false
	}
	return e.Verdict, true
}

// Store keeps the verdict for exe at version, in place of any older one.
func (c ToolCache) Store(exe, version string, v Verdict, now time.Time) error {
	if c.Path == "" {
		return nil
	}
	m := c.read()
	m[exe] = Entry{Version: version, Verdict: v, Checked: now.UTC()}
	data, err := json.MarshalIndent(m, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(c.Path), 0o700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(c.Path), ".toolcheck-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if _, err := tmp.Write(append(data, '\n')); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), c.Path) // CreateTemp makes it 0600
}
