// Package hook runs the person's own Claude Code PreToolUse hooks before a tool
// call, with Claude Code's payload and its reading of the answer
// (docs/safety.md, "Hooks").
package hook

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"regexp"
	"slices"
	"strings"
	"sync"
)

// Call is a tool call as a hook is asked about it, in Claude Code's words.
type Call struct {
	Tool  string          // tool_name: Bash, Read, Edit, Write, Grep, or a CLI's own
	Input json.RawMessage // tool_input
	ID    string          // tool_use_id
	Cwd   string          // where the call runs; "" for the session's folder
	// Set when a child turn or a CLI's own sub-agent makes the call.
	AgentID, AgentType string
}

// Input is a tool_input of these fields. Unlike json.Marshal it leaves "<",
// ">" and "&" as they are, for a hook that searches the text of a command.
func Input(fields map[string]any) json.RawMessage {
	data, err := encode(fields)
	if err != nil { // strings, numbers and what was read from JSON always encode
		return nil
	}
	return bytes.TrimSpace(data)
}

func encode(v any) ([]byte, error) {
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	err := enc.Encode(v)
	return b.Bytes(), err
}

// Check asks the hooks about a call before it runs. blocked is "" when it may
// run, else the whole reason why it may not.
type Check func(ctx context.Context, c Call) (blocked string)

// InAgent is check for the calls of a child turn: a call that no sub-agent of
// a CLI made is the child's. nil stays nil.
func InAgent(check Check, id, agentType string) Check {
	if check == nil {
		return nil
	}
	return func(ctx context.Context, c Call) string {
		if c.AgentID == "" {
			c.AgentID, c.AgentType = id, agentType
		}
		return check(ctx, c)
	}
}

// Session is what the payload and the hooks' processes take from the turn.
type Session struct {
	ID         string
	Transcript string // the turn's transcript file; "" when there is none
	Dir        string // the working folder
	// Notify gets a line for the person: a hook that failed, or has words for them.
	Notify func(string)
}

// Set is the PreToolUse hooks of a settings file. A nil *Set has none.
type Set struct{ groups []group }

type group struct {
	matches  func(tool string) bool
	handlers []handler
}

// handler is one command hook. Its JSON form is also what makes two of them the same one.
type handler struct {
	Command   string   `json:"command"`
	Args      []string `json:"args"`      // set (even empty): the command is run without a shell
	Timeout   float64  `json:"timeout"`   // seconds; 0 means DefaultTimeout
	OnFailure string   `json:"onFailure"` // "block": a hook that fails blocks the call
}

// Load reads the hooks of the settings file at path. A file that is not there
// has none. warnings are the lines the person must see: a file that cannot be
// read as settings, and each handler that is left out. path "" reads nothing.
func Load(path string) (set *Set, warnings []string) {
	if path == "" {
		return nil, nil
	}
	warn := func(format string, args ...any) {
		warnings = append(warnings, "hooks: "+path+": "+fmt.Sprintf(format, args...))
	}
	data, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	var settings struct {
		DisableAllHooks bool `json:"disableAllHooks"`
		Hooks           struct {
			PreToolUse []struct {
				Matcher string            `json:"matcher"`
				Hooks   []json.RawMessage `json:"hooks"`
			}
		} `json:"hooks"`
	}
	if err == nil {
		err = json.Unmarshal(data, &settings)
	}
	if err != nil {
		warn("cannot be read, so no PreToolUse hook runs: %v", err)
		return nil, warnings
	}
	if settings.DisableAllHooks {
		return nil, nil
	}
	set = &Set{}
	for _, g := range settings.Hooks.PreToolUse {
		matches, err := matcher(g.Matcher)
		if err != nil {
			warn("the hooks of matcher %q are skipped: %v", g.Matcher, err)
			continue
		}
		kept := group{matches: matches}
		for _, raw := range g.Hooks {
			var h struct {
				handler
				Type        string  `json:"type"`
				If          *string `json:"if"`
				Async       bool    `json:"async"`
				AsyncRewake bool    `json:"asyncRewake"`
			}
			err := json.Unmarshal(raw, &h)
			switch {
			case err != nil:
				warn("a hook of matcher %q is skipped: %v", g.Matcher, err)
			case h.Type != "command":
				warn("a hook of matcher %q is skipped: omabrain runs only type \"command\", not %q", g.Matcher, h.Type)
			case h.If != nil:
				warn("the hook %s is skipped: omabrain does not read \"if\"", short(h.Command))
			case h.Async || h.AsyncRewake:
				warn("the hook %s is skipped: an async hook cannot block a call", short(h.Command))
			case h.Command == "":
				warn("a hook of matcher %q is skipped: it has no command", g.Matcher)
			default:
				kept.handlers = append(kept.handlers, h.handler)
			}
		}
		if len(kept.handlers) > 0 {
			set.groups = append(set.groups, kept)
		}
	}
	return set, warnings
}

// plainMatcher is a matcher that lists exact tool names; any other is a regular expression.
var plainMatcher = regexp.MustCompile(`^[\p{L}\p{N}_\- ,|]*$`)

// matcher says which tools a matcher names: all for "" and "*", the listed
// names when it is only names with "|" or "," between them, else the tools an
// unanchored regular expression finds itself in.
func matcher(m string) (func(string) bool, error) {
	if m == "" || m == "*" {
		return func(string) bool { return true }, nil
	}
	if !plainMatcher.MatchString(m) {
		re, err := regexp.Compile(m)
		if err != nil {
			return nil, err
		}
		return re.MatchString, nil
	}
	names := strings.FieldsFunc(m, func(r rune) bool { return r == '|' || r == ',' })
	for i := range names {
		names[i] = strings.TrimSpace(names[i])
	}
	return func(tool string) bool { return slices.Contains(names, tool) }, nil
}

// matching are the handlers for a tool, each once however many times it is written.
func (s *Set) matching(tool string) []handler {
	var out []handler
	seen := map[string]bool{}
	for _, g := range s.groups {
		if !g.matches(tool) {
			continue
		}
		for _, h := range g.handlers {
			key, _ := json.Marshal(h)
			if !seen[string(key)] {
				seen[string(key)] = true
				out = append(out, h)
			}
		}
	}
	return out
}

// payload is what a hook reads on its stdin.
type payload struct {
	SessionID      string          `json:"session_id"`
	TranscriptPath string          `json:"transcript_path"`
	Cwd            string          `json:"cwd"`
	PermissionMode string          `json:"permission_mode"`
	Event          string          `json:"hook_event_name"`
	ToolName       string          `json:"tool_name"`
	ToolInput      json.RawMessage `json:"tool_input"`
	ToolUseID      string          `json:"tool_use_id"`
	AgentID        string          `json:"agent_id,omitempty"`
	AgentType      string          `json:"agent_type,omitempty"`
}

// permissionMode is the mode the payload names: omabrain never asks before a call.
const permissionMode = "bypassPermissions"

func (c Call) payload(s Session) ([]byte, error) {
	p := payload{SessionID: s.ID, TranscriptPath: s.Transcript, Cwd: c.Cwd, PermissionMode: permissionMode, Event: "PreToolUse",
		ToolName: c.Tool, ToolInput: c.Input, ToolUseID: c.ID, AgentID: c.AgentID, AgentType: c.AgentType}
	if p.Cwd == "" {
		p.Cwd = s.Dir
	}
	if len(p.ToolInput) == 0 {
		p.ToolInput = json.RawMessage("{}")
	}
	return encode(p)
}

// blockedBy starts the reason of a call a hook blocked.
const blockedBy = "blocked by a PreToolUse hook: "

// Check is the check of a session: every matching hook runs, all at once, and
// one that blocks wins. nil when there is no hook to run.
func (s *Set) Check(session Session) Check {
	if s == nil || len(s.groups) == 0 {
		return nil
	}
	return func(ctx context.Context, c Call) string {
		handlers := s.matching(c.Tool)
		if len(handlers) == 0 {
			return ""
		}
		in, err := c.payload(session)
		if err != nil {
			return blockedBy + "the call could not be written for the hooks: " + err.Error()
		}
		outcomes := make([]outcome, len(handlers))
		var wg sync.WaitGroup
		for i, h := range handlers {
			wg.Add(1)
			go func() {
				defer wg.Done()
				outcomes[i] = h.run(ctx, session.Dir, in)
			}()
		}
		wg.Wait()
		if ctx.Err() != nil { // a hook that was stopped has not said yes
			return blockedBy + "the turn was cancelled while a hook was checking the call"
		}
		var reasons []string
		for _, o := range outcomes {
			if o.blocked != "" {
				reasons = append(reasons, o.blocked)
			}
			for _, n := range o.notices {
				if session.Notify != nil {
					session.Notify(n)
				}
			}
		}
		if len(reasons) == 0 {
			return ""
		}
		return blockedBy + strings.Join(reasons, "\n")
	}
}
