package brain

import "context"

// The dialect of a CLI (GLOSSARY.md, "dialect"): what to write to it and what its
// lines mean. It holds the wire state of one process and does no I/O of its own:
// the transport (liveProc) hands it each line of stdout and writes back what it
// says. Two adapters: claudeDialect (stream-json) and acpDialect (the Agent
// Client Protocol). newDialect is the one place that picks one.
type dialect interface {
	// open readies a new process for its first prompt: ACP opens a session,
	// stream-json needs nothing. ask is the transport's exchange.
	open(ctx context.Context, opt openOptions, ask exchange) error
	// begin starts a prompt, whose calls and text go to h, and returns what to write.
	begin(prompt string, h hooks) (string, error)
	// line reads a line of the exchange in flight: back is what the CLI is to be
	// answered (nil: nothing), and done says the line ends the exchange.
	line(ctx context.Context, line []byte) (back []byte, done bool)
	// stray reads a line that came when no prompt was waiting for it (a leftover
	// of a call that ended). A request in it is refused: the CLI waits for an
	// answer. ends says it closes a prompt, so the process is out of step.
	stray(line []byte) (back []byte, ends bool)
	// reply turns the lines of the prompt into the Reply.
	reply(out []byte) (Reply, error)
	// tools are the calls of the prompt in flight; nil for a CLI that runs none.
	tools() []ToolCall
	// leaves reports whether the CLI ends by itself after its answer once its input ends.
	leaves() bool
}

// exchange writes a line to the process and returns the output up to and
// including the line that ends the exchange (liveProc.ask).
type exchange func(ctx context.Context, line string) ([]byte, error)

// openOptions is what a session is opened with besides the profile: the system
// text, and the model and the effort for a CLI whose config options set them
// (Profile.ACPConfig).
type openOptions struct {
	system, model, effort string
}

// hooks are what one call hears of its prompt, and what it routes with.
type hooks struct {
	onTool     func(ToolCall)
	onSubagent func(context.Context, SubagentRequest) SubagentResult
	agents     map[string]bool // names of omabrain's agent definitions the CLI was told of
	onText     func(TextKind, string)
}

// wireState is what both dialects hold.
type wireState struct {
	// native says the CLI runs its own tools (Profile.Native): book gathers the
	// calls of the prompt in flight (a new one for each prompt).
	native bool
	cwd    string            // the folder the CLI works in
	deny   map[string]string // the tools it may not use (Profile.DenyTools)
	book   *toolBook
	hooks  hooks

	parse Parser
	delta func(line []byte) (TextKind, string) // nil for a CLI that cannot be streamed

	model   string  // the model the last reply named
	running bool    // the parser's cost is a sum since the start (runningCost)
	spent   float64 // the last such sum the CLI reported
}

// newDialect is the dialect of a process of the profile that works in cwd.
func newDialect(prof Profile, cwd string) dialect {
	w := wireState{native: prof.Native(), cwd: cwd, deny: prof.DenyTools, parse: parsers[prof.Parser], delta: streamers[prof.Parser], running: runningCost[prof.Parser]}
	if w.native {
		w.parse = nativeParsers[prof.Parser]
	}
	if prof.Stdin == "acp" {
		return &acpDialect{wireState: w, events: prof.ACPEvents, session: prof.ACPSession, config: prof.ACPConfig, judge: startJudges[prof.Parser]}
	}
	// stream-json, and until #106 the plain arm (the prompt as text, or in a file): StdinText encodes each.
	return &claudeDialect{wireState: w, encode: prof.StdinText}
}

// start takes the hooks of a prompt and, for a native CLI, opens its book.
func (w *wireState) start(h hooks) {
	w.hooks = h
	if w.native {
		w.book = newToolBook(w.cwd)
		w.book.deny = w.deny
	}
}

// emit gives the text a line carries to the call's stream. A native reply is
// plain words in many messages, and its calls are shown by onTool: only its
// thinking streams.
func (w *wireState) emit(line []byte) {
	if w.hooks.onText == nil || w.delta == nil {
		return
	}
	if kind, chunk := w.delta(line); chunk != "" && !(w.native && kind == TextReply) {
		w.hooks.onText(kind, chunk)
	}
}

// reply parses the lines of one prompt. The model is the last one named when the
// stream names none. The cost is the prompt's own: for a CLI that reports a sum,
// what the prompt added to it.
func (w *wireState) reply(out []byte) (Reply, error) {
	r, err := w.parse(out)
	if err == nil && w.native {
		err = nativeReply(&r, w.book)
	}
	if err != nil {
		return Reply{}, err
	}
	if r.Model == "" {
		r.Model = w.model
	}
	w.model = r.Model
	if total := r.CostUSD; w.running {
		r.CostUSD = max(total-w.spent, 0)
		if total > 0 { // a prompt that reports no cost leaves the sum as it was
			w.spent = total
		}
	}
	return r, nil
}

func (w *wireState) tools() []ToolCall {
	if w.book == nil {
		return nil
	}
	return w.book.all()
}
