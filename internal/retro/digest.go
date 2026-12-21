package retro

import (
	"cmp"
	"fmt"
	"maps"
	"path/filepath"
	"slices"
	"strings"

	"github.com/bmaltais/omabrain/internal/act"
	"github.com/bmaltais/omabrain/internal/outcome"
)

const (
	requestRunes  = 240     // of a turn's request
	itemRunes     = 160     // of one command, refusal or error
	listed        = 5       // of each such list of a turn
	sequenceBytes = 8 << 10 // the part of the cap kept for what turns repeat
	longest       = 4       // the steps of a sequence
	sequences     = 25      // listed, the most repeated first
	commands      = 15
)

// Grade is what the outcome log says of one turn.
type Grade struct {
	Results []string // "ok (brain/model)", one for each brain that took part
	Later   []string // evidence found after the turn
}

// Grades joins the lines of the outcome log by the turn they name.
func Grades(lines []outcome.Line) map[string]Grade {
	out := map[string]Grade{}
	for _, l := range lines {
		if l.Turn == "" {
			continue
		}
		g := out[l.Turn]
		switch l.Result {
		case outcome.Later:
			g.Later = append(g.Later, string(l.Evidence))
		case outcome.Corrected:
			g.Later = append(g.Later, string(outcome.CorrectedLater))
		default:
			g.Results = append(g.Results, fmt.Sprintf("%s (%s)", l.Result, strings.Trim(oneLine(l.Brain+"/"+l.Model), "/")))
		}
		out[l.Turn] = g
	}
	return out
}

// Digest is what the brain is sent about the turns, with the names it may cite.
type Digest struct {
	Text  string
	IDs   map[string]string // the digest's name of a turn ("t1") to the transcript's
	Turns int
}

// Builder fills a digest a turn at a time, the newest first, so that the caller
// reads no more transcripts than the cap holds.
type Builder struct {
	grades  map[string]Grade
	secrets []string
	room    int // bytes left for turns
	full    bool
	blocks  []string
	turns   []Turn // those in the digest
}

// NewBuilder starts a digest of at most limit bytes, with secrets (act.Secrets)
// redacted.
func NewBuilder(grades map[string]Grade, secrets []string, limit int) *Builder {
	return &Builder{grades: grades, secrets: secrets, room: limit - sequenceBytes}
}

// Add puts t in the digest, older than the turns before it. False means the cap
// is reached: t is not in, and no later turn will be.
func (b *Builder) Add(t Turn) bool {
	t = t.redact(b.secrets) // before anything is cut: a part of a secret matches nothing
	block := b.block(t, alias(len(b.turns)))
	if b.full || len(block) > b.room {
		b.full = true
		return false
	}
	b.room -= len(block)
	b.blocks = append(b.blocks, block)
	b.turns = append(b.turns, t)
	return true
}

func alias(i int) string { return fmt.Sprintf("t%d", i+1) }

// redact is t with every secret replaced.
func (t Turn) redact(secrets []string) Turn {
	one := func(s string) string { return act.Redact(s, secrets) }
	all := func(list []string) []string {
		out := make([]string, len(list))
		for i, s := range list {
			out[i] = one(s)
		}
		return out
	}
	t.Dir, t.Request, t.By = one(t.Dir), one(t.Request), all(t.By)
	tools := map[string]int{}
	for kind, n := range t.Tools {
		tools[one(kind)] += n
	}
	t.Tools = tools
	t.Steps, t.Commands, t.Failed, t.Denied, t.Errors = all(t.Steps), all(t.Commands), all(t.Failed), all(t.Denied), all(t.Errors)
	return t
}

// Digest is the text of the turns added and of what they repeat. leftOut is how
// many older turns the cap kept out, which the brain is told.
func (b *Builder) Digest(leftOut int) Digest {
	d := Digest{IDs: map[string]string{}, Turns: len(b.turns)}
	for i, t := range b.turns {
		d.IDs[alias(i)] = t.ID
	}
	head := "## Turns, newest first"
	if leftOut > 0 {
		head += fmt.Sprintf(" (%d older turns of the period do not fit and are left out)", leftOut)
	}
	d.Text = head + "\n\n" + strings.Join(b.blocks, "") + "## Repeated across turns\n" + repeated(b.turns)
	return d
}

func (b *Builder) block(t Turn, name string) string {
	var s strings.Builder
	field := func(label, value string) {
		if value != "" {
			fmt.Fprintf(&s, "%s: %s\n", label, value)
		}
	}
	fmt.Fprintf(&s, "### %s\n", name)
	head := t.Time.UTC().Format("2006-01-02 15:04")
	if t.Dir != "" {
		head += ", folder " + oneLine(filepath.Base(t.Dir))
	}
	field("when", head)
	field("request", cut(t.Request, requestRunes))
	g := b.grades[t.ID]
	var result []string
	if len(g.Results) > 0 {
		result = append(result, "outcome: "+strings.Join(g.Results, ", "))
	}
	if len(g.Later) > 0 {
		result = append(result, "later: "+strings.Join(g.Later, ", "))
	}
	if t.Stop != "" {
		result = append(result, "stop: "+t.Stop)
	}
	if len(result) > 0 {
		s.WriteString(strings.Join(result, "; ") + "\n")
	}
	field("by", strings.Join(t.By, ", "))
	if t.Confined {
		field("confined", "yes (--root)")
	}
	took := fmt.Sprintf("rounds %d, secs %.0f, cost $%.2f", t.Rounds, t.Secs, t.Cost)
	for _, n := range []struct {
		label string
		n     int
	}{{"repairs", t.Repairs}, {"nudges", t.Nudges}, {"fallbacks", t.Fallbacks}} {
		if n.n > 0 {
			took += fmt.Sprintf(", %s %d", n.label, n.n)
		}
	}
	s.WriteString(took + "\n")
	var tools []string
	for _, kind := range slices.Sorted(maps.Keys(t.Tools)) {
		tools = append(tools, fmt.Sprintf("%s %d", kind, t.Tools[kind]))
	}
	did := strings.Join(tools, ", ")
	if programs := programsOf(t.Steps); programs != "" {
		did += " (" + programs + ")"
	}
	field("tools", did)
	field("failed", list(t.Failed))
	field("denied", list(t.Denied))
	if t.NoFallback {
		field("fallback", "off (--no-fallback), so no other brain was asked")
	}
	field("errors", list(t.Errors))
	s.WriteString("\n")
	return s.String()
}

// programsOf names what the commands among steps ran most: "go test 4, grep 2".
func programsOf(steps []string) string {
	count := map[string]int{}
	for _, s := range steps {
		if p, ok := strings.CutPrefix(s, "$"); ok {
			count[p]++
		}
	}
	names := slices.SortedFunc(maps.Keys(count), func(a, b string) int { return cmp.Or(cmp.Compare(count[b], count[a]), strings.Compare(a, b)) })
	var out []string
	for _, n := range names[:min(len(names), listed)] {
		out = append(out, fmt.Sprintf("%s %d", cut(n, 40), count[n]))
	}
	return strings.Join(out, ", ")
}

// list is the first few different items on one line, each with how often it
// came when more than once, and how many more there are.
func list(items []string) string {
	count := map[string]int{}
	var different []string
	for _, item := range items {
		if count[item] == 0 {
			different = append(different, item)
		}
		count[item]++
	}
	var out []string
	for _, item := range different[:min(len(different), listed)] {
		text := cut(item, itemRunes)
		if count[item] > 1 {
			text += fmt.Sprintf(" (x%d)", count[item])
		}
		out = append(out, text)
	}
	if n := len(different) - listed; n > 0 {
		out = append(out, fmt.Sprintf("(+%d more)", n))
	}
	return strings.Join(out, " | ")
}

// found is something that several turns hold.
type found struct {
	what  string
	steps []string // of a sequence
	in    []string // the digest's names of the turns
}

// repeated lists the sequences of steps and the command lines that more than one
// turn holds, within sequenceBytes.
func repeated(turns []Turn) string {
	grams, lines := map[string]*found{}, map[string]*found{}
	note := func(set map[string]*found, what, turn string, steps []string) {
		f := set[what]
		if f == nil {
			f = &found{what: what, steps: steps}
			set[what] = f
		}
		if len(f.in) == 0 || f.in[len(f.in)-1] != turn {
			f.in = append(f.in, turn)
		}
	}
	for i, t := range turns {
		steps := slices.Compact(slices.Clone(t.Steps))
		for n := 2; n <= longest; n++ {
			for from := 0; from+n <= len(steps); from++ {
				gram := steps[from : from+n]
				// Looking at files and editing them is every turn's shape, not a finding.
				if slices.ContainsFunc(gram, tells) {
					note(grams, strings.Join(gram, " → "), alias(i), gram)
				}
			}
		}
		for _, c := range t.Commands {
			note(lines, cut(c, itemRunes), alias(i), nil)
		}
	}
	all := top(grams, len(grams))
	var keep []*found
	for _, f := range all {
		// A longer sequence with the same turns says what this one says.
		if !slices.ContainsFunc(all, func(g *found) bool {
			return len(g.steps) > len(f.steps) && len(g.in) == len(f.in) && holds(g.steps, f.steps)
		}) {
			keep = append(keep, f)
		}
	}
	var s strings.Builder
	add := func(kind string, list []*found) {
		for _, f := range list {
			turns := strings.Join(f.in[:min(len(f.in), 8)], " ")
			l := fmt.Sprintf("%s %s: %d turns (%s)\n", kind, f.what, len(f.in), turns)
			if s.Len()+len(l) <= sequenceBytes-200 { // the headings take the rest
				s.WriteString(l)
			}
		}
	}
	add("sequence", keep[:min(len(keep), sequences)])
	add("command", top(lines, commands))
	if s.Len() == 0 {
		return "nothing\n"
	}
	return s.String()
}

// looks are the programs that only look at files.
var looks = []string{"cat", "find", "grep", "head", "ls", "rg", "sed", "tail", "wc"}

// tells reports whether a step is a command that does more than look.
func tells(step string) bool {
	p, ok := strings.CutPrefix(step, "$")
	return ok && !slices.Contains(looks, p)
}

// top is the at most n of set that two or more turns hold, the most held first.
func top(set map[string]*found, n int) []*found {
	var out []*found
	for _, f := range set {
		if len(f.in) > 1 {
			out = append(out, f)
		}
	}
	slices.SortFunc(out, func(a, b *found) int {
		return cmp.Or(cmp.Compare(len(b.in), len(a.in)), cmp.Compare(len(b.steps), len(a.steps)), strings.Compare(a.what, b.what))
	})
	return out[:min(len(out), n)]
}

// holds reports whether the run of steps part is in whole.
func holds(whole, part []string) bool {
	for i := 0; i+len(part) <= len(whole); i++ {
		if slices.Equal(whole[i:i+len(part)], part) {
			return true
		}
	}
	return false
}
