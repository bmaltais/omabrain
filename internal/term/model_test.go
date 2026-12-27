package term

import (
	"cmp"
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/bmaltais/omabrain/internal/act"
	"github.com/bmaltais/omabrain/internal/blend"
	"github.com/bmaltais/omabrain/internal/brain"
	"github.com/bmaltais/omabrain/internal/discover"
	"github.com/bmaltais/omabrain/internal/layer"
	"github.com/bmaltais/omabrain/internal/look"
	"github.com/bmaltais/omabrain/internal/outcome"
)

// fakeBrain returns its replies in order and keeps what it was asked.
type fakeBrain struct {
	replies []string
	seen    []brain.Request
	model   string
	hold    bool
	held    string
	block   chan struct{} // when set, Ask closes it, then waits for the cancel
	slow    time.Duration // how long a cancelled Ask still takes to end
	pause   chan struct{} // when set, the first Ask waits for it or cancellation
	started chan struct{} // closed when the first paused Ask starts
	down    bool          // when set, every call fails as a brain that is down
	// chunks is the reply as a brain that streams sends it, and thought the
	// thinking it sends first when the request asks for it.
	chunks, thought []string
}

func (f *fakeBrain) Ask(ctx context.Context, req brain.Request) (brain.Reply, error) {
	f.seen = append(f.seen, req)
	if f.down {
		return brain.Reply{}, &brain.DownError{Brain: "alpha", Reason: "refused"}
	}
	if f.block != nil {
		close(f.block)
		<-ctx.Done()
		time.Sleep(f.slow)
		return brain.Reply{}, ctx.Err()
	}
	if f.pause != nil && len(f.seen) == 1 {
		close(f.started)
		select {
		case <-f.pause:
		case <-ctx.Done():
			return brain.Reply{}, ctx.Err()
		}
	}
	if req.OnText != nil {
		if req.Thinking {
			for _, c := range f.thought {
				req.OnText(brain.TextThinking, c)
			}
		}
		for _, c := range f.chunks {
			req.OnText(brain.TextReply, c)
		}
	}
	if f.hold {
		f.held = req.Session
	}
	return brain.Reply{Text: f.replies[len(f.seen)-1], Model: cmp.Or(f.model, "fake-1"), TokensIn: 10, TokensOut: 5, CostUSD: 0.25}, nil
}

func (f *fakeBrain) Holds(session string) bool { return f.hold && f.held == session }

func (f *fakeBrain) Release(session string) {
	if f.held == session {
		f.held = ""
	}
}

// lookup is the dialect's surroundings: the commands, the roles, brains and
// skills as commands, and three programs.
type lookup struct {
	set    *blend.Set
	skills *layer.Composer
}

func (l lookup) IsCommand(n string) bool {
	return pinLookup{set: l.set, skills: l.skills}.IsCommand(n) || slices.Contains(CommandNames, n)
}
func (lookup) IsPath(w string) bool { return w == "/tmp" }
func (lookup) IsProgram(w string) bool {
	return slices.Contains([]string{"ls", "cd", "echo", "exit", "sudo", "doas", "pkexec", "sudoku"}, w)
}

// rig is a model with its seams recorded and no terminal.
type rig struct {
	t       *testing.T
	m       *model
	dir     string
	printed []string
	execs   []*exec.Cmd
	sent    []tea.Msg
	now     time.Time
	quit    bool
	set     *blend.Set
	found   *discover.Found
	config  string
	state   string
}

// newRig is a terminal with one brain, claude, that lists the model haiku.
func newRig(t *testing.T, b *fakeBrain) *rig {
	return newRigWith(t, map[string]*fakeBrain{"claude": b})
}

// newRigWith has the brains given, each listing the model haiku, and a scratch
// config and state folder.
func newRigWith(t *testing.T, brains map[string]*fakeBrain) *rig {
	t.Helper()
	return newRigCfg(t, brains, nil)
}

// newRigPrompt is a terminal in the folder repo of a scratch tree, with the
// files given (path relative to the scratch root, which is the home folder).
// The folder has a .git, so the repository starts there.
func newRigPrompt(t *testing.T, b *fakeBrain, files map[string]string) *rig {
	t.Helper()
	home := t.TempDir()
	files["repo/.git/HEAD"] = ""
	for p, text := range files {
		writeFile(t, filepath.Join(home, p), text)
	}
	return newRigCfg(t, map[string]*fakeBrain{"claude": b}, func(c *Config) {
		c.Home, c.Dir = home, filepath.Join(home, "repo")
		c.Prompt = layer.NewComposer(layer.Env{Home: home}, act.System)
	})
}

func writeFile(t *testing.T, path, text string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
}

// newRigCfg builds the rig; adjust, when set, changes the Config before the
// model is made.
func newRigCfg(t *testing.T, brains map[string]*fakeBrain, adjust func(*Config)) *rig {
	t.Helper()
	r := &rig{t: t, dir: t.TempDir(), now: time.Unix(1000, 0), config: t.TempDir(), state: t.TempDir()}
	var found discover.Found
	for name := range brains {
		found.Brains = append(found.Brains, brain.Spec{Name: name, Kind: "command", Command: []string{"x"}, Models: []string{"haiku"}, Source: brain.SourceFound})
	}
	sort.Slice(found.Brains, func(i, j int) bool { return found.Brains[i].Name < found.Brains[j].Name })
	r.found = &found
	r.set = blend.Start(blend.Options{ConfigDir: r.config, StateDir: r.state,
		Discover: func() discover.Found { return *r.found },
		NewBrain: func(s brain.Spec) (brain.Brain, error) { return brains[s.Name], nil },
		Now:      func() time.Time { return r.now }, Rand: func() int { return 1 }})
	if err := r.set.Wait(context.Background()); err != nil {
		t.Fatal(err)
	}
	cfg := Config{Brains: r.set, Model: "haiku", Effort: "low", Dir: r.dir, Home: "/home/x", StateDir: r.state, Machine: fakeMachine,
		History: LoadHistory(filepath.Join(t.TempDir(), "history")), Now: func() time.Time { return r.now },
		Environ: func() []string { return nil }}
	if adjust != nil {
		adjust(&cfg)
		r.dir = cfg.Dir
	}
	if cfg.Prompt == nil {
		cfg.Prompt = layer.NewComposer(layer.Env{Home: cfg.Home}, act.System)
	}
	cfg.Lookup = lookup{r.set, cfg.Prompt}
	r.m = newModel(cfg)
	r.m.emit = func(s string) tea.Cmd { r.printed = append(r.printed, s); return nil }
	r.m.exec = func(c *exec.Cmd, cb tea.ExecCallback) tea.Cmd {
		r.execs = append(r.execs, c)
		return func() tea.Msg { return cb(nil) }
	}
	r.m.send = func(msg tea.Msg) { r.sent = append(r.sent, msg) }
	r.m.tick = func(int) tea.Cmd { return nil }
	r.m.out = io.Discard
	// No test reads or writes the person's clipboard.
	r.m.clip = func(context.Context) ([]byte, string, error) { return nil, "", errNoImage }
	r.m.textPaste = func() tea.Msg { return nil }
	// seq runs its commands in order at once and hands back their messages.
	r.m.seq = func(cmds ...tea.Cmd) tea.Cmd {
		return func() tea.Msg {
			var out tea.BatchMsg
			for _, c := range cmds {
				if c != nil {
					msg := c()
					out = append(out, func() tea.Msg { return msg })
				}
			}
			return out
		}
	}
	return r
}

func (r *rig) update(msg tea.Msg) tea.Cmd {
	_, cmd := r.m.Update(msg)
	return cmd
}

func (r *rig) typ(s string) {
	for _, c := range s {
		r.update(tea.KeyPressMsg{Code: c, Text: string(c)})
	}
}

func (r *rig) press(code rune, mod tea.KeyMod) tea.Cmd {
	return r.update(tea.KeyPressMsg{Code: code, Mod: mod})
}

// enter types a line and presses Enter. The line's echo is printed and the
// line is then run; enter returns what running it gave (the turn, if any).
func (r *rig) enter(line string) tea.Cmd {
	r.typ(line)
	cmd := r.press(tea.KeyEnter, 0)
	if cmd == nil {
		return nil
	}
	batch, _ := cmd().(tea.BatchMsg)
	for _, c := range batch {
		if sm, ok := c().(submitMsg); ok {
			return r.update(sm)
		}
	}
	return nil
}

// run executes a command as the program would, in this goroutine, and feeds
// every message it gives (the batch members, the rounds sent, the end) back.
func (r *rig) run(cmd tea.Cmd) {
	r.t.Helper()
	if cmd == nil {
		return
	}
	switch msg := cmd().(type) {
	case nil:
	case tea.BatchMsg:
		for _, c := range msg {
			r.run(c)
		}
	default:
		for len(r.sent) > 0 {
			sent := r.sent
			r.sent = nil
			for _, s := range sent {
				r.run(r.update(s))
			}
		}
		r.run(r.update(msg))
	}
}

func (r *rig) text() string { return strings.Join(r.printed, "\n") }

// flat is what is printed, without the side of the frame and with each run of
// white space as one space, so that a phrase is found where the text was
// wrapped.
func (r *rig) flat() string {
	return strings.Join(strings.Fields(strings.ReplaceAll(r.text(), "│", "")), " ")
}

var helloReplies = []string{
	`{"say":"Writing it.","actions":[{"kind":"write","path":"hello.txt","text":"hi\n"},{"kind":"run","cmd":"cat hello.txt"}],"more":true}`,
	`{"say":"hello.txt holds hi."}`,
}

// measured matches the time of an action or of a brain in what is printed.
var measured = regexp.MustCompile(`· [0-9.]+s`)

func TestBrainLinePrintsRoundsAndStatus(t *testing.T) {
	b := &fakeBrain{replies: helloReplies}
	r := newRig(t, b)
	cmd := r.enter("make a hello file")
	if !r.m.running || !strings.Contains(r.m.View().Content, "⠋ choosing a brain · round 1 · 0s · ↓ 0 · esc to stop") {
		t.Fatalf("running=%v view:\n%s", r.m.running, r.m.View().Content)
	}
	r.update(pickMsg{act.Pick{Name: "claude", Model: "haiku", Why: "sampled"}})
	if !strings.Contains(r.m.View().Content, "⠋ claude haiku (sampled) · round 1 · 0s · ↓ 0 · esc to stop") {
		t.Fatalf("view after the pick:\n%s", r.m.View().Content)
	}
	r.now = r.now.Add(75 * time.Second)
	if !strings.Contains(r.m.View().Content, "1m15s") {
		t.Errorf("elapsed missing:\n%s", r.m.View().Content)
	}
	r.run(cmd)
	want := "\n› make a hello file\n▎\n▎ ● Writing it.\n▎\n▎ ● Write hello.txt\n▎   ⎿ 1 line, new file\n▎\n▎ ● Run cat hello.txt\n▎   ⎿ exit 0 · T\n▎     hi\n▎\n▎ ● hello.txt holds hi.\n\n╰ claude fake-1 · 2 rounds · T · 20 in / 10 out · $0.5000"
	got := measured.ReplaceAllString(r.text(), "· T") // the times are the real clock's
	if got != want {
		t.Errorf("printed:\n%s\nwant:\n%s", got, want)
	}
	if data, _ := os.ReadFile(filepath.Join(r.dir, "hello.txt")); string(data) != "hi\n" {
		t.Errorf("file = %q", data)
	}
	if r.m.running || strings.Contains(r.m.View().Content, "round") {
		t.Errorf("the status line stays after the turn:\n%s", r.m.View().Content)
	}
	if b.seen[0].Model != "haiku" || b.seen[0].Effort != "low" {
		t.Errorf("request = %+v", b.seen[0])
	}
}

func TestFollowUpKnowsTheEarlierRequestAndClearForgetsIt(t *testing.T) {
	b := &fakeBrain{replies: []string{helloReplies[0], helloReplies[1], `{"say":"it is"}`, `{"say":"new"}`}}
	r := newRig(t, b)
	r.run(r.enter("make a hello file"))
	r.run(r.enter("show that file"))
	follow := b.seen[2].Text()
	for _, want := range []string{"1. Request: make a hello file", "Said: hello.txt holds hi.", "- write hello.txt: ok", "# Request\nshow that file"} {
		if !strings.Contains(follow, want) {
			t.Errorf("follow-up prompt lacks %q:\n%s", want, follow)
		}
	}
	r.run(r.enter("/clear"))
	r.run(r.enter("something else"))
	if strings.Contains(b.seen[3].Text(), "hello file") || r.m.task.Len() != 1 {
		t.Errorf("/clear kept the record:\n%s", b.seen[3].Text())
	}
}

func TestCommands(t *testing.T) {
	b := &fakeBrain{replies: helloReplies}
	r := newRig(t, b)
	r.run(r.enter("make a hello file"))
	r.printed = nil
	r.run(r.enter("/cost"))
	r.run(r.enter("/brains"))
	r.run(r.enter("/help"))
	for _, want := range []string{"1 request, 20 tokens in, 10 tokens out, $0.5000", "claude command found", "1/1", "/NAME request", "Ctrl+R searches"} {
		if !strings.Contains(r.flat(), want) {
			t.Errorf("output lacks %q:\n%s", want, r.text())
		}
	}
}

// A "/word" that is no command, role, brain or skill is a mistake: it is told
// and no brain is asked. A line that starts with a path is a request.
func TestAnUnknownCommandIsToldAndSendsNothing(t *testing.T) {
	b := &fakeBrain{replies: []string{`{"say":"ok"}`, `{"say":"ok"}`}}
	r := newRig(t, b)
	r.run(r.enter("/nope"))
	r.run(r.enter("/nope with some words"))
	if len(b.seen) != 0 || strings.Count(r.text(), "unknown command /nope (see /help)") != 2 || r.m.running {
		t.Errorf("seen = %d, printed:\n%s", len(b.seen), r.text())
	}
	// A folder that exists and a longer path are requests, as before.
	r.run(r.enter("/tmp is full"))
	r.run(r.enter("/etc/hosts has a typo"))
	if len(b.seen) != 2 || !strings.Contains(b.seen[0].Text(), "# Request\n/tmp is full") || !strings.Contains(b.seen[1].Text(), "# Request\n/etc/hosts has a typo") {
		t.Errorf("seen = %+v", b.seen)
	}
}

// While a request runs an unknown command is still told: it waits for nothing.
func TestAnUnknownCommandIsToldWhileATurnRuns(t *testing.T) {
	r := newRig(t, &fakeBrain{})
	r.enter("explain it") // running, not yet finished
	r.printed = nil
	r.enter("/nope")
	if !strings.Contains(r.text(), "unknown command /nope (see /help)") || strings.Contains(r.text(), "busy") {
		t.Errorf("printed %q", r.printed)
	}
}

func TestShellLineRunsBashInTheFolderAndReportsAnExit(t *testing.T) {
	r := newRig(t, &fakeBrain{})
	cmd := r.enter("ls -l")
	if len(r.execs) != 1 {
		t.Fatalf("execs = %d", len(r.execs))
	}
	c := r.execs[0]
	if strings.Join(c.Args, " ") != "bash -c ls -l" || c.Dir != r.dir {
		t.Errorf("command = %v in %q", c.Args, c.Dir)
	}
	r.run(cmd)
	r.update(shellDoneMsg{line: "ls -l", err: exec.Command("sh", "-c", "exit 3").Run()})
	if !strings.Contains(r.text(), "[exit 3]") {
		t.Errorf("printed %q", r.printed)
	}
	if r.m.hist.Len() != 1 {
		t.Error("the line is not in the history")
	}
}

func TestBangForcesTheShellAndQuestionMarkTheBrain(t *testing.T) {
	b := &fakeBrain{replies: []string{`{"say":"ok"}`}}
	r := newRig(t, b)
	r.enter("! make me happy")
	if got := strings.Join(r.execs[0].Args, " "); got != "bash -c make me happy" {
		t.Errorf("bang: %q", got)
	}
	r.run(r.enter("? ls the files"))
	if len(r.execs) != 1 || !strings.Contains(b.seen[0].Text(), "# Request\nls the files") {
		t.Errorf("question mark: execs=%d seen=%+v", len(r.execs), b.seen)
	}
}

func TestCdIsOmabrainsOwnAndShowsInThePrompt(t *testing.T) {
	r := newRig(t, &fakeBrain{})
	sub := filepath.Join(r.dir, "sub")
	if err := os.Mkdir(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	r.enter("cd sub")
	if r.m.dir != sub || len(r.execs) != 0 || !strings.HasSuffix(r.m.shortDir(), "sub") || r.m.prompt("") != "› " {
		t.Fatalf("dir=%q execs=%d folder=%q prompt=%q", r.m.dir, len(r.execs), r.m.shortDir(), r.m.prompt(""))
	}
	r.enter("cd nowhere")
	if r.m.dir != sub || !strings.Contains(r.text(), "cd: nowhere: not a folder") {
		t.Errorf("a bad cd moved to %q:\n%s", r.m.dir, r.text())
	}
	r.enter("cd ..")
	r.enter("cd -")
	if r.m.dir != sub {
		t.Errorf("cd - went to %q", r.m.dir)
	}
	r.enter("cd sub && ls")
	if len(r.execs) != 1 {
		t.Error("a cd with an operator must run in bash")
	}
	r.m.cfg.Home = r.dir
	if got := r.m.shortDir(); got != "~/sub" {
		t.Errorf("folder with home = %q", got)
	}
}

// cd is omabrain's own, so the dialect must look a path up from omabrain's
// folder, not from the process's.
func TestAProgramByPathIsFoundFromTheFolderOfOmabrain(t *testing.T) {
	r := newRig(t, &fakeBrain{})
	r.m.cfg.Lookup = layer.System{}
	r.m.cfg.Home = r.dir
	writeFile(t, filepath.Join(r.dir, "sub", "omabrain-test.sh"), "#!/bin/sh\n")
	if err := os.Chmod(filepath.Join(r.dir, "sub", "omabrain-test.sh"), 0o755); err != nil {
		t.Fatal(err)
	}
	r.enter("cd sub")
	r.enter("./omabrain-test.sh")
	r.enter("~/sub/omabrain-test.sh")
	if len(r.execs) != 2 {
		t.Errorf("%d lines ran in the shell, want 2", len(r.execs))
	}
}

// The input wraps at the terminal's width with the prompt of the folder it is
// in now, a wide name too.
func TestTheInputFitsTheTerminalAfterCd(t *testing.T) {
	r := newRig(t, &fakeBrain{})
	writeFile(t, filepath.Join(r.dir, "a-much-longer-folder-name-日本", "x"), "")
	r.m.cfg.Home = r.dir
	r.enter("cd ~") // the prompt is short
	r.update(tea.WindowSizeMsg{Width: 60, Height: 20})
	r.enter("cd a-much-longer-folder-name-日本")
	r.typ(strings.Repeat("word ", 30))
	view := r.m.View().Content
	for _, row := range strings.Split(view, "\n") {
		if w := lipgloss.Width(row); w > 60 {
			t.Errorf("a row is %d wide: %q", w, row)
		}
	}
	if n := strings.Count(view, "word"); n != 30 {
		t.Errorf("%d of the 30 words show:\n%s", n, view)
	}
}

// prompted is the input as it shows in its box, without colour.
func (r *rig) prompted() string {
	var in []string
	for _, row := range strings.Split(ansi.Strip(r.m.View().Content), "\n") {
		if text, ok := strings.CutPrefix(row, "│ "); ok {
			in = append(in, strings.TrimRight(strings.TrimSuffix(text, "│"), " "))
		}
	}
	return strings.TrimRight(strings.Join(in, "\n"), " \n")
}

func TestThePromptShowsWhereTheLineWillGo(t *testing.T) {
	r := newRig(t, &fakeBrain{})
	r.m.cfg.Home = r.dir
	r.enter("cd ~")
	if got := r.prompted(); got != "›" {
		t.Errorf("empty prompt = %q", got)
	}
	// The folder is on the status line, right after the name, and not in the box.
	if rows := strings.Split(ansi.Strip(r.m.View().Content), "\n"); !strings.Contains(rows[len(rows)-1], "✻ omabrain · ~ · ") {
		t.Errorf("status line = %q", rows[len(rows)-1])
	}
	// The box shows "›" for every route; the mark of the route follows each key.
	for _, step := range [][2]string{{"l", "?"}, {"s", "$"}, {" the", "?"}, {"|wc", "$"}} {
		r.typ(step[0])
		line := r.m.ta.Value()
		if got := r.prompted(); got != "› "+line {
			t.Errorf("after %q: %q, want the arrow and %q", step[0], got, line)
		}
		if got := r.m.mark(line); got != step[1] {
			t.Errorf("after %q: mark %q, want %q", step[0], got, step[1])
		}
	}
	for line, want := range map[string]string{
		"/clear": "/", "/nope": "/", "/tmp is full": "?", "! make me": "$", "? ls": "?", "ls|wc -l": "$",
	} {
		r.m.ta.Reset()
		r.typ(line)
		if got := r.prompted(); got != "› "+line {
			t.Errorf("%q shows %q", line, got)
		}
		if got := r.m.mark(line); got != want {
			t.Errorf("%q has the mark %q, want %q", line, got, want)
		}
	}
	// The scrollback keeps the route, and a line from the history has its own.
	r.m.ta.Reset()
	r.printed = nil
	r.enter("ls")
	if r.printed[0] != "\n› ~$ ls" {
		t.Errorf("echo = %q", r.printed[0])
	}
	r.press(tea.KeyUp, 0)
	if got := r.prompted(); got != "› ls" {
		t.Errorf("recalled line: %q", got)
	}
}

// countingLookup counts the program lookups of the dialect.
type countingLookup struct {
	layer.Lookup
	n *int
}

func (c countingLookup) IsProgram(w string) bool { *c.n++; return c.Lookup.IsProgram(w) }

// The prompt is drawn far more often than the line changes.
func TestTheMarkIsWorkedOutOncePerLine(t *testing.T) {
	r := newRig(t, &fakeBrain{})
	n := 0
	r.m.cfg.Lookup = countingLookup{r.m.cfg.Lookup, &n}
	r.typ("echo")
	r.m.View()
	first := n
	for range 5 {
		r.m.View()
	}
	if first == 0 || n != first {
		t.Errorf("%d lookups for the first draw, %d after five more", first, n)
	}
	// What can change the answer for the same line has it worked out again.
	for name, msg := range map[string]tea.Msg{"a shell line": shellDoneMsg{line: "make install"}, "a refresh": refreshMsg{}} {
		before := n
		r.update(msg)
		r.m.View()
		if n == before {
			t.Errorf("%s: the mark was not worked out again", name)
		}
	}
}

func TestARunningTurnIsMarkedInTheViewAlone(t *testing.T) {
	r := newRig(t, &fakeBrain{replies: []string{`{"say":"done"}`}})
	rows := func() []string { return strings.Split(r.prompted(), "\n") }
	top := func() string { return strings.SplitN(ansi.Strip(r.m.View().Content), "\n", 2)[0] }
	idle := rows()
	if len(idle) != 1 || !strings.HasSuffix(idle[0], "›") || !strings.HasPrefix(top(), "╭") {
		t.Fatalf("idle view: %q", idle)
	}
	cmd := r.enter("please think")
	printed := len(r.printed)
	first := rows()
	if len(first) != 1 || !strings.HasPrefix(top(), "⠋ ") || !strings.HasSuffix(first[0], "›") {
		t.Fatalf("running view: %q", first)
	}
	if lipgloss.Width(first[0]) != lipgloss.Width(idle[0]) {
		t.Errorf("the prompt moved: %q, idle %q", first[0], idle[0])
	}
	r.now = r.now.Add(spinStep)
	r.update(tickMsg{r.m.turnNo})
	if !strings.HasPrefix(top(), "⠙ ") {
		t.Errorf("the spinner did not move: %q", top())
	}
	if len(r.printed) != printed {
		t.Errorf("a tick printed a line: %q", r.printed[printed:])
	}
	// A typed line keeps the mark of its route.
	r.typ("ls")
	if got := rows()[0]; !strings.HasSuffix(got, "› ls") {
		t.Errorf("typed during a turn: %q", got)
	}
	r.m.ta.Reset()
	r.run(cmd)
	if after := rows(); len(after) != 1 || after[0] != idle[0] {
		t.Errorf("after the turn: %q", after)
	}
}

// The tick of a finished turn must not start a second chain beside the next
// turn's.
func TestAnOldTickEnds(t *testing.T) {
	r := newRig(t, &fakeBrain{replies: []string{`{"say":"one"}`, `{"say":"two"}`}})
	ticks := 0
	r.m.tick = func(int) tea.Cmd { ticks++; return nil }
	r.run(r.enter("please go"))
	r.enter("please go on")
	ticks = 0
	r.update(tickMsg{r.m.turnNo - 1})
	if ticks != 0 {
		t.Error("the tick of the first turn goes on")
	}
	r.update(tickMsg{r.m.turnNo})
	if ticks != 1 {
		t.Errorf("the tick of the running turn gave %d ticks", ticks)
	}
}

func TestBrainLineWhileATurnRunsIsQueuedAndShellRuns(t *testing.T) {
	b := &fakeBrain{replies: append(slices.Clone(helloReplies), `{"say":"queued"}`)}
	r := newRig(t, b)
	cmd := r.enter("make a hello file")
	r.printed = nil
	r.typ("another request")
	r.run(r.press(tea.KeyEnter, 0))
	if len(r.m.queue) != 1 || r.m.ta.Value() != "" || !strings.Contains(r.m.statusNow().Enter, "1 queued") {
		t.Errorf("queue=%v prompt=%q view:\n%s", r.m.queue, r.m.ta.Value(), r.m.View().Content)
	}
	r.enter("ls")
	if len(r.execs) != 1 {
		t.Error("a shell line must run during a turn")
	}
	r.enter("/clear")
	if !strings.Contains(r.text(), "! busy:") {
		t.Error("/clear must wait for the turn")
	}
	r.run(cmd)
	if len(b.seen) != 2 || !strings.Contains(b.seen[1].Text(), "The person added while you worked:\nanother request") || len(r.m.queue) != 0 {
		t.Errorf("the line did not reach the turn's next round: %+v", b.seen)
	}
}

func TestQueuedRequestsRunInFIFOOrder(t *testing.T) {
	b := &fakeBrain{
		replies: []string{`{"say":"first done"}`, `{"say":"second done"}`, `{"say":"third done"}`},
		pause:   make(chan struct{}),
		started: make(chan struct{}),
	}
	r := newRig(t, b)
	first := r.enter("first request")
	done := make(chan tea.Msg, 1)
	go func() { done <- first() }()
	<-b.started

	r.run(r.enter("second request"))
	r.run(r.enter("third request"))
	if len(b.seen) != 1 || len(r.m.queue) != 2 {
		t.Fatalf("queued work ran early: seen=%d queue=%v", len(b.seen), r.m.queue)
	}

	close(b.pause)
	end := <-done
	sent := r.sent // what the loop sent while it ran comes before its end
	r.sent = nil
	for _, s := range sent {
		r.run(r.update(s))
	}
	r.run(r.update(end))
	if len(b.seen) != 2 || r.m.running || len(r.m.queue) != 0 {
		t.Fatalf("seen=%d running=%v queue=%v", len(b.seen), r.m.running, r.m.queue)
	}
	if !strings.Contains(b.seen[1].Text(), "The person added while you worked:\nsecond request\nthird request") {
		t.Errorf("the lines did not reach the turn in order: %q", b.seen[1].Text())
	}
}

func TestQueuedRequestRunsAfterCancellation(t *testing.T) {
	b := &fakeBrain{
		replies: []string{`{"say":"cancelled"}`, `{"say":"queued done"}`},
		pause:   make(chan struct{}),
		started: make(chan struct{}),
	}
	r := newRig(t, b)
	first := r.enter("stop this request")
	done := make(chan tea.Msg, 1)
	go func() { done <- first() }()
	<-b.started
	r.run(r.enter("run this after stopping"))
	r.press(tea.KeyEsc, 0)

	r.run(r.update(<-done))
	if len(b.seen) != 2 || !strings.Contains(b.seen[1].Text(), "# Request\nrun this after stopping") {
		t.Fatalf("queued request did not follow cancellation: %+v", b.seen)
	}
	if !strings.Contains(r.text(), "stopped (esc)") {
		t.Errorf("cancellation was not reported:\n%s", r.text())
	}
}

func TestAStoppedOrFailedTurnSaysSoAndNamesWhatItCost(t *testing.T) {
	turn := act.Turn{Rounds: make([]act.Round, 3), Uses: []act.Use{{Brain: "claude", Model: "haiku", Rounds: 3, CostUSD: 0.25}}}
	for _, tc := range []struct {
		err  error
		want string
	}{
		{context.Canceled, "⎿ stopped (ctrl+c) after round 3"},
		{errors.New("no brain answered"), "✗ omabrain: no brain answered"},
	} {
		r := newRig(t, &fakeBrain{})
		r.m.running, r.m.cancel = true, func() {}
		r.update(turnDoneMsg{turn: turn, err: tc.err})
		want := "│ " + tc.want + "\n\n╰ claude haiku · 3 rounds · 0s · 0 in / 0 out · $0.2500"
		if got := r.text(); got != want {
			t.Errorf("printed %q, want %q", got, want)
		}
	}
}

func TestCtrlCCancelsTheTurnAndKeepsRunning(t *testing.T) {
	b := &fakeBrain{block: make(chan struct{})}
	r := newRig(t, b)
	cmd := r.enter("think hard")
	done := make(chan tea.Msg, 1)
	go func() { done <- cmd() }()
	<-b.block
	r.typ("half typed")
	r.press('c', tea.ModCtrl)
	msg := <-done
	if _, ok := msg.(turnDoneMsg); !ok {
		t.Fatalf("msg = %T", msg)
	}
	r.update(msg)
	if r.m.running || r.m.quitting || r.m.ta.Value() != "half typed" || !strings.Contains(r.text(), "⎿ stopped (ctrl+c)") {
		t.Errorf("running=%v prompt=%q printed=%q", r.m.running, r.m.ta.Value(), r.printed)
	}
	if r.m.task.Len() != 1 {
		t.Errorf("a cancelled request leaves %d records, want 1 (the request, no rounds)", r.m.task.Len())
	}
	// Idle: Ctrl+C clears the line.
	r.press('c', tea.ModCtrl)
	if r.m.ta.Value() != "" || r.m.quitting {
		t.Errorf("idle Ctrl+C: prompt=%q", r.m.ta.Value())
	}
}

func TestCtrlDExitsOnlyOnAnEmptyLine(t *testing.T) {
	r := newRig(t, &fakeBrain{})
	r.typ("abc")
	if cmd := r.press('d', tea.ModCtrl); r.m.quitting || cmd != nil {
		t.Error("Ctrl+D quit on a non-empty line")
	}
	r.m.ta.Reset()
	cmd := r.press('d', tea.ModCtrl)
	if !r.m.quitting || cmd == nil || r.printed[len(r.printed)-1] != "│ exit" || r.m.View().Content != "" {
		t.Errorf("quitting=%v printed=%q view=%q", r.m.quitting, r.printed, r.m.View().Content)
	}
}

func TestUpAndDownWalkTheHistory(t *testing.T) {
	r := newRig(t, &fakeBrain{})
	r.enter("echo one")
	r.enter("echo two")
	r.typ("dra")
	r.press(tea.KeyUp, 0)
	if r.m.ta.Value() != "echo two" {
		t.Fatalf("Up = %q", r.m.ta.Value())
	}
	r.press(tea.KeyUp, 0)
	if r.m.ta.Value() != "echo one" {
		t.Errorf("Up Up = %q", r.m.ta.Value())
	}
	r.press(tea.KeyDown, 0)
	r.press(tea.KeyDown, 0)
	if r.m.ta.Value() != "dra" {
		t.Errorf("Down Down = %q, want the draft", r.m.ta.Value())
	}
}

func TestCtrlRSearchesTheHistory(t *testing.T) {
	r := newRig(t, &fakeBrain{})
	for _, l := range []string{"echo alpha", "ls beta", "echo gamma"} {
		r.enter(l)
	}
	r.press('r', tea.ModCtrl)
	r.typ("echo")
	if got := r.m.View().Content; !strings.Contains(got, "(reverse-i-search)`echo': echo gamma") {
		t.Fatalf("view = %q", got)
	}
	r.press('r', tea.ModCtrl)
	if !strings.Contains(r.m.View().Content, "echo alpha") {
		t.Errorf("second Ctrl+R: %q", r.m.View().Content)
	}
	r.press(tea.KeyEnter, 0)
	if r.m.searching || r.m.ta.Value() != "echo alpha" || len(r.execs) != 3 {
		t.Errorf("searching=%v prompt=%q execs=%d (Enter accepts, it does not run)", r.m.searching, r.m.ta.Value(), len(r.execs))
	}
	r.m.ta.Reset()
	r.press('r', tea.ModCtrl)
	r.typ("beta")
	if !strings.Contains(r.m.View().Content, "(reverse-i-search)`beta': ls beta") {
		t.Errorf("view = %q", r.m.View().Content)
	}
	r.typ("x")
	if !strings.Contains(r.m.View().Content, "(failed reverse-i-search)`betax': ") {
		t.Errorf("a missing match: %q", r.m.View().Content)
	}
	r.press(tea.KeyBackspace, 0)
	if !strings.Contains(r.m.View().Content, "`beta': ls beta") {
		t.Errorf("Backspace did not search again: %q", r.m.View().Content)
	}
	r.press(tea.KeyEscape, 0)
	if r.m.searching || r.m.ta.Value() != "" {
		t.Errorf("Esc: searching=%v prompt=%q", r.m.searching, r.m.ta.Value())
	}
}

func TestPasteArrivesAsOneInput(t *testing.T) {
	b := &fakeBrain{replies: []string{`{"say":"ok"}`}}
	r := newRig(t, b)
	r.update(tea.PasteMsg{Content: "first line\nsecond line\nthird line"})
	if len(b.seen) != 0 || !strings.Contains(r.m.ta.Value(), "second line") {
		t.Fatalf("a paste submitted early or was lost: %q", r.m.ta.Value())
	}
	r.run(r.press(tea.KeyEnter, 0))
	if len(b.seen) != 1 || !strings.Contains(b.seen[0].Text(), "# Request\nfirst line\nsecond line\nthird line") {
		t.Errorf("seen %d: %+v", len(b.seen), b.seen)
	}
	if !strings.Contains(r.printed[0], "› first line\n  second line") {
		t.Errorf("the echo does not indent continuation lines: %q", r.printed[0])
	}
}

func TestAFailedTurnShowsTheError(t *testing.T) {
	b := &fakeBrain{replies: []string{"not json", "not json", "not json"}}
	r := newRig(t, b)
	r.run(r.enter("do it"))
	if !strings.Contains(r.text(), "omabrain: the brain's answer stayed invalid") {
		t.Errorf("printed %q", r.printed)
	}
}

func TestEmptyLineDoesNothing(t *testing.T) {
	r := newRig(t, &fakeBrain{})
	r.enter("   ")
	r.enter("?")
	if len(r.printed) != 0 || len(r.execs) != 0 || r.m.hist.Len() != 0 {
		t.Errorf("printed=%q execs=%d", r.printed, len(r.execs))
	}
}

func twoBrains() map[string]*fakeBrain {
	return map[string]*fakeBrain{
		"alpha": {replies: []string{`{"say":"from alpha"}`}},
		"beta":  {replies: []string{`{"say":"from beta"}`}},
	}
}

func TestSlashNamePinsTheTurnToABrainOrARole(t *testing.T) {
	brains := twoBrains()
	r := newRigWith(t, brains)
	if err := os.WriteFile(filepath.Join(r.config, "roles.toml"), []byte("[review]\nbrain = \"beta\"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	r.set.Refresh()
	r.run(r.enter("/alpha explain the loop"))
	r.run(r.enter("/review explain it again"))
	if len(brains["alpha"].seen) != 1 || len(brains["beta"].seen) != 1 {
		t.Fatalf("alpha %d calls, beta %d calls", len(brains["alpha"].seen), len(brains["beta"].seen))
	}
	// The text after the name is the request, without the pin.
	if p := brains["alpha"].seen[0].Text(); !strings.Contains(p, "# Request\nexplain the loop") || strings.Contains(p, "/alpha") {
		t.Errorf("prompt:\n%s", p)
	}
	if !strings.Contains(r.text(), "from alpha") || !strings.Contains(r.text(), "from beta") {
		t.Errorf("printed %q", r.printed)
	}
	// The pin is in the log: one line per brain, pinned to the role or the task.
	ls, _ := outcome.Recent(filepath.Join(r.state, blend.LogName), 10)
	if len(ls) != 2 || ls[0].Role != "chat" || ls[1].Role != "review" {
		t.Errorf("log = %+v", ls)
	}
}

func TestSlashNameWithNoTextExplainsAndBusyTurnQueuesPinnedRequests(t *testing.T) {
	r := newRigWith(t, twoBrains())
	r.run(r.enter("/alpha"))
	if !strings.Contains(r.text(), "usage: /alpha request") || r.m.running {
		t.Errorf("printed %q running=%v", r.printed, r.m.running)
	}
	r.printed = nil
	r.enter("explain it") // running, not yet finished
	r.enter("/beta explain it")
	if len(r.m.queue) != 1 || r.m.queue[0].raw != "/beta explain it" || r.m.ta.Value() != "" {
		t.Errorf("queue=%v prompt=%q", r.m.queue, r.m.ta.Value())
	}
}

func TestACommandNameWinsOverABrainOfTheSameName(t *testing.T) {
	r := newRigWith(t, map[string]*fakeBrain{"help": {replies: []string{`{"say":"x"}`}}})
	r.run(r.enter("/help"))
	if !strings.Contains(r.flat(), "Ctrl+R searches") || !strings.Contains(r.m.report(), "/help is a command of omabrain, so it cannot pin") {
		t.Errorf("printed %q\nreport: %s", r.printed, r.m.report())
	}
}

func TestBrainsListsEachArmWithItsPrice(t *testing.T) {
	r := newRigWith(t, twoBrains())
	r.run(r.enter("/brains"))
	if !strings.Contains(r.text(), "ARM") || !strings.Contains(r.text(), "PRICE") || !strings.Contains(r.text(), "alpha") {
		t.Errorf("printed %q", r.printed)
	}
}

func TestBrainsRefreshFindsNewBrains(t *testing.T) {
	brains := twoBrains()
	r := newRigWith(t, brains)
	brains["gamma"] = &fakeBrain{}
	r.found.Brains = append(r.found.Brains, brain.Spec{Name: "gamma", Kind: "command", Command: []string{"x"}, Source: brain.SourceFound})
	r.printed = nil
	r.run(r.enter("/brains refresh"))
	if !strings.Contains(r.text(), "refreshing brains...") || !strings.Contains(r.text(), "brains refreshed") || !strings.Contains(r.text(), "gamma") {
		t.Errorf("printed %q", r.printed)
	}
}

func TestBrainsRefreshReleasesHeldCLIConversation(t *testing.T) {
	b := &fakeBrain{replies: []string{`{"say":"ok"}`, `{"say":"again"}`}, hold: true}
	r := newRig(t, b)
	r.run(r.enter("first request"))
	oldSession := r.m.sessionID
	if !b.Holds(oldSession) {
		t.Fatal("the first request did not leave its CLI held")
	}

	r.run(r.enter("/brains refresh"))
	if r.m.sessionID == oldSession || b.Holds(oldSession) {
		t.Fatalf("refresh kept the old conversation: session=%q held=%v", r.m.sessionID, b.Holds(oldSession))
	}
	r.run(r.enter("second request"))
	if got := b.seen[1]; got.Session != r.m.sessionID || got.Continuation {
		t.Errorf("request after refresh = %+v, want a fresh conversation", got)
	}
	r.set.Release(r.m.sessionID)
}

func TestBrainsRefreshIsBusyWhileATurnRuns(t *testing.T) {
	r := newRig(t, &fakeBrain{replies: []string{`{"say":"ok"}`}})
	turn := r.enter("first request")
	session := r.m.sessionID
	r.enter("/brains refresh")
	if !strings.Contains(r.text(), "! busy:") || r.m.sessionID != session || r.m.ta.Value() != "/brains refresh" {
		t.Errorf("refresh was not held for the running turn: session=%q input=%q output=%q",
			r.m.sessionID, r.m.ta.Value(), r.printed)
	}
	r.run(turn)
}

func TestAFallbackPrintsOneLineAndTheStatusFollowsTheBrain(t *testing.T) {
	brains := map[string]*fakeBrain{"alpha": {down: true}, "beta": {replies: []string{`{"say":"from beta"}`}}}
	r := newRigWith(t, brains)
	r.run(r.enter("/alpha explain it"))
	if !strings.Contains(r.text(), "alpha failed (refused), trying beta...") || !strings.Contains(r.text(), "from beta") {
		t.Errorf("printed %q", r.printed)
	}
	ls, _ := outcome.Recent(filepath.Join(r.state, blend.LogName), 10)
	if len(ls) != 2 || ls[0].Result != outcome.Down || ls[1].Brain != "beta" {
		t.Errorf("log = %+v", ls)
	}
	r.update(pickMsg{act.Pick{Name: "alpha", Why: "pinned"}})
	r.update(roundMsg{act.Round{Model: "m-1"}})
	r.update(pickMsg{act.Pick{Name: "beta", Why: "sampled"}})
	r.m.running = true
	if v := r.m.View().Content; !strings.Contains(v, " beta default (sampled) · round") {
		t.Errorf("the model of the first brain must not follow the turn: %q", v)
	}
}

// skillFile is a SKILL.md; extra is a frontmatter line such as
// "disable-model-invocation: true".
func skillFile(name, extra string) string {
	return "---\nname: " + name + "\ndescription: Does " + name + " things.\n" + extra + "\n---\nSteps of " + name + ".\n"
}

var promptFiles = func() map[string]string {
	return map[string]string{
		"repo/AGENTS.md":                        "Always run the tests first.",
		"repo/CLAUDE.local.md":                  "Private note.",
		".claude/skills/shown/SKILL.md":         skillFile("shown", ""),
		".claude/skills/hidden/SKILL.md":        skillFile("hidden", "disable-model-invocation: true"),
		"repo/sub/AGENTS.md":                    "Sub folder rule.",
		"repo/sub/.agents/skills/near/SKILL.md": skillFile("near", ""),
	}
}

func TestSystemTextHasTheInstructionsAndTheCatalogAndStaysTheSame(t *testing.T) {
	b := &fakeBrain{replies: []string{`{"say":"one"}`, `{"say":"two"}`}}
	r := newRigPrompt(t, b, promptFiles())
	r.run(r.enter("first request"))
	r.run(r.enter("second request"))
	sys := b.seen[0].System
	for _, want := range []string{act.System, "Always run the tests first.", "Private note.", "- shown (", "Does shown things."} {
		if !strings.Contains(sys, want) {
			t.Errorf("the system text lacks %q", want)
		}
	}
	if strings.Contains(sys, "hidden") || !strings.HasPrefix(sys, act.System) {
		t.Errorf("a user-only skill is in the text, or the base is not first:\n%s", sys)
	}
	if b.seen[1].System != sys {
		t.Error("the system text changed between two turns")
	}
	if r.m.cfg.Prompt.Current() == nil || r.m.cfg.Prompt.Current().Dir != r.dir {
		t.Error("no prompt for the folder")
	}
}

func TestTheTextIsBuiltAgainAfterCdAndAfterAFileChanges(t *testing.T) {
	b := &fakeBrain{replies: []string{`{"say":"1"}`, `{"say":"2"}`, `{"say":"3"}`, `{"say":"4"}`}}
	r := newRigPrompt(t, b, promptFiles())
	r.run(r.enter("one"))
	kept := r.m.cfg.Prompt.Current()
	r.run(r.enter("two"))
	if r.m.cfg.Prompt.Current() != kept || b.seen[1].System != b.seen[0].System {
		t.Fatal("the text was built again with nothing changed")
	}
	r.enter("cd sub")
	moved := r.m.cfg.Prompt.Current()
	if moved == kept || !strings.Contains(moved.Text, "Sub folder rule.") {
		t.Fatalf("cd did not build the text of the new folder:\n%s", moved.Text)
	}
	r.run(r.enter("three"))
	if b.seen[2].System == b.seen[0].System || !strings.Contains(b.seen[2].System, "- near (") {
		t.Errorf("the turn after cd has the old text")
	}
	writeFile(t, filepath.Join(r.dir, "AGENTS.md"), "Changed sub rule.")
	at := time.Now().Add(time.Hour)
	if err := os.Chtimes(filepath.Join(r.dir, "AGENTS.md"), at, at); err != nil {
		t.Fatal(err)
	}
	r.run(r.enter("four"))
	if !strings.Contains(b.seen[3].System, "Changed sub rule.") {
		t.Error("a changed file did not reach the next turn")
	}
}

func TestSlashSkillNameRunsATurnWithTheSkillTextFirst(t *testing.T) {
	b := &fakeBrain{replies: []string{`{"say":"a"}`, `{"say":"b"}`, `{"say":"c"}`}}
	r := newRigPrompt(t, b, promptFiles())
	r.run(r.enter("/shown explain the bug"))
	r.run(r.enter("/hidden"))
	r.run(r.enter("/nobody fix it"))
	if len(b.seen) != 2 || !strings.Contains(r.text(), "unknown command /nobody (see /help)") {
		t.Fatalf("an unknown name asked a brain (%d calls):\n%s", len(b.seen), r.text())
	}
	first := b.seen[0].Messages[0].Text
	skillAt, requestAt := strings.Index(first, "# Skill: shown"), strings.Index(first, "# Request\nexplain the bug")
	if skillAt < 0 || requestAt < skillAt || !strings.Contains(first, "Steps of shown.") || !strings.Contains(first, "name: shown") ||
		!strings.Contains(first, filepath.Join(filepath.Dir(r.dir), ".claude/skills/shown")) {
		t.Errorf("first message:\n%s", first)
	}
	// A user-only skill runs by name, with no request text.
	if second := b.seen[1].Messages[0].Text; !strings.Contains(second, "Steps of hidden.") || !strings.Contains(second, "# Request\nFollow the skill hidden.") {
		t.Errorf("user-only skill:\n%s", second)
	}
	// The skill is not in the system text of its turn beyond the catalog.
	if strings.Contains(b.seen[0].System, "Steps of shown.") {
		t.Error("the skill text is in the system text")
	}
	if second := b.seen[1].Messages[0].Text; !strings.Contains(second, "1. Request: /shown explain the bug") {
		t.Errorf("the record does not show the skill:\n%s", second)
	}
}

func TestACommandThenARoleOrBrainWinOverASkillOfTheSameName(t *testing.T) {
	files := promptFiles()
	files[".claude/skills/clear/SKILL.md"] = skillFile("clear", "")
	files[".claude/skills/claude/SKILL.md"] = skillFile("claude", "")
	b := &fakeBrain{replies: []string{`{"say":"x"}`}}
	r := newRigPrompt(t, b, files)
	r.run(r.enter("/clear"))
	if len(b.seen) != 0 || !strings.Contains(r.text(), "new task record") {
		t.Fatalf("the command did not win: seen %d\n%s", len(b.seen), r.text())
	}
	r.run(r.enter("/claude say hi"))
	if len(b.seen) != 1 || strings.Contains(b.seen[0].Messages[0].Text, "# Skill") || b.seen[0].Messages[0].Text == "" {
		t.Errorf("the brain did not win over the skill: %+v", b.seen)
	}
	r.printed = nil
	r.run(r.enter("/help"))
	if !strings.Contains(r.text(), "clear(hidden: a command, role or brain has that name)") {
		t.Errorf("/help does not say that a skill is hidden:\n%s", r.text())
	}
}

func TestHelpListsTheSkillsByName(t *testing.T) {
	r := newRigPrompt(t, &fakeBrain{}, promptFiles())
	r.run(r.enter("/help"))
	for _, want := range []string{"Skills (/NAME request runs one):", " hidden", " shown", "/context"} {
		if !strings.Contains(r.text(), want) {
			t.Errorf("/help lacks %q:\n%s", want, r.text())
		}
	}
}

func TestContextCommand(t *testing.T) {
	r := newRigPrompt(t, &fakeBrain{}, promptFiles())
	r.run(r.enter("/context"))
	p := r.m.cfg.Prompt.Current()
	for _, want := range []string{
		"system text for " + r.dir,
		strconv.Itoa(len(p.Text)) + " bytes, about " + strconv.Itoa(p.Tokens()) + " tokens",
		"instruction files read (2):",
		filepath.Join(r.dir, "AGENTS.md"), filepath.Join(r.dir, "CLAUDE.local.md"),
		"skills: 2 found, 1 in the catalog, 1 user-only",
	} {
		if !strings.Contains(r.flat(), want) {
			t.Errorf("/context lacks %q:\n%s", want, r.text())
		}
	}
}

func TestLoadProblemsAreToldOnceAndNeverFailATurn(t *testing.T) {
	files := promptFiles()
	files[".claude/skills/broken/SKILL.md"] = "no frontmatter at all"
	b := &fakeBrain{replies: []string{`{"say":"one"}`, `{"say":"two"}`}}
	r := newRigPrompt(t, b, files)
	if len(r.m.startup) != 1 || !strings.Contains(r.m.startup[0], "broken") {
		t.Fatalf("startup = %q", r.m.startup)
	}
	r.update(tea.WindowSizeMsg{Width: 80, Height: 24})
	r.run(r.enter("one"))
	r.run(r.enter("two"))
	told := strings.Count(r.text(), "no frontmatter")
	if told != 1 || len(b.seen) != 2 || strings.Contains(r.text(), "omabrain: "+"turn") {
		t.Errorf("told %d times, %d turns:\n%s", told, len(b.seen), r.text())
	}
}

// Run must not return while a cancelled turn still writes its records: --demo
// removes their folder next.
func TestExitingWaitsForTheCancelledTurn(t *testing.T) {
	b := &fakeBrain{block: make(chan struct{}), slow: 50 * time.Millisecond}
	r := newRig(t, b)
	turn := r.enter("hello")
	go turn()
	<-b.block
	r.press('d', tea.ModCtrl)
	r.m.stopTurn(5 * time.Second)
	log, err := os.ReadFile(r.set.LatestTranscript())
	if err != nil || !strings.Contains(string(log), "context canceled") {
		t.Errorf("the transcript is not whole when the terminal exits: %v\n%s", err, log)
	}
}

func TestExitingDoesNotWaitForEverForATurn(t *testing.T) {
	r := newRig(t, &fakeBrain{})
	r.enter("hello") // the turn is never run, so it never ends
	start := time.Now()
	r.m.stopTurn(10 * time.Millisecond)
	if d := time.Since(start); d < 10*time.Millisecond || d > time.Second {
		t.Errorf("waited %v", d)
	}
}

func TestStartupProblemsArePrintedAtTheTerminalsWidth(t *testing.T) {
	r := newRig(t, &fakeBrain{})
	r.m.startup = []string{"a problem"}
	var widths []int
	r.m.emit = func(string) tea.Cmd { widths = append(widths, r.m.cols); return nil }
	r.m.Init()
	r.update(tea.WindowSizeMsg{Width: 40, Height: 20})
	r.update(tea.WindowSizeMsg{Width: 50, Height: 20})
	if !slices.Equal(widths, []int{40}) {
		t.Errorf("printed at widths %v, want once at 40", widths)
	}
}

func TestExitLinesQuitLikeCtrlD(t *testing.T) {
	for _, line := range []string{"/exit", "/quit", "exit", "  exit  "} {
		r := newRig(t, &fakeBrain{})
		cmd := r.enter(line)
		if !r.m.quitting || cmd == nil || r.m.View().Content != "" {
			t.Errorf("%q: quitting=%v cmd=%v", line, r.m.quitting, cmd != nil)
		}
	}
	// Other lines are not the way out.
	for _, line := range []string{"exit 3", "exit;", "! exit", "/help"} {
		r := newRig(t, &fakeBrain{})
		r.run(r.enter(line))
		if r.m.quitting {
			t.Errorf("%q quit", line)
		}
	}
}

func TestExitWhileATurnRunsCancelsIt(t *testing.T) {
	for _, line := range []string{"/exit", "/quit", "exit"} {
		b := &fakeBrain{block: make(chan struct{})}
		r := newRig(t, b)
		cmd := r.enter("think hard")
		done := make(chan tea.Msg, 1)
		go func() { done <- cmd() }()
		<-b.block
		qcmd := r.enter(line)
		if !r.m.quitting || qcmd == nil {
			t.Fatalf("%q: quitting=%v", line, r.m.quitting)
		}
		if _, ok := (<-done).(turnDoneMsg); !ok {
			t.Fatalf("%q: the turn did not end", line)
		}
		r.m.stopTurn(time.Second) // as Run does after the program ends
	}
}

func TestExitIsListedInHelp(t *testing.T) {
	r := newRig(t, &fakeBrain{})
	r.run(r.enter("/help"))
	if !strings.Contains(r.text(), "/exit") || !strings.Contains(r.text(), "/quit") {
		t.Errorf("/help lacks /exit or /quit:\n%s", r.text())
	}
}

func TestOutputOfExitIsEmpty(t *testing.T) {
	r := newRig(t, &fakeBrain{})
	for _, c := range []string{"exit", "quit"} {
		if out, err := Output(r.m.cfg, c, ""); out != "" || err != nil {
			t.Errorf("Output(%s) = %q, %v", c, out, err)
		}
	}
}

// A command's output fits the screen: broken at spaces and not in a word, its
// table cut, and the models that no pairing connects named dim.
func TestCommandOutputFitsTheScreen(t *testing.T) {
	for _, cols := range []int{40, 100} {
		r := newRig(t, &fakeBrain{})
		r.found.Unpaired = []discover.Unpaired{{Host: "gx10-f5f4", Recipe: "inkling-2-mini-tensorfold"}}
		writeFile(t, filepath.Join(r.config, "roles.toml"), "[build]\nbrain = \"claude\"\nmodel = \"qwen3.8-27b-abliterated-tensorfold-gx10\"\n")
		r.set.Refresh()
		r.update(tea.WindowSizeMsg{Width: cols, Height: 30})
		r.m.style = look.Colour
		r.printed = nil
		r.run(r.enter("/help"))
		r.run(r.enter("/brains"))
		for _, line := range strings.Split(r.text(), "\n") {
			plain := ansi.Strip(line)
			if strings.HasSuffix(plain, " /help") || strings.HasSuffix(plain, " /brains") {
				continue // the echo of the line, which has its own rule
			}
			if w := ansi.StringWidth(plain); w > cols && len(strings.Fields(plain)) > 1 {
				t.Errorf("%d columns: a line is %d wide: %q", cols, w, plain)
			}
		}
		flat := strings.Join(strings.Fields(strings.ReplaceAll(ansi.Strip(r.text()), "│", "")), " ")
		for _, want := range []string{"and goes to the brain otherwise.", "gx10-f5f4 also shares inkling-2-mini-tensorfold; to use it: omarchy models pair gx10-f5f4 inkling-2-mini-tensorfold"} {
			if !strings.Contains(flat, want) {
				t.Errorf("%d columns: the output lacks %q:\n%s", cols, want, r.text())
			}
		}
		if strings.Contains(flat, "th e brain") || strings.Contains(flat, "ablitera ted") {
			t.Errorf("%d columns: a word was broken:\n%s", cols, r.text())
		}
		if !strings.Contains(r.text(), "\x1b[2mgx10-f5f4 also shares") {
			t.Errorf("%d columns: the hint is not dim: %q", cols, r.text())
		}
	}
}

func TestAPluginSkillIsListedAndRunsByItsPrefixedName(t *testing.T) {
	b := &fakeBrain{replies: []string{`{"say":"a"}`}}
	r := newRigPrompt(t, b, promptFiles())
	home := r.m.cfg.Home
	plugin := filepath.Join(home, "plug", "pstack")
	writeFile(t, filepath.Join(plugin, "skills", "poteto-mode", "SKILL.md"),
		"---\nname: poteto-mode\ndescription: a style\ndisable-model-invocation: true\n---\nSteps of poteto.\n")
	writeFile(t, filepath.Join(home, ".claude", "plugins", "installed_plugins.json"),
		`{"version":2,"plugins":{"pstack@market":[{"scope":"user","installPath":"`+plugin+`"}]}}`)
	writeFile(t, filepath.Join(home, ".claude", "settings.json"), `{"enabledPlugins":{"pstack@market":true}}`)
	r.m.cfg.Prompt.For(r.dir)

	r.run(r.enter("/help"))
	if !strings.Contains(r.text(), " pstack:poteto-mode") {
		t.Errorf("/help does not list the plugin skill:\n%s", r.text())
	}
	r.run(r.enter("/pstack:poteto-mode explain the bug"))
	if len(b.seen) != 1 || strings.Contains(r.text(), "unknown command") {
		t.Fatalf("the plugin skill did not run (%d calls):\n%s", len(b.seen), r.text())
	}
	first := b.seen[0].Messages[0].Text
	if !strings.Contains(first, "# Skill: pstack:poteto-mode") || !strings.Contains(first, "Steps of poteto.") || !strings.Contains(first, "# Request\nexplain the bug") {
		t.Errorf("first message:\n%s", first)
	}
}

func TestALineTypedDuringATurnReachesItsNextRound(t *testing.T) {
	b := &fakeBrain{replies: helloReplies, pause: make(chan struct{}), started: make(chan struct{})}
	r := newRig(t, b)
	first := r.enter("make a hello file")
	done := make(chan tea.Msg, 1)
	go func() { done <- first() }()
	<-b.started
	r.run(r.enter("and say thanks"))
	if len(r.m.queue) != 1 {
		t.Fatalf("the line must wait in the queue until the loop takes it: %v", r.m.queue)
	}
	close(b.pause)
	msg := <-done
	// The loop's messages come through the rig's send; deliver them in order.
	sent := r.sent
	r.sent = nil
	for _, s := range sent {
		r.run(r.update(s))
	}
	if len(b.seen) != 2 || !strings.Contains(b.seen[1].Text(), "The person added while you worked:\nand say thanks") {
		t.Fatalf("the second round did not carry the line: %+v", b.seen)
	}
	r.update(msg)
	if len(r.m.queue) != 0 {
		t.Errorf("a line the turn took must not run again after it: %v", r.m.queue)
	}
}

// A retired brain name typed as a command says which arm replaced it.
func TestUnknownCommandNamesTheNativeArmOfARetiredBrain(t *testing.T) {
	if got := unknownCommand("claude"); !strings.Contains(got, "claude-native") {
		t.Fatalf("no hint: %s", got)
	}
}
