// Command omabrain is a native terminal that blends many AI models into one
// coding agent. Without -p it starts the interactive terminal (docs/terminal.md);
// with -p it runs one request and exits (omabrain -p "request").
package main

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"slices"
	"strings"
	"syscall"

	"github.com/bmaltais/omabrain/internal/act"
	"github.com/bmaltais/omabrain/internal/blend"
	"github.com/bmaltais/omabrain/internal/environ"
	"github.com/bmaltais/omabrain/internal/layer"
	"github.com/bmaltais/omabrain/internal/modelfact"
	"github.com/bmaltais/omabrain/internal/term"
	"github.com/bmaltais/omabrain/internal/transcript"
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	dir, err := os.Getwd()
	if err != nil {
		fmt.Fprintln(os.Stderr, "omabrain:", err)
		os.Exit(1)
	}
	home, _ := os.UserHomeDir()
	d := deps{
		options: blend.DefaultOptions(os.Getenv, home),
		home:    home,
		Getenv:  os.Getenv,
		temps:   []string{"/tmp", "/var/tmp", os.TempDir()},
		terminal: func(cfg term.Config) error {
			// Ctrl+C belongs to the terminal's own keys (and, while a child
			// program runs, to that child), so the signals do not cancel turns.
			cfg.Ctx = context.WithoutCancel(ctx)
			return term.Run(cfg)
		},
	}
	os.Exit(run(ctx, os.Args[1:], os.Stdout, os.Stderr, dir, d))
}

// deps is what run needs from the machine, so a test can pass fakes.
type deps struct {
	options  blend.Options // where the brains come from and the log goes
	home     string
	Getenv   func(string) string // reads the environment; nil reads none (no vault)
	temps    []string            // the folders a retro takes for temporary ones
	terminal func(term.Config) error
}

// run is main without the process: it takes its streams, its folder and its
// dependencies, so a test can pass fakes. It returns the exit code.
func run(ctx context.Context, args []string, stdout, stderr io.Writer, dir string, d deps) int {
	if len(args) > 0 && args[0] == "replay" { // a report over the outcome log (docs/routing.md, "Replay")
		return runReplay(args[1:], stdout, stderr, d)
	}
	if len(args) > 0 && args[0] == "retro" { // proposals from the transcripts (docs/retro.md)
		return runRetro(ctx, args[1:], stdout, stderr, d)
	}
	fs := flag.NewFlagSet("omabrain", flag.ContinueOnError)
	fs.SetOutput(stderr)
	prompt := fs.String("p", "", "run one `request` or /command without the terminal, then exit")
	format := fs.String("output-format", "text", "`text` or json")
	model := fs.String("model", "", "the model to ask, such as haiku; a brain that lists it gets it")
	effort := fs.String("effort", "", "the effort to ask: none, minimal, low, medium, high, xhigh or max")
	pin := fs.String("brain", "", "pin the turn to a brain or a role `NAME` (-p only; the terminal's /NAME)")
	noFallback := fs.Bool("no-fallback", false, "a brain that fails, or a pinned brain that cannot take the turn, fails the turn: no other brain answers")
	style := fs.String("style", "standard", "the system text: `standard`, or worker (shorter, with an example for each action, and only the project's own instructions; for a small local brain)")
	skill := fs.String("skill", "", "run the -p request with the skill `NAME` (the terminal's /NAME)")
	showVersion := fs.Bool("version", false, "print the version and commit of this build, then exit")
	showContext := fs.Bool("context", false, "print the instruction files read, the skills and the size of the system text, then exit (the terminal's /context)")
	root := fs.String("root", "", "confine the -p turn to the folder `DIR`: edit and write refuse paths outside it, run cannot write outside it, and DIR is the working folder")
	var allowRead stringList
	fs.Var(&allowRead, "allow-read", "with --root, also let read and search touch `PATH` (repeatable)")
	demoMode := fs.Bool("demo", false, "show the terminal on a scripted turn: no real model, nothing written outside a scratch home")
	demoSpeed := fs.Float64("demo-speed", 1, "how fast --demo plays, in `times` a person's speed; 0 means no waits")
	cont := fs.Bool("continue", false, "go on with the newest saved task of this folder (in the terminal, /resume picks another)")
	fs.BoolVar(cont, "c", false, "short for --continue")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if *showVersion {
		version, commit := buildVersion()
		fmt.Fprintln(stdout, strings.TrimSpace("omabrain "+version+" "+commit))
		return 0
	}
	// A word after the flags is taken by no flag: `-p --model X "req"` gives -p
	// the request "--model" and leaves X and "req" here, so the turn would run
	// the wrong request.
	if fs.NArg() > 0 && !*demoMode {
		fmt.Fprintf(stderr, "omabrain: unexpected argument %q: -p takes the request as its value, so put -p last or quote the request\n", fs.Arg(0))
		return 2
	}
	if *demoMode {
		// The demo has its own brains, folder and home, so no other flag means
		// anything with it.
		other := fs.NArg() > 0
		fs.Visit(func(f *flag.Flag) { other = other || f.Name != "demo" && f.Name != "demo-speed" })
		if other || !(*demoSpeed >= 0) {
			fmt.Fprintln(stderr, "omabrain: --demo takes only --demo-speed, of 0 or more")
			return 2
		}
		return runDemo(stderr, *demoSpeed, d)
	}
	// A bad level would fail every brain, and be logged against each.
	if *effort != "" && !slices.Contains(modelfact.Efforts, *effort) {
		fmt.Fprintf(stderr, "omabrain: unknown effort %q (want one of %s)\n", *effort, strings.Join(modelfact.Efforts, ", "))
		return 2
	}
	if *skill != "" && *prompt == "" {
		fmt.Fprintln(stderr, "omabrain: --skill needs -p")
		return 2
	}
	if *style != "standard" && *style != "worker" {
		fmt.Fprintf(stderr, "omabrain: unknown style %q (want standard or worker)\n", *style)
		return 2
	}
	var confine *act.Confine
	switch {
	case *root == "" && len(allowRead) > 0:
		fmt.Fprintln(stderr, "omabrain: --allow-read needs --root")
		return 2
	case *root != "" && *prompt == "":
		fmt.Fprintln(stderr, "omabrain: --root needs -p")
		return 2
	case *root != "":
		var err error
		if confine, err = act.NewConfine(*root, allowRead); err != nil {
			fmt.Fprintln(stderr, "omabrain:", err)
			return 2
		}
		defer confine.Close()
		dir = confine.Root // the working folder is the root
		fmt.Fprintln(stderr, "omabrain: confined to", dir+"; "+confineNote(confine))
	}
	env := layer.Env{Home: d.home, Getenv: d.Getenv}
	if confine != nil { // the worker's files may not import what it cannot read
		env.Root, env.AllowRead = confine.Root, confine.AllowRead
	}
	composer := layer.NewComposer(env, act.System)
	if *style == "worker" { // no global instructions or user skills: the worker's text stays short
		env.Home, env.Getenv = "", nil
		composer = layer.NewComposer(env, act.WorkerSystem)
	}
	if *showContext {
		p, _ := composer.For(dir)
		fmt.Fprintln(stdout, p.Context())
		return 0
	}
	if *prompt == "" {
		set := blend.Start(d.options)
		for _, e := range set.ConfigErrors() {
			fmt.Fprintln(stderr, "omabrain: config:", e)
		}
		return runTerminal(stderr, dir, *model, *effort, *noFallback, *cont, set, composer, d)
	}
	if *format != "text" && *format != "json" {
		fmt.Fprintf(stderr, "omabrain: --output-format %q is not supported yet (text or json)\n", *format)
		return 2
	}
	// The system text is built once, at the start: a load problem is told here
	// and never fails the turn.
	sys, warns := composer.For(dir)
	for _, w := range warns {
		fmt.Fprintln(stderr, "omabrain:", w)
	}
	request := *prompt
	var named layer.Skill // the skill to run with; its Name is "" for none
	if *skill != "" {
		sk, ok := composer.Skill(*skill)
		if !ok {
			fmt.Fprintf(stderr, "omabrain: --skill %q: no such skill (omabrain --context counts them)\n", *skill)
			return 2
		}
		named = sk
	}
	d.options.Oneshot = true // one request: no check of another arm runs in the background
	set := blend.Start(d.options)
	defer set.Close()
	for _, e := range set.ConfigErrors() {
		fmt.Fprintln(stderr, "omabrain: config:", e)
	}
	// A "/name" line is read as the terminal reads it. With --skill, the text
	// is that skill's request and stays as it is.
	if line := strings.TrimSpace(*prompt); *skill == "" && strings.HasPrefix(line, "/") {
		if err := set.Wait(ctx); err != nil { // a found brain is a /name too
			fmt.Fprintln(stderr, "omabrain:", err)
			return 1
		}
		sl := term.ParseLine(line, set, composer)
		switch {
		case sl.Problem != "":
			fmt.Fprintln(stderr, "omabrain:", sl.Problem)
			return 2
		case sl.Command != "" && *format != "text":
			fmt.Fprintf(stderr, "omabrain: /%s prints text only, not --output-format %s\n", sl.Command, *format)
			return 2
		case sl.Command != "":
			cfg := term.Config{Brains: set, Prompt: composer, Model: *model, Effort: *effort, Dir: dir, Home: d.home, StateDir: d.options.StateDir}
			out, err := term.Output(cfg, sl.Command, sl.Arg)
			if err != nil {
				fmt.Fprintln(stderr, "omabrain:", err)
				return 2
			}
			if out != "" {
				fmt.Fprintln(stdout, out)
			}
			return 0
		case set.IsSelector(sl.Pin) && *model != "":
			fmt.Fprintf(stderr, "omabrain: /%s and --model both select the arms of the turn; give one\n", sl.Pin)
			return 2
		case sl.Pin != "" && !set.IsSelector(sl.Pin) && *pin != "":
			fmt.Fprintf(stderr, "omabrain: /%s and --brain both pin the turn; give one\n", sl.Pin)
			return 2
		}
		request, named = sl.Request, sl.Skill
		if set.IsSelector(sl.Pin) { // /small text: a class is no pin; the router picks among its arms
			*model = sl.Pin
		} else {
			*pin = cmp.Or(sl.Pin, *pin)
		}
		*effort = cmp.Or(sl.Effort, *effort)
	}
	var withSkill act.Skill
	if named.Name != "" {
		text, err := composer.Env.Activate(named)
		if err != nil {
			fmt.Fprintln(stderr, "omabrain:", err)
			return 1
		}
		withSkill = act.Skill{Name: named.Name, Text: text}
		request = withSkill.Request(request)
	}
	chooser, err := set.NewTurn(ctx, request, blend.TurnOpts{Pin: *pin, Model: *model, Effort: *effort, NoFallback: *noFallback, Confined: confine != nil, Agents: sys.Agents, Dir: dir})
	if err != nil {
		fmt.Fprintln(stderr, "omabrain:", err)
		if errors.Is(err, blend.ErrUnknownPin) {
			return 2
		}
		return 1
	}
	// A notice or an error can quote a brain or its server.
	tell := func(s string) { fmt.Fprintln(stderr, "omabrain:", act.Plain(s, false)) }
	set.Notes(tell, tell)
	for _, w := range set.Warnings() { // known now: NewTurn waited for discovery
		fmt.Fprintln(stderr, "omabrain: warning:", w)
	}
	// --continue: the turn goes on with the newest saved task of the folder,
	// and the task is saved again after it (docs/terminal.md, "Session resume").
	var task *act.Task
	var resumed term.Saved
	if *cont {
		task, resumed = loadContinued(stderr, d.options.StateDir, dir)
	}
	first := true
	head := transcript.Header{Request: request, Dir: dir, System: sys.Text}
	if confine != nil {
		head.Confined, head.AllowRead = true, confine.AllowRead
	}
	rec := set.BeginRecord(ctx, head, tell, confine)
	loop := &act.Loop{Chooser: chooser, Tools: act.FS{Root: dir, Confine: confine}, Dir: dir, Env: environ.Gather(environ.Here(ctx, dir)).Block(), Task: task, System: sys.Text, NativeSystem: sys.With(act.NativeBase), Skill: withSkill,
		OnPick: func(p act.Pick) { // a later brain is told by the fallback notice
			if first {
				fmt.Fprintf(stderr, "omabrain: %s (%s)\n", p.Name, p.Why)
			}
			first = false
		},
		OnCall:   rec.OnCall,
		OnNotice: tell}
	if *format == "text" {
		loop.OnRound = func(r act.Round) { printRound(stdout, r) }
		loop.OnTool = func(res act.Result) { // a call of a native brain, when it ends: its round can take minutes
			if res.Ended() {
				fmt.Fprintln(stdout, res.Text())
			}
		}
	}
	chooser.Attach(rec, loop) // after the hooks above: it wraps them, and a hook set later would replace its own
	turn, err := loop.Run(ctx, request)
	transcriptPath, facts := rec.End(ctx, turn, err)
	if task != nil && task.Len() > 0 && d.options.StateDir != "" {
		if _, serr := term.SaveTaskState(d.options.StateDir, dir, resumed.ID, task, resumed.Watch); serr != nil {
			tell("the task cannot be saved: " + serr.Error())
		}
	}
	gitLine := facts.Line()
	if transcriptPath != "" {
		fmt.Fprintln(stderr, "omabrain: transcript", transcriptPath)
	}
	switch {
	case *format == "json":
		printJSON(stdout, turn, err, transcriptPath, gitLine)
	case err == nil && turn.Stop == act.StopRounds:
		fmt.Fprintf(stderr, "omabrain: stopped at the limit of %d rounds\n", act.MaxRounds)
	}
	if gitLine != "" && *format == "text" {
		fmt.Fprintln(stderr, act.Plain(gitLine, false)) // git's own account, not the brain's
	}
	if err != nil {
		tell(err.Error())
		return 1
	}
	if turn.Stop != act.StopDone {
		return 1
	}
	return 0
}

// stringList is a flag that may be given more than once.
type stringList []string

func (l *stringList) String() string     { return strings.Join(*l, ",") }
func (l *stringList) Set(v string) error { *l = append(*l, v); return nil }

// confineNote says what a confined turn may do, for its first line.
func confineNote(c *act.Confine) string {
	note := "edit and write stay inside it"
	if c.NoRun != "" {
		note += ", run is refused (" + c.NoRun + ")"
	} else {
		note += ", run changes only it, its scratch folder and the Go build cache, with no network and an empty home folder (bubblewrap)"
	}
	if len(c.AllowRead) > 0 {
		note += ", reads also allowed in " + strings.Join(c.AllowRead, ", ")
	}
	return note
}

// loadContinued is the task that -p --continue goes on with: the newest saved
// one of dir, or an empty one with a line that says why. The Saved is zero
// when there is none, so the turn is saved as a new task.
func loadContinued(stderr io.Writer, state, dir string) (*act.Task, term.Saved) {
	task := new(act.Task)
	s, ok, err := term.LoadTask(state, dir)
	switch {
	case state == "":
		fmt.Fprintln(stderr, "omabrain: --continue: there is no state folder, so no task was saved; starting a new task")
	case err != nil:
		fmt.Fprintln(stderr, "omabrain: --continue: the saved tasks cannot be read:", err)
	case !ok:
		fmt.Fprintln(stderr, "omabrain: --continue: no saved task in this folder; starting a new task")
	default:
		*task = s.Task
		first := []rune(strings.Join(strings.Fields(act.Plain(s.FirstRequest, false)), " "))
		if len(first) > 80 {
			first = append(first[:79], '…')
		}
		fmt.Fprintf(stderr, "omabrain: continuing the last task of this folder (first request: %s)\n", string(first))
		return task, s
	}
	return task, term.Saved{}
}

// runTerminal starts the interactive terminal.
func runTerminal(stderr io.Writer, dir, model, effort string, noFallback, cont bool, set *blend.Set, composer *layer.Composer, d deps) int {
	cfg := term.Config{Brains: set, Prompt: composer, Model: model, Effort: effort, NoFallback: noFallback, Dir: dir, Home: d.home,
		StateDir: d.options.StateDir, Continue: cont,
		History: term.LoadHistory(term.HistoryPath(os.Getenv, d.home))}
	cfg.Version, cfg.Commit = buildVersion()
	if err := d.terminal(cfg); err != nil {
		fmt.Fprintln(stderr, "omabrain:", err)
		return 1
	}
	return 0
}

// printRound shows a round as plain text.
func printRound(w io.Writer, r act.Round) {
	if text := r.Text(); text != "" {
		fmt.Fprintln(w, text)
	}
}

type jsonAction struct {
	Kind   string `json:"kind"`
	Target string `json:"target"`
	OK     bool   `json:"ok"`
	Output string `json:"output,omitempty"`
	Error  string `json:"error,omitempty"`
}

type jsonRound struct {
	Say     string       `json:"say"`
	Actions []jsonAction `json:"actions"`
	Repairs int          `json:"repairs"`
}

type jsonTurn struct {
	Say       string      `json:"say"`
	Stop      act.Stop    `json:"stop"`
	Rounds    []jsonRound `json:"rounds"`
	Model     string      `json:"model"`
	Brain     string      `json:"brain"`
	TokensIn  int         `json:"tokens_in"`
	TokensOut int         `json:"tokens_out"`
	CostUSD   float64     `json:"cost_usd"`
	// Git is git's own line about the turn (internal/gitfact), not the
	// brain's: left out outside a repository and when the turn changed nothing.
	Git        string `json:"git,omitempty"`
	Transcript string `json:"transcript,omitempty"` // the turn's transcript file
	Error      string `json:"error,omitempty"`
}

func printJSON(w io.Writer, t act.Turn, err error, transcriptPath, gitLine string) {
	out := jsonTurn{Stop: t.Stop, Rounds: []jsonRound{}, Model: t.Model, Brain: t.Brain, TokensIn: t.TokensIn, TokensOut: t.TokensOut, CostUSD: t.CostUSD,
		Git: gitLine, Transcript: transcriptPath}
	if err != nil {
		out.Error = err.Error()
	}
	for _, r := range t.Rounds {
		round := jsonRound{Say: r.Answer.Say, Actions: []jsonAction{}, Repairs: r.Repairs}
		for _, res := range r.Results {
			round.Actions = append(round.Actions, jsonAction{
				Kind: res.Action.Kind(), Target: act.Target(res.Action), OK: res.OK(), Output: res.Output, Error: res.Err})
		}
		out.Rounds = append(out.Rounds, round)
		if r.Answer.Say != "" {
			out.Say = r.Answer.Say
		}
	}
	enc := json.NewEncoder(w)
	enc.SetIndent("", "  ")
	_ = enc.Encode(out)
}
