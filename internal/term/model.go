// Package term is omabrain's interactive terminal: a Bubble Tea program in
// inline mode (docs/terminal.md). The prompt is the terminal's own line, and
// finished output is printed above it into the terminal's scrollback.
package term

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode/utf8"

	"charm.land/bubbles/v2/textarea"
	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
	xterm "github.com/charmbracelet/x/term"

	"github.com/bmaltais/omabrain/internal/act"
	"github.com/bmaltais/omabrain/internal/blend"
	"github.com/bmaltais/omabrain/internal/brain"
	"github.com/bmaltais/omabrain/internal/environ"
	"github.com/bmaltais/omabrain/internal/gitfact"
	"github.com/bmaltais/omabrain/internal/layer"
	"github.com/bmaltais/omabrain/internal/look"
	"github.com/bmaltais/omabrain/internal/transcript"
)

// CommandNames are the commands of omabrain (docs/terminal.md).
var CommandNames = []string{"clear", "resume", "cost", "usage", "brains", "context", "transcript", "effort", "model", "thinking", "agents", "help", "exit", "quit"}

// Config is what the terminal needs from outside.
type Config struct {
	Ctx    context.Context // parent of every turn; nil means Background
	Brains *blend.Set      // the brains, the router and the log
	Model  string          // --model, asked of a brain that lists it
	// Version and Commit are what the banner says omabrain is; "" leaves one out.
	Version, Commit string
	Effort          string // --effort, asked of any brain
	// NoFallback is --no-fallback: an answer failure may still retry its first
	// brain once at higher effort, but no other brain takes the turn.
	NoFallback bool
	Dir        string // the starting working folder
	Home       string // the home folder, for "~"
	History    *History
	Prompt     *layer.Composer  // the system text of each folder; nil means one for Home, with act.System
	Lookup     layer.Lookup     // nil means the real machine, with the pin and skill names as commands
	Now        func() time.Time // nil means time.Now
	// Script is util-linux script, which lets the output of a shell line be
	// kept for the brain; "" keeps none. Run finds it.
	Script string
	// Environ is omabrain's environment, whose secret variables are removed
	// from shell lines; nil means os.Environ.
	Environ func() []string
	// Machine is what the environment block of a turn reads (environ.Here);
	// nil means the real machine. Tests inject it.
	Machine func(ctx context.Context, dir string) environ.Source
	// Replay is lines typed into the prompt at the start, for --demo
	// (replay.go). ReplaySpeed is how fast, in times a person's speed; 0 means
	// no waits.
	Replay      []string
	ReplaySpeed float64
	// AtHangup runs when SIGHUP or SIGTERM reaches omabrain during a shell
	// line: after the line has been ended and before the signal ends omabrain.
	// --demo removes its scratch home in it.
	AtHangup func()
	// StateDir is omabrain's state folder, where each task is saved at the end
	// of a turn for /resume and --continue; "" saves nothing.
	StateDir string
	// Continue is --continue: the terminal starts with the newest saved task of
	// Dir loaded.
	Continue bool
}

type queuedPrompt struct {
	id      int
	raw     string
	offered bool
}

// steerBox holds the plain requests typed while a turn runs, for the turn's
// loop to take after its next round (act.Loop.Steer). The queue keeps each
// of them too until the loop has taken it (steeredMsg), so one the loop never
// reached still runs after the turn.
type steerBox struct {
	mu    sync.Mutex
	lines []steerLine
}

type steerLine struct {
	id   int
	text string
}

func (b *steerBox) put(id int, text string) {
	b.mu.Lock()
	b.lines = append(b.lines, steerLine{id, text})
	b.mu.Unlock()
}

func (b *steerBox) take() []steerLine {
	b.mu.Lock()
	defer b.mu.Unlock()
	out := b.lines
	b.lines = nil
	return out
}

// Messages the model sends itself.
type (
	roundMsg    struct{ round act.Round }
	actionMsg   struct{ action act.Action } // the one about to run
	toolMsg     struct{ res act.Result }    // a call a native brain runs: it appeared, or it ended
	sayMsg      struct{ text string }       // the words the brain has said so far, whole
	thinkMsg    struct{ chunk string }      // a piece of the brain's thinking
	printedMsg  struct{}                    // lines were printed above the view
	turnDoneMsg struct {
		turn act.Turn
		err  error
		path string         // the turn's transcript file; "" when none
		git  *gitfact.Facts // what git says the turn left; nil when nothing to show
	}
	pickMsg      struct{ pick act.Pick }
	noticeMsg    struct{ text string }
	infoMsg      struct{ text string } // what is going on that is not a problem
	refreshMsg   struct{}
	shellDoneMsg struct {
		line   string
		forced bool        // run with "!", so it is not offered to a brain
		out    *tailWriter // nil when the output was not kept
		err    error
	}
	submitMsg struct {
		raw     string
		offered bool // the line is the offer, not typed
		queued  bool
	}
	queuedTurnMsg struct{ prompt queuedPrompt }
	steeredMsg    struct{ ids []int }
	// tickMsg redraws the view while the turn it names runs.
	tickMsg struct{ turn int }
	// clickMsg is a click at view row y. A mouse click is converted to one once
	// the terminal has reported the cursor's row (subagents.go).
	clickMsg struct {
		x, y   int
		button tea.MouseButton
	}
)

type model struct {
	cfg          Config
	ta           textarea.Model
	cols         int // the width of the terminal
	refit        *refit
	hist         *History
	sessionID    string // the agent CLI session for this terminal
	sessionBrain string // the brain whose process holds the session
	task         act.Task
	// watch follows the task's finished edits for later evidence (the outcome
	// log); it ends with the task.
	watch *blend.Watch
	// taskID and taskDir name the task's saved file, "" until its first save and
	// after /clear. resuming is the picker of /resume, open or nil. resumeNote
	// is what --continue loaded, told under the banner.
	taskID, taskDir string
	resuming        *resumePicker
	resumeNote      string
	saveWarned      bool
	dir             string
	old             string // the folder before the last cd, for "cd -"
	// offer is a shell line that failed: an empty prompt shows it as "? line",
	// and Enter sends it to a brain. "" when there is none.
	offer string
	queue []queuedPrompt // brain requests awaiting their turn
	steer *steerBox      // the running turn's: plain requests its loop takes after a round
	qid   int
	// The mark of marked, the last line it was worked out for; "" is none. The
	// prompt is drawn far more often than the line changes, and a mark takes a
	// look through PATH and the skills.
	marked, markIs string

	// The turn that runs, if any.
	running bool
	cancel  context.CancelFunc
	started time.Time
	rounds  int // rounds finished
	// The rounds of the last turn, kept for the pager (Ctrl+O); the first round
	// of the next turn replaces them.
	turnRounds []act.Round
	// children and childView are the subagents on screen and the view of them
	// (subagents.go): those of the turn that runs, or, after /agents, of the last
	// turn that ran any. lastKids keeps those until the next turn that runs any
	// replaces them.
	children  map[int]*child
	childView *childView
	lastKids  map[int]*child
	// clickRows and clickTop are the drawn child rows and the view row of the
	// first. hits says what a click on each row does. childRoom is how many
	// rows the child UI may take. anchorY is the cursor's row in the view, so
	// a screen click can be turned into a view row. wantClick is a mouse click
	// waiting for the cursor report.
	clickRows []string
	clickTop  int
	hits      []childHit
	childRoom int
	anchorY   int
	wantClick *clickMsg
	spent     float64    // cost so far, from the finished rounds
	curMod    string     // the model of the last answer
	brain     act.Pick   // the brain the turn is on; zero until one is chosen
	turnNo    int        // counts the turns started, so an old tick ends
	action    act.Action // the action that runs; nil while the brain is asked
	turnOut   int        // tokens out of the finished rounds
	// The text of the round that arrives (docs/terminal-look.md, "Streaming"):
	// the words so far, and the thinking when /thinking is on. The round that
	// ends replaces them.
	liveSay, liveThink string
	runTail            *runTail
	thinking           bool // /thinking: the brain's thinking is shown
	// The pin and the effort the turn was asked with, and the key that stopped it.
	pin, turnEffort, stopKey string
	turnOneShot              bool
	// The input tokens of the last round and the context window of its brain,
	// for the share of the context; 0 before a round.
	ctxIn, ctxWindow int
	sized            bool          // the terminal has told its width
	bannerDue        bool          // the banner waits for the brains
	prints           int           // counts the prints, so that View differs after each
	ended            chan struct{} // closed when the last turn's goroutine returns
	taken            act.ShellLog  // the shell lines the turn was given

	// The session's totals, for /cost.
	turns         int
	tokIn, tokOut int
	cost          float64
	spend         spend // by brain and model, from the finished rounds
	histWarned    bool
	quitting      bool
	startup       []string // what loading the instructions and skills said at the start

	// The file of the last turn's transcript, for /transcript (trust.go).
	lastTranscript string

	// The lines of Config.Replay still to type, and the characters of the
	// first that are typed. shelling is true while a shell line runs.
	replay   []string
	typed    int
	shelling bool

	// Reverse search (Ctrl+R).
	submitting bool // a line's echo is on its way to the scrollback
	searching  bool
	// choice is the pin of /model for the session; the zero value is auto. picking
	// is the picker, open or nil. rowsHigh is the terminal's height, 0 before it is known.
	choice   blend.Selection
	autoPin  bool // choice follows the brain that most recently held the auto-routed session
	picking  *picker
	rowsHigh int
	query    string
	matchAt  int
	match    string

	// The "/" menu (slashmenu.go): the row under the cursor and the first row
	// shown, reset when the text changes (menuSeen is the text they were set
	// for); menuShut is the text that Esc closed the menu on, and a line that
	// was recalled, so that the menu stays shut until the text changes.
	menuCur, menuTop   int
	menuSeen, menuShut string

	// The seams: the real ones in Run, replaced by tests.
	send  func(tea.Msg)
	tick  func(turn int) tea.Cmd
	after func(time.Duration, tea.Msg) tea.Cmd
	emit  func(string) tea.Cmd // prints above the view (println, block)
	// clip reads the picture on the clipboard, and textPaste pastes its text.
	clip      func(context.Context) (data []byte, ext string, err error)
	textPaste tea.Cmd
	style     look.Style // of what is printed; the plain one until Run
	seq       func(...tea.Cmd) tea.Cmd
	exec      func(*exec.Cmd, tea.ExecCallback) tea.Cmd
	out       io.Writer // the terminal, for the output of a captured shell line
}

var terminalSessions atomic.Uint64

func newSessionID() string { return fmt.Sprintf("terminal-%d", terminalSessions.Add(1)) }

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
	if cfg.Machine == nil {
		cfg.Machine = environ.Here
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
	// MaxHeight is only how many rows show. Without this the text area also
	// refuses a new line once it holds that many, and the next lines run together.
	ta.MaxContentHeight = 10000
	ta.SetVirtualCursor(false)
	ta.KeyMap.InsertNewline.SetKeys("alt+enter", "shift+enter", "ctrl+j")
	st := textarea.DefaultStyles(true)
	// The default paints the cursor's line on a black background, which is
	// wrong on any other theme; the prompt takes the terminal's colours.
	st.Focused.CursorLine = lipgloss.NewStyle()
	st.Blurred.CursorLine = lipgloss.NewStyle()
	// The prompt brings its own colours (look.Prompt).
	st.Focused.Prompt, st.Blurred.Prompt = lipgloss.NewStyle(), lipgloss.NewStyle()
	st.Focused.Placeholder, st.Blurred.Placeholder = lipgloss.NewStyle().Faint(true), lipgloss.NewStyle().Faint(true)
	ta.SetStyles(st)
	ta.Focus()
	m := &model{cfg: cfg, ta: ta, cols: 80, hist: cfg.History, dir: cfg.Dir, sessionID: newSessionID(), watch: cfg.Brains.NewWatch(),
		send: func(tea.Msg) {}, tick: tick, after: after, seq: tea.Sequence, exec: execLine(cfg.AtHangup), out: os.Stdout, replay: cfg.Replay,
		clip: wlImage, textPaste: textarea.Paste}
	// Every print is followed by printedMsg, which has the view drawn again.
	m.emit = func(s string) tea.Cmd {
		return tea.Sequence(tea.Println(fit(s, m.cols)), func() tea.Msg { return printedMsg{} })
	}
	m.setPrompt()
	// The first build tells its problems once, when the program starts.
	_, m.startup = cfg.Prompt.For(cfg.Dir)
	if cfg.Continue {
		m.continueTask()
	}
	return m
}

// resetBrainSession ends the held CLI conversation and starts a fresh one.
func (m *model) resetBrainSession() {
	m.cfg.Brains.Release(m.sessionID)
	m.sessionID = newSessionID()
	m.sessionBrain = ""
	m.ctxIn, m.ctxWindow = 0, 0
}

// prompt is the text before a line in the input: "›", in the colour of where
// the line will go (mark). The working folder is on the status line.
func (m *model) prompt(line string) string {
	return look.BoxMark(m.mark(line), m.style)
}

// homePath is the working folder, with "~" for home.
func (m *model) homePath() string {
	dir := m.dir
	if h := m.cfg.Home; h != "" && h != "/" {
		if dir == h {
			dir = "~"
		} else if rest, ok := strings.CutPrefix(dir, h+"/"); ok {
			dir = "~/" + rest
		}
	}
	return dir
}

// shortDir is the folder as the prompt shows it: shortened when long, and cut
// when the input would have under 10 cells left beside it.
func (m *model) shortDir() string {
	dir := m.homePath()
	if utf8.RuneCountInString(dir) > 40 {
		dir = ".../" + filepath.Base(filepath.Dir(dir)) + "/" + filepath.Base(dir)
	}
	if room := max(m.inner()-12, 1); lipgloss.Width(dir) > room {
		dir = ansi.Truncate(".../"+filepath.Base(m.dir), room, "…")
	}
	return dir
}

// mark is the route of a line by the dialect: "$" shell, "?" brain, "/"
// command, and for no line ">", or "…" while a turn runs, so that the
// screen does not read as idle. Each is one column wide, so the line does not
// move as the mark changes.
func (m *model) mark(line string) string {
	if strings.TrimSpace(line) == "" {
		if m.running {
			return runningMark
		}
		return ">"
	}
	if m.markIs == "" || line != m.marked {
		m.marked, m.markIs = line, "?"
		switch m.classify(line).Kind {
		case layer.Shell:
			m.markIs = "$"
		case layer.Command, layer.Unknown:
			m.markIs = "/"
		}
	}
	return m.markIs
}

// forgetMark has the mark worked out again, after what can change it for the
// same line: the folder, a program installed, the skills or the brains.
func (m *model) forgetMark() { m.markIs = "" }

func (m *model) setPrompt() {
	m.forgetMark()
	width := lipgloss.Width(m.prompt(""))
	pad := strings.Repeat(" ", width)
	m.ta.SetPromptFunc(width, func(i textarea.PromptInfo) string {
		if i.LineNumber == 0 {
			return m.prompt(m.ta.Value())
		}
		return pad
	})
	// The text area takes the prompt off its width only here.
	m.ta.SetWidth(m.inner())
}

// echo is what a line looks like in the scrollback once it is run.
func (m *model) echo(raw string) []string {
	return look.Echo(m.shortDir(), m.mark(raw), strings.TrimRight(raw, "\n "), m.cols, m.style)
}

func (m *model) Init() tea.Cmd {
	var replay tea.Cmd
	if len(m.replay) > 0 {
		replay = m.replayNext(linePause)
	}
	return tea.Batch(textarea.Blink, replay)
}

// println prints text that is not styled. It is made plain first: the colours
// of what a command or an error holds must not dress up or hide a line.
func (m *model) println(s string) tea.Cmd { return m.emit(act.Plain(s, false)) }

// block prints the lines of package look, which has styled them and made the
// text in them plain.
func (m *model) block(lines []string) tea.Cmd {
	if len(lines) == 0 {
		return nil
	}
	return m.emit(strings.Join(lines, "\n"))
}

func (m *model) notice(mark look.Mark, text string) tea.Cmd {
	return m.block(look.Notice(mark, text, m.cols, m.style))
}

// warned is the notice for the problems of loading the instructions and
// skills, or nil when there are none. It is told once, as one block.
func (m *model) warned(warns []string) tea.Cmd {
	if len(warns) == 0 {
		return nil
	}
	return m.notice(look.Warn, "omabrain: "+strings.Join(warns, "\nomabrain: "))
}

func (m *model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		// Before the width changes: the rows on screen are still the last frame
		// drawn, and the terminal has already reflowed them to the new width.
		kernel := kernelWidth(os.Stdout.Fd())
		window := windowWidth(msg.Width, kernel)
		msg.Width = widthNow(msg.Width, kernel)
		m.refit.noteSize(msg.Width, window, m.cols, m.sized)
		m.cols, m.rowsHigh = msg.Width, msg.Height
		// The view must fit the terminal: Bubble Tea drops the top rows of a taller
		// one without moving the cursor. Around the input are the working line, the
		// two borders and the status line, and one row is spare.
		if msg.Height > 0 {
			m.ta.MaxHeight = min(max(msg.Height-5, 1), 10)
			m.ta.SetHeight(m.ta.Height())
		}
		m.setPrompt()
		// The banner and the problems found at the start wait for the first
		// size, which the program sends at once: before it, the width is a guess.
		if m.sized {
			return m, settleSize(msg.Width, msg.Height)
		}
		m.sized = true
		return m, m.firstSize()
	case bannerMsg:
		if m.bannerDue {
			return m, m.greet()
		}
		return m, nil
	case childStartMsg:
		if m.childOfThisTurn(msg.turn) {
			m.startChild(msg.ev)
		}
		return m, nil
	case childMsg:
		if m.childOfThisTurn(msg.turn) {
			m.childEvent(msg.ev)
		}
		return m, nil
	case childStopMsg:
		if c := m.child(msg.id); c != nil {
			c.stopping = true
			if c.stop != nil {
				c.stop()
			}
		}
		return m, nil
	case actionMsg:
		m.action = msg.action
		return m, nil
	case toolMsg:
		if !msg.res.Ended() {
			m.action = msg.res.Action // the status line names it while it runs
			return m, nil
		}
		m.action = nil
		return m, m.block(look.Tool(msg.res, m.cols, m.style))
	case printedMsg:
		m.prints++
		return m, nil
	case sayMsg:
		if m.running {
			m.liveSay = msg.text
		}
		return m, nil
	case thinkMsg:
		if m.running && m.thinking {
			m.liveThink += msg.chunk
		}
		return m, nil
	case roundMsg:
		if m.rounds == 0 {
			m.turnRounds = nil
		}
		m.turnRounds = append(m.turnRounds, msg.round)
		m.rounds++
		m.spent += msg.round.CostUSD
		m.turnOut += msg.round.TokensOut
		m.action = nil
		if msg.round.ContextIn > 0 {
			m.ctxIn, m.ctxWindow = msg.round.ContextIn, cmp.Or(msg.round.Window, m.brain.Window, brain.DefaultWindow)
		}
		if msg.round.Model != "" {
			m.curMod = msg.round.Model
		}
		// The round replaces what streamed; the thinking stays above it, dim.
		think := m.liveThink
		m.liveSay, m.liveThink = "", ""
		var lead tea.Cmd
		if m.thinking {
			lead = m.block(look.Thinking(think, m.cols, m.style))
		}
		round := m.block(look.Round(msg.round, m.cols, m.style))
		if lead == nil {
			return m, round
		}
		return m, m.seq(lead, round)
	case pickMsg:
		m.brain, m.curMod = msg.pick, ""
		return m, nil
	case noticeMsg:
		return m, m.notice(look.Warn, msg.text)
	case infoMsg:
		return m, m.notice(look.Note, msg.text)
	case refreshMsg:
		m.forgetMark()
		return m, m.commandBlock("brains", "brains refreshed")
	case turnDoneMsg:
		return m, m.turnDone(msg)
	case queuedTurnMsg:
		return m, m.runQueued(msg.prompt)
	case steeredMsg:
		m.queue = slices.DeleteFunc(m.queue, func(q queuedPrompt) bool { return slices.Contains(msg.ids, q.id) })
		return m, m.notice(look.Note, "sent to the agent with its last step's results")
	case submitMsg:
		m.submitting = false
		if msg.queued {
			m.ta.Reset()
			m.offer = ""
			return m, tea.Batch(m.remember(msg.raw), m.notice(look.Note, "queued: the agent gets it after its next step, or after the turn"))
		}
		return m, m.run(msg.raw, msg.offered)
	case shellDoneMsg:
		return m, m.finishShell(msg)
	case pagerDoneMsg:
		return m, m.finishPager(msg)
	case tickMsg:
		if m.running && msg.turn == m.turnNo {
			return m, m.tick(msg.turn)
		}
		return m, nil
	case replayMsg:
		return m, m.replayStep()
	case tea.KeyPressMsg:
		m.stopReplay()
		// The offer lasts only until the person does something else.
		if msg.String() != "enter" {
			m.offer = ""
		}
		if m.resuming != nil {
			return m, m.resumeKey(msg)
		}
		if m.picking != nil {
			return m, m.pickerKey(msg)
		}
		if m.searching {
			return m, m.searchKey(msg)
		}
		if cmd, handled := m.menuKey(msg); handled {
			return m, cmd
		}
		if m.childView != nil && len(m.children) > 0 { // the subagents' views take their keys first
			if c := m.childOpen(); c != nil {
				if cmd, handled := m.childKey(c, msg); handled {
					return m, cmd
				}
			} else if cmd, handled := m.childListKey(msg); handled {
				return m, cmd
			}
		}
		if cmd, handled := m.key(msg); handled {
			return m, cmd
		}
	case tea.PasteMsg:
		m.stopReplay()
		m.offer = ""
		if m.ignoresPaste() {
			return m, nil
		}
		if msg.Content == "" { // a terminal with only a picture to paste may send no text
			return m, m.pasteImage(false)
		}
	case clipMsg:
		return m, m.pasted(msg)
	case tea.MouseClickMsg:
		// The click's row is on the screen. The cursor report says where the
		// view sits, and the click is matched against the rows that were drawn.
		if len(m.children) > 0 {
			m.wantClick = &clickMsg{x: msg.X, y: msg.Y, button: msg.Button}
			return m, func() tea.Msg { return tea.RequestCursorPosition() }
		}
		return m, nil
	case tea.MouseWheelMsg:
		if c := m.childOpen(); c != nil {
			switch msg.Button {
			case tea.MouseWheelUp:
				m.childScroll(c, 3)
			case tea.MouseWheelDown:
				m.childScroll(c, -3)
			}
		}
		return m, nil
	case sizeEchoMsg:
		return m, nil
	case tea.CursorPositionMsg:
		if m.wantClick == nil {
			return m, nil
		}
		click := *m.wantClick
		m.wantClick = nil
		click.y = viewRow(click.y, msg.Y, m.anchorY)
		return m, m.click(click)
	case clickMsg:
		return m, m.click(msg)
	}
	return m, m.edit(msg)
}

// edit gives msg to the line editor.
func (m *model) edit(msg tea.Msg) tea.Cmd {
	var cmd tea.Cmd
	m.ta, cmd = m.ta.Update(msg)
	if v := m.ta.Value(); v != m.menuSeen {
		m.menuSeen, m.menuCur, m.menuTop = v, 0, 0
	}
	return cmd
}

// ignoresPaste reports whether the screen is somewhere a paste has no place.
func (m *model) ignoresPaste() bool {
	return m.searching || m.picking != nil || m.resuming != nil
}

// A running turn is marked by a spinner at the start of the status line, one
// frame each spinStep, and by runningMark on the empty prompt. Both are part of
// the view alone.
const (
	runningMark = "…"
	spinFrames  = "⠋⠙⠹⠸⠼⠴⠦⠧⠇⠏"
	spinStep    = 200 * time.Millisecond
)

// sizeEchoMsg is the follow-up read after a resize when the terminal is still
// the size just handled. A size that moved on arrives as a WindowSizeMsg.
type sizeEchoMsg struct{}

// settleSize reads the terminal again after a resize. The signal for a drag
// can be handled before the kernel's size has caught up, and with no further
// signal the box stays at the width it was last told (docs/decisions.md).
func settleSize(width, height int) tea.Cmd {
	return tea.Tick(20*time.Millisecond, func(time.Time) tea.Msg {
		w, h, err := xterm.GetSize(os.Stdout.Fd())
		if err != nil || w <= 0 || (widthNow(w, w) == width && h == height) {
			return sizeEchoMsg{}
		}
		return tea.WindowSizeMsg{Width: w, Height: h}
	})
}

func tick(turn int) tea.Cmd {
	return tea.Tick(spinStep, func(time.Time) tea.Msg { return tickMsg{turn} })
}

// after sends msg once d has passed.
func after(d time.Duration, msg tea.Msg) tea.Cmd {
	return tea.Tick(d, func(time.Time) tea.Msg { return msg })
}

// key handles the keys omabrain owns; the rest go to the line editor.
func (m *model) key(msg tea.KeyPressMsg) (tea.Cmd, bool) {
	switch msg.String() {
	case "esc":
		if m.running {
			m.stopKey = "esc"
			m.cancel()
			return nil, true
		}
	case "ctrl+c":
		if m.running {
			m.stopKey = "ctrl+c"
			m.cancel() // the turn ends with turnDoneMsg; typed text stays
		} else {
			m.ta.Reset()
		}
		return nil, true
	case "ctrl+d":
		if m.ta.Value() != "" {
			return nil, false
		}
		return tea.Sequence(m.own([]string{"exit"}), m.quit()), true
	case "ctrl+o":
		return m.page(), true
	case "ctrl+r":
		m.searching, m.query, m.match, m.matchAt = true, "", "", m.hist.Len()
		return nil, true
	case "enter":
		return m.submit(), true
	case "ctrl+v":
		return m.pasteImage(true), true
	case "up":
		if m.ta.Line() == 0 && m.ta.LineInfo().RowOffset == 0 {
			if line, ok := m.hist.Prev(m.ta.Value()); ok {
				m.ta.SetValue(line)
				m.menuShut = line
				m.ta.MoveToEnd()
			}
			return nil, true
		}
	case "down":
		if m.ta.Line() == m.ta.LineCount()-1 {
			if line, ok := m.hist.Next(); ok {
				m.ta.SetValue(line)
				m.menuShut = line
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
			m.menuShut = m.match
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
		return m.notice(look.Warn, "omabrain: the history file cannot be written: "+err.Error())
	}
	return nil
}

// classify is the dialect on a line, from omabrain's folder.
func (m *model) classify(line string) layer.Decision {
	return layer.Classify(line, dirLookup{m.cfg.Lookup, m.dir, m.cfg.Home})
}

// queueable reports whether line starts a brain turn rather than running a
// terminal command. Slash pins and skills are requests after parseSlash.
func (m *model) queueable(line string) bool {
	d := m.classify(line)
	if d.Kind == layer.Brain {
		return true
	}
	if d.Kind != layer.Command {
		return false
	}
	sl := parseSlash(line, dirLookup{m.cfg.Lookup, m.dir, m.cfg.Home}, m.cfg.Brains.SlashNames(), m.cfg.Prompt.Skill)
	return sl.Problem == "" && sl.Command == ""
}

// dirLookup looks a program given by its path up from omabrain's folder and
// home: cd is omabrain's own, so the process's folder does not follow it.
type dirLookup struct {
	layer.Lookup
	dir, home string
}

func (l dirLookup) IsProgram(word string) bool {
	if rest, ok := strings.CutPrefix(word, "~/"); ok {
		word = filepath.Join(l.home, rest)
	} else if strings.Contains(word, "/") && !filepath.IsAbs(word) {
		word = filepath.Join(l.dir, word)
	}
	return l.Lookup.IsProgram(word)
}

// waits reports whether a line must wait for the turn that runs.
func waits(d layer.Decision) bool {
	return d.Kind == layer.Brain || d.Kind == layer.Command &&
		(d.Name == "clear" || d.Name == "resume" || d.Name == "model" ||
			d.Name == "brains" && d.Text == "refresh" ||
			d.Name == "effort" && d.Text != "" || !slices.Contains(CommandNames, d.Name))
}

// quit ends the terminal as Ctrl+D does: a running request is cancelled, and
// Run waits for it (stopTurn) so that its transcript is whole.
func (m *model) quit() tea.Cmd {
	if m.running {
		m.cancel()
	}
	m.quitting = true
	return tea.Quit
}

// click is what a click on the drawn view does. The subagent list opens a
// child; a child's view goes back from its header, and its menu runs the row
// that was clicked. A left click on the prompt leaves the child's view.
func (m *model) click(msg clickMsg) tea.Cmd {
	if len(m.children) == 0 || len(m.hits) == 0 {
		return nil
	}
	row := msg.y - m.clickTop
	if row < 0 || row >= len(m.hits) {
		if m.childOpen() != nil && leftButton(msg.button) {
			m.childView.menu = false
			m.childView.open = 0
		}
		return nil
	}
	if msg.button == tea.MouseRight {
		if m.childOpen() != nil {
			m.childView.menu = true
		}
		return nil
	}
	if !leftButton(msg.button) {
		return nil
	}
	switch m.hits[row].kind {
	case hitOpen:
		m.openChild(m.hits[row].id)
	case hitBack:
		m.childView.menu = false
		m.childView.open = 0
	case hitMenu:
		m.childView.menu = !m.childView.menu
	case hitItem:
		return m.runMenuItem(m.childOpen(), m.hits[row].id)
	}
	return nil
}

// submit takes the line in the prompt. Its echo goes to the scrollback first,
// and only then does the line change anything on screen (run, by submitMsg):
// the renderer leaves a stale row behind when the view changes height in the
// same moment as a printed line.
func (m *model) submit() tea.Cmd {
	raw := m.ta.Value()
	offered := raw == "" && m.offer != ""
	if offered {
		raw = "? " + m.offer
	}
	d := m.classify(raw)
	switch {
	case m.submitting:
		return nil
	case strings.TrimSpace(raw) == "" || (d.Kind != layer.Command && d.Text == ""): // an Unknown has its line as Text
		m.ta.Reset()
		return nil
	case m.running && waits(d) && !m.queueable(raw):
		return m.notice(look.Warn, "busy: a request is running; Esc or Ctrl+C cancels it. Your line stays in the prompt.")
	}
	queued := m.running && m.queueable(raw)
	if queued {
		m.qid++
		m.queue = append(m.queue, queuedPrompt{id: m.qid, raw: raw, offered: offered})
		// A plain request also goes to the running turn, which takes it after
		// its next round; the queue runs it after the turn if it did not. One
		// that names a picture waits: the running brain may not see it.
		if d.Kind == layer.Brain && m.steer != nil && blend.NamedImage(d.Text, m.dir, m.cfg.Home) == "" {
			m.steer.put(m.qid, d.Text)
		}
	}
	m.submitting = true
	var banner tea.Cmd
	if m.bannerDue { // it comes before the first line
		banner = m.greet()
	}
	return m.seq(banner, m.block(m.echo(raw)), func() tea.Msg { return submitMsg{raw, offered, queued} })
}

// run runs a line that was echoed.
func (m *model) run(raw string, offered bool) tea.Cmd {
	return m.runLine(raw, offered, true)
}

func (m *model) runQueued(q queuedPrompt) tea.Cmd {
	return m.runLine(q.raw, q.offered, false)
}

func (m *model) runLine(raw string, offered, saveHistory bool) tea.Cmd {
	m.ta.Reset()
	m.offer = ""
	remember := m.remember
	if !saveHistory {
		remember = func(string) tea.Cmd { return nil }
	}
	if strings.TrimSpace(raw) == "exit" { // a shell user's way out; "exit 3" and "exit;" stay shell lines
		return tea.Batch(remember(raw), m.quit())
	}
	d := m.classify(raw)
	switch d.Kind {
	case layer.Unknown:
		return tea.Batch(remember(raw), m.notice(look.Warn, unknownCommand(d.Name)))
	case layer.Brain:
		return tea.Batch(remember(raw), m.startTurn(Slash{Request: d.Text}, offered))
	case layer.Shell:
		forced := strings.HasPrefix(strings.TrimSpace(raw), "!")
		return tea.Batch(remember(raw), m.runShell(d.Text, forced))
	}
	sl := parseSlash(raw, dirLookup{m.cfg.Lookup, m.dir, m.cfg.Home}, m.cfg.Brains.SlashNames(), m.cfg.Prompt.Skill)
	switch {
	case sl.Problem != "":
		return tea.Batch(remember(raw), m.notice(look.Warn, sl.Problem))
	case sl.Command == "":
		return tea.Batch(remember(raw), m.startTurn(sl, false))
	case sl.Command == "exit" || sl.Command == "quit":
		return tea.Batch(remember(raw), m.quit())
	case sl.Command == "resume":
		return tea.Batch(remember(raw), m.openResume())
	case sl.Command == "model":
		return tea.Batch(remember(raw), m.modelLine(sl.Arg))
	case sl.Command == "agents" && m.openAgents():
		return remember(raw)
	case sl.Command == "effort" && sl.Arg != "":
		return tea.Batch(remember(raw), m.effortLine(sl.Arg))
	case sl.Command == "brains" && sl.Arg == "refresh":
		m.resetBrainSession()
		return tea.Batch(remember(raw), m.own([]string{"refreshing brains..."}), func() tea.Msg {
			m.cfg.Brains.Refresh()
			return refreshMsg{}
		})
	}
	return tea.Batch(remember(raw), m.commandBlock(sl.Command, ""))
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
	if p.set != nil && slices.Contains(p.set.SlashNames(), name) {
		return true
	}
	if p.skills != nil {
		_, ok := p.skills.Skill(name)
		return ok
	}
	return false
}

// startTurn runs a request in a goroutine, with the pin, the skill and the
// effort of sl when they are set. An offered request is a shell line, so it is
// sent without secrets. The router picks the brain;
// each finished round comes back as a roundMsg, each brain it moves to as a
// pickMsg, and the end as a turnDoneMsg.
//
// The system text is the one built for the folder (layer.Composer): the same
// text as the turn before unless the folder or a file it came from changed, so
// a live process is not restarted.
func (m *model) startTurn(sl Slash, offered bool) tea.Cmd {
	request, skill := sl.Request, sl.Skill
	oneShot := sl.Pin != "" && m.cfg.Brains.IsBrain(sl.Pin)
	if oneShot {
		m.resetBrainSession()
	}
	m.turnOneShot = oneShot
	ctx, cancel := context.WithCancel(m.cfg.Ctx)
	m.running, m.cancel, m.started = true, cancel, m.cfg.Now()
	m.rounds, m.spent, m.curMod, m.brain = 0, 0, "", act.Pick{}
	m.children, m.childView = map[int]*child{}, nil
	m.action, m.turnOut, m.stopKey = nil, 0, ""
	m.liveSay, m.liveThink = "", ""
	// A pin of the request replaces the session's pin whole: its model is the
	// --model of the session, not the one that /model asked of another brain.
	// A request that names a brain replaces the session's pin for itself. One
	// that names a role sets the role and keeps the session's brain pin and
	// model; a role the session pinned is replaced, so it is not kept.
	sel, model := m.choice, cmp.Or(m.choice.Model, m.cfg.Model)
	role := ""
	switch {
	case sl.Pin == "":
	case m.cfg.Brains.IsBrain(sl.Pin):
		sel, model = blend.Selection{Pin: sl.Pin}, m.cfg.Model
	case m.cfg.Brains.IsSelector(sl.Pin): // /small text: the router picks among the arms of that class
		sel, model = blend.Selection{}, sl.Pin
	default:
		role = sl.Pin
		if !m.cfg.Brains.IsBrain(sel.Pin) {
			sel = blend.Selection{}
		}
	}
	pin := sel.Pin
	label := sel.Label()
	if role != "" {
		label = role
		if sel.Pin != "" {
			label += " " + sel.Label()
		}
	}
	m.pin, m.turnEffort = label, cmp.Or(sl.Effort, m.cfg.Effort)
	m.turnNo++
	send, dir, set, turnNo := m.send, m.dir, m.cfg.Brains, m.turnNo
	sessionID, sessionBrain := m.sessionID, m.sessionBrain
	keepSession := !m.turnOneShot
	sessionContextIn, sessionWindow := m.ctxIn, m.ctxWindow
	opts := blend.TurnOpts{Pin: pin, Role: role, Model: model, Effort: cmp.Or(sl.Effort, m.cfg.Effort), NoFallback: m.cfg.NoFallback, Dir: dir, Watch: m.watch}
	task, prompt := &m.task, m.cfg.Prompt
	showThinking := m.thinking // taken now: a toggle during the turn is for the next one
	runTail := &runTail{}
	m.runTail = runTail
	steer := &steerBox{}
	m.steer = steer
	// Taken here, not in the goroutine: a line that runs during the turn goes
	// to the next one.
	m.taken = m.task.Shell.Take()
	shell := m.taken
	ended := make(chan struct{})
	m.ended = ended
	return tea.Batch(m.tick(m.turnNo), func() tea.Msg {
		defer close(ended)
		sys, warns := prompt.For(dir)
		opts.Agents = sys.Agents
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
		// Read after NewTurn, which waits for discovery and so for its keys.
		secrets := m.secrets()
		if offered {
			request = act.Redact(request, secrets)
		}
		rec := set.BeginRecord(ctx, transcript.Header{Request: request, Dir: dir, System: sys.Text}, func(s string) { send(noticeMsg{s}) }, nil)
		env := environ.Gather(m.cfg.Machine(ctx, dir)).Block()
		loop := &act.Loop{Chooser: chooser, Tools: act.FS{Root: dir, OnRunOutput: runTail.append}, Dir: dir, Env: env, Task: task, System: sys.Text, NativeSystem: sys.With(act.NativeBase), Skill: run, Shell: shell.Redact(secrets),
			SessionID: sessionID, KeepSession: keepSession, SessionBrain: sessionBrain, SessionContextIn: sessionContextIn, SessionWindow: sessionWindow,
			OnCall: rec.OnCall,
			Steer: func() []string {
				taken := steer.take()
				if len(taken) == 0 {
					return nil
				}
				ids, lines := make([]int, len(taken)), make([]string, len(taken))
				for i, t := range taken {
					ids[i], lines[i] = t.id, act.Redact(t.text, secrets)
				}
				send(steeredMsg{ids})
				return lines
			},
			OnRound: func(r act.Round) { send(roundMsg{r}) },
			OnPick:  func(p act.Pick) { send(pickMsg{p}) },
			OnChild: func(e act.ChildEvent) {
				if e.Kind == act.ChildStart {
					send(childStartMsg{e, turnNo})
					return
				}
				send(childMsg{e, turnNo})
			},
			OnAction: func(a act.Action) {
				runTail.reset()
				send(actionMsg{a})
			},
			OnTool: func(r act.Result) {
				if !r.Ended() {
					runTail.reset()
				}
				send(toolMsg{r})
			},
			OnSay:        func(s string) { send(sayMsg{s}) },
			ShowThinking: showThinking,
			OnNotice:     func(s string) { send(noticeMsg{s}) }}
		if showThinking {
			loop.OnThinking = func(s string) { send(thinkMsg{s}) }
		}
		chooser.Attach(rec, loop)
		turn, err := loop.Run(ctx, request)
		path, git := rec.End(ctx, turn, err)
		return turnDoneMsg{turn, err, path, git}
	})
}

// finishTurn takes the turn's end into the session, and returns the notice of
// how it ended when that was not by itself.
func (m *model) finishTurn(d turnDoneMsg) []string {
	m.keepChildren()
	m.forgetMark()
	m.cancel()
	m.running = false
	m.liveSay, m.liveThink = "", ""
	m.turns++
	m.tokIn += d.turn.TokensIn
	m.tokOut += d.turn.TokensOut
	m.cost += d.turn.CostUSD
	m.spend.add(d.turn.Rounds)
	switch {
	case d.err != nil || m.turnOneShot:
		m.cfg.Brains.Release(m.sessionID)
		m.sessionBrain = ""
		m.ctxIn, m.ctxWindow = 0, 0
	case d.turn.Brain != "" && m.cfg.Brains.Holds(d.turn.Brain, m.sessionID):
		if m.sessionBrain != "" && m.sessionBrain != d.turn.Brain {
			m.cfg.Brains.ReleaseBrain(m.sessionBrain, m.sessionID)
		}
		m.sessionBrain = d.turn.Brain
		if m.choice == (blend.Selection{}) || m.autoPin {
			m.choice = blend.Selection{Pin: d.turn.Brain, Model: d.turn.ModelPick}
			m.autoPin = true
		}
	default:
		m.cfg.Brains.Release(m.sessionID)
		m.sessionBrain = ""
		m.ctxIn, m.ctxWindow = 0, 0
	}
	m.turnOneShot = false
	// A turn with no finished round showed the brain nothing that lasts: its
	// shell lines go to the next one.
	if len(d.turn.Rounds) == 0 {
		m.task.Shell.PutBack(m.taken)
	}
	m.taken = act.ShellLog{}
	notice := func(mark look.Mark, text string) []string { return look.Notice(mark, text, m.cols, m.style) }
	switch {
	case errors.Is(d.err, context.Canceled):
		text := "stopped (" + cmp.Or(m.stopKey, "ctrl+c") + ")"
		if n := len(d.turn.Rounds); n > 0 {
			text += fmt.Sprintf(" after round %d", n)
		}
		return notice(look.Stopped, text)
	case d.err != nil:
		return notice(look.Fail, "omabrain: "+d.err.Error())
	case d.turn.Stop == act.StopRounds:
		return notice(look.Warn, fmt.Sprintf("omabrain: stopped at the limit of %d rounds", act.MaxRounds))
	}
	return nil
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
	if target != m.dir {
		m.resetBrainSession()
	}
	m.old, m.dir = m.dir, target
	m.setPrompt()
	return nil
}

// costLine is the session's total, the first line of /cost.
func (m *model) costLine() string {
	requests := "requests"
	if m.turns == 1 {
		requests = "request"
	}
	return fmt.Sprintf("this session: %d %s, %d tokens in, %d tokens out, $%.4f", m.turns, requests, m.tokIn, m.tokOut, m.cost)
}

// command runs a command of omabrain and returns its output.
func (m *model) command(name string) string {
	switch name {
	case "clear":
		m.resetBrainSession()
		m.task.Reset()
		m.watch.Reset()
		m.taskID, m.taskDir = "", "" // the next save starts a file of its own
		return "new task record: earlier requests are forgotten"
	case "resume":
		return m.resumeListing()
	case "cost":
		return strings.Join(append([]string{m.costLine()}, look.Costs(m.spend.rows(), m.cols, look.Plain)...), "\n")
	case "usage":
		return m.cfg.Brains.Usage()
	case "brains":
		return m.report()
	case "context":
		p, _ := m.cfg.Prompt.For(m.dir)
		return p.Context()
	case "transcript":
		return m.transcriptText()
	case "effort":
		return m.effortText()
	case "model":
		return m.modelListing()
	case "agents":
		return noAgents // the terminal's own /agents opens the list when there is one (openAgents)
	case "thinking":
		m.thinking = !m.thinking
		if m.thinking {
			return "thinking is shown from the next request, dim, while the brain thinks and above its round (/thinking again hides it)"
		}
		return "thinking is hidden"
	default:
		return m.help()
	}
}

// own prints lines of omabrain's own, behind the side of the frame.
func (m *model) own(lines []string) tea.Cmd { return m.block(look.Side(lines, m.style)) }

// commandBlock prints the output of a command of omabrain, after the line
// first when there is one, in lines that fit beside the side of the frame: the
// text is broken at spaces and hangs, the table of /brains is cut, and its
// hints are dim.
func (m *model) commandBlock(name, first string) tea.Cmd {
	cols := max(m.cols-2, 1)
	var lines []string
	if first != "" {
		lines = look.Text(first, cols, false, m.style)
	}
	if name == "transcript" && m.lastTranscript != "" {
		// A path is one piece, to copy: the terminal wraps it. It is a link to the file.
		return m.own([]string{look.File(m.lastTranscript, m.style)})
	}
	if name == "cost" {
		lines = append(lines, look.Text(m.costLine(), cols, false, m.style)...)
		return m.own(append(lines, look.Costs(m.spend.rows(), cols, m.style)...))
	}
	if name == "usage" {
		parts := m.cfg.Brains.UsageParts()
		out := append(lines, look.Text(parts.Header, cols, false, m.style)...)
		if parts.Table != "" {
			out = append(out, look.Table(parts.Table, cols)...)
		}
		if len(parts.Notes) > 0 {
			out = append(out, look.Text(strings.Join(parts.Notes, "\n"), cols, true, m.style)...)
		}
		return m.own(out)
	}
	if name != "brains" {
		return m.own(append(lines, look.Text(m.command(name), cols, false, m.style)...))
	}
	parts := m.reportParts()
	if parts.Table != "" {
		lines = append(lines, look.Table(parts.Table, cols)...)
	}
	if parts.Arms != "" {
		lines = append(lines, "")
		lines = append(lines, look.Table(parts.Arms, cols)...)
	}
	if len(parts.Hints) > 0 {
		lines = append(lines, look.Text(strings.Join(parts.Hints, "\n"), cols, true, m.style)...)
	}
	return m.own(append(lines, look.Text(strings.Join(parts.Notes, "\n"), cols, false, m.style)...))
}

// report is the list of brains, with a note for each name that a command of
// omabrain hides: `/NAME` cannot pin it.
func (m *model) report() string { return m.reportParts().String() }

func (m *model) reportParts() blend.ReportParts {
	parts := m.cfg.Brains.Parts()
	for _, n := range m.cfg.Brains.Names() {
		if slices.Contains(CommandNames, n) {
			parts.Notes = append(parts.Notes, "/"+n+" is a command of omabrain, so it cannot pin the brain or role "+n)
		}
	}
	return parts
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
		return slices.Contains(CommandNames, n) || slices.Contains(m.cfg.Brains.SlashNames(), n)
	}
	out += "\nSkills (/NAME request runs one):"
	for _, sk := range p.Catalog.Skills {
		out += " " + sk.Name
		if taken(sk.Name) {
			out += "(hidden: a command, role or brain has that name)"
		}
	}
	return out
}

const helpText = `A line is run as a shell command when its first word is a program or a shell builtin, and goes to the brain otherwise.
  ? text           always ask the brain
  ! text           always run in the shell
  /clear           forget the task so far
  /resume          pick a saved task of this folder to go on with (up/down, enter, esc)
  /cost            this session's spending
  /usage           what each brain did, from the outcome log
  /brains          the brains and their state
  /brains refresh  find the brains again
  /help            this text
  /context         the instruction files read, the skills and the size of the system text
  /transcript      the file that holds every call of the last request
  /exit            leave omabrain (also /quit, or exit alone on a line)
  /NAME request    run one request on the role or brain NAME (see /brains)
  /effort LEVEL    set the effort of the session (/effort default undoes it); /effort alone shows the current one
  /effort LEVEL request   run one request at that effort
  /model           pick the brain and model for the session, or auto (up/down, enter, esc)
  /thinking        show or hide the brain's thinking, dim, while it comes (a brain that sends none shows none)
  /agents          open the list of the subagents of the last request that ran any (Esc leaves)
  /model NAME      pin the session to a brain, a role or a model a brain lists; /model auto clears it
As you type, the prompt shows where the line will go: $ shell, ? brain, / command.
A shell line that fails is offered as "? line": Enter asks the brain, any other key drops it.
Enter runs the line. Alt+Enter adds a line. Up and Down walk the history, Ctrl+R searches it.
Ctrl+V pastes. With a picture on the clipboard it saves it to a file and puts the path in the line, and a brain that can see takes the request.
Esc or Ctrl+C cancels a request. Ctrl+C on an idle prompt clears the line. Ctrl+D on an empty line exits, as /exit does.
While subagents run, a list under the working line opens the first. Click a row to open another. Esc goes back to the list, then to the prompt, and only then stops the turn. Right-click a subagent to stop it (Ctrl+S), open its transcript (Ctrl+O), or go back.
After the request ends, /agents opens the same list again. Ctrl+O shows the last request whole (every output and diff, unfolded) in $PAGER, less -R when it is unset. While a subagent is open, Ctrl+O shows that subagent's rounds.
The shell lines since your last request, with their output, go to the brain with the next one.`

// Run runs the terminal until the person exits it.
func Run(cfg Config) error {
	if !xterm.IsTerminal(os.Stdin.Fd()) {
		return errors.New("the terminal needs a terminal on its input; use -p for one request")
	}
	var noScript error
	if cfg.Script == "" {
		cfg.Script, noScript = exec.LookPath("script")
	}
	m := newModel(cfg)
	m.style = look.For(xterm.IsTerminal(os.Stdout.Fd()), os.Getenv("NO_COLOR"))
	if noScript != nil {
		m.startup = append(m.startup, "script (util-linux) is not installed, so the output of shell lines is not kept for the brain")
	}
	m.refit = &refit{}
	p := tea.NewProgram(m, tea.WithOutput(termOutput{file: os.Stdout, refit: m.refit}))
	m.send = p.Send
	// The checks of the brains' tools run in the background, from the start.
	cfg.Brains.Notes(func(s string) { p.Send(infoMsg{s}) }, func(s string) { p.Send(noticeMsg{s}) })
	cfg.Brains.Warmup()
	defer func() {
		cfg.Brains.Release(m.sessionID)
		cfg.Brains.Close()
	}()
	_, err := p.Run()
	m.stopTurn(turnEndWait)
	return err
}

// turnEndWait bounds the wait for a cancelled turn when the terminal exits.
const turnEndWait = 5 * time.Second

// stopTurn cancels the turn that still runs and waits for it to end, at most
// limit: it writes its transcript and outcome lines as it ends, and after Run
// the caller may take the folders and the environment away (--demo).
func (m *model) stopTurn(limit time.Duration) {
	if !m.running {
		return
	}
	m.cancel()
	select {
	case <-m.ended:
	case <-time.After(limit):
	}
}
