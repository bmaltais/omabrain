package term

import (
	tea "charm.land/bubbletea/v2"

	"github.com/bmaltais/omabrain/internal/look"
)

// What the terminal adds so that a turn's report can be checked against what
// happened: git's own line under the last say, and the path of the transcript
// (docs/terminal.md, "The git line" and "The transcript").

// turnDone ends a turn and prints, as one block, how it ended (finishTurn),
// then the brains it used and git's line.
func (m *model) turnDone(d turnDoneMsg) tea.Cmd {
	if d.path != "" {
		m.lastTranscript = d.path
	}
	return m.seq(m.block(append(m.finishTurn(d), look.End(d.turn.Uses, d.git, m.cols, m.style)...)), m.saveTask())
}

// transcriptText is the output of /transcript: the file of the last request.
func (m *model) transcriptText() string {
	if m.lastTranscript == "" {
		return "no transcript yet: it is written for each request"
	}
	return m.lastTranscript
}
