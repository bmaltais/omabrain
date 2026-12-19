// Package look draws what the terminal prints of a turn (docs/terminal-look.md,
// "Elements"): the answer and the actions of a round, omabrain's notices, the
// footer and the git line. It takes data and returns lines. A line may be wider
// than the terminal, which then wraps it; the terminal's print seam makes it
// safe to print (term.fit). All text that omabrain did not write is made plain
// here before it is styled, so that it cannot colour or hide a line.
package look

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/charmbracelet/x/ansi"

	"github.com/bmaltais/omabrain/internal/act"
	"github.com/bmaltais/omabrain/internal/brain"
	"github.com/bmaltais/omabrain/internal/gitfact"
)

// Style is the SGR parameters of each name of the palette, all of them among
// the terminal's 16 colours, so that its theme recolours everything. edge is the
// dim accent of the lines at the left of a block.
// links says whether the style draws terminal hyperlinks (link.go).
type Style struct {
	dim, bold, accent, edge, green, red, yellow, cyan, magenta string
	links                                                      bool
}

var (
	// Colour is the palette. The accent is blue, which is the accent of most
	// Omarchy themes.
	Colour = Style{dim: "2", bold: "1", accent: "34", edge: "2;34", green: "32", red: "31", yellow: "33", cyan: "36", magenta: "35", links: true}
	// Plain is its twin: the same glyphs, no SGR and no link.
	Plain = Style{}
)

// For is the style for an output that is a terminal or not, and for the value
// of NO_COLOR.
func For(terminal bool, noColor string) Style {
	if terminal && noColor == "" {
		return Colour
	}
	return Plain
}

// Unlinked is the style without terminal hyperlinks, for text that goes to a
// file.
func (s Style) Unlinked() Style {
	s.links = false
	return s
}

// blankStart is the empty lines a text starts with.
var blankStart = regexp.MustCompile(`^\s*\n`)

// Round is what a round prints: the answer under "●", then a block for each
// action with its result, each block after a line of the gutter alone and
// behind the gutter of the brain's words. A round that said and did nothing has none.
func Round(r act.Round, cols int, st Style) []string { return round(r, cols, st, false, false) }

// RoundShown is Round for a transcript drawn again each frame. A native call
// is included, because nothing has already printed it. The child view uses it.
func RoundShown(r act.Round, cols int, st Style) []string {
	return round(r, cols, st, false, true)
}

// Whole is Round with nothing folded: every head in full, each output and
// diff to its last line. The pager shows it (Ctrl+O).
func Whole(r act.Round, cols int, st Style) []string { return round(r, cols, st, true, false) }

func round(r act.Round, cols int, st Style, full, keepStreamed bool) []string {
	var out []string
	block := func(lines []string) {
		out = append(append(out, edged("▎", []string{""}, st)...), edged("▎", lines, st)...)
	}
	if full {
		if model := roundModel(r); model != "" {
			block([]string{paint(st.dim, "model: "+flat(model))})
		}
	}
	// The first line keeps its indent, which a list or code needs.
	say := blankStart.ReplaceAllString(strings.TrimRight(act.Plain(r.Answer.Say, false), " \t\n"), "")
	if say != "" {
		block(answer(say, cols-2, st))
	}
	for _, res := range r.Results {
		if res.Streamed() && !full && !keepStreamed {
			continue // drawn as it ran (Tool): the pager and RoundShown draw it again
		}
		block(action(res, cols-2, st, full))
	}
	return out
}

// Tool is the block of one call that a native brain ran, drawn when it ends,
// as a round draws its actions.
func Tool(res act.Result, cols int, st Style) []string {
	return append(edged("▎", []string{""}, st), edged("▎", action(res, cols-2, st, false), st)...)
}

// Pending is an action that has started and not finished. An empty result
// would read as success: a run says exit 0, a write says its line count.
func Pending(a act.Action, cols int, st Style) []string {
	verb, target := head(act.Result{Action: a}, st)
	room := max(cols-4, 2)
	lines := atMost(wrapAt(room, room, true, append([]span{{st.bold, verb, ""}, {"", " ", ""}}, target...)...), headLines, room)
	out := hang(st.accent, "●", lines)
	out = append(out, "  "+join([]span{{st.dim, "⎿ ", ""}, {st.dim, "running", ""}}))
	return append(edged("▎", []string{""}, st), edged("▎", out, st)...)
}

// answer is a brain's words, their markdown drawn, two cells in from the edge.
func answer(say string, cols int, st Style) []string {
	return hang(st.accent, "●", markdown(strings.Split(untab(say), "\n"), cols-2, "", 0, st))
}

// action is one action: its head, the "⎿" line of its result, for an edit its
// diff, and for a run the end of its output.
func action(res act.Result, cols int, st Style, full bool) []string {
	verb, target := head(res, st)
	// A long head is wrapped here, so that the gutter goes on beside it, and it
	// hangs under its text: a word wider than the line is cut by cells, so that
	// no piece is left for the terminal to wrap back to the first column. A head
	// of more than headLines lines ends in "…", put after the wrap so that it
	// is never split from its word.
	room := max(cols-2, 2)
	lines := wrapAt(room, room, true, append([]span{{st.bold, verb, ""}, {"", " ", ""}}, target...)...)
	if !full {
		lines = atMost(lines, headLines, room)
	}
	out := hang(st.accent, "●", lines)
	if child, ok := subagentResult(res); ok {
		return append(out, subagentOutput(child, cols, st, full)...)
	}
	under := func(spans ...span) {
		out = append(out, "  "+join(append([]span{{st.dim, "⎿ ", ""}}, spans...)))
	}
	if !res.OK() {
		under(span{st.red, "failed: " + flat(res.Failure()), ""})
		return out
	}
	switch a := res.Action.(type) {
	case act.Read:
		n, cut := res.Count()
		under(span{st.dim, act.Counted(n, cut, "line", "lines"), ""})
	case act.Search:
		if res.Output == act.NoMatches {
			under(span{st.dim, act.NoMatches, ""})
			break
		}
		n, cut := res.Count()
		under(span{st.dim, act.Counted(n, cut, "match", "matches"), ""})
	case act.Edit:
		count, lines := diff(res.Edited, st, full)
		under(span{st.dim, count, ""})
		out = append(out, lines...)
	case act.Write:
		note := "new file"
		if was, ok := res.Replaced(); ok {
			note = "was " + was
		}
		under(span{st.dim, act.Counted(act.LineCount(a.Text), false, "line", "lines") + ", " + note, ""})
	case act.Native:
		if res.Action.Kind() != "run" {
			under(span{st.dim, res.Note(), ""})
			break
		}
		out = append(out, runOutput(res, under, cols, st, full)...)
	case act.Run:
		out = append(out, runOutput(res, under, cols, st, full)...)
	}
	if full {
		out = append(out, whole(res)...)
	}
	return out
}

func roundModel(r act.Round) string {
	switch {
	case r.Brain == "":
		return r.Model
	case r.Model == "" || r.Model == r.Brain:
		return r.Brain
	default:
		return r.Brain + "/" + r.Model
	}
}

func subagentResult(res act.Result) (*brain.SubagentResult, bool) {
	if res.Subagent != nil {
		return res.Subagent, true
	}
	native, ok := res.Action.(act.Native)
	if !ok || native.Call.Subagent == nil || native.Call.Subagent.Result == nil {
		return nil, false
	}
	return native.Call.Subagent.Result, true
}

func subagentOutput(child *brain.SubagentResult, cols int, st Style, full bool) []string {
	var out []string
	under := func(colour, text string) {
		lines := wrapAt(max(cols-2, 1), max(cols-4, 1), true,
			span{st.dim, "⎿ ", ""}, span{colour, flat(text), ""})
		for i, line := range lines {
			if i == 0 {
				out = append(out, "  "+line)
			} else {
				out = append(out, "    "+line)
			}
		}
	}
	route := child.Brain
	if child.Model != "" {
		if route != "" && route != child.Model {
			route += "/"
		}
		route += child.Model
	}
	if route == "" {
		route = "unknown brain"
	}
	status := "routed to " + route
	if child.BackgroundRequested {
		status += " · background requested; ran inline to return the summary"
	}
	if child.Error != "" {
		status += " · failed: " + child.Error
	}
	colour := st.dim
	if child.Error != "" {
		colour = st.red
	}
	under(colour, status)
	if summary := strings.TrimSpace(act.Plain(child.Summary, false)); summary != "" {
		lines := strings.Split(untab(summary), "\n")
		if !full && len(lines) > 4 {
			hidden := len(lines) - 4
			lines = append(lines[:4], fmt.Sprintf("… +%d lines (ctrl+o)", hidden))
		}
		out = append(out, "    "+paint(st.dim, "Summary:"))
		for _, line := range markdown(lines, max(cols-4, 1), "", 0, st) {
			out = append(out, "    "+line)
		}
	}
	out = append(out, subagentList("Changed files", child.ChangedPaths, max(cols-4, 1), st.cyan, st, full, 4)...)
	var commands []string
	for _, command := range child.Commands {
		commands = append(commands, fmt.Sprintf("%s · exit %d", command.Line, command.Exit))
	}
	out = append(out, subagentList("Commands", commands, max(cols-4, 1), "", st, full, 4)...)
	return out
}

func subagentList(label string, values []string, width int, colour string, st Style, full bool, limit int) []string {
	if len(values) == 0 {
		return nil
	}
	hidden := 0
	if !full && len(values) > limit {
		hidden = len(values) - limit
		values = values[:limit]
	}
	out := []string{"    " + paint(st.dim, label+":")}
	for _, value := range values {
		for _, line := range wrapAt(width, width, true, span{colour, flat(value), ""}) {
			out = append(out, "    "+line)
		}
	}
	if hidden > 0 {
		out = append(out, fmt.Sprintf("    %s (ctrl+o)", paint(st.dim, fmt.Sprintf("… +%d more", hidden))))
	}
	return out
}

// runOutput is the "exit N · time" line of a command's result, which it puts
// under the head by under, and the end of its output.
func runOutput(res act.Result, under func(...span), cols int, st Style, full bool) []string {
	code, _ := res.Exit()
	colour := st.green
	if code != 0 {
		colour = st.red
	}
	under(span{colour, "exit " + strconv.Itoa(code), ""}, span{st.dim, " · " + took(res.Elapsed), ""})
	// The output is a preview (ctrl+o shows it whole): each line is cut to
	// the width, tabs expanded first so that the cut is by cells, and none is
	// left for the terminal to wrap back to the first column.
	keep := act.DetailLines
	if full {
		keep = everything
	}
	shown, hidden := res.Tail(keep)
	preview := max(cols-4, 1)
	var out []string
	if hidden > 0 {
		out = append(out, "    "+paint(st.dim, ansi.Truncate(act.Hidden(hidden)+" (ctrl+o)", preview, "…")))
	}
	for _, line := range shown {
		text := untab(line)
		if !full {
			text = ansi.Truncate(text, preview, "…")
		}
		out = append(out, "    "+text)
	}
	return out
}

// everything is more lines than any output has.
const everything = 1 << 30

// whole is what a read or a search returned, under its line, for a view with
// nothing folded: the terminal shows only its count.
func whole(res act.Result) []string {
	switch res.Action.(type) {
	case act.Read, act.Search:
	default:
		return nil
	}
	if res.Output == act.NoMatches {
		return nil
	}
	var out []string
	for _, line := range strings.Split(strings.TrimRight(untab(act.Plain(res.Output, false)), "\n"), "\n") {
		out = append(out, "    "+line)
	}
	return out
}

// headLines is the most lines of an action's head: the rest is cut with "…".
const headLines = 3

// atMost keeps the first n of lines. When some are left out, the last one kept
// ends in "…", in the room it has, so that the cut is one cell and whole.
func atMost(lines []string, n, room int) []string {
	if len(lines) <= n {
		return lines
	}
	lines = lines[:n]
	// One cell is kept for the ellipsis, also when the line fills its room.
	lines[n-1] = strings.TrimRight(ansi.Truncate(lines[n-1], room-1, ""), " ") + "…"
	return lines
}

// head is the verb of an action and its target, with paths coloured, and
// linked to the file when the action ran and the tools knew where it is.
func head(res act.Result, st Style) (verb string, target []span) {
	link := ""
	if res.OK() {
		link = st.file(res.Abs)
	}
	path := func(p string) span { return span{st.cyan, flat(p), link} }
	switch a := res.Action.(type) {
	case act.Read:
		return "Read", []span{path(a.Path)}
	case act.Edit:
		return "Edit", []span{path(a.Path)}
	case act.Write:
		return "Write", []span{path(a.Path)}
	case act.Search:
		target = []span{{"", `"` + flat(a.Pattern) + `"`, ""}}
		if a.Path != "" {
			target = append(target, span{"", " in ", ""}, path(a.Path))
		}
		return "Search", target
	case act.Run:
		return "Run", []span{{"", flat(a.Cmd), ""}}
	case act.Native:
		verb := strings.ToUpper(a.Kind()[:1]) + a.Kind()[1:]
		if len(a.Call.Paths) > 0 && a.Kind() != "run" {
			return verb, []span{path(act.Target(a))}
		}
		return verb, []span{{"", flat(act.Target(a)), ""}}
	}
	return flat(res.Action.Kind()), []span{{"", flat(act.Target(res.Action)), ""}}
}

// Mark is the kind of a notice.
type Mark int

const (
	Warn    Mark = iota // "!": a fallback, a warning
	Fail                // "✗": a request that failed
	Stopped             // "⎿": a request the person stopped
	Note                // "·": what is going on, dim: a check runs in the background
)

// Notice is a line of omabrain's own for each line of text, with its mark.
func Notice(m Mark, text string, cols int, st Style) []string {
	mark, colour := "!", st.yellow
	switch m {
	case Fail:
		mark, colour = "✗", st.red
	case Stopped:
		mark, colour = "⎿", st.dim
	case Note:
		mark, colour = "·", st.dim
	}
	var out []string
	for _, line := range strings.Split(untab(act.Plain(text, false)), "\n") {
		if strings.TrimSpace(line) != "" {
			out = append(out, hang(colour, mark, wrap(cols-4, span{colour, line, ""}))...)
		}
	}
	return edged("│", out, st)
}

// End closes a turn after an empty line: a line for each brain it used, then
// git's, behind the side and the corner of the frame. A turn with neither has
// none.
func End(uses []act.Use, git *gitfact.Facts, cols int, st Style) []string {
	lines := footer(uses, cols, st)
	if git != nil {
		lines = append(lines, gitLine(*git, cols, st)...)
	}
	if len(lines) == 0 {
		return nil
	}
	last := len(lines) - 1
	out := append([]string{""}, edged("│", lines[:last], st)...)
	return append(out, edged("╰", lines[last:], st)...)
}

// footer names every brain a turn used, with what each did. A brain that
// answered nothing and cost nothing is named on the line of the one that took
// over.
func footer(uses []act.Use, cols int, st Style) []string {
	var lines, after []string
	for _, u := range uses {
		if u.Rounds == 0 && u.TokensIn == 0 && u.TokensOut == 0 && u.CostUSD == 0 {
			name := u.Brain
			if u.Failed != "" {
				name += " (" + u.Failed + ")"
			}
			after = append(after, name)
			continue
		}
		name := u.Brain
		if u.Model != "" && u.Model != u.Brain {
			name += " " + u.Model
		}
		if len(after) > 0 {
			name += " after " + strings.Join(after, ", ")
			after = nil
		}
		if u.Failed != "" {
			name += " · failed: " + u.Failed
		}
		lines = append(lines, fmt.Sprintf("%s · %s · %s · %s in / %s out · $%.4f", name,
			act.Counted(u.Rounds, false, "round", "rounds"), Seconds(u.Time), thousands(u.TokensIn), thousands(u.TokensOut), u.CostUSD))
	}
	if len(lines) == 0 {
		return nil
	}
	if len(after) > 0 {
		lines = append(lines, "then tried "+strings.Join(after, ", "))
	}
	var out []string
	for _, line := range lines {
		out = append(out, wrap(cols-2, span{st.dim, flat(line), ""})...)
	}
	return out
}

// gitLine is git's own line about a turn.
func gitLine(f gitfact.Facts, cols int, st Style) []string {
	commits, subjects, left := f.Parts()
	made, rest := st.dim, st.dim
	switch {
	case f.MovedFrom != "":
		made = st.yellow
	case f.NewCommits > 0:
		made = st.green
	}
	if f.Uncommitted > 0 {
		rest = st.yellow
	}
	return wrap(cols-2, span{st.bold, "git:", ""}, span{st.dim, " ", ""}, span{made, commits, ""},
		span{st.dim, flat(subjects) + ", ", ""}, span{rest, left, ""})
}

// Seconds is a time in whole seconds, "52s" or "1m05s".
func Seconds(d time.Duration) string {
	s := int(d.Round(time.Second).Seconds())
	if s < 60 {
		return fmt.Sprintf("%ds", s)
	}
	return fmt.Sprintf("%dm%02ds", s/60, s%60)
}

// took is the time of an action, with tenths under a minute.
func took(d time.Duration) string {
	if d < time.Minute {
		return fmt.Sprintf("%.1fs", d.Seconds())
	}
	return Seconds(d)
}

// thousands is a token count, "18.2k" from a thousand up.
func thousands(n int) string {
	if n < 1000 {
		return strconv.Itoa(n)
	}
	return fmt.Sprintf("%.1fk", float64(n)/1000)
}

// flat is text omabrain did not write, plain and on one line.
func flat(s string) string {
	return strings.ReplaceAll(untab(act.Plain(s, false)), "\n", " ")
}

// untab writes tabs as spaces to stops of 8 cells, counted from the start of
// the text, so that what is indented later keeps its columns.
func untab(s string) string {
	var b strings.Builder
	at := 0
	for _, r := range s {
		switch r {
		case '\t':
			n := 8 - at%8
			b.WriteString(strings.Repeat(" ", n))
			at += n
		case '\n':
			b.WriteRune(r)
			at = 0
		default:
			b.WriteRune(r)
			at += ansi.WcWidth.StringWidth(string(r))
		}
	}
	return b.String()
}

// hang puts the mark before the first line and indents the rest under it.
func hang(colour, mark string, lines []string) []string {
	for i, line := range lines {
		switch {
		case i == 0:
			lines[i] = paint(colour, mark) + " " + line
		case line != "":
			lines[i] = "  " + line
		}
	}
	return lines
}

// span is text of one colour.
type span struct{ code, text, link string }

func paint(code, s string) string {
	if code == "" || s == "" {
		return s
	}
	return "\x1b[" + code + "m" + s + "\x1b[m"
}

// join paints the spans, those of one colour and one link together. A link
// ends with its line, and the next line of a wrapped one opens it again, as each
// line is joined by itself.
func join(spans []span) string {
	var out, run strings.Builder
	for i, s := range spans {
		run.WriteString(s.text)
		if i+1 == len(spans) || spans[i+1].code != s.code || spans[i+1].link != s.link {
			out.WriteString(linked(s.link, paint(s.code, run.String())))
			run.Reset()
		}
	}
	return out.String()
}

// wrap breaks the spans into lines of at most width cells, at spaces only, and
// colours each line by itself. A word that is wider stays whole, for the
// terminal to wrap, so that a path or a command can be copied.
func wrap(width int, spans ...span) []string { return wrapAt(width, width, false, spans...) }

// wrapAt is wrap with a first line of its own width: text that follows a
// prefix on its first line is narrower there than on the lines that hang. With
// cut, a word wider than its line is cut by cells into pieces that fill whole
// lines, so that each piece hangs; without it the word stays whole, for the
// terminal to wrap.
func wrapAt(first, width int, cut bool, spans ...span) []string {
	var lines []string
	var line, word, gap []span
	used, wordWidth, gapWidth := 0, 0, 0
	place := func() {
		if len(word) == 0 {
			return
		}
		limit := width
		if len(lines) == 0 {
			limit = first
		}
		fresh := limit // the room of the line the word would start
		if used > 0 {
			fresh = width
		}
		if cut && wordWidth > fresh {
			if used > 0 {
				lines = append(lines, join(line))
				line, used, gap, gapWidth = nil, 0, nil, 0
			}
			for wordWidth > fresh {
				var head []span
				head, word = cutSpans(word, fresh)
				lines = append(lines, join(head))
				wordWidth, fresh = wordWidth-fresh, width
			}
			limit = fresh
		}
		if used > 0 && used+gapWidth+wordWidth > limit {
			lines = append(lines, join(line))
			line, used = nil, 0
		} else {
			line, used = append(line, gap...), used+gapWidth
		}
		line, used = append(line, word...), used+wordWidth
		word, gap, wordWidth, gapWidth = nil, nil, 0, 0
	}
	for _, s := range spans {
		for text := s.text; text != ""; {
			if n := strings.IndexByte(text, ' '); n != 0 {
				if n < 0 {
					n = len(text)
				}
				word = append(word, span{s.code, text[:n], s.link})
				wordWidth += ansi.WcWidth.StringWidth(text[:n])
				text = text[n:]
				continue
			}
			place()
			n := len(text) - len(strings.TrimLeft(text, " "))
			gap, gapWidth = append(gap, span{s.code, text[:n], s.link}), gapWidth+n
			text = text[n:]
		}
	}
	place()
	return append(lines, join(line))
}

// cutSpans splits spans after the first n cells.
func cutSpans(spans []span, n int) (head, rest []span) {
	for i, s := range spans {
		for j, r := range s.text {
			w := ansi.WcWidth.StringWidth(string(r))
			if w > n {
				return append(head, span{s.code, s.text[:j], s.link}), append([]span{{s.code, s.text[j:], s.link}}, spans[i+1:]...)
			}
			n -= w
		}
		head = append(head, s)
	}
	return head, nil
}
