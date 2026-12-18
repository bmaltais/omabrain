package term

// The shell lines of the person, and what the brain gets of them
// (docs/terminal.md, "Shell lines and the brain").

import (
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"syscall"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/bmaltais/omabrain/internal/act"
)

// maxRawOutput is how much of a command's terminal bytes is held, before
// they are cleaned and cut to act.MaxShellOutput.
const maxRawOutput = 64 << 10

// notKept stands for the output of a line that ran without capture.
const notKept = "[output not kept]"

// background matches the "&" that starts a background job, not "&&", ">&",
// "&>" or "|&". A quoted "&" before a space matches too; that line only loses
// its captured output.
var background = regexp.MustCompile(`(^|[^&<>|])&($|[\s;)])`)

// elevate matches a line that starts with sudo, doas or pkexec. Their
// password is remembered per terminal, and each script run is a new one, so
// under script they would ask for it on every line.
var elevate = regexp.MustCompile(`^\s*(sudo|doas|pkexec)(\s|$)`)

// tailWriter passes what is written to it on to the terminal and keeps its
// end.
type tailWriter struct {
	to  io.Writer // nil passes nothing on
	b   []byte
	cut bool // the start is gone
}

func (w *tailWriter) Write(p []byte) (int, error) {
	if w.to != nil {
		if n, err := w.to.Write(p); err != nil {
			return n, err
		}
	}
	w.b = append(w.b, p...)
	if over := len(w.b) - maxRawOutput; over > 0 {
		w.b, w.cut = w.b[over:], true
	}
	return len(p), nil
}

// quote makes s one word of a POSIX shell.
func quote(s string) string { return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'" }

// ptyScript is what `script -c` runs for a line. script runs it with bash
// (see shellCmd); it puts the person's SHELL back and runs the line in bash,
// as without script. HUP is ignored, because the pseudo-terminal hangs up when
// the line ends and would kill what the line left in the background. So that
// omabrain can end the line when its own terminal closes (runScript), the shell
// first writes its process id, which is the session of the line, to fd 3.
func ptyScript(line, shell string, hasShell bool) string {
	restore := "unset SHELL"
	if hasShell {
		restore = "export SHELL=" + quote(shell)
	}
	return restore + "; { echo $$ >&3; } 2>/dev/null; exec 3>&-; trap '' HUP; exec bash -c " + quote(line)
}

// shellCmd is the command for a shell line, and where its output is kept; nil
// when it is not. To keep the output and still give the program a terminal,
// the line runs under util-linux script, which makes a pseudo-terminal, passes
// the keys and the size through, and writes what the program shows to its
// stdout. A line with a background job runs without it, so that the job keeps
// the real terminal, and so does a line of sudo, doas or pkexec, so that their
// password is asked once per terminal, not once per line.
func (m *model) shellCmd(line string) (*exec.Cmd, *tailWriter) {
	if m.cfg.Script == "" || background.MatchString(line) || elevate.MatchString(line) {
		c := exec.Command("bash", "-c", line)
		c.Dir = m.dir
		return c, nil
	}
	shell, has := os.LookupEnv("SHELL")
	c := exec.Command(m.cfg.Script, "-qec", ptyScript(line, shell, has), "/dev/null")
	c.Dir = m.dir
	c.Env = append(c.Environ(), "SHELL=/bin/bash") // script runs its -c string with $SHELL
	out := &tailWriter{to: m.out}
	c.Stdout = out
	c.WaitDelay = 2 * time.Second
	return c, out
}

// lineExec runs a shell line for tea.Exec, which has the terminal while Run
// lasts. The view comes back where the cursor is, so output that ends in the
// middle of a line (printf abc, an echoed ^C) is given its newline here.
type lineExec struct {
	*exec.Cmd
	atHangup func() // Config.AtHangup
}

func (e lineExec) SetStdin(r io.Reader) {
	if e.Stdin == nil {
		e.Stdin = r
	}
}

func (e lineExec) SetStdout(w io.Writer) {
	if t, ok := w.(termOutput); ok {
		w = t.file
	}
	if e.Stdout == nil {
		e.Stdout = w
	}
}

func (e lineExec) SetStderr(w io.Writer) {
	if e.Stderr == nil {
		e.Stderr = w
	}
}

func (e lineExec) Run() error {
	w, captured := e.Stdout.(*tailWriter) // and so it runs under script
	if !captured {
		return e.Cmd.Run()
	}
	err := runScript(e.Cmd, e.atHangup)
	if w.to != nil && act.MidLine(w.b) {
		io.WriteString(w.to, "\r\n")
	}
	return err
}

func execLine(atHangup func()) func(*exec.Cmd, tea.ExecCallback) tea.Cmd {
	return func(c *exec.Cmd, done tea.ExecCallback) tea.Cmd { return tea.Exec(lineExec{c, atHangup}, done) }
}

// secrets are the values a shell line's record must not hold: the brains'
// keys and the secret variables of omabrain's environment (act.Secrets), but
// not a variable that names a file or folder.
func (m *model) secrets() []string {
	var keys []string
	if m.cfg.Brains != nil {
		keys = m.cfg.Brains.Keys()
	}
	environ := os.Environ
	if m.cfg.Environ != nil {
		environ = m.cfg.Environ
	}
	return act.Secrets(slices.DeleteFunc(slices.Clone(environ()), namesAPath), keys)
}

// namesAPath says whether a variable's value is the absolute path of a file or
// folder that exists: SSH_KEY_PATH says where a key is, and is not one.
func namesAPath(kv string) bool {
	_, v, _ := strings.Cut(kv, "=")
	v = strings.TrimSpace(v)
	if !filepath.IsAbs(v) {
		return false
	}
	_, err := os.Stat(v)
	return err == nil
}

// offerLine offers a line that failed to a brain. Not one that Ctrl+C ended
// (130), not one forced with "!", and not over text already in the prompt.
func (m *model) offerLine(line string, exit int, forced bool) {
	if exit != 0 && exit != 130 && !forced && m.ta.Value() == "" {
		m.offer = line
	}
}

// runShell runs a shell line with the real terminal. cd is omabrain's own,
// because a child cannot change its parent's folder.
func (m *model) runShell(line string, forced bool) tea.Cmd {
	if dir, ok := parseCd(line); ok {
		if err := m.chdir(dir); err != nil {
			m.task.Shell.Add(act.NewShellLine(line, 1, []byte(err.Error()), false, m.secrets()))
			m.offerLine(line, 1, forced)
			return m.println(err.Error())
		}
		m.task.Shell.Add(act.NewShellLine(line, 0, nil, false, m.secrets()))
		// The new folder has its own instructions and skills: load them now, so
		// their /names are known and their problems told once.
		_, warns := m.cfg.Prompt.For(m.dir)
		return m.warned(warns)
	}
	c, out := m.shellCmd(line)
	m.shelling = true
	return m.exec(c, func(err error) tea.Msg { return shellDoneMsg{line, forced, out, err} })
}

// finishShell records a line that ran and tells the person when it failed.
func (m *model) finishShell(d shellDoneMsg) tea.Cmd {
	m.shelling = false
	m.forgetMark()
	err := d.err
	if errors.Is(err, exec.ErrWaitDelay) {
		err = nil // it exited with 0; something it started still held the pipe
	}
	exit, tell := 0, ""
	var raw []byte
	var cut bool
	if d.out != nil {
		raw, cut = d.out.b, d.out.cut
	}
	var ee *exec.ExitError
	switch {
	case err == nil:
	case errors.As(err, &ee) && ee.ExitCode() > 0:
		exit, tell = ee.ExitCode(), fmt.Sprintf("[exit %d]", ee.ExitCode())
	case errors.As(err, &ee):
		exit, tell = 1, "["+err.Error()+"]"
		if ws, ok := ee.Sys().(syscall.WaitStatus); ok && ws.Signaled() {
			exit = 128 + int(ws.Signal()) // as a shell counts it
		}
	default: // it did not run
		exit, tell = 126, "["+err.Error()+"]"
		raw = []byte(err.Error())
	}
	l := act.NewShellLine(d.line, exit, raw, cut, m.secrets())
	if d.out == nil && l.Output == "" {
		l.Output = notKept
	}
	m.task.Shell.Add(l)
	m.watch.Shell(m.dir, d.line, exit)
	m.offerLine(d.line, exit, d.forced)
	if tell == "" {
		return nil
	}
	return m.println(tell)
}
