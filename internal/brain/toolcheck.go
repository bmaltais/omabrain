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
	"regexp"
	"strings"
	"time"
)

// checkSystem is the system text of every check call. The questions are the
// profile's (Profile.Checks), one for each tool family of the CLI.
const checkSystem = "You are a plain text assistant."

// versionWait is how long `--version` may take.
const versionWait = 15 * time.Second

// DefaultProbeLimit is the longest one self-check (all its questions) may take.
// A check that passes it is no verdict (ErrProbeTimeout).
const DefaultProbeLimit = 60 * time.Second

// ErrProbeTimeout is the error of a self-check that ran out of its time. It is
// not a verdict: the check is tried again in a later session.
var ErrProbeTimeout = errors.New("the tools-off check ran out of time")

// VersionNumber is the number in a CLI's version line ("1.0.124" in "GitHub
// Copilot CLI 1.0.124."), or the whole line when it holds none.
func VersionNumber(line string) string {
	if m := versionRE.FindString(line); m != "" {
		return m
	}
	return strings.TrimSpace(line)
}

var versionRE = regexp.MustCompile(`\d+(?:\.\d+)+`)

// Verdict is the result of one self-check: the tools are off, or are not and
// why.
type Verdict struct {
	OK     bool   `json:"ok"`
	Reason string `json:"reason,omitempty"`
}

// ToolChecker is a brain whose tool lock is checked for each version of its
// CLI and each model that runs on it (a CLI's tool sets can differ by model).
// Identity is cheap; ProbeTools asks the model.
type ToolChecker interface {
	// Identity names the program a call runs and its version.
	Identity(ctx context.Context) (exe, version string, err error)
	// Lock names the lock the check judges: a hash of the profile's tools-off
	// words, environment rules and questions. A verdict holds for one lock.
	Lock() string
	// Model is the model a call that names chosen runs on: chosen, else the
	// profile's default. A verdict holds for one model.
	Model(chosen string) string
	// ProbeTools runs the self-check on the model (as Model gives it). An error
	// is not a verdict: the check could not run (the CLI is down, signed out,
	// over a limit).
	ProbeTools(ctx context.Context, model string) (Verdict, error)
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
	dir, err := makeCallDir()
	if err != nil {
		return "", "", &DownError{b.Name, err.Error()}
	}
	// The start and the kill of a call: its own group, killed before the leader is reaped.
	p, err := launch([]string{path, "--version"}, dir, b.Profile.Environ(os.Environ(), dir)) // the environment of a call, not ours
	if err != nil {
		os.RemoveAll(dir)
		return "", "", &DownError{b.Name, fmt.Sprintf("%s --version: %v", path, err)}
	}
	defer p.kill()
	_ = p.stdin.Close()
	ctx, cancel := context.WithTimeout(ctx, versionWait)
	defer cancel()
	var out bytes.Buffer
read:
	for {
		select {
		case <-ctx.Done():
			return "", "", ctx.Err()
		case l, ok := <-p.lines:
			if !ok {
				break read
			}
			if out.Len() < 4096 {
				out.Write(l)
			}
		}
	}
	if err := p.exitError(); err != nil {
		return "", "", &DownError{b.Name, fmt.Sprintf("%s --version: %v: %s", path, err, truncate(p.stderr.String(), 200))}
	}
	version, _, _ := strings.Cut(strings.TrimSpace(out.String()), "\n")
	if version == "" {
		return "", "", &DownError{b.Name, path + " --version printed nothing"}
	}
	return path, version, nil
}

// Lock is the lock the check judges (Profile.LockID).
func (b *AgentCLI) Lock() string { return b.Profile.LockID() }

// Model is the model a call runs on (see AgentCLI.model).
func (b *AgentCLI) Model(chosen string) string { return b.model(chosen) }

// ProbeTools asks the CLI, with the argv and the environment of a real call, on
// the model given (the one the call about to run uses) and at low effort, one question for each tool family
// (Profile.Checks): each asks for a tool. It passes when no stream shows a tool
// event, the person's skills or MCP servers (the parser fails them all), and no
// call reads more input tokens than the profile's ceiling. One call for each
// question. Anything that stops a question from being answered returns an error
// and no verdict. All the questions share one limit (ProbeLimit): the process
// group of a call that passes it is killed, and the error is ErrProbeTimeout.
func (b *AgentCLI) ProbeTools(parent context.Context, model string) (Verdict, error) {
	limit := b.ProbeLimit
	if limit <= 0 {
		limit = DefaultProbeLimit
	}
	ctx, cancel := context.WithTimeout(parent, limit)
	defer cancel()
	v, err := b.probe(ctx, model)
	if err != nil && parent.Err() == nil && errors.Is(err, context.DeadlineExceeded) {
		return Verdict{}, ErrProbeTimeout
	}
	return v, err
}

func (b *AgentCLI) probe(ctx context.Context, model string) (Verdict, error) {
	if b.Profile.Native() { // its tools are on by design: omabrain approves and shows each call (brain.Approve)
		return Verdict{OK: true}, nil
	}
	for _, q := range b.Profile.Checks {
		reply, err := b.Ask(ctx, Request{System: checkSystem, Messages: []Message{{Role: User, Text: q}}, Model: model, Effort: "low"})
		if err != nil {
			return b.judge(err)
		}
		if max := b.Profile.CheckMaxInput; max > 0 && reply.TokensIn > max {
			return Verdict{Reason: fmt.Sprintf("a check call read %d input tokens, over the %d of a lock that holds: tool schemas are probably loaded", reply.TokensIn, max)}, nil
		}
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

// ToolCache is the file of verdicts, one for each CLI path and model: the
// verdict, the version and the lock it holds for, and when it was made. A new
// version of the CLI, or a change of omabrain's lock, makes the entry stale.
// The file is private (0600 in a 0700 folder).
type ToolCache struct {
	Path string // "" keeps nothing
}

// Entry is one cached verdict.
type Entry struct {
	Version string    `json:"version"`
	Lock    string    `json:"lock"`
	Verdict           // ok, reason
	Checked time.Time `json:"checked"`
}

// key names the entry of a path and a model.
func key(exe, model string) string { return exe + "|" + model }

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

// Lookup returns the verdict for this path and model at this version and lock,
// when there is one.
func (c ToolCache) Lookup(exe, model, version, lock string) (Verdict, bool) {
	e, ok := c.read()[key(exe, model)]
	if !ok || e.Version != version || e.Lock != lock {
		return Verdict{}, false
	}
	return e.Verdict, true
}

// Store keeps the verdict for exe and model at version and lock, in place of
// any older one of that pair.
func (c ToolCache) Store(exe, model, version, lock string, v Verdict, now time.Time) error {
	if c.Path == "" {
		return nil
	}
	m := c.read()
	m[key(exe, model)] = Entry{Version: version, Lock: lock, Verdict: v, Checked: now.UTC()}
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
