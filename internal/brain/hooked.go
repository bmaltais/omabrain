package brain

import (
	"cmp"
	"encoding/json"
	"path/filepath"
	"strings"

	"github.com/bmaltais/omabrain/internal/hook"
)

// What the person's PreToolUse hooks are told of a native CLI's call. claude's
// calls are Claude Code's own, so they go as they are (feedClaude). An ACP CLI
// has names and inputs of its own: they are put in Claude Code's words, by the
// kind of the call, so that a hook written for Claude Code judges them too.

// hookCalls are the calls the hooks are asked about for an ACP call: one, or
// one for each file of a call that names several.
func (b *toolBook) hookCalls(c *ToolCall) []hook.Call {
	var in map[string]any
	raw := b.raw[c.ID]
	_ = json.Unmarshal(raw, &in)
	text := func(keys ...string) (string, bool) {
		for _, k := range keys {
			if v, ok := in[k].(string); ok {
				return v, true
			}
		}
		return "", false
	}
	use := func(tool string, input map[string]any) hook.Call {
		return hook.Call{Tool: tool, Input: hook.Input(input), ID: c.ID}
	}
	perFile := func(tool string, input map[string]any) []hook.Call {
		if len(c.Paths) == 0 {
			return []hook.Call{use(tool, input)}
		}
		out := make([]hook.Call, len(c.Paths))
		for i, p := range c.Paths {
			if !filepath.IsAbs(p) {
				p = filepath.Join(b.dir, p)
			}
			input["file_path"] = p
			out[i] = use(tool, input)
		}
		return out
	}
	switch c.Kind {
	case "execute":
		command, ok := text("command", "CommandLine", "cmd")
		if !ok {
			if words, list := in["command"].([]any); list {
				parts := make([]string, len(words))
				for i, w := range words {
					parts[i], _ = w.(string)
				}
				command = strings.Join(parts, " ")
			} else if json.Unmarshal(raw, &command) != nil {
				command = c.Title
			}
		}
		u := use("Bash", map[string]any{"command": command})
		u.Cwd, _ = text("cwd", "Cwd")
		return []hook.Call{u}
	case "read":
		return perFile("Read", map[string]any{})
	case "search":
		input := map[string]any{}
		if p, ok := text("pattern", "query", "Query"); ok {
			input["pattern"] = p
		}
		if len(c.Paths) > 0 {
			if p := c.Paths[0]; filepath.IsAbs(p) {
				input["path"] = p
			} else {
				input["path"] = filepath.Join(b.dir, p)
			}
		}
		return []hook.Call{use("Grep", input)}
	case "edit", "delete", "move": // Claude Code has no tool that deletes or moves: a guard of a path hears of an edit of it
		old, hasOld := text("old_string", "old_str", "Target")
		next, hasNew := text("new_string", "new_str", "Replacement")
		content, whole := text("content", "Content", "file_text")
		switch {
		case hasOld || hasNew:
			return perFile("Edit", map[string]any{"old_string": old, "new_string": next})
		case whole:
			return perFile("Write", map[string]any{"content": content})
		}
		patch, ok := text("diff", "patch", "input")
		if !ok {
			_ = json.Unmarshal(raw, &patch) // apply_patch: the input is the patch
		}
		if patch != "" {
			return perFile("Edit", map[string]any{"new_string": patch})
		}
		return perFile("Edit", map[string]any{})
	}
	name := cmp.Or(c.Tool, c.Kind, "other")
	if c.Kind == "fetch" {
		name = "WebFetch"
	}
	if in == nil {
		return []hook.Call{use(name, map[string]any{})}
	}
	return []hook.Call{{Tool: name, Input: raw, ID: c.ID}} // as the CLI wrote it
}

// agentType is the type of the sub-agent that makes the call id: the one its
// Agent call named. "" when the stream did not show which call that was.
func (b *toolBook) agentType(id string) string {
	parent := b.parent[id]
	if parent == "" {
		return ""
	}
	return cmp.Or(subagentInput(b.raw[parent], parent).Agent, "general-purpose")
}
