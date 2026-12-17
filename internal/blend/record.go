package blend

import (
	"os"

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
// none. notice hears a failure to write it. Call End when the turn ends.
func (s *Set) BeginRecord(h transcript.Header, notice func(string)) *Record {
	return &Record{
		tr:  transcript.Start(s.opt.StateDir, h, act.Secrets(os.Environ(), s.Keys()), s.opt.Now(), notice),
		git: gitfact.Begin(h.Dir),
	}
}

// OnCall is the loop's act.Loop.OnCall.
func (r *Record) OnCall(c act.Call) { r.tr.OnCall(c) }

// End closes the transcript and returns its path ("" when there is none) and
// the git line ("" when the folder is not in a repository, or the turn
// changed nothing git can see).
func (r *Record) End(t act.Turn, err error) (transcriptPath, gitLine string) {
	r.tr.End(t, err)
	return r.tr.Path(), r.git.Line()
}
