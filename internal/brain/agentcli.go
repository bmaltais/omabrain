// Package brain reaches a model. A Spec describes a brain; New builds the brain
// of its kind: agent-cli, openai or command.
package brain

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

// AgentCLI is a brain that runs an agent CLI as a model transport with every
// tool off. A call with a Session on a profile that is `live` keeps one process
// for the session: the process is a cache of the task record, and any failure,
// cancel, timeout or change of model, effort or system text kills it. A call
// with no Session, or on a profile that is not live, uses one process once.
type AgentCLI struct {
	Name    string
	Profile Profile
	Exe     string        // overrides the profile's exe: the path the call runs
	Timeout time.Duration // longest wait for one answer; 0 means AgentTimeout
	// ProbeLimit is the longest one tools-off check may take; 0 means DefaultProbeLimit.
	ProbeLimit time.Duration

	mu    sync.Mutex
	procs map[string]*liveProc // by session
	kept  map[string]*keptDir  // by session: the folders of the saved sessions of a CLI that ends after each answer
}

// drainWait is how long a process that has answered may take to leave by itself.
const drainWait = 2 * time.Second

// DefaultTimeout is the longest wait for one answer of a command or hosted
// openai brain that sets none (an agent CLI waits AgentTimeout).
const DefaultTimeout = 180 * time.Second

// NewAgentCLI returns the brain of a shipped profile.
func NewAgentCLI(profile string) (*AgentCLI, error) {
	p, err := LoadProfile(profile)
	if err != nil {
		return nil, err
	}
	return &AgentCLI{Name: profile, Profile: p}, nil
}

func (b *AgentCLI) exe() string {
	if b.Exe != "" {
		return b.Exe
	}
	return b.Profile.Exe
}

// model is the model a call runs on: the one chosen, else the profile's
// default, so a call never runs on the CLI's own default model.
func (b *AgentCLI) model(chosen string) string {
	if chosen != "" {
		return chosen
	}
	return b.Profile.DefaultModel
}

func (b *AgentCLI) timeout() time.Duration {
	if b.Timeout > 0 {
		return b.Timeout
	}
	return AgentTimeout
}

// Ask sends the messages the process has not seen (all of them, replayed as
// one, when it has none) and returns its answer. A transport failure is a
// *DownError; a bad answer is an *AnswerError. A cancelled ctx returns ctx's
// error. The process is killed on every error.
func (b *AgentCLI) Ask(ctx context.Context, req Request) (Reply, error) {
	if err := req.validate(b.Name); err != nil {
		return Reply{}, err
	}
	path, err := exec.LookPath(b.exe())
	if err != nil {
		return Reply{}, &DownError{b.Name, fmt.Sprintf("cannot find %q on PATH", b.exe())}
	}
	argv, err := b.Profile.Command(path, req.System, b.model(req.Model), req.Effort)
	if err != nil {
		return Reply{}, &AnswerError{Brain: b.Name, Reason: err.Error()}
	}
	if req.Thinking {
		argv = append(argv, b.Profile.ThinkingArgv...)
	}
	key := strings.Join(argv, "\x00")
	mapped, _ := b.Profile.mapEffort(b.model(req.Model), req.Effort) // Command has judged it
	if len(b.Profile.ACPConfig) > 0 {
		key += "\x00" + b.model(req.Model) + "\x00" + mapped // the session was opened with them, not the command
	}
	native := b.Profile.Native()
	if native {
		if !filepath.IsAbs(req.Dir) {
			return Reply{}, &AnswerError{Brain: b.Name, Reason: "a native brain needs the working folder (an absolute path) to run its tools in"}
		}
		sum := sha256.Sum256([]byte(req.System))
		key += "\x00" + req.Dir + "\x00" + hex.EncodeToString(sum[:6]) // its folder and its system text are part of what it started with
	}
	sessioned := req.Session != ""
	live := b.Profile.Live && sessioned
	resume := b.Profile.Resumes() && sessioned

	proc := b.take(req.Session, live)
	if proc != nil && !(proc.key == key && (req.Continuation || proc.extends(req.Messages)) && proc.inStep()) {
		proc.kill() // not what it has seen, or not what it started with: a cache miss
		proc = nil
	}
	var kept *keptDir
	if resume {
		kept = b.takeKept(req.Session)
		if kept != nil && !(kept.key == key && (req.Continuation || extendsSeen(kept.seen, req.Messages))) {
			kept.remove() // the same cache miss, for a saved session
			kept = nil
		}
	}
	held := proc != nil || kept != nil
	text, fresh, replayed := req.Last(), 1, false
	if held && req.Continuation {
		text = req.Delta[0].Text
	}
	if !held {
		text, fresh = replay(req.Messages), 0
		replayed = sessioned && (req.Continuation && (live || resume) || b.Profile.Kept() && len(req.Messages) > 1)
	}
	drop := func() { // the call failed: nothing it holds can be trusted
		if proc != nil {
			proc.kill()
		}
		kept.remove()
	}
	prompt := b.Profile.Prompt(text)
	if lim := b.Profile.PromptBytes; lim > 0 && len(prompt) > lim {
		drop()
		return Reply{}, &AnswerError{Brain: b.Name, Reason: fmt.Sprintf("the prompt is %d bytes, past the %d the CLI shows the model in full", len(prompt), lim)}
	}
	line, err := b.Profile.StdinText(prompt)
	if err != nil {
		drop()
		return Reply{}, err
	}
	if proc == nil {
		if resume {
			if kept == nil {
				dir, err := makeCallDir()
				if err != nil {
					return Reply{}, &DownError{b.Name, fmt.Sprintf("cannot make a folder for the call: %v", err)}
				}
				kept = &keptDir{dir: dir, id: newSessionID(), key: key}
			}
			argv = append(argv, b.Profile.SessionWords(len(kept.seen) == 0, kept.id)...)
		}
		files := b.Profile.FileTexts(req.System, prompt)
		// A login lock held by another call is waited for as long as a call may take.
		lockCtx, stop := context.WithTimeout(ctx, b.timeout())
		dir, cwd := "", ""
		switch {
		case kept != nil:
			dir = kept.dir
		case native: // its home outlives it, and its tools run in the person's folder
			if dir, err = nativeHome(b.Name); err != nil {
				stop()
				return Reply{}, &DownError{b.Name, fmt.Sprintf("cannot make the home of the brain: %v", err)}
			}
			cwd = req.Dir
		}
		proc, err = startLiveIn(lockCtx, argv, key, files, b.Profile, os.Environ(), dir, cwd)
		stop()
		if err == nil && native {
			pruneAgents(dir)
		}
		if err == nil && b.Profile.Stdin == "acp" {
			startCtx, stop := context.WithTimeout(ctx, b.timeout())
			if err = proc.acpStart(startCtx, b.Profile, acpStartOptions{System: b.Profile.escape(req.System), Model: b.model(req.Model), Effort: mapped}); err != nil {
				proc.kill()
				stop()
				if ctx.Err() != nil {
					return Reply{}, ctx.Err()
				}
				if errors.Is(err, ErrToolUse) {
					return Reply{}, &AnswerError{Brain: b.Name, Reason: err.Error(), Cause: ErrToolUse}
				}
				return Reply{}, &DownError{b.Name, fmt.Sprintf("cannot open a session on %q: %v", path, err)}
			}
			stop()
		}
		if err != nil {
			kept.remove()
			if ctx.Err() != nil {
				return Reply{}, ctx.Err()
			}
			return Reply{}, &DownError{b.Name, fmt.Sprintf("cannot start %q: %v", path, err)}
		}
	}
	if b.Profile.Stdin == "acp" {
		line = proc.acpPromptLine(prompt)
	} else {
		proc.newBook() // a native process's calls of this prompt
	}

	timeout := b.timeout()
	callCtx, cancel := context.WithTimeout(ctx, timeout)
	if native { // a long build keeps streaming: only a silence is a hang
		cancel()
		callCtx, cancel = context.WithCancel(ctx)
		proc.idle, proc.onTool, proc.onSubagent = timeout, req.OnTool, req.OnSubagent
	}
	defer cancel()
	proc.onLine = b.streamHook(req)
	out, err := proc.ask(callCtx, line, !live && b.Profile.Stdin != "acp")
	proc.onLine, proc.onTool, proc.onSubagent = nil, nil, nil
	reply, err := b.settle(ctx, proc, out, err, timeout)
	if err != nil {
		var done Reply // a native call that failed may have run tools: they happened, and are recorded
		if native && proc.book != nil {
			done.Tools = proc.book.all()
		}
		proc.kill()
		kept.remove()
		return done, err
	}
	reply.Fresh, reply.Replayed = fresh, replayed
	seenMessages := req.Messages
	if held && req.Continuation {
		switch {
		case proc != nil:
			seenMessages = append(append([]Message{}, proc.seen...), req.Delta...)
		case kept != nil:
			seenMessages = append(append([]Message{}, kept.seen...), req.Delta...)
		}
	}
	seen := append(append([]Message{}, seenMessages...), Message{Role: Assistant, Text: NoAnswer(reply.Text)})
	switch {
	case live:
		proc.seen = seen
		b.put(req.Session, proc)
	case resume:
		proc.drain(drainWait)
		kept.seen = seen
		b.putKept(req.Session, kept)
	case b.Profile.Stdin == "acp":
		proc.kill() // used once: no wait for an exit it was not asked for
	default:
		proc.drain(drainWait)
	}
	return reply, nil
}

// streamHook is what hears each line of the stream for req.OnText: nil when
// the call asks for no streaming, or the CLI has no reader for its stream.
func (b *AgentCLI) streamHook(req Request) func([]byte) {
	delta := streamers[b.Profile.Parser]
	if req.OnText == nil || delta == nil {
		return nil
	}
	native := b.Profile.Native()
	return func(line []byte) {
		// A native reply is plain words in many messages, and its calls are shown
		// by OnTool: only its thinking streams.
		if kind, chunk := delta(line); chunk != "" && !(native && kind == TextReply) {
			req.OnText(kind, chunk)
		}
	}
}

// settle turns what a call read into a Reply or an error of the kinds the
// router knows.
func (b *AgentCLI) settle(ctx context.Context, proc *liveProc, out []byte, askErr error, timeout time.Duration) (Reply, error) {
	if ctx.Err() != nil {
		return Reply{}, ctx.Err()
	}
	parse := parsers[b.Profile.Parser]
	if b.Profile.Native() {
		parse = nativeParsers[b.Profile.Parser]
	}
	reply, perr := parse(out)
	if perr == nil && b.Profile.Native() {
		perr = nativeReply(&reply, proc)
	}
	if errors.Is(perr, ErrToolUse) {
		// Even when the call was stopped (it timed out, or read too much) after
		// the tool event: the lock failed, whatever came after.
		return Reply{}, &AnswerError{Brain: b.Name, Reason: perr.Error(), Cause: ErrToolUse}
	}
	switch {
	case errors.Is(perr, ErrQuota):
		return Reply{}, &DownError{b.Name, perr.Error()}
	case errors.Is(askErr, context.DeadlineExceeded):
		return Reply{}, &DownError{b.Name, fmt.Sprintf("timed out after %s", timeout)}
	case errors.Is(askErr, errIdle):
		return Reply{}, &DownError{b.Name, fmt.Sprintf("no output for %s", timeout)}
	case errors.Is(askErr, errTooBig):
		return Reply{}, &AnswerError{Brain: b.Name, Reason: askErr.Error()}
	}
	switch {
	case perr == nil:
		reply.Text = b.Profile.unescape(reply.Text)
		if reply.Model == "" {
			reply.Model = proc.model
		}
		proc.model = reply.Model
		total := reply.CostUSD // total_cost_usd is a sum since the process started
		reply.CostUSD = max(total-proc.spent, 0)
		proc.spent = total
		return reply, nil
	case errors.Is(perr, ErrNoResult):
		if exit := proc.exitError(); exit != nil {
			return Reply{}, &DownError{b.Name, fmt.Sprintf("%v: %s", exit, truncate(proc.stderr.String(), 200))}
		}
	}
	reason := perr.Error()
	if !b.Profile.Live { // it ends after its answer, and says why it failed on stderr just before
		select {
		case <-proc.exited:
		case <-time.After(time.Second):
		}
	}
	if msg := proc.stderr.String(); msg != "" {
		reason += ": " + truncate(msg, 200) // a bad model, a signed-out account
	}
	return Reply{}, &AnswerError{Brain: b.Name, Reason: reason}
}

// take removes the session's process from the brain: the caller owns it until
// it puts it back.
func (b *AgentCLI) take(session string, live bool) *liveProc {
	if !live {
		return nil
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	p := b.procs[session]
	delete(b.procs, session)
	return p
}

func (b *AgentCLI) put(session string, p *liveProc) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.procs == nil {
		b.procs = map[string]*liveProc{}
	}
	if old := b.procs[session]; old != nil && old != p {
		old.kill()
	}
	b.procs[session] = p
}

// Release kills the process of a session and removes its saved session: the
// task ended, or the record changed. It is safe when the session has none.
func (b *AgentCLI) Release(session string) {
	b.mu.Lock()
	p, k := b.procs[session], b.kept[session]
	delete(b.procs, session)
	delete(b.kept, session)
	b.mu.Unlock()
	if p != nil {
		p.kill()
	}
	k.remove()
}

// Holds reports whether the brain keeps a process or a saved session for the
// session: a call then sends only what is new.
func (b *AgentCLI) Holds(session string) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	if p := b.procs[session]; p != nil {
		return !p.finished()
	}
	return b.kept[session] != nil
}

// Sessions is how many live processes and saved sessions the brain holds.
func (b *AgentCLI) Sessions() int {
	b.mu.Lock()
	defer b.mu.Unlock()
	return len(b.procs) + len(b.kept)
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

// nativeReply adds what the process's tool book holds to a native reply: the
// calls, and whether the prompt ended before the work did. A refused call ends
// the prompt in the CLI, with a notice of its own and no answer, so it is
// unfinished; so is a prompt the CLI cut at its own limit. A reply with no
// words and no call is no answer.
func nativeReply(r *Reply, proc *liveProc) error {
	if proc.book != nil {
		r.Tools = proc.book.all()
	}
	for _, c := range r.Tools {
		if c.Denied != "" {
			r.Unfinished = true
		}
	}
	r.Unfinished = r.Unfinished || r.Truncated
	if isQuota(r.Notice) { // a spent quota ends the turn, whatever tools ran before it
		return noAnswerError(r.Notice)
	}
	if strings.TrimSpace(r.Text) == "" && !r.Refused && len(r.Tools) == 0 {
		return noAnswerError(r.Notice)
	}
	return nil
}

// nativeHome is the home of a native brain: $XDG_STATE_HOME/omabrain/homes/NAME
// (0700). The CLI keeps its config, its sessions and its memory there, from one
// call to the next, so what it remembers lasts; it is the brain's own, never the
// person's (~/.copilot).
func nativeHome(name string) (string, error) {
	home, _ := os.UserHomeDir()
	root := XDGDir(os.Getenv, home, "XDG_STATE_HOME", filepath.Join(".local", "state"))
	if root == "" {
		return "", errors.New("no state folder (set HOME or XDG_STATE_HOME)")
	}
	dir := filepath.Join(root, "homes", filepath.Base(name))
	return dir, os.MkdirAll(dir, 0o700)
}

// staleAgent is how long an agent file of a native home may go unused before it
// is removed. A process that starts with a file writes it or touches it first
// (writeIfChanged), and the CLI reads it at its start, so a day is long past
// any process that could still need it.
const staleAgent = 24 * time.Hour

// pruneAgents removes the agent files of the home that nothing has started with
// for a day (the ones of system texts that changed).
func pruneAgents(home string) {
	files, _ := filepath.Glob(filepath.Join(home, "copilot-home", "agents", "brain-*.agent.md"))
	for _, f := range files {
		if fi, err := os.Lstat(f); err == nil && time.Since(fi.ModTime()) > staleAgent {
			_ = os.Remove(f)
		}
	}
}
