package brain

import (
	"context"
	"fmt"
	"strings"

	"github.com/bmaltais/omabrain/internal/hook"
)

// Role is who said a message of the conversation.
type Role string

// The two roles of a conversation. The system text is not a message: it is
// Request.System.
const (
	User      Role = "user"
	Assistant Role = "assistant"
)

// Message is one turn of the conversation: what the person (omabrain) said, or
// what the brain answered.
//
// A user message that answers the calls of the answer before it holds the result
// of each call in Parts, in the order of the calls, and Next, the words that
// follow the results. Text is then the same message as one text (the results
// numbered, then the words), which every brain but a tools brain sends: it
// answers the JSON object, and Next tells it to answer in calls. A tools brain
// pairs Parts with the call ids and never cuts Text apart, so a result that
// holds a numbered list stays whole.
//
// Repair marks a message of a repair or a nudge: the refused answer and the
// refusal that the loop sends after the record and does not keep. A transport
// that holds state (a live process) has taken them in, so it keeps them in what
// it has seen and leaves them out when it compares the next round's record
// with it (liveProc.extends).
type Message struct {
	Role   Role
	Text   string
	Parts  []string
	Next   string
	Repair bool
}

// sameText reports whether two messages say the same thing to a brain that
// takes text: the role and the text, not how a tools brain would split it.
func (m Message) sameText(o Message) bool { return m.Role == o.Role && m.Text == o.Text }

// Request is one call: the system text, the conversation so far and what to
// run it on. Messages is the whole record of the task (docs/data-model.md), and
// the last message is the user's. A held interactive session receives Delta;
// Messages stays available to stateless brains and to a session that must replay.
type Request struct {
	System   string
	Messages []Message
	Model    string // "" lets the brain choose (an agent CLI: its profile's default_model)
	Effort   string // a name of the effort scale; "" for the CLI's own default
	// Session names the task for a brain that keeps a live process for it
	// (docs/brains.md, "Live processes"). "" means one call with no state kept.
	Session string
	// Continuation means this is another prompt in an interactive session.
	// A CLI that still holds Session appends Delta; if it no longer holds the
	// session, it replays Messages instead.
	Continuation bool
	// Delta is the new user message to append to a held session. Messages
	// remains the full task record, for stateless brains and process restarts.
	Delta []Message
	// Protocol is the answer format as data. A brain whose server can enforce
	// it (an openai brain with the format schema or tools) does; any other
	// ignores it. nil means the system text alone teaches the format.
	Protocol *Protocol
	// OnText, when set, hears the text of the call as it arrives, a piece at a
	// time (docs/brains.md, "Streaming"). A brain that cannot stream never calls
	// it, and the reply is the same either way: the answer is read from the whole
	// text. It is called from the goroutine that runs Ask.
	OnText func(kind TextKind, chunk string)
	// Thinking asks a brain that hides its thinking by default to send it, for
	// OnText. A brain that always sends it, or cannot, ignores it.
	Thinking bool
	// Dir is the working folder. A native brain runs its tools in it (and Approve
	// refuses to delete it); any other brain ignores it.
	Dir string
	// OnTool, when set, hears each tool call of a native brain when it appears and
	// when it ends, whole. It is called from the goroutine that runs Ask.
	OnTool func(ToolCall)
	// PreTool, when set, is asked about each call a native brain asks permission
	// for, before it is allowed: the person's PreToolUse hooks. It is called from
	// the goroutine that runs Ask.
	PreTool hook.Check
	// OnSubagent routes a native CLI's request for a child turn through omabrain.
	// When nil, the CLI's subagent call is refused.
	OnSubagent func(context.Context, SubagentRequest) SubagentResult
	// Agents are omabrain's named agent definitions. A native CLI that takes
	// custom agents (Profile.AgentsArgv) is told their names, so that its own
	// Agent tool accepts them; a call naming one is routed through OnSubagent
	// and refused to the CLI, with the child's report as the reason.
	Agents []AgentDef
}

// AgentDef is a named agent definition as a native CLI is told of it.
type AgentDef struct {
	Name        string `json:"-"`
	Description string `json:"description"`
	Prompt      string `json:"prompt"`
}

// SubagentRequest is the independent task a native brain asks a child to do.
type SubagentRequest struct {
	ID          string
	Agent       string
	Description string
	Prompt      string
	Background  bool
}

// SubagentCommand is a command a routed child turn ran.
type SubagentCommand struct {
	Line string
	Exit int
}

// SubagentResult is the routed child's summary and evidence.
type SubagentResult struct {
	Brain               string
	Model               string
	Summary             string
	ChangedPaths        []string
	Commands            []SubagentCommand
	BackgroundRequested bool
	Error               string
}

// Report is the child's result as the parent reads it: where it ran, its
// summary, the files it changed and the commands it ran. head names the call
// ("subagent explore").
func (child SubagentResult) Report(head string) string {
	var b strings.Builder
	route := child.Brain
	if route == "" {
		route = "no brain"
	}
	fmt.Fprintf(&b, "%s routed to %s", head, route)
	if child.Model != "" {
		fmt.Fprintf(&b, "/%s", child.Model)
	}
	if child.BackgroundRequested {
		b.WriteString(" (background requested; omabrain ran it inline to return the summary)")
	}
	if child.Error != "" {
		fmt.Fprintf(&b, " and failed: %s", child.Error)
	}
	if child.Summary != "" {
		b.WriteString("\nSummary:\n")
		b.WriteString(child.Summary)
	}
	if len(child.ChangedPaths) > 0 {
		b.WriteString("\nChanged files:\n")
		b.WriteString(strings.Join(child.ChangedPaths, "\n"))
	}
	if len(child.Commands) > 0 {
		b.WriteString("\nCommands:\n")
		for _, command := range child.Commands {
			fmt.Fprintf(&b, "%s: exit %d\n", command.Line, command.Exit)
		}
	}
	return b.String()
}

// TextKind says what a piece of streamed text is.
type TextKind string

const (
	// TextReply is a piece of the reply text, which holds the JSON answer.
	TextReply TextKind = "reply"
	// TextThinking is a piece of the brain's thinking.
	TextThinking TextKind = "thinking"
)

// Single is a request of one user message: the shape of a call with no history.
func Single(system, text string) Request {
	return Request{System: system, Messages: []Message{{Role: User, Text: text}}}
}

// Last is the text of the last message: what the brain is asked now.
func (r Request) Last() string {
	if len(r.Messages) == 0 {
		return ""
	}
	return r.Messages[len(r.Messages)-1].Text
}

// Text is the whole conversation as one text (Transcript).
func (r Request) Text() string { return Transcript(r.Messages) }

// validate checks the shape every brain relies on: at least one message, the
// last one the user's.
func (r Request) validate(name string) error {
	if len(r.Messages) == 0 || r.Messages[len(r.Messages)-1].Role != User {
		return &AnswerError{Brain: name, Reason: "the request has no user message to answer"}
	}
	if r.Continuation && (len(r.Delta) != 1 || r.Delta[0].Role != User) {
		return &AnswerError{Brain: name, Reason: "a continued session needs one new user message"}
	}
	return nil
}

// Transcript writes a conversation as one text, for a transport that takes
// text and not messages (a command brain, a process that was just started).
// One user message is its own text; more are headed by their role.
func Transcript(msgs []Message) string {
	if len(msgs) == 1 && msgs[0].Role == User {
		return msgs[0].Text
	}
	var b strings.Builder
	for i, m := range msgs {
		if i > 0 {
			b.WriteString("\n\n")
		}
		fmt.Fprintf(&b, "## %s\n%s", m.Role, strings.TrimSpace(m.Text))
	}
	return b.String()
}

// replay is the first message of a process that starts in the middle of a task:
// the earlier messages as a transcript, then the newest user message. The
// process takes user lines only, so the record cannot be sent as it is.
func replay(msgs []Message) string {
	if len(msgs) <= 1 {
		return Transcript(msgs)
	}
	last := msgs[len(msgs)-1]
	return "Earlier in this conversation (replayed, because a new process took it over):\n\n" +
		Transcript(msgs[:len(msgs)-1]) +
		"\n\n## end of the earlier messages\nThe newest message follows. Answer it.\n\n" + last.Text
}

// noAnswer is the text a message holds in place of an answer that has none:
// an assistant message cannot be empty.
const noAnswer = "(no answer)"

// NoAnswer is text, or "(no answer)" when it is only space. The loop stores a
// refused answer that way after the record, and a live process stores the
// answer it gave the same way, so the two agree on what the process has seen.
func NoAnswer(text string) string {
	if strings.TrimSpace(text) == "" {
		return noAnswer
	}
	return text
}
