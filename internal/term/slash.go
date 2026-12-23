package term

// The "/name text" lines, read the same way by the terminal and by -p
// (docs/terminal.md, "Commands").

import (
	"fmt"
	"slices"
	"strings"
	"unicode"

	tea "charm.land/bubbletea/v2"

	"github.com/bmaltais/omabrain/internal/blend"
	"github.com/bmaltais/omabrain/internal/layer"
	"github.com/bmaltais/omabrain/internal/look"
	"github.com/bmaltais/omabrain/internal/modelfact"
)

// Slash is what a line that may start with "/" asks for: a command of
// omabrain, or a request for a brain, with a pin, a skill or an effort.
type Slash struct {
	Command, Arg string      // a command of omabrain; Command is "" for a request
	Request      string      // the request, without what was read off its front
	Pin          string      // the role or brain of /NAME
	Skill        layer.Skill // the skill of /NAME; its Name is "" for none
	Effort       string      // the effort of /effort LEVEL, for this request alone
	Problem      string      // why the line cannot run; "" when it can
}

// ParseLine reads a line as the terminal does, with the commands of omabrain,
// the roles and brains of set and the skills that composer last loaded. Wait
// for set's discovery first, or a found brain is not known yet.
func ParseLine(line string, set *blend.Set, composer *layer.Composer) Slash {
	lk := pinLookup{layer.System{Commands: CommandNames}, set, composer}
	return parseSlash(line, lk, set.SlashNames(), composer.Skill)
}

// parseSlash is ParseLine on the parts it needs. A line that is no command of
// lk is a request as it stands.
func parseSlash(line string, lk layer.Lookup, names []string, skill func(string) (layer.Skill, bool)) Slash {
	d := layer.Classify(line, lk)
	switch {
	case d.Kind == layer.Unknown:
		return Slash{Problem: unknownCommand(d.Name)}
	case d.Kind != layer.Command:
		return Slash{Request: line}
	case d.Name == "effort" && d.Text != "":
		return parseEffort(d.Text, lk, names, skill)
	case slices.Contains(CommandNames, d.Name):
		return Slash{Command: d.Name, Arg: d.Text}
	case slices.Contains(names, d.Name): // a role or brain wins over a skill
		if d.Text == "" {
			return Slash{Problem: "usage: /" + d.Name + " request   (runs the request on " + d.Name + ")"}
		}
		return Slash{Request: d.Text, Pin: d.Name}
	}
	if sk, ok := skill(d.Name); ok {
		return Slash{Request: d.Text, Skill: sk}
	}
	return Slash{Request: line} // the skill went away since the classification
}

// unknownCommand is the notice for a "/word" that is no command, role, brain or
// skill: the line goes to no brain.
func unknownCommand(name string) string {
	msg := "unknown command /" + name + " (see /help)"
	if hint := modelfact.RetiredHint(name); hint != "" {
		msg += ": " + hint
	}
	return msg
}

// modelLine is the line `/model` or `/model NAME`: alone it opens the picker.
func (m *model) modelLine(arg string) tea.Cmd {
	if arg == "" {
		m.openPicker()
		return nil
	}
	text, err := m.selectModel(arg)
	if err != nil {
		return m.notice(look.Warn, err.Error())
	}
	return m.own([]string{text})
}

// parseEffort reads what follows "/effort ": a level, then the request, which
// may itself start with the /NAME of a role, brain or skill.
func parseEffort(text string, lk layer.Lookup, names []string, skill func(string) (layer.Skill, bool)) Slash {
	level, rest := text, ""
	if i := strings.IndexFunc(text, unicode.IsSpace); i >= 0 {
		level, rest = text[:i], strings.TrimSpace(text[i:])
	}
	if level != "default" && !slices.Contains(modelfact.Efforts, level) {
		return Slash{Problem: fmt.Sprintf("unknown effort %q (want one of %s, or default)", level, strings.Join(modelfact.Efforts, ", "))}
	}
	if rest == "" { // a level alone is for the session
		return Slash{Command: "effort", Arg: level}
	}
	if level == "default" {
		return Slash{Problem: "/effort default sets the session's effort back: it takes no request (say a level to run one at it)"}
	}
	switch d := layer.Classify(rest, lk); d.Kind {
	case layer.Shell:
		return Slash{Problem: "/effort goes before a brain request, not before a shell line"}
	case layer.Brain:
		return Slash{Request: d.Text, Effort: level}
	}
	s := parseSlash(rest, lk, names, skill)
	switch {
	case s.Command != "" || s.Effort != "":
		return Slash{Problem: "/effort goes before a request, not before a command of omabrain"}
	case s.Problem == "":
		s.Effort = level
	}
	return s
}

// effortLine is `/effort LEVEL`: the effort of every request from the next
// one (the running one has its own), over --effort. "default" sets it back to
// the role's effort, else the brain's own.
func (m *model) effortLine(level string) tea.Cmd {
	text := "effort: back to the role's, else the brain's own default, from the next request"
	m.cfg.Effort = ""
	if level != "default" {
		m.cfg.Effort = level
		text = "effort: " + level + " for every request from the next one (/effort default sets it back)"
	}
	return m.own(look.Text(text, max(m.cols-2, 1), false, m.style))
}

// effortText is the output of /effort: the effort the next request asks for,
// and where it comes from.
func (m *model) effortText() string {
	var out string
	if m.cfg.Effort != "" {
		out = "effort: " + m.cfg.Effort + " for every request (--effort or /effort LEVEL)"
	} else {
		out = "effort: none set (--effort or /effort LEVEL); a request takes its role's effort, else the brain's own default"
		for _, line := range m.cfg.Brains.RoleEfforts() {
			out += "\n" + line
		}
	}
	return out + "\n/effort LEVEL request sets it for one request, /effort LEVEL alone for the session, /effort default undoes it (" + strings.Join(modelfact.Efforts, ", ") + ")"
}

// Output runs a command of omabrain with no terminal, for -p: it is what a
// terminal that has just started would print. /transcript names the newest
// file there is, as that terminal has no request of its own. /model NAME has no
// session to pin, so it is read and told, and a name that is not known is an
// error.
func Output(cfg Config, command, arg string) (string, error) {
	m := newModel(cfg)
	switch {
	case command == "brains" && arg == "refresh":
		cfg.Brains.Refresh()
		return "brains refreshed\n" + m.report(), nil
	case command == "exit" || command == "quit":
		return "", nil // nothing to leave: -p has no terminal
	case command == "transcript":
		m.lastTranscript = cfg.Brains.LatestTranscript()
	case command == "model" && arg != "":
		text, err := m.selectModel(arg)
		return text + " (-p has no session: --brain or --model pins a request)", err
	}
	return m.command(command), nil
}
