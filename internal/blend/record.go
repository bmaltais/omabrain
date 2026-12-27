package blend

import (
	"context"
	"os"
	"path/filepath"
	"strings"

	"github.com/bmaltais/omabrain/internal/act"
	"github.com/bmaltais/omabrain/internal/gitfact"
	"github.com/bmaltais/omabrain/internal/transcript"
)

// Record is what one turn keeps so that its report can be checked: a
// transcript of every call to a brain (docs/data-model.md, "Transcript"), and
// git's own account of what the turn committed and left (docs/terminal.md,
// "The git line"). The -p mode and the terminal start one for each turn.
type Record struct {
	tr  *transcript.Writer
	git *gitfact.Watch
}

// BeginRecord starts the record of a turn that works in h.Dir. The transcript
// goes in the state folder, with the values of the brains' keys and of this
// process's secret-looking variables redacted; with no state folder there is
// none. notice hears a failure to write it. ctx is the turn's: git's calls end
// with it (internal/gitfact). The state folder is left out of git's account,
// because the turn itself writes in it. Call End when the turn ends.
//
// With confine, the turn's folder is the worker's to change, git's config,
// hooks and filters in it included: omabrain's git calls run in the sandbox of
// the confinement, read-only, and there are none when it cannot be made.
func (s *Set) BeginRecord(ctx context.Context, h transcript.Header, notice func(string), confine *act.Confine) *Record {
	r := &Record{tr: transcript.Start(s.opt.StateDir, h, act.Secrets(os.Environ(), s.Keys()), s.opt.Now(), notice)}
	switch {
	case confine == nil:
		r.git = gitfact.Begin(ctx, h.Dir, s.opt.StateDir)
	case confine.GitSandbox() != nil:
		r.git = gitfact.BeginIn(ctx, confine.GitSandbox(), h.Dir, s.opt.StateDir)
	}
	return r
}

// OnCall is the loop's act.Loop.OnCall.
func (r *Record) OnCall(c act.Call) { r.tr.OnCall(c) }

// End closes the transcript and returns its path ("" when there is none) and
// what git says the turn left (nil when the folder is not in a repository, the turn changed
// nothing git can see, git was too slow, or ctx has ended: a cancelled turn
// shows no line).
func (r *Record) End(ctx context.Context, t act.Turn, err error) (transcriptPath string, git *gitfact.Facts) {
	r.tr.End(t, err)
	return r.tr.Path(), r.git.Facts(ctx)
}

// Path is the transcript's file; "" when there is none (and for a nil Record).
func (r *Record) Path() string {
	if r == nil {
		return ""
	}
	return r.tr.Path()
}

// ID names the turn in the outcome log: the transcript's file name without its
// extension. "" when there is no transcript (and for a nil Record).
func (r *Record) ID() string {
	if r == nil {
		return ""
	}
	name := filepath.Base(r.tr.Path())
	if name == "." || name == string(filepath.Separator) {
		return ""
	}
	return strings.TrimSuffix(name, ".jsonl")
}

// StateDir is omabrain's state folder; "" when there is none.
func (s *Set) StateDir() string { return s.opt.StateDir }

// LatestTranscript is the file written last, by any omabrain; "" when there is
// none.
func (s *Set) LatestTranscript() string { return transcript.Latest(s.opt.StateDir) }
