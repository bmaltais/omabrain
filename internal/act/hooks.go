package act

import (
	"context"
	"fmt"
	"path/filepath"
	"sync/atomic"

	"github.com/bmaltais/omabrain/internal/hook"
)

// uses numbers the actions put to the hooks, for their tool_use_id.
var uses atomic.Int64

// blocked asks the hooks about an action before it runs: "" when it may run. A
// subagent action is put to none: the router picks the child's model, so there
// is nothing of it for a hook to judge.
func (l *Loop) blocked(ctx context.Context, a Action) string {
	if l.PreTool == nil {
		return ""
	}
	abs := func(p string) string {
		if at, ok := l.Tools.(Locator); ok {
			return at.Abs(p)
		}
		if filepath.IsAbs(p) {
			return filepath.Clean(p)
		}
		return filepath.Join(l.Dir, p)
	}
	var (
		tool, cwd string
		in        = map[string]any{} // Claude Code's names for the fields
	)
	switch a := a.(type) {
	case Read:
		tool, in["file_path"] = "Read", abs(a.Path)
		if a.From > 0 {
			in["offset"] = a.From
		}
		if a.Lines > 0 {
			in["limit"] = a.Lines
		}
	case Edit:
		tool, in["file_path"], in["old_string"], in["new_string"] = "Edit", abs(a.Path), a.Old, a.New
	case Write:
		tool, in["file_path"], in["content"] = "Write", abs(a.Path), a.Text
	case Search:
		tool, in["pattern"] = "Grep", a.Pattern
		if a.Path != "" {
			in["path"] = abs(a.Path)
		}
	case Run:
		tool, in["command"] = "Bash", a.Cmd
		if a.Timeout > 0 {
			in["timeout"] = a.Timeout * 1000 // milliseconds
		}
		if a.Cwd != "" {
			cwd = abs(a.Cwd)
		}
	default:
		return ""
	}
	return l.PreTool(ctx, hook.Call{Tool: tool, Input: hook.Input(in), Cwd: cwd, ID: fmt.Sprintf("omabrain-%d", uses.Add(1))})
}
