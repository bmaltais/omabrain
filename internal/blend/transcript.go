package blend

import (
	"os"

	"github.com/bmaltais/omabrain/internal/act"
	"github.com/bmaltais/omabrain/internal/transcript"
)

// Transcript starts the file of one turn (docs/data-model.md, "Transcript") in
// the state folder. The values of the brains' keys and of the secret-looking
// variables of this process are redacted from it. A caller sets the returned
// writer's OnCall as the loop's, and ends it with End. With no state folder
// the writer is nil, which writes nothing.
func (s *Set) Transcript(h transcript.Header, notice func(string)) *transcript.Writer {
	return transcript.Start(s.opt.StateDir, h, act.Secrets(os.Environ(), s.Keys()), s.opt.Now(), notice)
}
