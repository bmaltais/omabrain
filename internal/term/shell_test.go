package term

import (
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
)

const section = "# Shell lines since the previous request"

// shellRuns makes the rig's shell lines run under a script that is not there:
// each one shows out on its terminal and ends with err.
func (r *rig) shellRuns(out string, err error) {
	r.m.cfg.Script = "/fake/script"
	r.m.exec = func(c *exec.Cmd, cb tea.ExecCallback) tea.Cmd {
		r.execs = append(r.execs, c)
		return func() tea.Msg {
			if c.Stdout != nil {
				io.WriteString(c.Stdout, out)
			}
			return cb(err)
		}
	}
}

func exitWith(code string) error { return exec.Command("sh", "-c", "exit "+code).Run() }

func TestTheNextBrainTurnGetsTheShellLinesOnce(t *testing.T) {
	b := &fakeBrain{replies: []string{`{"say":"ok"}`, `{"say":"ok"}`, `{"say":"ok"}`}}
	r := newRig(t, b)
	r.shellRuns("\x1b[31mboom\x1b[0m\r\n", exitWith("3"))
	r.run(r.enter("echo check"))
	if !strings.Contains(r.text(), "[exit 3]") {
		t.Errorf("printed %q", r.printed)
	}
	r.run(r.enter("explain that"))
	first := b.seen[0].Text()
	if !strings.Contains(first, section) || !strings.Contains(first, "$ echo check\nexit 3\n  boom\n\n# Request\nexplain that\n") {
		t.Errorf("first message:\n%q", first)
	}
	r.run(r.enter("and again"))
	if strings.Contains(b.seen[1].Text(), section) || strings.Contains(b.seen[1].Text(), "boom") {
		t.Errorf("the line was repeated:\n%s", b.seen[1].Text())
	}
	// Only the lines since that turn.
	r.shellRuns("fine\r\n", nil)
	r.run(r.enter("echo later"))
	r.run(r.enter("once more"))
	third := b.seen[2].Text()
	if !strings.Contains(third, "$ echo later\nexit 0\n  fine\n") || strings.Contains(third, "echo check") {
		t.Errorf("third message:\n%s", third)
	}
}

func TestClearDropsTheShellLines(t *testing.T) {
	b := &fakeBrain{replies: []string{`{"say":"ok"}`}}
	r := newRig(t, b)
	r.shellRuns("secretive\n", nil)
	r.run(r.enter("echo one"))
	r.run(r.enter("/clear"))
	r.run(r.enter("explain that"))
	if strings.Contains(b.seen[0].Text(), section) {
		t.Errorf("/clear kept the lines:\n%s", b.seen[0].Text())
	}
}

func TestATurnNoBrainAnsweredKeepsTheShellLines(t *testing.T) {
	b := &fakeBrain{block: make(chan struct{}), replies: []string{"", `{"say":"ok"}`}}
	r := newRig(t, b)
	r.shellRuns("boom\n", exitWith("1"))
	r.run(r.enter("echo check"))
	turn := r.enter("explain that")
	done := make(chan struct{})
	go func() { r.run(turn); close(done) }()
	<-b.block
	r.press('c', tea.ModCtrl)
	<-done
	b.block = nil
	r.run(r.enter("try again"))
	if len(b.seen) != 2 || !strings.Contains(b.seen[1].Text(), "$ echo check\nexit 1\n  boom\n") {
		t.Errorf("calls %d, last message:\n%s", len(b.seen), b.seen[len(b.seen)-1].Text())
	}
}

func TestALineRunDuringATurnGoesToTheNextOne(t *testing.T) {
	b := &fakeBrain{replies: []string{`{"say":"ok"}`, `{"say":"ok"}`}}
	r := newRig(t, b)
	r.shellRuns("", nil)
	turn := r.enter("please wait") // started, not yet run
	r.run(r.enter("echo meanwhile"))
	r.run(turn)
	r.run(r.enter("what happened"))
	if strings.Contains(b.seen[0].Text(), "meanwhile") || !strings.Contains(b.seen[1].Text(), "$ echo meanwhile\nexit 0\n") {
		t.Errorf("first:\n%s\nsecond:\n%s", b.seen[0].Text(), b.seen[1].Text())
	}
}

func TestCdIsKeptAsAShellLine(t *testing.T) {
	b := &fakeBrain{replies: []string{`{"say":"ok"}`}}
	r := newRig(t, b)
	r.run(r.enter("cd nowhere"))
	r.run(r.enter("cd /"))
	r.run(r.enter("where am i"))
	msg := b.seen[0].Text()
	if !strings.Contains(msg, "$ cd nowhere\nexit 1\n  cd: nowhere: not a folder\n$ cd /\nexit 0\n") {
		t.Errorf("message:\n%s", msg)
	}
}

func TestAShellLineRunsUnderScriptUnlessItStartsAJob(t *testing.T) {
	b := &fakeBrain{replies: []string{`{"say":"ok"}`}}
	r := newRig(t, b)
	r.shellRuns("seen\n", nil)
	r.run(r.enter("echo a && echo b >&2"))
	c := r.execs[0]
	if c.Path != "/fake/script" || c.Dir != r.dir || c.Args[1] != "-qec" || c.Args[3] != "/dev/null" ||
		!strings.HasSuffix(c.Args[2], `exec bash -c 'echo a && echo b >&2'`) || !slices.Contains(c.Env, "SHELL=/bin/bash") {
		t.Errorf("command = %q in %q", c.Args, c.Dir)
	}
	r.run(r.enter("echo job &"))
	if got := strings.Join(r.execs[1].Args, " "); got != "bash -c echo job &" || r.execs[1].Stdout != nil {
		t.Errorf("background line = %q", got)
	}
	r.run(r.enter("what happened"))
	if msg := b.seen[0].Text(); !strings.Contains(msg, "$ echo job &\nexit 0\n  [output not kept]\n") {
		t.Errorf("message:\n%s", msg)
	}
}

// sudo, doas and pkexec remember a password per terminal; under script each
// line would be a new one.
func TestALineThatElevatesRunsWithoutScript(t *testing.T) {
	b := &fakeBrain{replies: []string{`{"say":"ok"}`}}
	r := newRig(t, b)
	r.shellRuns("", exitWith("1"))
	lines := []string{"sudo pacman -Syu", "  doas true", "pkexec", "sudoku", "echo sudo"}
	for _, l := range lines {
		r.run(r.enter(l))
	}
	for i, l := range lines {
		c := r.execs[i]
		if bare := c.Path != "/fake/script"; bare != (i < 3) {
			t.Errorf("%q: command %q", l, c.Args)
		}
	}
	r.run(r.enter("what happened"))
	if msg := b.seen[0].Text(); !strings.Contains(msg, "$ sudo pacman -Syu\nexit 1\n  [output not kept]\n") {
		t.Errorf("message:\n%s", msg)
	}
}

func TestSecretsDoNotReachTheBrain(t *testing.T) {
	b := &fakeBrain{replies: []string{`{"say":"ok"}`}}
	r := newRig(t, b)
	r.m.cfg.Environ = func() []string { return []string{"GH_TOKEN=ghp_0123456789", "PATH=/usr/bin"} }
	r.shellRuns("GH_TOKEN=ghp_0123456789\r\nPATH=/usr/bin\r\n", nil)
	r.run(r.enter("echo ghp_0123456789; env"))
	r.run(r.enter("what happened"))
	msg := b.seen[0].Text()
	if strings.Contains(msg, "ghp_0123456789") || !strings.Contains(msg, "$ echo [redacted]; env\nexit 0\n  GH_TOKEN=[redacted]\n  PATH=/usr/bin\n") {
		t.Errorf("message:\n%s", msg)
	}
}

// SSH_KEY_PATH names where a key is, and is not one: its path stays wherever
// it shows. A brain's key is taken as it is.
func TestAVariableThatNamesAnExistingPathIsNoSecret(t *testing.T) {
	file := filepath.Join(t.TempDir(), "id_ed25519")
	writeFile(t, file, "x")
	folder := t.TempDir()
	b := &fakeBrain{}
	r := newRig(t, b)
	r.m.cfg.Environ = func() []string {
		return []string{"SSH_KEY_PATH=" + file, "KEY_DIR=" + folder, "API_KEY=/no/such/file/abc", "DB_PASSWORD=hunter22hunter"}
	}
	if got, want := r.m.secrets(), []string{"/no/such/file/abc", "hunter22hunter"}; !slices.Equal(got, want) {
		t.Errorf("secrets = %q, want %q", got, want)
	}
}

// A found brain's key is not known until discovery ends, and a line can end
// before that: the turn, which waits for discovery, removes it.
func TestASecretKnownOnlyAtTheTurnIsRemoved(t *testing.T) {
	b := &fakeBrain{replies: []string{`{"say":"ok"}`}}
	r := newRig(t, b)
	r.shellRuns("ghp_0123456789\r\n", nil)
	r.run(r.enter("echo ghp_0123456789"))
	r.m.cfg.Environ = func() []string { return []string{"GH_TOKEN=ghp_0123456789"} }
	r.run(r.enter("what happened"))
	if msg := b.seen[0].Text(); strings.Contains(msg, "ghp_0123456789") || !strings.Contains(msg, "$ echo [redacted]\nexit 0\n  [redacted]\n") {
		t.Errorf("message:\n%s", msg)
	}
}

// A shell line that failed is offered to a brain, unsent; Enter sends it.
func TestAFailedLineIsOfferedToABrain(t *testing.T) {
	b := &fakeBrain{replies: []string{`{"say":"ok"}`}}
	r := newRig(t, b)
	r.m.cfg.Home = r.dir
	r.enter("cd ~")
	r.shellRuns("boom\n", exitWith("3"))
	r.run(r.enter("echo check"))
	if got := r.prompted(); got != "› ? echo check" {
		t.Fatalf("prompt = %q", got)
	}
	if len(b.seen) != 0 {
		t.Fatal("the offer was sent unasked")
	}
	r.printed = nil
	r.run(r.press(tea.KeyEnter, 0))
	if len(b.seen) != 1 {
		t.Fatalf("%d calls after Enter", len(b.seen))
	}
	if msg := b.seen[0].Text(); !strings.Contains(msg, "$ echo check\nexit 3\n  boom\n\n# Request\necho check\n") {
		t.Errorf("message:\n%s", msg)
	}
	if r.printed[0] != "\n› ? echo check" || r.prompted() != "›" {
		t.Errorf("echo %q, prompt %q", r.printed[0], r.prompted())
	}
	r.press(tea.KeyUp, 0)
	if r.m.ta.Value() != "? echo check" {
		t.Errorf("history = %q", r.m.ta.Value())
	}
}

func TestAnyEditOrEscDropsTheOffer(t *testing.T) {
	for name, do := range map[string]func(*rig){
		"a letter":    func(r *rig) { r.typ("x"); r.press(tea.KeyBackspace, 0) },
		"Backspace":   func(r *rig) { r.press(tea.KeyBackspace, 0) },
		"Esc":         func(r *rig) { r.press(tea.KeyEscape, 0) },
		"Ctrl+C":      func(r *rig) { r.press('c', tea.ModCtrl) },
		"a new row":   func(r *rig) { r.press('j', tea.ModCtrl); r.press(tea.KeyBackspace, 0) },
		"a paste":     func(r *rig) { r.update(tea.PasteMsg{Content: "x"}); r.press(tea.KeyBackspace, 0) },
		"the history": func(r *rig) { r.press(tea.KeyUp, 0); r.press(tea.KeyDown, 0) },
		"a search":    func(r *rig) { r.press('r', tea.ModCtrl); r.press(tea.KeyEscape, 0) },
	} {
		r := newRig(t, &fakeBrain{})
		r.shellRuns("", exitWith("1"))
		r.run(r.enter("echo check"))
		if !strings.HasSuffix(r.prompted(), "› ? echo check") {
			t.Fatalf("%s: no offer: %q", name, r.prompted())
		}
		do(r)
		if strings.Contains(r.prompted(), "echo") || r.press(tea.KeyEnter, 0) != nil {
			t.Errorf("%s kept the offer: %q", name, r.prompted())
		}
	}
}

func TestWhichLinesAreOffered(t *testing.T) {
	for _, c := range []struct {
		line, exit string
		offered    bool
	}{
		{"echo x", "1", true},
		{"echo x", "127", true}, // command not found
		{"echo x", "143", true},
		{"echo x", "0", false},
		{"echo x", "130", false}, // Ctrl+C
		{"! echo x", "1", false},
		{"cd nowhere", "0", true}, // omabrain's own cd fails
		{"! cd nowhere", "0", false},
	} {
		r := newRig(t, &fakeBrain{})
		var err error
		if c.exit != "0" {
			err = exitWith(c.exit)
		}
		r.shellRuns("", err)
		r.run(r.enter(c.line))
		if got := strings.Contains(r.prompted(), "› ? "); got != c.offered {
			t.Errorf("%q, exit %s: offered %v, prompt %q", c.line, c.exit, got, r.prompted())
		}
	}
}

// The offer takes one row, and Enter sends the whole line.
func TestALongOfferedLineShowsOnOneRow(t *testing.T) {
	b := &fakeBrain{replies: []string{`{"say":"ok"}`}}
	r := newRig(t, b)
	r.shellRuns("", exitWith("1"))
	line := "echo one\necho " + strings.Repeat("long ", 40) + "end"
	r.update(tea.PasteMsg{Content: line})
	r.run(r.press(tea.KeyEnter, 0))
	view := r.prompted()
	if strings.Contains(view, "\n") || !strings.Contains(view, "? echo one echo long") || !strings.HasSuffix(view, "...") {
		t.Errorf("offer = %q", view)
	}
	r.run(r.press(tea.KeyEnter, 0))
	if len(b.seen) != 1 || !strings.Contains(b.seen[0].Text(), "# Request\n"+line+"\n") {
		t.Errorf("calls %d", len(b.seen))
	}
}

func TestAnOfferStaysWhileATurnRuns(t *testing.T) {
	b := &fakeBrain{replies: []string{`{"say":"ok"}`, `{"say":"ok"}`}}
	r := newRig(t, b)
	r.shellRuns("", exitWith("1"))
	turn := r.enter("please wait") // started, not yet run
	r.run(r.enter("echo check"))
	r.printed = nil
	r.press(tea.KeyEnter, 0)
	if !strings.HasPrefix(r.text(), "│ ! busy:") || !strings.Contains(r.prompted(), "? echo check") {
		t.Errorf("printed %q, prompt %q", r.printed, r.prompted())
	}
	r.run(turn)
	r.run(r.press(tea.KeyEnter, 0))
	if len(b.seen) != 2 || !strings.Contains(b.seen[1].Text(), "# Request\necho check\n") {
		t.Errorf("calls %d", len(b.seen))
	}
}

// The offered line reaches the brain as the shell lines do: without secrets.
func TestAnOfferedLineIsSentWithoutSecrets(t *testing.T) {
	b := &fakeBrain{replies: []string{`{"say":"ok"}`, `{"say":"ok"}`}}
	r := newRig(t, b)
	r.shellRuns("", exitWith("1"))
	r.run(r.enter("echo ghp_0123456789"))
	r.m.cfg.Environ = func() []string { return []string{"GH_TOKEN=ghp_0123456789"} }
	r.run(r.press(tea.KeyEnter, 0))
	r.run(r.enter("and then"))
	for _, req := range b.seen {
		if msg := req.Text(); strings.Contains(msg, "ghp_0123456789") || !strings.Contains(msg, "echo [redacted]") {
			t.Errorf("message:\n%s", msg)
		}
	}
}

// The string that script runs is run here by sh alone: the line keeps its
// quotes and newlines, and SHELL is the person's again.
func TestPtyScriptQuotesTheLine(t *testing.T) {
	line := "printf '%s|' \"it's\" \"$SHELL\"\nprintf end"
	c := exec.Command("sh", "-c", ptyScript(line, "/opt/a shell's", true))
	c.Dir = t.TempDir()
	c.Env = []string{"PATH=" + os.Getenv("PATH"), "HOME=" + filepath.Clean(c.Dir), "SHELL=/bin/bash"}
	out, err := c.Output()
	if want := "it's|/opt/a shell's|end"; err != nil || string(out) != want {
		t.Errorf("%q %v, want %q", out, err, want)
	}
}

func TestALineThatEndsMidLineIsGivenItsNewline(t *testing.T) {
	for script, want := range map[string]string{
		"printf abc":      "abc\r\n",
		"printf 'abc\\n'": "abc\n",
		"printf 'a\\n\\033[?1049hpage\\033[?1049l'": "a\n\x1b[?1049hpage\x1b[?1049l",
		"true": "",
	} {
		var screen strings.Builder
		c := exec.Command("sh", "-c", script)
		c.Stdout = &tailWriter{to: &screen}
		if err := (lineExec{Cmd: c}).Run(); err != nil || screen.String() != want {
			t.Errorf("%s: %q %v, want %q", script, screen.String(), err, want)
		}
	}
}

func TestTailWriterKeepsTheEnd(t *testing.T) {
	var w tailWriter
	w.Write([]byte(strings.Repeat("a", maxRawOutput)))
	if w.cut {
		t.Error("cut before it was full")
	}
	w.Write([]byte("end"))
	if !w.cut || len(w.b) != maxRawOutput || !strings.HasSuffix(string(w.b), "aend") {
		t.Errorf("cut=%v len=%d", w.cut, len(w.b))
	}
}
