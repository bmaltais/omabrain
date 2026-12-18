package term

// Session resume: --continue and /resume (docs/terminal.md, "Session resume").

import (
	"fmt"
	"slices"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/bmaltais/omabrain/internal/act"
	"github.com/bmaltais/omabrain/internal/look"
)

// resumePicker is the list of /resume, open in the live area in place of the
// input, as the picker of /model is.
type resumePicker struct {
	rows     []Saved // the last saved first
	cur, top int
}

// savedAgo is how long ago a task was saved, roughly.
func savedAgo(d time.Duration) string {
	switch {
	case d < time.Minute:
		return "just now"
	case d < time.Hour:
		return fmt.Sprintf("%dm ago", int(d/time.Minute))
	case d < 48*time.Hour:
		return fmt.Sprintf("%dh ago", int(d/time.Hour))
	}
	return fmt.Sprintf("%dd ago", int(d/(24*time.Hour)))
}

// describe is a saved task in one line: its size, its age and its first request.
func (m *model) describe(s Saved) string {
	n := "1 request"
	if s.Requests != 1 {
		n = fmt.Sprintf("%d requests", s.Requests)
	}
	first := strings.Join(strings.Fields(act.Plain(s.FirstRequest, false)), " ")
	return fmt.Sprintf("%s · %s · %s", n, savedAgo(m.cfg.Now().Sub(s.Updated)), first)
}

// adopt makes a saved task the session's task. The shell lines run since the
// last turn stay: they are not part of any task.
func (m *model) adopt(s Saved) {
	m.resetBrainSession()
	shell := m.task.Shell
	m.task = s.Task
	m.task.Shell = shell
	m.watch.Restore(s.Watch)
	m.taskID, m.taskDir = s.ID, s.Dir
	m.ctxIn, m.ctxWindow = 0, 0
}

// continueTask is --continue: it loads the newest task of the folder, and sets
// the notice that the banner is followed by.
func (m *model) continueTask() {
	if m.cfg.StateDir == "" {
		m.resumeNote = "--continue: there is no state folder, so no task was saved; starting a new task"
		return
	}
	s, ok, err := LoadTask(m.cfg.StateDir, m.dir)
	switch {
	case err != nil:
		m.resumeNote = "--continue: the saved tasks cannot be read (" + err.Error() + "); starting a new task"
	case !ok:
		m.resumeNote = "--continue: no saved task in this folder; starting a new task"
	default:
		m.adopt(s)
		m.resumeNote = "continuing the last task of this folder: " + m.describe(s)
	}
}

// saveTask writes the task at the end of a turn. It returns a notice when the
// file cannot be written, once.
func (m *model) saveTask() tea.Cmd {
	if m.cfg.StateDir == "" || m.task.Len() == 0 {
		return nil
	}
	dir := m.taskDir
	if dir == "" {
		dir = m.dir
	}
	s, err := SaveTask(m.cfg.StateDir, dir, m.taskID, &m.task, m.watch)
	if err != nil {
		if m.saveWarned {
			return nil
		}
		m.saveWarned = true
		return m.notice(look.Warn, "omabrain: the task cannot be saved: "+err.Error())
	}
	m.taskID, m.taskDir = s.ID, s.Dir
	return nil
}

// savedHere is the saved tasks of the folder other than the one in use.
func (m *model) savedHere() ([]Saved, error) {
	all, err := ListTasks(m.cfg.StateDir, m.dir)
	return slices.DeleteFunc(all, func(s Saved) bool { return m.taskID != "" && s.ID == m.taskID }), err
}

// openResume opens the picker of /resume, or says why it cannot.
func (m *model) openResume() tea.Cmd {
	if m.cfg.StateDir == "" {
		return m.notice(look.Warn, "omabrain: there is no state folder, so no task is saved")
	}
	rows, err := m.savedHere()
	switch {
	case err != nil:
		return m.notice(look.Warn, "omabrain: the saved tasks cannot be read: "+err.Error())
	case len(rows) == 0:
		return m.own(look.Text("no other saved task in this folder", max(m.cols-2, 1), false, m.style))
	}
	m.resuming = &resumePicker{rows: rows}
	m.scrollResume()
	return nil
}

// resumeListing is /resume as text, for -p: it has no picker.
func (m *model) resumeListing() string {
	if m.cfg.StateDir == "" {
		return "there is no state folder, so no task is saved"
	}
	rows, err := ListTasks(m.cfg.StateDir, m.dir)
	if err != nil {
		return "the saved tasks cannot be read: " + err.Error()
	}
	if len(rows) == 0 {
		return "no saved task in this folder"
	}
	lines := []string{"saved tasks of this folder, the last saved first:"}
	for _, s := range rows {
		lines = append(lines, "  "+m.describe(s))
	}
	return strings.Join(append(lines, "--continue (-c) starts with the first; /resume in the terminal picks one"), "\n")
}

// resume loads the picked task and tells which.
func (m *model) resume(s Saved) tea.Cmd {
	m.adopt(s)
	return m.own(look.Text("resumed: "+m.describe(s), max(m.cols-2, 1), false, m.style))
}

func (m *model) scrollResume() {
	p := m.resuming
	p.top, _, _, _ = window(len(p.rows), m.pickerFit(), p.top, p.cur)
}

// resumeKey handles a key while the picker of /resume is open.
func (m *model) resumeKey(msg tea.KeyPressMsg) tea.Cmd {
	p := m.resuming
	switch msg.String() {
	case "esc", "ctrl+c", "ctrl+g":
		m.resuming = nil
	case "up", "ctrl+p":
		p.cur = max(p.cur-1, 0)
	case "down", "ctrl+n":
		p.cur = min(p.cur+1, len(p.rows)-1)
	case "enter":
		m.resuming = nil
		return m.resume(p.rows[p.cur])
	}
	if m.resuming != nil {
		m.scrollResume()
	}
	return nil
}

// resumeView is the rows of the picker for the live area, which boxes them,
// as pickerView does.
func (m *model) resumeView() []string {
	p := m.resuming
	lines := make([]string, len(p.rows))
	for i, s := range p.rows {
		mark := "  "
		if i == p.cur {
			mark = "▸ "
		}
		lines[i] = ansi.Truncate(mark+m.describe(s), max(m.inner()-2, 10), "…")
	}
	top, slots, up, down := window(len(lines), m.pickerFit(), p.top, p.cur)
	rows := []string{look.PickerTitle("resume a saved task", m.style)}
	if up > 0 {
		rows = append(rows, look.PickerTitle(fmt.Sprintf("↑ %d more", top), m.style))
	}
	rows = append(rows, look.PickerRows(lines[top:top+slots], p.cur-top, m.style)...)
	if down > 0 {
		rows = append(rows, look.PickerTitle(fmt.Sprintf("↓ %d more", len(lines)-top-slots), m.style))
	}
	return rows
}
