// Package term is omabrain's interactive terminal: a Bubble Tea program in
// inline mode (docs/terminal.md). The prompt is the terminal's own line, and
// finished output is printed above it into the terminal's scrollback.
package term

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
	"unicode/utf8"

	"charm.land/bubbles/v2/textarea"
	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	xterm "github.com/charmbracelet/x/term"

	"github.com/bmaltais/omabrain/internal/act"
	"github.com/bmaltais/omabrain/internal/layer"
)

// CommandNames are the commands of omabrain (docs/terminal.md).
var CommandNames = []string{"clear", "cost", "brains", "help"}

// Config is what the terminal needs from outside.
type Config struct {
	Ctx       context.Context // parent of every turn; nil means Background
	Brain     act.Brain
	BrainName string // shown in the status line and /brains
	Model     string // asked of the brain; "" for its own default
	Effort    string
	Dir       string // the starting working folder
	Home      string // the home folder, for "~"
	History   *History
	Lookup    layer.Lookup     // nil means the real machine
	Now       func() time.Time // nil means time.Now
}

// Messages the model sends itself.
type (
	roundMsg    struct{ round act.Round }
	turnDoneMsg struct {
		turn act.Turn
		err  error
	}
	shellDoneMsg struct{ err error }
	submitMsg    struct{ raw string }
	tickMsg      struct{}
)

type model struct {
	cfg  Config
	ta   textarea.Model
	hist *History
	task act.Task
	dir  string
	old  string // the folder before the last cd, for "cd -"

	// The turn that runs, if any.
	running bool
	cancel  context.CancelFunc
	started time.Time
	rounds  int     // rounds finished
	spent   float64 // cost so far, from the finished rounds
	curMod  string  // the model of the last answer
	lastErr string  // why the last turn failed, "" when it did not

	// The session's totals, for /cost.
	turns         int
	tokIn, tokOut int
	cost          float64
	histWarned    bool
	quitting      bool

	// Reverse search (Ctrl+R).
	submitting bool // a line's echo is on its way to the scrollback
	searching  bool
	query      string
	matchAt    int
	match      string

	// The seams: the real ones in Run, replaced by tests.
	send    func(tea.Msg)
	tick    func() tea.Cmd
	println func(string) tea.Cmd
	seq     func(...tea.Cmd) tea.Cmd
	exec    func(*exec.Cmd, tea.ExecCallback) tea.Cmd
}

func newModel(cfg Config) *model {
	if cfg.Ctx == nil {
		cfg.Ctx = context.Background()
	}
	if cfg.Lookup == nil {
		cfg.Lookup = layer.System{Commands: CommandNames}
	}
	if cfg.Now == nil {
		cfg.Now = time.Now
	}
	if cfg.History == nil {
		cfg.History = LoadHistory("")
	}
	ta := textarea.New()
	ta.ShowLineNumbers = false
	ta.DynamicHeight = true
	ta.MinHeight = 1
	ta.MaxHeight = 10
	ta.SetVirtualCursor(false)
	ta.SetWidth(80)
	ta.KeyMap.InsertNewline.SetKeys("alt+enter", "shift+enter", "ctrl+j")
	st := textarea.DefaultStyles(true)
	// The default paints the cursor's line on a black background, which is
	// wrong on any other theme; the prompt takes the terminal's colours.
	st.Focused.CursorLine = lipgloss.NewStyle()
	st.Blurred.CursorLine = lipgloss.NewStyle()
	ta.SetStyles(st)
	ta.Focus()
	m := &model{cfg: cfg, ta: ta, hist: cfg.History, dir: cfg.Dir,
		send: func(tea.Msg) {}, tick: tick, seq: tea.Sequence, println: func(s string) tea.Cmd { return tea.Println(s) }, exec: tea.ExecProcess}
	m.setPrompt()
	return m
}

// prompt is the text before the first line: the working folder, then "> ".
func (m *model) prompt() string {
	dir := m.dir
	if h := m.cfg.Home; h != "" && h != "/" {
		if dir == h {
			dir = "~"
		} else if rest, ok := strings.CutPrefix(dir, h+"/"); ok {
			dir = "~/" + rest
		}
	}
	if utf8.RuneCountInString(dir) > 40 {
		dir = ".../" + filepath.Base(filepath.Dir(dir)) + "/" + filepath.Base(dir)
	}
	return dir + "> "
}

func (m *model) setPrompt() {
	p := m.prompt()
	pad := strings.Repeat(" ", utf8.RuneCountInString(p))
	m.ta.SetPromptFunc(utf8.RuneCountInString(p), func(i textarea.PromptInfo) string {
		if i.LineNumber == 0 {
			return p
		}
		return pad
	})
}

// echo is what a line looks like in the scrollback once it is run: the
// prompt and the line, as a shell leaves it.
func (m *model) echo(raw string) string {
	p := m.prompt()
	return p + strings.ReplaceAll(strings.TrimRight(raw, "\n "), "\n", "\n"+strings.Repeat(" ", utf8.RuneCountInString(p)))
}

func (m *model) Init() tea.Cmd { return textarea.Blink }

func (m *model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.ta.SetWidth(msg.Width)
		return m, nil
	case roundMsg:
		m.rounds++
		m.spent += msg.round.CostUSD
		if msg.round.Model != "" {
			m.curMod = msg.round.Model
		}
		if text := msg.round.Text(); text != "" {
			return m, m.println(text)
		}
		return m, nil
	case turnDoneMsg:
		return m, m.finishTurn(msg)
	case submitMsg:
		m.submitting = false
		return m, m.run(msg.raw)
	case shellDoneMsg:
		var ee *exec.ExitError
		switch {
		case msg.err == nil:
			return m, nil
		case errors.As(msg.err, &ee) && ee.ExitCode() > 0:
			return m, m.println(fmt.Sprintf("[exit %d]", ee.ExitCode()))
		default:
			return m, m.println("[" + msg.err.Error() + "]")
		}
	case tickMsg:
		if m.running {
			return m, m.tick()
		}
		return m, nil
	case tea.KeyPressMsg:
		if m.searching {
			return m, m.searchKey(msg)
		}
		if cmd, handled := m.key(msg); handled {
			return m, cmd
		}
	case tea.PasteMsg:
		if m.searching {
			return m, nil
		}
	}
	var cmd tea.Cmd
	m.ta, cmd = m.ta.Update(msg)
	return m, cmd
}

func tick() tea.Cmd {
	return tea.Tick(time.Second, func(time.Time) tea.Msg { return tickMsg{} })
}

// key handles the keys omabrain owns; the rest go to the line editor.
func (m *model) key(msg tea.KeyPressMsg) (tea.Cmd, bool) {
	switch msg.String() {
	case "ctrl+c":
		if m.running {
			m.cancel() // the turn ends with turnDoneMsg; typed text stays
		} else {
			m.ta.Reset()
		}
		return nil, true
	case "ctrl+d":
		if m.ta.Value() != "" {
			return nil, false
		}
		if m.running {
			m.cancel()
		}
		m.quitting = true
		return tea.Sequence(m.println("exit"), tea.Quit), true
	case "ctrl+r":
		m.searching, m.query, m.match, m.matchAt = true, "", "", m.hist.Len()
		return nil, true
	case "enter":
		return m.submit(), true
	case "up":
		if m.ta.Line() == 0 && m.ta.LineInfo().RowOffset == 0 {
			if line, ok := m.hist.Prev(m.ta.Value()); ok {
				m.ta.SetValue(line)
				m.ta.MoveToEnd()
			}
			return nil, true
		}
	case "down":
		if m.ta.Line() == m.ta.LineCount()-1 {
			if line, ok := m.hist.Next(); ok {
				m.ta.SetValue(line)
				m.ta.MoveToEnd()
			}
			return nil, true
		}
	}
	return nil, false
}

// searchKey handles a key while Ctrl+R is searching the history.
func (m *model) searchKey(msg tea.KeyPressMsg) tea.Cmd {
	switch msg.String() {
	case "esc", "ctrl+c", "ctrl+g":
		m.searching = false
	case "ctrl+r":
		m.find(m.matchAt)
	case "backspace":
		if _, n := utf8.DecodeLastRuneInString(m.query); n > 0 {
			m.query = m.query[:len(m.query)-n]
			m.matchAt = m.hist.Len()
			m.find(m.matchAt)
		}
	default:
		if msg.Text != "" {
			m.query += msg.Text
			m.find(m.matchAt + 1) // the match so far may still match
			return nil
		}
		// Any other key accepts the match into the prompt.
		m.searching = false
		if m.match != "" {
			m.ta.SetValue(m.match)
			m.ta.MoveToEnd()
		}
	}
	return nil
}

func (m *model) find(from int) {
	if i, line, ok := m.hist.Search(m.query, from); ok {
		m.matchAt, m.match = i, line
	} else {
		m.match = "" // no match: the view says so, and Enter takes nothing
	}
}

func (m *model) remember(raw string) tea.Cmd {
	if err := m.hist.Add(raw); err != nil && !m.histWarned {
		m.histWarned = true
		return m.println("omabrain: the history file cannot be written: " + err.Error())
	}
	return nil
}

// submit takes the line in the prompt. Its echo goes to the scrollback first,
// and only then does the line change anything on screen (run, by submitMsg):
// the renderer leaves a stale row behind when the view changes height in the
// same moment as a printed line.
func (m *model) submit() tea.Cmd {
	raw := m.ta.Value()
	d := layer.Classify(raw, m.cfg.Lookup)
	switch {
	case m.submitting:
		return nil
	case strings.TrimSpace(raw) == "" || (d.Kind != layer.Command && d.Text == ""):
		m.ta.Reset()
		return nil
	case m.running && (d.Kind == layer.Brain || d.Kind == layer.Command && d.Name == "clear"):
		return m.println("busy: a request is running; Ctrl+C cancels it. Your line stays in the prompt.")
	}
	m.submitting = true
	return m.seq(m.println(m.echo(raw)), func() tea.Msg { return submitMsg{raw} })
}

// run runs a line that was echoed.
func (m *model) run(raw string) tea.Cmd {
	m.ta.Reset()
	d := layer.Classify(raw, m.cfg.Lookup)
	switch d.Kind {
	case layer.Brain:
		return tea.Batch(m.remember(raw), m.startTurn(d.Text))
	case layer.Shell:
		return tea.Batch(m.remember(raw), m.runShell(d.Text))
	}
	return tea.Batch(m.remember(raw), m.println(m.command(d.Name)))
}

// startTurn runs a request through the brain in a goroutine. Each finished
// round comes back as a roundMsg and the end as a turnDoneMsg.
func (m *model) startTurn(request string) tea.Cmd {
	ctx, cancel := context.WithCancel(m.cfg.Ctx)
	m.running, m.cancel, m.started = true, cancel, m.cfg.Now()
	m.rounds, m.spent, m.curMod = 0, 0, ""
	send := m.send
	loop := &act.Loop{Brain: m.cfg.Brain, Tools: act.FS{Root: m.dir}, Dir: m.dir,
		Model: m.cfg.Model, Effort: m.cfg.Effort, Task: &m.task,
		OnRound: func(r act.Round) { send(roundMsg{r}) }}
	return tea.Batch(m.tick(), func() tea.Msg {
		turn, err := loop.Run(ctx, request)
		return turnDoneMsg{turn, err}
	})
}

func (m *model) finishTurn(d turnDoneMsg) tea.Cmd {
	m.cancel()
	m.running = false
	m.turns++
	m.tokIn += d.turn.TokensIn
	m.tokOut += d.turn.TokensOut
	m.cost += d.turn.CostUSD
	m.lastErr = ""
	switch {
	case errors.Is(d.err, context.Canceled):
		return m.println("^C request cancelled")
	case d.err != nil:
		m.lastErr = d.err.Error()
		return m.println("omabrain: " + d.err.Error())
	case d.turn.Stop == act.StopRounds:
		return m.println(fmt.Sprintf("omabrain: stopped at the limit of %d rounds", act.MaxRounds))
	}
	return nil
}

// runShell runs a shell line with the real terminal. cd is omabrain's own,
// because a child cannot change its parent's folder.
func (m *model) runShell(line string) tea.Cmd {
	if dir, ok := parseCd(line); ok {
		if err := m.chdir(dir); err != nil {
			return m.println(err.Error())
		}
		return nil
	}
	c := exec.Command("bash", "-c", line)
	c.Dir = m.dir
	return m.exec(c, func(err error) tea.Msg { return shellDoneMsg{err} })
}

// parseCd reads "cd", "cd DIR" and "cd -". A line with a shell operator is
// left to bash.
func parseCd(line string) (arg string, ok bool) {
	f := strings.Fields(line)
	if len(f) == 0 || len(f) > 2 || f[0] != "cd" || strings.ContainsAny(line, ";&|<>()`") {
		return "", false
	}
	if len(f) == 2 {
		arg = strings.Trim(f[1], `'"`)
	}
	return arg, true
}

func (m *model) chdir(arg string) error {
	target := os.ExpandEnv(arg)
	switch {
	case arg == "" || arg == "~":
		target = m.cfg.Home
	case arg == "-":
		target = m.old
	case strings.HasPrefix(arg, "~/"):
		target = filepath.Join(m.cfg.Home, arg[2:])
	}
	if target == "" {
		return errors.New("cd: no folder to go to")
	}
	if !filepath.IsAbs(target) {
		target = filepath.Join(m.dir, target)
	}
	target = filepath.Clean(target)
	if info, err := os.Stat(target); err != nil || !info.IsDir() {
		return fmt.Errorf("cd: %s: not a folder", arg)
	}
	m.old, m.dir = m.dir, target
	m.setPrompt()
	return nil
}

// command runs a command of omabrain and returns its output.
func (m *model) command(name string) string {
	switch name {
	case "clear":
		m.task.Reset()
		return "new task record: earlier requests are forgotten"
	case "cost":
		return fmt.Sprintf("this session: %d requests, %d tokens in, %d tokens out, $%.4f", m.turns, m.tokIn, m.tokOut, m.cost)
	case "brains":
		state := "ready"
		switch {
		case m.running:
			state = fmt.Sprintf("running a request (round %d)", m.rounds+1)
		case m.lastErr != "":
			state = "last request failed: " + m.lastErr
		}
		return fmt.Sprintf("%s  %s  model %s  effort %s", m.cfg.BrainName, state, orDefault(m.cfg.Model), orDefault(m.cfg.Effort))
	default:
		return helpText
	}
}

func orDefault(s string) string {
	if s == "" {
		return "default"
	}
	return s
}

const helpText = `A line is run as a shell command when its first word is a program or a shell builtin, and goes to the brain otherwise.
  ? text    always ask the brain         ! text    always run in the shell
  /clear    forget the task so far       /cost     this session's spending
  /brains   the brains and their state   /help     this text
Enter runs the line. Alt+Enter adds a line. Up and Down walk the history, Ctrl+R searches it.
Ctrl+C cancels a request, or clears the line. Ctrl+D on an empty line exits.`

func (m *model) status() string {
	if !m.running {
		return ""
	}
	e := m.cfg.Now().Sub(m.started).Round(time.Second)
	elapsed := fmt.Sprintf("%ds", int(e.Seconds()))
	if e >= time.Minute {
		elapsed = fmt.Sprintf("%dm%02ds", int(e.Minutes()), int(e.Seconds())%60)
	}
	model := m.curMod
	if model == "" {
		model = orDefault(m.cfg.Model)
	}
	return fmt.Sprintf("[%s %s | round %d | %s | $%.4f]", m.cfg.BrainName, model, m.rounds+1, elapsed, m.spent)
}

func (m *model) View() tea.View {
	if m.quitting {
		return tea.NewView("")
	}
	var b strings.Builder
	rows := 0
	if s := m.status(); s != "" {
		b.WriteString(s + "\n")
		rows = 1
	}
	if m.searching {
		label := "reverse-i-search"
		if m.query != "" && m.match == "" {
			label = "failed reverse-i-search"
		}
		fmt.Fprintf(&b, "(%s)`%s': %s", label, m.query, m.match)
		return tea.NewView(b.String())
	}
	b.WriteString(m.ta.View())
	v := tea.NewView(b.String())
	if c := m.ta.Cursor(); c != nil {
		c.Y += rows
		v.Cursor = c
	}
	return v
}

// Run runs the terminal until the person exits it.
func Run(cfg Config) error {
	if !xterm.IsTerminal(os.Stdin.Fd()) {
		return errors.New("the terminal needs a terminal on its input; use -p for one request")
	}
	m := newModel(cfg)
	p := tea.NewProgram(m)
	m.send = p.Send
	_, err := p.Run()
	if m.running {
		m.cancel()
	}
	return err
}
