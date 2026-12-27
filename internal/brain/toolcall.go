package brain

import (
	"cmp"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

// ToolCall is one tool call that a native brain ran itself (docs/brains.md,
// "Native tools"): the CLI's own tool, which omabrain approved by Approve,
// recorded and showed. It is read from the CLI's stream at the boundary
// (toolBook); the loop and the screens see only this.
type ToolCall struct {
	ID    string
	Kind  string   // the kind ACP gives it: read, edit, delete, move, search, execute, fetch, think, switch_mode, other
	Title string   // what the CLI calls it: the command of an execute, "Viewing ..." of a read
	Paths []string // the files it names, as the CLI wrote them: locations, else the paths of its input
	Input string   // its input, compact: the command of an execute, the patch of an edit
	// Status is pending, in_progress, completed or failed.
	Status string
	// Tool is the CLI's own name for the tool, when its stream gives one (grok:
	// run_terminal_command, use_tool); "" otherwise.
	Tool string
	// Denied is why omabrain refused it (Approve); "" when it was allowed or never asked.
	Denied string
	// Reported is set when the refusal itself carried the answer (claude: the
	// child's report is the refusal's reason and the model carries on from it),
	// so the refusal does not end the prompt.
	Reported bool
	Output   string // what it returned, cut to MaxToolOutput
	Exit     int    // the exit code of a command that ran (kind execute); 0 otherwise
	// Took is how long it ran, from first sight to its end; 0 while it runs.
	Took time.Duration
	// Subagent is present for a native CLI's child-turn tool. It is kept out of
	// JSON output because the routed request and result are recorded separately.
	Subagent *RoutedSubagent `json:"-"`
}

// RoutedSubagent is the request and result of a native child-turn tool.
type RoutedSubagent struct {
	Request SubagentRequest
	Result  *SubagentResult
}

// MaxToolOutput is the most of one call's output that is kept: the start and
// the end of a longer one, because the error and the summary come last.
const MaxToolOutput = 16 << 10

// Ended reports whether the call has finished, whatever its end.
func (c ToolCall) Ended() bool { return c.Status == "completed" || c.Status == "failed" }

// Native reports whether the brain runs its own tools.
func (b *AgentCLI) Native() bool { return b.Profile.Native() }

// IsNative reports whether b, or a brain it wraps, runs its own tools.
func IsNative(b Brain) bool {
	n, ok := As[interface{ Native() bool }](b)
	return ok && n.Native()
}

// Approve is the rule that answers the permission request of a native CLI, with
// no model (docs/safety.md, "Native tools"): everything is allowed and shown,
// wherever the files are (the person works on other projects from the folder
// they start in), except
//   - switch_mode (the CLI changing its own permission mode);
//   - a delete or a move of the working folder itself.
//
// A relative path is the folder's, and a link of the existing part of a path is
// followed. A shell command is allowed whatever it does: it is logged, not
// confined.
func Approve(kind string, paths []string, dir string) (ok bool, why string) {
	if kind == "switch_mode" {
		return false, "a change of the CLI's own permission mode is not allowed"
	}
	if kind != "delete" && kind != "move" {
		return true, ""
	}
	for _, p := range paths {
		if rel, in := within(dir, p); in && rel == "." {
			return false, kind + " of the working folder itself: " + p
		}
	}
	return true, ""
}

// within reports whether path, as the CLI wrote it, is dir or inside it, and
// where, relative to dir ("." for dir itself).
func within(dir, path string) (rel string, in bool) {
	if !filepath.IsAbs(path) {
		path = filepath.Join(dir, path)
	}
	root, err := filepath.EvalSymlinks(dir)
	if err != nil {
		root = filepath.Clean(dir)
	}
	real, ok := resolve(filepath.Clean(path))
	if !ok {
		return "", false
	}
	rel, err = filepath.Rel(root, real)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return "", false
	}
	return rel, true
}

// resolve follows the links of the part of path that exists. The rest is a file
// that is yet to be made, and has none. A link that leads nowhere (or in a
// loop) is no such part: a write through it would make its target, so ok is
// false.
func resolve(path string) (real string, ok bool) {
	var rest []string
	for p := path; ; {
		if real, err := filepath.EvalSymlinks(p); err == nil {
			return filepath.Join(append([]string{real}, rest...)...), true
		}
		if _, err := os.Lstat(p); err == nil {
			return "", false
		}
		parent := filepath.Dir(p)
		if parent == p {
			return path, true
		}
		rest = append([]string{filepath.Base(p)}, rest...)
		p = parent
	}
}

// pathKeys are the fields of a tool's input that hold a path.
var pathKeys = []string{"path", "Path", "paths", "fileName", "file_path", "filePath", "notebook_path", "file", "filename", "files",
	"source", "src", "destination", "dest", "target", "from", "to", "old_path", "new_path", "oldPath", "newPath"}

// patchFile matches the lines of an apply_patch text that name a file.
var patchFile = regexp.MustCompile(`(?m)^\*\*\* (?:Add File|Update File|Delete File|Move to): (.+?)\s*$`)

// inputPaths are the paths a tool's input names: the path fields of an object,
// or the files of a patch (the input of apply_patch is the patch text, which
// also sits as a string in an object).
func inputPaths(raw json.RawMessage) []string {
	var text string
	if json.Unmarshal(raw, &text) == nil {
		return patchPaths(text)
	}
	var in map[string]any
	if json.Unmarshal(raw, &in) != nil {
		return nil
	}
	var out []string
	for _, k := range pathKeys {
		switch v := in[k].(type) {
		case string:
			out = append(out, v)
		case []any:
			for _, e := range v {
				if s, ok := e.(string); ok {
					out = append(out, s)
				}
			}
		}
	}
	for _, v := range in {
		if s, ok := v.(string); ok && strings.Contains(s, "*** Begin Patch") {
			out = append(out, patchPaths(s)...)
		}
	}
	return out
}

func patchPaths(patch string) []string {
	var out []string
	for _, m := range patchFile.FindAllStringSubmatch(patch, -1) {
		out = append(out, m[1])
	}
	return out
}

// acpTool is the part of a tool_call, a tool_call_update or a permission
// request's toolCall that omabrain reads.
type acpTool struct {
	Update    string          `json:"sessionUpdate"`
	ID        string          `json:"toolCallId"`
	Name      string          `json:"name"` // agy's own name for the tool, at the top (grok's is in _meta)
	Title     string          `json:"title"`
	Kind      string          `json:"kind"`
	Status    string          `json:"status"`
	RawInput  json.RawMessage `json:"rawInput"`
	RawOutput json.RawMessage `json:"rawOutput"`
	Meta      struct {
		Tool struct {
			Name string `json:"name"`
			Kind string `json:"kind"`
		} `json:"x.ai/tool"`
	} `json:"_meta"`
	Locations []struct {
		Path string `json:"path"`
	} `json:"locations"`
	Content []struct {
		Type    string `json:"type"`
		Path    string `json:"path"`
		NewText string `json:"newText"`
		Content struct {
			Text string `json:"text"`
		} `json:"content"`
	} `json:"content"`
}

// toolBook gathers the tool calls of one prompt from the CLI's stream, and
// judges each when the CLI asks for its permission. A permission request names
// the call it is for, and by then the call has been announced, so the paths of
// its input (all the files of a patch) are judged with the ones the request
// names: the request alone may name only the first file of a patch.
type toolBook struct {
	dir   string
	deny  map[string]string // the tools refused whatever Approve says (Profile.DenyTools)
	order []string
	calls map[string]*ToolCall
	seen  map[string]time.Time // when each call first appeared
	// What the hooks are asked with: each call's input as the CLI wrote it, whole
	// (ToolCall.Input is cut), and the Agent call a sub-agent's call belongs to.
	raw    map[string]json.RawMessage
	parent map[string]string
}

func newToolBook(dir string) *toolBook {
	return &toolBook{dir: dir, calls: map[string]*ToolCall{}, seen: map[string]time.Time{},
		raw: map[string]json.RawMessage{}, parent: map[string]string{}}
}

// all are the calls in order of first sight, as copies.
func (b *toolBook) all() []ToolCall {
	out := make([]ToolCall, 0, len(b.order))
	for _, id := range b.order {
		out = append(out, *b.calls[id])
	}
	return out
}

// feed reads one message of the stream. It returns the call the message
// concerns, or nil when it concerns none, and whether the message is worth
// telling the person of: a call that appears, one that ends, one that is
// refused. A permission request is judged here (ToolCall.Denied).
func (b *toolBook) feed(m acpMsg) (c *ToolCall, notable bool) {
	switch {
	case m.Method == "session/update":
		var p struct {
			Update acpTool `json:"update"`
		}
		if json.Unmarshal(m.Params, &p) != nil || (p.Update.Update != "tool_call" && p.Update.Update != "tool_call_update") {
			return nil, false
		}
		return b.merge(p.Update)
	case m.request() && m.Method == "session/request_permission":
		var p struct {
			ToolCall acpTool `json:"toolCall"`
		}
		if json.Unmarshal(m.Params, &p) != nil || p.ToolCall.ID == "" {
			return nil, false
		}
		c, _ = b.merge(p.ToolCall)
		b.judge(c)
		// Notable whether allowed or not: the loop hears the call, with all its
		// paths, before the CLI is answered (and so before it changes a file).
		return c, true
	}
	return nil, false
}

// judge applies the rule to a call the CLI asks permission for: Approve, then
// the tools refused by name. Denied says why a call is refused, "" when allowed.
func (b *toolBook) judge(c *ToolCall) {
	if ok, why := Approve(c.Kind, c.Paths, b.dir); !ok {
		c.Denied = why
	} else if why, no := b.deny[c.Tool]; no && c.Tool != "" {
		c.Denied = "the tool " + c.Tool + " is not allowed: " + why
	}
}

// merge takes what an update says of a call into it, and makes the call on
// first sight. A field the update leaves out is kept.
func (b *toolBook) merge(u acpTool) (c *ToolCall, notable bool) {
	c = b.calls[u.ID]
	if c == nil {
		c = &ToolCall{ID: u.ID, Status: "pending"}
		b.calls[u.ID] = c
		b.order = append(b.order, u.ID)
		b.seen[u.ID] = time.Now()
		notable = true
	}
	ended := c.Ended()
	if len(u.RawInput) > 0 && string(u.RawInput) != "null" {
		b.raw[u.ID] = u.RawInput
	}
	if u.Kind != "" {
		c.Kind = u.Kind
	} else if c.Kind == "" && isACPKind(u.Meta.Tool.Kind) { // grok's first announcement of a call has no kind but its tool's, which is one of ACP's for the common ones
		c.Kind = u.Meta.Tool.Kind
	}
	if name := cmp.Or(u.Meta.Tool.Name, u.Name); name != "" {
		c.Tool = name
	}
	// The call's own title (a request's is a generic "Fetch content from this URL."); grok's first
	// announcement of a call is the name of its tool, and its next update says what it does.
	if u.Title != "" && (c.Title == "" || c.Title == c.Tool && u.Title != c.Tool) {
		c.Title = u.Title
	}
	if req, ok := parseSubagent(c.Tool, c.Title, u.RawInput, c.ID); ok {
		if c.Subagent == nil {
			c.Subagent = &RoutedSubagent{}
		}
		c.Subagent.Request = mergeSubagentRequest(c.Subagent.Request, req, u.RawInput)
	}
	if u.Status != "" {
		c.Status = u.Status
	}
	for _, l := range u.Locations {
		b.addPath(c, l.Path)
	}
	for _, p := range inputPaths(u.RawInput) {
		b.addPath(c, p)
	}
	if in := inputText(c.Kind, u.RawInput); in != "" && (c.Input == "" || u.Update == "tool_call") {
		c.Input = in
	}
	if text, exit, ok := outputOf(u); ok {
		c.Output, c.Exit = text, exit
	}
	if c.Ended() && !ended {
		c.Took, notable = time.Since(b.seen[u.ID]), true
	}
	return c, notable
}

func parseSubagent(tool, title string, raw json.RawMessage, id string) (SubagentRequest, bool) {
	switch strings.ToLower(tool) {
	case "spawn_subagent", "subagent", "run_subagent", "delegate_to_agent", "task":
	default:
		if strings.ToLower(title) != "spawn_subagent" && strings.ToLower(title) != "task" {
			return SubagentRequest{}, false
		}
	}
	return subagentInput(raw, id), true
}

// subagentInput reads the fields of a child-turn request: the agent is named `agent`,
// `agent_name`, `agentName` or, for claude's Agent tool, `subagent_type`.
func subagentInput(raw json.RawMessage, id string) SubagentRequest {
	var input struct {
		Agent           string `json:"agent"`
		AgentName       string `json:"agent_name"`
		AgentNameCamel  string `json:"agentName"`
		SubagentType    string `json:"subagent_type"`
		Description     string `json:"description"`
		Prompt          string `json:"prompt"`
		Task            string `json:"task"`
		Instructions    string `json:"instructions"`
		Background      *bool  `json:"background"`
		RunInBackground *bool  `json:"run_in_background"`
	}
	if err := json.Unmarshal(raw, &input); err != nil {
		return SubagentRequest{ID: id}
	}
	background := false
	if input.Background != nil {
		background = *input.Background
	}
	if input.RunInBackground != nil {
		background = *input.RunInBackground
	}
	prompt := input.Prompt
	if prompt == "" {
		prompt = input.Task
	}
	if prompt == "" {
		prompt = input.Instructions
	}
	agent := input.Agent
	if agent == "" {
		agent = input.AgentName
	}
	if agent == "" {
		agent = input.AgentNameCamel
	}
	if agent == "" {
		agent = input.SubagentType
	}
	return SubagentRequest{ID: id, Agent: agent, Description: input.Description, Prompt: prompt, Background: background}
}

func mergeSubagentRequest(current, next SubagentRequest, raw json.RawMessage) SubagentRequest {
	if next.ID != "" {
		current.ID = next.ID
	}
	if next.Agent != "" {
		current.Agent = next.Agent
	}
	if next.Description != "" {
		current.Description = next.Description
	}
	if next.Prompt != "" {
		current.Prompt = next.Prompt
	}
	var fields map[string]json.RawMessage
	if json.Unmarshal(raw, &fields) == nil {
		if _, ok := fields["background"]; ok {
			current.Background = next.Background
		}
		if _, ok := fields["run_in_background"]; ok {
			current.Background = next.Background
		}
	}
	return current
}

// isACPKind reports whether kind is one of the kinds ACP defines for a tool call.
func isACPKind(kind string) bool {
	switch kind {
	case "read", "edit", "delete", "move", "search", "execute", "fetch", "think", "switch_mode", "other":
		return true
	}
	return false
}

// addPath notes a path of the call, unless it names a file the call has
// already: a patch says "a.txt" and the permission request says "/folder/a.txt".
func (b *toolBook) addPath(c *ToolCall, p string) {
	if p == "" {
		return
	}
	abs := func(p string) string {
		if !filepath.IsAbs(p) {
			p = filepath.Join(b.dir, p)
		}
		return filepath.Clean(p)
	}
	for _, have := range c.Paths {
		if abs(have) == abs(p) {
			return
		}
	}
	c.Paths = append(c.Paths, p)
}

// inputText is a tool's input as one short text: the command of an execute, the
// string of a patch, else the object as compact JSON.
func inputText(kind string, raw json.RawMessage) string {
	var text string
	if json.Unmarshal(raw, &text) == nil {
		return capText(text, 2000)
	}
	var in map[string]any
	if json.Unmarshal(raw, &in) != nil {
		return ""
	}
	if cmd, ok := in["command"].(string); ok && kind == "execute" {
		return capText(cmd, 2000)
	}
	data, _ := json.Marshal(in)
	return capText(string(data), 2000)
}

// shellTrailer is the line copilot ends a command's output with.
var shellTrailer = regexp.MustCompile(`\n?<shellId: \S+ completed with exit code (-?\d+)>\s*$`)

// outputOf is the output text of an update that has one: rawOutput's content
// (a string), else the text of its content parts, else a diff's path. Its exit
// code is the command's: grok's rawOutput has it (`exit_code`), and copilot puts
// a trailer after a command's output (which is cut off the text). ok is false
// when the update has no output, and no failing exit code.
func outputOf(u acpTool) (text string, exit int, ok bool) {
	var raw struct {
		Content  string `json:"content"`
		Message  string `json:"message"`
		ExitCode *int   `json:"exit_code"`
	}
	if json.Unmarshal(u.RawOutput, &raw) == nil {
		text = raw.Content
		if text == "" {
			text = raw.Message
		}
		if raw.ExitCode != nil {
			exit = *raw.ExitCode
		}
	}
	if text == "" {
		for _, p := range u.Content {
			switch {
			case p.Type == "diff":
				text += "diff of " + p.Path + "\n"
			case p.Content.Text != "":
				text += p.Content.Text
			}
		}
	}
	if text == "" {
		return "", exit, exit != 0 // a command that failed with nothing to say
	}
	if m := shellTrailer.FindStringSubmatch(text); m != nil {
		fmt.Sscan(m[1], &exit)
		text = strings.TrimSuffix(text[:len(text)-len(m[0])], "\n")
	}
	return capText(text, MaxToolOutput), exit, true
}

// capText keeps the first and the last of text when it is over max bytes, with
// a note of what was cut between them, never inside a character.
func capText(text string, max int) string {
	if len(text) <= max {
		return text
	}
	head, tail := max/2, max/2
	for head > 0 && !isRuneStart(text[head]) {
		head--
	}
	for tail > 0 && !isRuneStart(text[len(text)-tail]) {
		tail--
	}
	return fmt.Sprintf("%s\n[... %d bytes cut ...]\n%s", text[:head], len(text)-head-tail, text[len(text)-tail:])
}

func isRuneStart(b byte) bool { return b&0xC0 != 0x80 }
