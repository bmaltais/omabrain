// Command omabrain is a native terminal that blends many AI models into one
// coding agent. This slice has the headless mode only: omabrain -p "request".
package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"strings"
	"syscall"

	"github.com/bmaltais/omabrain/internal/act"
	"github.com/bmaltais/omabrain/internal/brain"
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	dir, err := os.Getwd()
	if err != nil {
		fmt.Fprintln(os.Stderr, "omabrain:", err)
		os.Exit(1)
	}
	os.Exit(run(ctx, os.Args[1:], os.Stdout, os.Stderr, dir, func() (act.Brain, error) { return brain.NewAgentCLI("claude") }))
}

// run is main without the process: it takes its streams, its folder and a way
// to get the brain, so a test can pass a fake. It returns the exit code.
func run(ctx context.Context, args []string, stdout, stderr io.Writer, dir string, newBrain func() (act.Brain, error)) int {
	fs := flag.NewFlagSet("omabrain", flag.ContinueOnError)
	fs.SetOutput(stderr)
	prompt := fs.String("p", "", "run one `request` without the terminal, then exit")
	format := fs.String("output-format", "text", "`text` or json")
	model := fs.String("model", "", "the model to ask, such as haiku")
	effort := fs.String("effort", "", "the effort to ask: none, minimal, low, medium, high, xhigh or max")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	switch {
	case *prompt == "":
		fmt.Fprintln(stderr, `omabrain: the interactive terminal is not built yet; use -p "request"`)
		return 2
	case *format != "text" && *format != "json":
		fmt.Fprintf(stderr, "omabrain: --output-format %q is not supported yet (text or json)\n", *format)
		return 2
	}
	b, err := newBrain()
	if err != nil {
		fmt.Fprintln(stderr, "omabrain:", err)
		return 1
	}
	loop := &act.Loop{Brain: b, Tools: act.FS{Root: dir}, Dir: dir, Model: *model, Effort: *effort}
	if *format == "text" {
		loop.OnRound = func(r act.Round) { printRound(stdout, r) }
	}
	turn, err := loop.Run(ctx, *prompt)
	switch {
	case *format == "json":
		printJSON(stdout, turn, err)
	case err == nil && turn.Stop == act.StopRounds:
		fmt.Fprintf(stderr, "omabrain: stopped at the limit of %d rounds\n", act.MaxRounds)
	}
	if err != nil {
		fmt.Fprintln(stderr, "omabrain:", err)
		return 1
	}
	if turn.Stop != act.StopDone {
		return 1
	}
	return 0
}

// printRound shows what the brain said, then one line for each action and its
// result. A run's output goes under its line.
func printRound(w io.Writer, r act.Round) {
	if say := strings.TrimSpace(r.Answer.Say); say != "" {
		fmt.Fprintln(w, say)
	}
	for _, res := range r.Results {
		fmt.Fprintln(w, "  "+res.Line())
		if detail := res.Detail(10); detail != "" {
			fmt.Fprintln(w, "    "+strings.ReplaceAll(detail, "\n", "\n    "))
		}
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
	TokensIn  int         `json:"tokens_in"`
	TokensOut int         `json:"tokens_out"`
	CostUSD   float64     `json:"cost_usd"`
	Error     string      `json:"error,omitempty"`
}

func printJSON(w io.Writer, t act.Turn, err error) {
	out := jsonTurn{Stop: t.Stop, Rounds: []jsonRound{}, Model: t.Model, TokensIn: t.TokensIn, TokensOut: t.TokensOut, CostUSD: t.CostUSD}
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
