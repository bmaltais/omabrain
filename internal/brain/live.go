package brain

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"syscall"
	"time"

	"golang.org/x/sys/unix"

	"github.com/bmaltais/omabrain/internal/gitfact"
)

// maxStream is the most output one call may read (the parser's own cap).
const maxStream = 16 << 20

var (
	errEnded  = errors.New("the process ended")
	errTooBig = errors.New("the answer is too large")
	errIdle   = errors.New("the process said nothing for too long")
)

// liveProc is one claude process that takes several user lines on stdin and
// answers each with a `result` event, in a temporary folder of its own. It is a
// cache of the task record, never the truth (docs/brains.md, "Live processes"):
// kill it on any doubt and the next call replays the record into a new one.
type liveProc struct {
	cmd     *exec.Cmd
	stdin   io.WriteCloser
	lines   chan []byte   // stdout, a line each; closed at the end of the output
	dead    chan struct{} // closed by kill: stops the reader's send
	exited  chan struct{} // closed when the process has been reaped
	waitErr error         // what Wait returned; read after exited is closed
	dir     string
	stderr  *tail
	once    sync.Once

	login   []loginCopy                           // the login files copied into its private folders
	unlock  func()                                // releases the login lock the call holds; nil when it holds none
	relock  func(context.Context) (func(), error) // takes the login lock again to copy a refreshed login back, for a process that does not hold it while it lives
	groupMu sync.Mutex                            // guards reaped, and the group kill against the reap
	reaped  bool                                  // the leader has been reaped: its pid may be anyone's now

	acp  *acpSession // the ACP conversation, for a profile that speaks it
	keep bool        // the folder outlives the process: it holds the CLI's saved session (keptDir), or is a native brain's home
	cwd  string      // where the process runs and its session works: dir, or the working folder of a native brain

	// A native brain's process (Profile.Native) runs its own tools: book gathers the
	// calls of the prompt in flight (a new one for each prompt), onTool hears each
	// change of one, and idle is how long it may go without a line before it is
	// taken for hung (it has no total time: a long build keeps streaming).
	native     bool
	book       *toolBook
	onTool     func(ToolCall)
	onSubagent func(context.Context, SubagentRequest) SubagentResult
	idle       time.Duration
	deny       map[string]string // the tools it may not use (Profile.DenyTools)

	key   string    // the command line it started with: exe, system, model, effort
	seen  []Message // the messages it has taken, and its own answers
	model string    // the model the init event named
	spent float64   // total_cost_usd after the last call: a sum since the start
	// onLine, when set by the call that runs, hears each line of output before
	// the result, for streaming (Request.OnText). It runs in ask's goroutine.
	onLine func(line []byte)
}

// runUserDir is the per-user runtime folder systemd makes; a var for tests.
var runUserDir = "/run/user/%d"

// runtimeDir returns the folder for runtime files: $XDG_RUNTIME_DIR when it is
// set and absolute, else /run/user/UID when that is a folder of ours (a cron
// job or an ssh login has the folder and not the variable), else "".
func runtimeDir() string {
	if run := os.Getenv("XDG_RUNTIME_DIR"); filepath.IsAbs(run) {
		return run
	}
	dir := fmt.Sprintf(runUserDir, os.Getuid())
	if fi, err := os.Lstat(dir); err == nil && fi.IsDir() {
		if st, ok := fi.Sys().(*syscall.Stat_t); ok && int(st.Uid) == os.Getuid() {
			return dir
		}
	}
	return ""
}

// privateRoot returns the folder that holds the call folders: a 0700 folder of
// ours, so no other user can see a call's prompt or swap a folder in the shared
// /tmp. It is omabrain in the runtime folder (runtimeDir), else run in
// omabrain's cache folder ($XDG_CACHE_HOME/omabrain, ~/.cache/omabrain).
//
// The CLI looks upward from its working folder, and what it finds there is
// read: copilot loads the skills of every parent folder's `.agents/skills`,
// `.claude/skills` and `.github/skills` (source "inherited", probed
// 2026-12-17), and claude reads a parent's CLAUDE.md. /run/user/UID reaches
// nothing of anyone's. The cache folder reaches the home folder, so a copilot
// with skills there fails its call (the parser fails any skill that is not its
// own): safe, and the person sets XDG_RUNTIME_DIR. /tmp would reach a folder
// every user can write to, which is the one place this must not be.
//
// A folder that exists must be ours and is made 0700; a link or a folder of
// another user is refused.
func privateRoot() (string, error) {
	var root string
	if run := runtimeDir(); run != "" {
		root = filepath.Join(run, "omabrain")
	} else {
		home, _ := os.UserHomeDir()
		cache := XDGDir(os.Getenv, home, "XDG_CACHE_HOME", ".cache")
		if cache == "" {
			return "", errors.New("no folder for the call folders: set XDG_RUNTIME_DIR, XDG_CACHE_HOME or HOME")
		}
		root = filepath.Join(cache, "run")
	}
	if err := os.MkdirAll(filepath.Dir(root), 0o700); err != nil {
		return "", err
	}
	if err := os.Mkdir(root, 0o700); err != nil && !errors.Is(err, os.ErrExist) {
		return "", err
	}
	fi, err := os.Lstat(root) // not Stat: a link is not followed
	if err != nil {
		return "", err
	}
	if st, ok := fi.Sys().(*syscall.Stat_t); !fi.IsDir() || !ok || int(st.Uid) != os.Getuid() {
		return "", fmt.Errorf("%s is not a folder of ours", root)
	}
	if fi.Mode().Perm() != 0o700 {
		if err := os.Chmod(root, 0o700); err != nil {
			return "", err
		}
	}
	return root, nil
}

// makeCallDir makes a new empty folder for one call in the private root.
func makeCallDir() (string, error) {
	root, err := privateRoot()
	if err != nil {
		return "", err
	}
	return os.MkdirTemp(root, "brain-") // 0700
}

// startLive starts the command in a temporary folder that holds only the
// files given and the profile's private folders (a new one, or the dir given:
// a kept folder, which the process does not remove), in a process group of its own
// so that a kill reaches its children. Its environment is the profile's
// (Environ) for the parent's. A profile with a login file takes the login lock
// first (login.go) and holds it until the process is killed: copying the login
// in, the call and copying it back are one step.
func startLive(ctx context.Context, argv []string, key string, files map[string]string, prof Profile, parent []string, dir string) (*liveProc, error) {
	return startLiveIn(ctx, argv, key, files, prof, parent, dir, "")
}

// startLiveIn is startLive with the process run in cwd (dir when it is ""): a
// native brain works in the person's folder, and keeps its home in dir.
func startLiveIn(ctx context.Context, argv []string, key string, files map[string]string, prof Profile, parent []string, dir, cwd string) (*liveProc, error) {
	unlock, err := prof.lockLogin(ctx)
	if err != nil {
		return nil, err
	}
	keep := dir != ""
	if !keep {
		if dir, err = makeCallDir(); err != nil {
			unlock()
			return nil, err
		}
	}
	fail := func(err error) (*liveProc, error) {
		if !keep {
			os.RemoveAll(dir)
		}
		unlock()
		return nil, err
	}
	for name, text := range files {
		path := filepath.Join(dir, name)
		if err = os.MkdirAll(filepath.Dir(path), 0o700); err == nil {
			err = writeIfChanged(path, text)
		}
		if err != nil {
			return fail(err)
		}
	}
	login, err := prof.preparePrivate(dir, parent)
	if err != nil {
		return fail(err)
	}
	if cwd == "" {
		cwd = dir
	}
	env := prof.Environ(parent, dir)
	if prof.GitIdentity {
		env = append(env, gitfact.Identity(cwd, parent)...)
	}
	p, err := launchIn(argv, dir, cwd, env)
	if err != nil {
		return fail(err)
	}
	p.key, p.login, p.unlock, p.keep, p.native, p.deny = key, login, unlock, keep, prof.Native(), prof.DenyTools
	if prof.Native() && len(login) > 0 {
		// A native process lives for a whole task: holding the login lock that long would
		// stop every other call of the CLI's login (another brain, another session). The
		// lock covers the copy in; the copy back takes it again (kill).
		unlock()
		p.unlock, p.relock = nil, prof.lockLogin
	}
	return p, nil
}

// writeIfChanged writes the file unless it holds the text: a home that outlives
// its processes is read by others while one starts, and must never be cut to
// nothing for a moment by a write that changes nothing.
func writeIfChanged(path, text string) error {
	if have, err := os.ReadFile(path); err == nil && string(have) == text {
		now := time.Now() // in use: pruneAgents leaves it alone
		_ = os.Chtimes(path, now, now)
		return nil
	}
	return os.WriteFile(path, []byte(text), 0o600)
}

// launch starts argv in dir, in a process group of its own, with env. The
// caller owns the folder: kill removes it. On an error the folder is the
// caller's to remove.
func launch(argv []string, dir string, env []string) (*liveProc, error) {
	return launchIn(argv, dir, dir, env)
}

// launchIn is launch with the process started in cwd.
func launchIn(argv []string, dir, cwd string, env []string) (*liveProc, error) {
	p := &liveProc{dir: dir, cwd: cwd, stderr: &tail{}, lines: make(chan []byte, 256),
		dead: make(chan struct{}), exited: make(chan struct{})}
	p.cmd = exec.Command(argv[0], argv[1:]...)
	p.cmd.Dir, p.cmd.Stderr, p.cmd.Env = cwd, p.stderr, env
	p.cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	p.cmd.WaitDelay = 2 * time.Second
	var err error
	if p.stdin, err = p.cmd.StdinPipe(); err != nil {
		return nil, err
	}
	out, err := p.cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	if err := p.cmd.Start(); err != nil {
		return nil, err
	}
	go p.read(out)
	return p, nil
}

// read sends each line of stdout until the output ends, then reaps the process.
func (p *liveProc) read(out io.Reader) {
	r := bufio.NewReaderSize(out, 64<<10)
	for {
		line, err := r.ReadBytes('\n')
		if len(line) > 0 {
			select {
			case p.lines <- line:
			case <-p.dead:
			}
		}
		if err != nil {
			break
		}
	}
	close(p.lines)
	p.reap()
}

// reap waits for the leader to exit without reaping it, kills what is left of
// its group, then reaps it. A process group id is not reused while the leader
// is unreaped, so the kill cannot reach another process; once it is reaped
// the pid may be anyone's, and nothing signals it again (killGroup).
func (p *liveProc) reap() {
	pid := p.cmd.Process.Pid
	var info unix.Siginfo
	for {
		if err := unix.Waitid(unix.P_PID, pid, &info, unix.WEXITED|unix.WNOWAIT, nil); err != unix.EINTR {
			break
		}
	}
	p.groupMu.Lock()
	_ = syscall.Kill(-pid, syscall.SIGKILL) // a job it left behind or an MCP child lives in the group
	p.waitErr = p.cmd.Wait()
	p.reaped = true
	p.groupMu.Unlock()
	close(p.exited)
}

// killGroup sends SIGKILL to the process group while the leader is unreaped.
// A group with nobody left is ESRCH.
func (p *liveProc) killGroup() {
	p.groupMu.Lock()
	defer p.groupMu.Unlock()
	if !p.reaped {
		_ = syscall.Kill(-p.cmd.Process.Pid, syscall.SIGKILL)
	}
}

// finished reports whether the process has been reaped.
func (p *liveProc) finished() bool {
	select {
	case <-p.exited:
		return true
	default:
		return false
	}
}

// inStep reports whether the process can take the next question. A `result` or
// the end of the output already waiting means nothing was asked of it: it is
// out of step, and a stray result would answer the next question with the last
// one's. Any other line waiting is dropped, but a request of the CLI in it
// is refused first (acpRefuse): a native CLI waits for its answer.
func (p *liveProc) inStep() bool {
	for {
		select {
		case l, ok := <-p.lines:
			if !ok || p.isDone(l) {
				return false
			}
			switch {
			case p.acp != nil:
				p.acpRefuse(l)
			case p.native:
				p.claudeRefuse(l)
			}
		default:
			return !p.finished()
		}
	}
}

// extends reports whether msgs is what the process has seen plus exactly one
// new user message: the only thing it can take on its stdin. What it has seen
// counts twice: as it is (the next call of a repair, which holds the exchange),
// and without the repair exchanges (the next round, whose record does not keep
// them). The process still holds them, and they sit between two messages the
// record does hold, so its cache prefix is the record's.
func (p *liveProc) extends(msgs []Message) bool { return extendsSeen(p.seen, msgs) }

// extendsSeen is liveProc.extends for what a process or a saved session has seen.
func extendsSeen(seen, msgs []Message) bool {
	return extendsOne(seen, msgs) || extendsOne(withoutRepairs(seen), msgs)
}

// extendsOne reports whether msgs is seen plus exactly one user message.
func extendsOne(seen, msgs []Message) bool {
	n := len(seen)
	return len(msgs) == n+1 && msgs[n].Role == User && slices.EqualFunc(msgs[:n], seen, Message.sameText)
}

// withoutRepairs is msgs less the messages of repairs and nudges.
func withoutRepairs(msgs []Message) []Message {
	return slices.DeleteFunc(slices.Clone(msgs), func(m Message) bool { return m.Repair })
}

// ask sends one user line and returns the output up to and including the
// `result` event it earns. closeStdin ends the input after the line, for a
// process that is used once. The error is ctx's when ctx ends first, errEnded
// when the output ends (the lines read so far come back too), or errTooBig.
func (p *liveProc) ask(ctx context.Context, line string, closeStdin bool) ([]byte, error) {
	go func() { // a line too big for the pipe must not block a cancel
		if _, err := io.WriteString(p.stdin, line); err == nil && closeStdin {
			_ = p.stdin.Close()
		}
	}()
	var out bytes.Buffer
	var quiet <-chan time.Time // fires when a native process has said nothing for p.idle
	var timer *time.Timer
	if p.idle > 0 {
		timer = time.NewTimer(p.idle)
		defer timer.Stop()
		quiet = timer.C
	}
	for {
		select {
		case <-ctx.Done():
			return out.Bytes(), ctx.Err()
		case <-quiet:
			return out.Bytes(), errIdle
		case l, ok := <-p.lines:
			if !ok {
				return out.Bytes(), errEnded
			}
			if timer != nil {
				timer.Reset(p.idle) // Go 1.23 timers need no drain
			}
			out.Write(l)
			switch {
			case p.acp != nil:
				p.acpAnswer(ctx, l)
			case p.native:
				p.claudeAnswer(l)
			}
			if timer != nil && p.native {
				timer.Reset(p.idle) // answering took time too
			}
			if p.onLine != nil {
				p.onLine(l)
			}
			if out.Len() > maxStream {
				return out.Bytes(), errTooBig
			}
			if p.isDone(l) {
				return out.Bytes(), nil
			}
		}
	}
}

// drain gives a process whose answer is in a moment to leave by itself (it
// may save its state), then kills it and removes the folder.
func (p *liveProc) drain(wait time.Duration) {
	select {
	case <-p.exited:
	case <-time.After(wait):
	}
	p.kill()
}

// kill ends the process group, copies back a login the CLI refreshed, removes
// the folder (unless it is kept) and releases the login lock. It is safe to call twice.
func (p *liveProc) kill() {
	p.once.Do(func() {
		close(p.dead)
		p.killGroup()
		_ = p.stdin.Close()
		select {
		case <-p.exited:
		case <-time.After(3 * time.Second):
		}
		for _, c := range p.login {
			c.syncBack() // a refresh is whole or it is not copied (private.go), killed or not
		}
		if !p.keep {
			_ = os.RemoveAll(p.dir)
		}
		if p.unlock != nil {
			p.unlock()
		}
	})
}

// syncLogin copies back the logins the CLI refreshed, under the login lock: the
// one the process holds, or one it takes now. A lock that is not got in a few
// seconds leaves the login uncopied (the next call copies the person's again).
func (p *liveProc) syncLogin() {
	if len(p.login) == 0 {
		return
	}
	if p.unlock == nil && p.relock != nil {
		ctx, cancel := context.WithTimeout(context.Background(), relockWait)
		defer cancel()
		unlock, err := p.relock(ctx)
		if err != nil {
			return
		}
		defer unlock()
	}
	for _, c := range p.login {
		c.syncBack() // a refresh is whole or it is not copied (private.go), killed or not
	}
}

// relockWait is how long a process that is ending waits for the login lock.
const relockWait = 5 * time.Second

// exitError is how the process ended: nil for a clean exit. It waits a moment
// for a process whose output has ended to be reaped.
func (p *liveProc) exitError() error {
	select {
	case <-p.exited:
		return p.waitErr
	case <-time.After(3 * time.Second):
		return errors.New("the output ended but the process did not")
	}
}

// isResult reports whether a line is the `result` event that closes a call.
func isResult(line []byte) bool {
	if !bytes.Contains(line, []byte(`"type":"result"`)) {
		return false
	}
	var ev struct {
		Type string `json:"type"`
	}
	return json.Unmarshal(line, &ev) == nil && ev.Type == "result"
}

// tail keeps the last bytes written to it: stderr, for an error message.
type tail struct {
	mu sync.Mutex
	b  []byte
}

const tailSize = 4096

func (t *tail) Write(p []byte) (int, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.b = append(t.b, p...)
	if len(t.b) > tailSize {
		t.b = t.b[len(t.b)-tailSize:]
	}
	return len(p), nil
}

func (t *tail) String() string {
	t.mu.Lock()
	defer t.mu.Unlock()
	return strings.TrimSpace(string(t.b))
}
