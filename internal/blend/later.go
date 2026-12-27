package blend

import (
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/bmaltais/omabrain/internal/act"
	"github.com/bmaltais/omabrain/internal/brain"
	"github.com/bmaltais/omabrain/internal/hook"
	"github.com/bmaltais/omabrain/internal/outcome"
	"github.com/bmaltais/omabrain/internal/route"
)

// Watch follows the turns of one task after they end, and appends what happens
// to them to the outcome log as later evidence (docs/routing.md, "Later
// evidence"). The terminal holds one for its task and ends it with /clear; -p
// has none, because nothing comes after its turn.
//
// A turn is followed when it passed and changed a file. Two things can then be
// said of it, each once:
//
//   - build_ok or build_fail: the first build or test command run in its
//     folder after it, by the person's shell line (Shell) or by the actions of
//     a later turn.
//   - reverted: at the next request, every file the turn changed is back to
//     its content before the turn (a partly reverted turn is left alone).
//   - corrected: the next turn that changed files was asked for with a request
//     that reads as a fix (isFixRequest) and changed a file this turn changed.
//
// A later turn that changed files ends the following of the turns before it:
// a build after it says something of its changes too. The content hashes live
// in memory, for as long as the task; a saved task (State) holds them in its
// own private file, so that a resumed task keeps its evidence. No file text is
// written anywhere. A nil *Watch does nothing.
type Watch struct {
	mu        sync.Mutex
	path      string // the outcome log; "" writes nothing
	now       func() time.Time
	pending   []*followed
	last      string // the brain that answered the task's last request and did not fail it
	lastModel string // and its model (an arm is a brain and a model)
	fixing    bool   // the task's latest request reads as a fix (isFixRequest)
}

// followed is a turn that is waiting for its evidence.
type followed struct {
	id, dir string
	before  map[string]string // each file it changed (absolute path): its hash before the turn
	checked bool              // the revert was looked at, at the request after it
	built   bool              // its build evidence is written
}

// NewWatch starts the following of a task.
func (s *Set) NewWatch() *Watch {
	if s == nil {
		return nil
	}
	w := &Watch{now: s.opt.Now}
	if s.opt.StateDir != "" {
		w.path = filepath.Join(s.opt.StateDir, LogName)
	}
	return w
}

// Reset forgets the turns it follows: the task is over (/clear).
func (w *Watch) Reset() {
	if w == nil {
		return
	}
	w.mu.Lock()
	w.pending = nil
	w.last, w.lastModel, w.fixing = "", "", false
	w.mu.Unlock()
}

// answered says which brain finished the task's last request ("" when it
// failed, or a brain failed it). The next request of the task starts from it
// (sticky): its prompt cache is warm.
func (w *Watch) answered(brain, model string) {
	if w == nil {
		return
	}
	w.mu.Lock()
	w.last, w.lastModel = brain, model
	w.mu.Unlock()
}

// sticky is the brain and model that answered the task's last request, or "".
func (w *Watch) sticky() (brain, model string) {
	if w == nil {
		return "", ""
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.last, w.lastModel
}

// Shell hears a line the person ran in the shell, in dir, with its exit code.
// The first build or test among them settles the turns that wait for one.
func (w *Watch) Shell(dir, line string, exit int) {
	if w == nil || !route.IsBuildCommand(line) {
		return
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	_ = w.build(dir, exit == 0) // a log that cannot be written is told by the turn's own line
}

// request hears that the person asked for something: a turn that is not back
// to what it was before has not been reverted, and will not be looked at again.
// The text is kept as a flag, for the turn this request starts: when it changes
// files that an earlier turn changed, and the text reads as a fix, the earlier
// turn was corrected (ended).
func (w *Watch) request(text string) {
	if w == nil {
		return
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	w.fixing = isFixRequest(text)
	keep := w.pending[:0]
	for _, f := range w.pending {
		if !f.checked {
			f.checked = true
			if f.reverted() {
				_ = w.note(f, outcome.Reverted)
				continue
			}
		}
		keep = append(keep, f)
	}
	w.pending = keep
}

// ended hears that a graded turn ended. cmds are the commands it ran, changed
// the files it changed with their hashes from before it, and res its grade.
func (w *Watch) ended(id, dir string, cmds []route.Command, changed map[string]string, res outcome.Result) error {
	if w == nil {
		return nil
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	var err error
	for _, c := range cmds { // the first build of the turn is a build after the earlier turns
		if route.IsBuildCommand(c.Line) {
			err = w.build(dir, c.Exit == 0)
			break
		}
	}
	if len(changed) == 0 {
		return err
	}
	if w.fixing {
		for _, f := range w.pending {
			if f.touchedBy(changed) {
				if nerr := w.note(f, outcome.CorrectedLater); err == nil {
					err = nerr
				}
			}
		}
	}
	w.pending = nil
	if res == outcome.OK && id != "" {
		w.pending = []*followed{{id: id, dir: dir, before: changed}}
	}
	return err
}

// build writes the build evidence of every turn that waits for it in dir.
func (w *Watch) build(dir string, ok bool) error {
	e := outcome.BuildFail
	if ok {
		e = outcome.BuildOK
	}
	var first error
	for _, f := range w.pending {
		if f.built || !related(f.dir, dir) {
			continue
		}
		f.built = true
		if err := w.note(f, e); err != nil && first == nil {
			first = err
		}
	}
	return first
}

func (w *Watch) note(f *followed, e outcome.Evidence) error {
	if w.path == "" {
		return nil
	}
	return outcome.AppendLater(w.path, f.id, e, w.now())
}

// reverted is true when every file the turn changed has its old content again.
func (f *followed) reverted() bool {
	for p, h := range f.before {
		if fileHash(p) != h {
			return false
		}
	}
	return true
}

// touchedBy is true when a turn that changed the files in changed changed one
// the followed turn changed too.
func (f *followed) touchedBy(changed map[string]string) bool {
	for p := range changed {
		if _, ok := f.before[p]; ok {
			return true
		}
	}
	return false
}

// related is true when a folder is the other or inside it: a build run in a
// folder of the project says something of a turn that worked at its root.
func related(a, b string) bool {
	a, b = filepath.Clean(a), filepath.Clean(b)
	return a == b || strings.HasPrefix(a, b+string(filepath.Separator)) || strings.HasPrefix(b, a+string(filepath.Separator))
}

// fileHash is a short hash of the content of the file at path, "" when it does
// not exist. A file that cannot be read has a hash of its own that no content
// has, so it is never taken for unchanged or for reverted.
func fileHash(path string) string {
	f, err := os.Open(path)
	if os.IsNotExist(err) {
		return ""
	}
	if err != nil {
		return "unreadable"
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "unreadable"
	}
	return hex.EncodeToString(h.Sum(nil)[:12])
}

// before keeps the hash of a file that an action is about to write or edit,
// the first time the turn touches it. It is the loop's OnAction.
func (t *Turn) before(a act.Action) {
	if t.opt.Watch == nil {
		return
	}
	switch a := a.(type) {
	case act.Write:
		t.hashBefore(a.Path)
	case act.Edit:
		t.hashBefore(a.Path)
	}
}

// beforeCall is before for a call a native brain begins: its own edit, delete or
// move, announced and awaiting omabrain's answer to its permission request, has
// not changed the file yet. It is the loop's OnTool.
func (t *Turn) beforeCall(res act.Result) {
	if n, ok := res.Action.(act.Native); ok && t.opt.Watch != nil && !res.Ended() {
		switch n.Call.Kind {
		case "edit", "delete", "move":
			for _, p := range n.Call.Paths {
				t.hashBefore(p)
			}
		}
	}
}

func (t *Turn) hashBefore(p string) {
	p = act.FS{Root: t.opt.Dir}.Abs(p)
	t.hashMu.Lock()
	defer t.hashMu.Unlock()
	if _, seen := t.hashes[p]; p == "" || seen {
		return
	}
	if t.hashes == nil {
		t.hashes = map[string]string{}
	}
	t.hashes[p] = fileHash(p)
}

// changed is the files the turn really changed, with their hashes from before.
func (t *Turn) changed() map[string]string {
	var out map[string]string
	t.hashMu.Lock()
	defer t.hashMu.Unlock()
	for p, h := range t.hashes {
		if fileHash(p) != h {
			if out == nil {
				out = map[string]string{}
			}
			out[p] = h
		}
	}
	return out
}

// Attach joins the turn to its record and its loop: the transcript's name is
// the turn's id in the outcome log, and the loop's actions are heard before
// they run, to keep the hashes of the files they change (only when the turn has
// a Watch). It gives the loop the person's hooks; a child turn has its parent's
// (runSubagent). It also tells the loop whether the turn is meant to change files
// (loop.Changes: a build or edit turn, not a chat one). Call it after
// BeginRecord and before loop.Run; rec may be nil.
func (t *Turn) Attach(rec *Record, loop *act.Loop) {
	t.id = rec.ID()
	loop.Changes = t.task != route.TaskChat // a build or edit turn is nudged once when it ends with no file changed
	if t.opt.Subagent {
		loop.InlineSubagents = true // the refusal is at once
		loop.OnSubagent = func(context.Context, brain.SubagentRequest) brain.SubagentResult {
			return brain.SubagentResult{Error: "nested child turns are disabled"}
		}
	} else {
		// A confined worker can write to the folder a hook runs in, and the hook
		// runs outside the sandbox: with a hook, the worker could get out.
		if !t.opt.Confined {
			loop.PreTool = t.set.hooks.Check(hook.Session{
				ID: cmp.Or(loop.SessionID, t.id), Transcript: rec.Path(), Dir: loop.Dir,
				Notify: func(line string) {
					if loop.OnNotice != nil {
						loop.OnNotice(line)
					}
				},
			})
		}
		loop.Agents = agentDefs(t.opt.Agents)
		loop.OnSubagent = func(ctx context.Context, request brain.SubagentRequest) brain.SubagentResult {
			return t.runSubagent(ctx, loop, request)
		}
	}
	if t.opt.Watch == nil {
		return
	}
	prev := loop.OnAction
	loop.OnAction = func(a act.Action) {
		t.before(a)
		if prev != nil {
			prev(a)
		}
	}
	prevTool := loop.OnTool
	loop.OnTool = func(res act.Result) {
		t.beforeCall(res)
		if prevTool != nil {
			prevTool(res)
		}
	}
}
