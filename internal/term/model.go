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
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"charm.land/bubbles/v2/textarea"
	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	xterm "github.com/charmbracelet/x/term"

	"github.com/bmaltais/omabrain/internal/act"
	"github.com/bmaltais/omabrain/internal/blend"
	"github.com/bmaltais/omabrain/internal/layer"
	"github.com/bmaltais/omabrain/internal/transcript"
)

// CommandNames are the commands of omabrain (docs/terminal.md).
var CommandNames = []string{"clear", "cost", "brains", "context", "transcript", "help"}

// Config is what the terminal needs from outside.
type Config struct {
	Ctx     context.Context // parent of every turn; nil means Background
	Brains  *blend.Set      // the brains, the router and the log
	Model   string          // --model, asked of a brain that lists it
	Effort  string          // --effort, asked of any brain
	Dir     string          // the starting working folder
	Home    string          // the home folder, for "~"
	History *History
	Prompt  *layer.Composer  // the system text of each folder; nil means one for Home, with act.System
	Lookup  layer.Lookup     // nil means the real machine, with the pin and skill names as commands
	Now     func() time.Time // nil means time.Now
}

// Messages the model sends itself.
type (
	roundMsg    struct{ round act.Round }
	turnDoneMsg struct {
		turn act.Turn
		err  error
		path string // the turn's transcript file; "" when none
		git  string // git's line about the turn; "" when none
	}
	pickMsg      struct{ pick act.Pick }
	noticeMsg    struct{ text string }
	refreshMsg   struct{}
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
	rounds  int      // rounds finished
	spent   float64  // cost so far, from the finished rounds
	curMod  string   // the model of the last answer
	brain   act.Pick // the brain the turn is on; zero until one is chosen

	// The session's totals, for /cost.
	turns         int
	tokIn, tokOut int
	cost          float64
	histWarned    bool
	quitting      bool
	startup       []string // what loading the instructions and skills said at the start

	// The file of the last turn's transcript, for /transcript (trust.go).
	lastTranscript string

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
	if cfg.Prompt == nil {
		cfg.Prompt = layer.NewComposer(layer.Env{Home: cfg.Home}, act.System)
	}
	if cfg.Lookup == nil {
		cfg.Lookup = pinLookup{layer.System{Commands: CommandNames}, cfg.Brains, cfg.Prompt}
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
	// The first build tells its problems once, when the program starts.
	_, m.startup = cfg.Prompt.For(cfg.Dir)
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

func (m *model) Init() tea.Cmd {
	return tea.Batch(textarea.Blink, m.warned(m.startup))
}

// warned is the notice for the problems of loading the instructions and
// skills, or nil when there are none. It is told once, as one block.
func (m *model) warned(warns []string) tea.Cmd {
	if len(warns) == 0 {
		return nil
	}
	return m.println("omabrain: " + strings.Join(warns, "\nomabrain: "))
}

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
	case pickMsg:
		m.brain, m.curMod = msg.pick, ""
		return m, nil
	case noticeMsg:
		return m, m.println(msg.text)
	case refreshMsg:
		return m, m.println("brains refreshed\n" + m.report())
	case turnDoneMsg:
		return m, m.turnDone(msg)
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
	case m.running && (d.Kind == layer.Brain || d.Kind == layer.Command && (d.Name == "clear" || !slices.Contains(CommandNames, d.Name))):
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
		return tea.Batch(m.remember(raw), m.startTurn(d.Text, "", layer.Skill{}))
	case layer.Shell:
		return tea.Batch(m.remember(raw), m.runShell(d.Text))
	}
	if !slices.Contains(CommandNames, d.Name) {
		// Not a command, so a role or brain (which wins), or else a skill.
		if !slices.Contains(m.cfg.Brains.Names(), d.Name) {
			sk, ok := m.cfg.Prompt.Skill(d.Name)
			if !ok { // the skill went away between the classification and now
				return tea.Batch(m.remember(raw), m.startTurn(raw, "", layer.Skill{}))
			}
			return tea.Batch(m.remember(raw), m.startTurn(d.Text, "", sk))
		}
		if d.Text == "" {
			return tea.Batch(m.remember(raw), m.println("usage: /"+d.Name+" request   (runs the request on "+d.Name+")"))
		}
		return tea.Batch(m.remember(raw), m.startTurn(d.Text, d.Name, layer.Skill{}))
	}
	if d.Name == "brains" && d.Text == "refresh" {
		return tea.Batch(m.remember(raw), m.println("refreshing brains..."), func() tea.Msg {
			m.cfg.Brains.Refresh()
			return refreshMsg{}
		})
	}
	return tea.Batch(m.remember(raw), m.println(m.command(d.Name)))
}

// pinLookup adds the roles, the brains and the skills to the commands of the
// dialect. On a clash a command's own name wins, then a role or brain, then a
// skill (docs/terminal.md).
type pinLookup struct {
	layer.System
	set    *blend.Set
	skills *layer.Composer
}

func (p pinLookup) IsCommand(name string) bool {
	if p.System.IsCommand(name) {
		return true
	}
	if p.set != nil && slices.Contains(p.set.Names(), name) {
		return true
	}
	if p.skills != nil {
		_, ok := p.skills.Skill(name)
		return ok
	}
	return false
}

// startTurn runs a request in a goroutine, on the role or brain pin when it is
// not "", and with the skill when its Name is set. The router picks the brain;
// each finished round comes back as a roundMsg, each brain it moves to as a
// pickMsg, and the end as a turnDoneMsg.
//
// The system text is the one built for the folder (layer.Composer): the same
// text as the turn before unless the folder or a file it came from changed, so
// a live process is not restarted.
func (m *model) startTurn(request, pin string, skill layer.Skill) tea.Cmd {
	ctx, cancel := context.WithCancel(m.cfg.Ctx)
	m.running, m.cancel, m.started = true, cancel, m.cfg.Now()
	m.rounds, m.spent, m.curMod, m.brain = 0, 0, "", act.Pick{}
	send, dir, set := m.send, m.dir, m.cfg.Brains
	opts := blend.TurnOpts{Pin: pin, Model: m.cfg.Model, Effort: m.cfg.Effort}
	task, prompt := &m.task, m.cfg.Prompt
	return tea.Batch(m.tick(), func() tea.Msg {
		sys, warns := prompt.For(dir)
		if len(warns) > 0 {
			send(noticeMsg{"omabrain: " + strings.Join(warns, "\nomabrain: ")})
		}
		var run act.Skill
		if skill.Name != "" {
			text, err := prompt.Env.Activate(skill)
			if err != nil {
				return turnDoneMsg{err: err}
			}
			run = act.Skill{Name: skill.Name, Text: text}
			request = run.Request(request)
		}
		chooser, err := set.NewTurn(ctx, request, opts)
		if err != nil {
			return turnDoneMsg{err: err}
		}
		chooser.Notice = func(s string) { send(noticeMsg{s}) }
		rec := set.BeginRecord(ctx, transcript.Header{Request: request, Dir: dir, System: sys.Text}, func(s string) { send(noticeMsg{s}) })
		loop := &act.Loop{Chooser: chooser, Tools: act.FS{Root: dir}, Dir: dir, Task: task, System: sys.Text, Skill: run,
			OnCall:   rec.OnCall,
			OnRound:  func(r act.Round) { send(roundMsg{r}) },
			OnPick:   func(p act.Pick) { send(pickMsg{p}) },
			OnNotice: func(s string) { send(noticeMsg{s}) }}
		turn, err := loop.Run(ctx, request)
		path, git := rec.End(ctx, turn, err)
		return turnDoneMsg{turn, err, path, git}
	})
}

func (m *model) finishTurn(d turnDoneMsg) tea.Cmd {
	m.cancel()
	m.running = false
	m.turns++
	m.tokIn += d.turn.TokensIn
	m.tokOut += d.turn.TokensOut
	m.cost += d.turn.CostUSD
	switch {
	case errors.Is(d.err, context.Canceled):
		return m.println("^C request cancelled")
	case d.err != nil:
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
		// The new folder has its own instructions and skills: load them now, so
		// their /names are known and their problems told once.
		_, warns := m.cfg.Prompt.For(m.dir)
		return m.warned(warns)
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
		return m.report()
	case "context":
		p, _ := m.cfg.Prompt.For(m.dir)
		return p.Context()
	case "transcript":
		return m.transcriptText()
	default:
		return m.help()
	}
}

// report is the list of brains, with a note for each name that a command of
// omabrain hides: `/NAME` cannot pin it.
func (m *model) report() string {
	out := m.cfg.Brains.Report()
	for _, n := range m.cfg.Brains.Names() {
		if slices.Contains(CommandNames, n) {
			out += "\n/" + n + " is a command of omabrain, so it cannot pin the brain or role " + n
		}
	}
	return out
}

func orDefault(s string) string {
	if s == "" {
		return "default"
	}
	return s
}

// help is the help text, then the skills of the folder by name.
func (m *model) help() string {
	out := helpText
	p := m.cfg.Prompt.Current()
	if p == nil || len(p.Catalog.Skills) == 0 {
		return out
	}
	taken := func(n string) bool {
		return slices.Contains(CommandNames, n) || slices.Contains(m.cfg.Brains.Names(), n)
	}
	line := "Skills (/NAME request runs one):"
	out += "\n"
	for _, sk := range p.Catalog.Skills {
		n := sk.Name
		if taken(n) {
			n += "(hidden: a command, role or brain has that name)"
		}
		if len(line)+len(n)+1 > 100 {
			out += "\n" + line
			line = " "
		}
		line += " " + n
	}
	return out + "\n" + line
}

const helpText = `A line is run as a shell command when its first word is a program or a shell builtin, and goes to the brain otherwise.
  ? text    always ask the brain         ! text    always run in the shell
  /clear    forget the task so far       /cost     this session's spending
  /brains   the brains and their state   /help     this text
  /brains refresh   find the brains again
  /context  the instruction files read, the skills and the size of the system text
  /transcript   the file that holds every call of the last request
  /NAME request     run one request on the role or brain NAME (see /brains)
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
		model = orDefault(m.brain.Model)
	}
	who := "choosing a brain"
	if m.brain.Name != "" {
		who = m.brain.Name + " " + model + " | " + m.brain.Why
	}
	return fmt.Sprintf("[%s | round %d | %s | $%.4f]", who, m.rounds+1, elapsed, m.spent)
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
