package term

// The replay of `omabrain --demo`: lines typed into the prompt as a person
// would type them, each when the one before it has finished
// (docs/terminal-look.md, "Demo mode"). A key of the person ends it.

import (
	"time"

	tea "charm.land/bubbletea/v2"
)

// The waits of a person at speed 1.
const (
	typeStep  = 60 * time.Millisecond  // between two characters
	linePause = 900 * time.Millisecond // before a line, and before its Enter
	// replayMin is the shortest wait, at speed 0 too: what the last line
	// printed must be on the screen before the next one is typed.
	replayMin = 50 * time.Millisecond
)

type replayMsg struct{}

// replayNext asks for the next step after d, divided by the replay's speed.
func (m *model) replayNext(d time.Duration) tea.Cmd {
	wait := replayMin
	if s := m.cfg.ReplaySpeed; s > 0 {
		wait = max(replayMin, time.Duration(float64(d)/s))
	}
	return m.after(wait, replayMsg{})
}

// replayStep types the next character of the line, or presses Enter on a line
// that is whole. It waits while the line before still runs.
func (m *model) replayStep() tea.Cmd {
	switch {
	case len(m.replay) == 0:
		return nil
	case m.running || m.submitting || m.shelling || m.bannerDue:
		return m.replayNext(0)
	}
	line := []rune(m.replay[0])
	if m.typed < len(line) {
		m.typed++
		if m.cfg.ReplaySpeed == 0 {
			m.typed = len(line)
		}
		m.ta.SetValue(string(line[:m.typed]))
		m.ta.MoveToEnd()
		if m.typed < len(line) {
			return m.replayNext(typeStep)
		}
		return m.replayNext(linePause)
	}
	m.replay, m.typed = m.replay[1:], 0
	if len(m.replay) == 0 {
		return m.submit()
	}
	return tea.Batch(m.submit(), m.replayNext(linePause))
}

// stopReplay ends the replay and takes a half-typed line of it out of the
// prompt, which is the person's from now.
func (m *model) stopReplay() {
	if m.typed > 0 {
		m.ta.Reset()
	}
	m.replay, m.typed = nil, 0
}
