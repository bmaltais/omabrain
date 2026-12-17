package term

import tea "charm.land/bubbletea/v2"

// What the terminal adds so that a turn's report can be checked against what
// happened: git's own line under the last say, and the path of the transcript
// (docs/terminal.md, "The git line" and "The transcript").

// turnDone ends a turn: the turn's own end (finishTurn), then git's line.
func (m *model) turnDone(d turnDoneMsg) tea.Cmd {
	if d.path != "" {
		m.lastTranscript = d.path
	}
	end := m.finishTurn(d)
	if d.git == "" {
		return end
	}
	if end == nil {
		return m.println(d.git)
	}
	return m.seq(end, m.println(d.git))
}

// transcriptText is the output of /transcript: the file of the last request.
func (m *model) transcriptText() string {
	if m.lastTranscript == "" {
		return "no transcript yet: it is written for each request"
	}
	return m.lastTranscript
}
