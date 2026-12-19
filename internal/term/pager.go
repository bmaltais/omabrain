package term

import (
	"os"
	"os/exec"
	"strings"

	tea "charm.land/bubbletea/v2"

	"github.com/bmaltais/omabrain/internal/look"
)

// Ctrl+O (docs/terminal-look.md, decision 4): the whole last turn in a pager.
// The terminal folds a Run's output and an edit's diff; the pager shows what
// the brain saw. The turn is drawn again with nothing folded, into a private
// file of the state folder, and $PAGER shows the file through tea.Exec, so the
// terminal is handed over and comes back with the live area intact.

// defaultPager is what runs when PAGER is not set.
const defaultPager = "less -R"

// pagerDoneMsg ends the pager: it names the file to remove and the pager's
// command, for a notice when it failed.
type pagerDoneMsg struct {
	file, pager string
	err         error
}

// pager is the command of the environment's PAGER, a shell word list that the
// file is added to; it comes from the environment only.
func (m *model) pager() string {
	environ := os.Environ
	if m.cfg.Environ != nil {
		environ = m.cfg.Environ
	}
	for _, kv := range environ() {
		if v, ok := strings.CutPrefix(kv, "PAGER="); ok && strings.TrimSpace(v) != "" {
			return v
		}
	}
	return defaultPager
}

// page writes the last turn, or the turn so far while one runs, unfolded to a
// file and runs the pager on it.
func (m *model) page() tea.Cmd {
	if len(m.turnRounds) == 0 {
		return m.notice(look.Warn, "ctrl+o: no request yet, nothing to page")
	}
	var lines []string
	for _, r := range m.turnRounds {
		lines = append(lines, look.Whole(r, m.cols, m.style.Unlinked())...)
	}
	return m.pageLines(lines)
}

// pageLines writes lines to a file of the state folder and runs the pager on it,
// for Ctrl+O of a turn and of one of its subagents (subagents.go).
func (m *model) pageLines(lines []string) tea.Cmd {
	dir := m.cfg.Brains.StateDir()
	if dir != "" {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			return m.notice(look.Fail, "ctrl+o: "+err.Error())
		}
	}
	f, err := os.CreateTemp(dir, "pager-*.txt") // mode 0600
	if err != nil {
		return m.notice(look.Fail, "ctrl+o: "+err.Error())
	}
	_, err = f.WriteString(strings.Join(lines, "\n") + "\n")
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		os.Remove(f.Name())
		return m.notice(look.Fail, "ctrl+o: "+err.Error())
	}
	pager := m.pager()
	c := exec.Command("sh", "-c", pager+` "$1"`, "pager", f.Name())
	c.Dir = m.dir
	return m.exec(c, func(err error) tea.Msg { return pagerDoneMsg{f.Name(), pager, err} })
}

// finishPager removes the file, and says when the pager did not run or failed:
// a missing pager is a notice, not a crash.
func (m *model) finishPager(d pagerDoneMsg) tea.Cmd {
	os.Remove(d.file)
	if d.err == nil {
		return nil
	}
	return m.notice(look.Warn, "ctrl+o: the pager failed ("+d.pager+"): "+d.err.Error()+"; set PAGER to another")
}
