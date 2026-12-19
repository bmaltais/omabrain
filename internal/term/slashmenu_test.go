package term

import (
	"path/filepath"
	"slices"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/bmaltais/omabrain/internal/look"
)

// ownerSkills are names like the owner's: plain, long, with a plugin prefix,
// and one user-only skill (disable-model-invocation).
var ownerSkills = []string{
	"code-review", "codebase-design", "improve-codebase-architecture", "commander", "pstack:poteto-mode",
	"prototype", "diagnosing-bugs", "domain-modeling", "grilling", "harden", "tdd", "research",
	"skillpack", "work-on", "writing-for-agents", "ui-review", "ui-ergonomics", "setup-pre-commit",
	"scaffold-exercises", "git-guardrails-claude-code", "wizard",
}

// menuRig is a terminal in a folder whose home holds the skills above;
// "wizard" is user-only. The terminal is 100 columns by high rows.
func menuRig(t *testing.T, high int) *rig {
	t.Helper()
	files := map[string]string{}
	for _, n := range ownerSkills {
		extra := ""
		if n == "wizard" {
			extra = "disable-model-invocation: true"
		}
		files[".claude/skills/"+n+"/SKILL.md"] = skillFile(n, extra)
	}
	r := newRigPrompt(t, &fakeBrain{}, files)
	// Two roles, over the brain claude.
	writeFile(t, filepath.Join(r.config, "roles.toml"), "[build]\nbrain = \"claude\"\n[edit]\nbrain = \"claude\"\n")
	r.set.Refresh()
	r.m.dir = r.dir
	r.update(tea.WindowSizeMsg{Width: 100, Height: high})
	return r
}

func menuNames(r *rig) []string {
	items, _ := r.m.menuItems()
	var out []string
	for _, it := range items {
		out = append(out, it.name)
	}
	return out
}

func TestTheMenuRanksTheSkillTheOwnerMeans(t *testing.T) {
	r := menuRig(t, 30)
	for _, q := range []string{"ica", "arch", "improve", "impcode"} {
		r.m.ta.Reset()
		r.typ("/" + q)
		got := menuNames(r)
		if len(got) == 0 || got[0] != "improve-codebase-architecture" {
			t.Errorf("/%s ranks %v", q, got)
		}
	}
	r.m.ta.Reset()
	r.typ("/pmo")
	if got := menuNames(r); len(got) == 0 || got[0] != "pstack:poteto-mode" {
		t.Errorf("/pmo ranks %v", got)
	}
}

func TestRankingOrderAndTies(t *testing.T) {
	items := []slashItem{{name: "zeta"}, {name: "co", kind: look.KindRole}, {name: "code", kind: look.KindSkill}, {name: "cost"}, {name: "x-code"}, {name: "xcode"},
		{name: "cob", kind: look.KindBrain}, {name: "cod", kind: look.KindSkill}}
	var got []string
	for _, it := range rankSlash("CO", items) {
		got = append(got, it.name)
	}
	// prefix: by kind (command, skill, brain, role), then shorter, then
	// alphabetical; then a word of the name; then the letters in order.
	want := []string{"cost", "cod", "code", "cob", "co", "x-code", "xcode"}
	if !slices.Equal(got, want) {
		t.Errorf("rank = %v, want %v", got, want)
	}
}

func TestAUserOnlySkillIsListedAndCompletesLikeAnyOther(t *testing.T) {
	r := menuRig(t, 30)
	r.typ("/wiz")
	if got := menuNames(r); len(got) != 1 || got[0] != "wizard" {
		t.Fatalf("rank = %v", got)
	}
	r.press(tea.KeyEnter, 0)
	if r.m.ta.Value() != "/wizard " {
		t.Errorf("value %q", r.m.ta.Value())
	}
}

func TestSlashOpensTheMenuUnderTheInputWithCommandsAndSkills(t *testing.T) {
	r := menuRig(t, 30)
	r.typ("/")
	view := strings.Join(r.view(), "\n")
	for _, want := range []string{"▸ /cost", "/exit", "↓ ", "more", "↑↓ move · tab complete · esc close"} {
		if !strings.Contains(view, want) {
			t.Errorf("the menu lacks %q:\n%s", want, view)
		}
	}
	rows := r.view()
	if n := len(rows); n > 30 {
		t.Errorf("%d rows", n)
	}
	if strings.Contains(r.status(), "/ unknown") {
		t.Error("the status line still has the route")
	}
	// Under the box, above the status line.
	boxEnd := -1
	for i, row := range rows {
		if strings.HasPrefix(row, "╰") {
			boxEnd = i
		}
	}
	if boxEnd < 0 || !strings.Contains(rows[boxEnd+1], "/cost") {
		t.Errorf("the menu is not under the box:\n%s", view)
	}
	r.typ("ica")
	view = strings.Join(r.view(), "\n")
	if !strings.Contains(view, "▸ /improve-codebase-architecture") || !strings.Contains(view, "Does improve-codebase-architecture things.") {
		t.Errorf("no row with its description:\n%s", view)
	}
}

func TestTabCompletesWithASpaceAndClosesTheMenu(t *testing.T) {
	r := menuRig(t, 30)
	r.typ("/ica")
	r.press(tea.KeyTab, 0)
	if r.m.ta.Value() != "/improve-codebase-architecture " {
		t.Fatalf("value %q", r.m.ta.Value())
	}
	if _, open := r.m.menuItems(); open {
		t.Error("the menu stays open after Tab")
	}
}

func TestEnterRunsACommandAndCompletesASkill(t *testing.T) {
	r := menuRig(t, 30)
	r.typ("/hel")
	cmd := r.press(tea.KeyEnter, 0)
	if cmd == nil || r.m.ta.Value() != "/help" {
		t.Fatalf("value %q", r.m.ta.Value())
	}
	r.run(cmd)
	if !strings.Contains(r.text(), "/help") || !strings.Contains(r.text(), "Skills (/NAME request runs one)") {
		t.Errorf("/help did not run:\n%s", r.text())
	}
	r.typ("/ica")
	r.press(tea.KeyEnter, 0)
	if r.m.ta.Value() != "/improve-codebase-architecture " {
		t.Errorf("value %q", r.m.ta.Value())
	}
	// A whole name typed is submitted as it stands.
	r.m.ta.Reset()
	r.typ("/effort")
	r.press(tea.KeyEnter, 0)
	if !r.m.submitting {
		t.Errorf("a whole name did not run: value %q", r.m.ta.Value())
	}
	r.m.submitting = false
	// A command that wants text completes.
	r.m.ta.Reset()
	r.typ("/effo")
	r.press(tea.KeyEnter, 0)
	if r.m.ta.Value() != "/effort " {
		t.Errorf("value %q", r.m.ta.Value())
	}
}

func TestEscClosesTheMenuAndKeepsTheText(t *testing.T) {
	r := menuRig(t, 30)
	r.typ("/ica")
	r.press(tea.KeyEscape, 0)
	if _, open := r.m.menuItems(); open || r.m.ta.Value() != "/ica" {
		t.Fatalf("open or text lost: %q", r.m.ta.Value())
	}
	if !strings.Contains(r.status(), "/ unknown") {
		t.Errorf("status %q", r.status())
	}
	r.typ("x") // a change of the text opens it again, on no match
	if _, open := r.m.menuItems(); !open {
		t.Error("the menu stays shut after the text changed")
	}
}

func TestUpAndDownStopAtTheEnds(t *testing.T) {
	r := menuRig(t, 30)
	r.typ("/")
	r.press(tea.KeyUp, 0)
	if r.m.menuCur != 0 {
		t.Errorf("cur %d", r.m.menuCur)
	}
	n := len(menuNames(r))
	for range n + 5 {
		r.press(tea.KeyDown, 0)
	}
	if r.m.menuCur != n-1 {
		t.Errorf("cur %d of %d", r.m.menuCur, n)
	}
	rows := r.view()
	view := strings.Join(rows[:len(rows)-1], "\n") // not the status line, which has "↑↓"
	if !strings.Contains(view, "↑ ") || strings.Contains(view, "↓ ") || !strings.Contains(view, "▸ /"+menuNames(r)[n-1]) {
		t.Errorf("the last row is not in view:\n%s", view)
	}
	r.press(tea.KeyUp, 0)
	if r.m.menuCur != n-2 {
		t.Errorf("cur %d", r.m.menuCur)
	}
}

func TestASpaceOrANonSlashOrAPathClosesTheMenu(t *testing.T) {
	r := menuRig(t, 30)
	for _, line := range []string{"/ica ", "ica", "/usr/bin", "/a\nb"} {
		r.m.ta.Reset()
		r.m.ta.SetValue(line)
		if _, open := r.m.menuItems(); open {
			t.Errorf("%q opens the menu", line)
		}
	}
}

func TestNoMatchIsOneDimRowAndEnterStillSubmits(t *testing.T) {
	r := menuRig(t, 30)
	r.typ("/qqz")
	if !strings.Contains(strings.Join(r.view(), "\n"), "no match") {
		t.Errorf("no 'no match':\n%s", strings.Join(r.view(), "\n"))
	}
	r.run(r.enter(""))
	if !strings.Contains(r.text(), "unknown command /qqz") {
		t.Errorf("printed %q", r.printed)
	}
}

func TestTheMenuViewNeverPassesTheTerminalHeight(t *testing.T) {
	for _, high := range []int{14, 10, 8, 30} {
		for _, running := range []bool{false, true} {
			r := menuRig(t, high)
			r.m.running = running
			for _, in := range []string{"/", "/c", "/qqz"} {
				r.m.ta.Reset()
				r.typ(in)
				for range 6 {
					r.press(tea.KeyDown, 0)
				}
				rows := strings.Split(r.m.View().Content, "\n")
				if len(rows) > high {
					t.Errorf("height %d running %v %q: %d rows", high, running, in, len(rows))
				}
				for _, row := range rows {
					if ansi.StringWidth(row) > 100 {
						t.Errorf("a row of %d cells", ansi.StringWidth(row))
					}
				}
			}
		}
	}
	r := menuRig(t, 30)
	r.typ("/")
	if got := len(r.view()); got > 3+1+8+1 { // the box, the status and at most 8 menu rows
		t.Errorf("%d rows", got)
	}
}

func TestEveryCommandHasADescription(t *testing.T) {
	for _, n := range CommandNames {
		if commandDesc[n] == "" {
			t.Errorf("/%s has no description for the menu", n)
		}
	}
}

func TestHistoryRecallDoesNotOpenTheMenu(t *testing.T) {
	r := menuRig(t, 30)
	r.run(r.enter("/cost"))
	r.press(tea.KeyUp, 0)
	if r.m.ta.Value() != "/cost" {
		t.Fatalf("value %q", r.m.ta.Value())
	}
	if _, open := r.m.menuItems(); open {
		t.Error("a recalled line opens the menu, and Up would move in it")
	}
}

func TestTheMenuListsEveryKindWithItsWordAndItsColour(t *testing.T) {
	r := menuRig(t, 40)
	r.m.style = look.Colour
	r.typ("/")
	rows := strings.Split(r.m.View().Content, "\n")
	// The four kinds, each by a name of the fixture and the word at the row's end.
	for _, c := range []struct{ name, word, code string }{
		{"cost", "command", "34"}, {"wizard", "skill", "32"}, {"claude", "brain", "35"}, {"build", "role", "33"},
	} {
		r.m.ta.Reset()
		r.typ("/" + c.name)
		rows = strings.Split(r.m.View().Content, "\n")
		var row string
		for _, x := range rows {
			if strings.Contains(ansi.Strip(x), "/"+c.name+" ") {
				row = x
			}
		}
		if row == "" {
			t.Errorf("/%s has no row:\n%s", c.name, strings.Join(rows, "\n"))
			continue
		}
		if !strings.Contains(row, "\x1b[1;"+c.code+"m/"+c.name) && !strings.Contains(row, "\x1b["+c.code+"m/"+c.name) {
			t.Errorf("/%s is not in colour %s: %q", c.name, c.code, row)
		}
		if plain := strings.TrimRight(ansi.Strip(row), " "); !strings.HasSuffix(plain, c.word) {
			t.Errorf("/%s does not end in %q: %q", c.name, c.word, plain)
		}
	}
	// The plain twin has no colour, and says the kind all the same.
	r.m.style = look.Plain
	r.m.ta.Reset()
	r.typ("/build")
	row := strings.Split(r.m.View().Content, "\n")
	if strings.Contains(strings.Join(row, ""), "\x1b[3") || !strings.Contains(strings.Join(row, "\n"), "role") {
		t.Errorf("the plain menu: %q", row)
	}
}

func TestAPhoneMenuDropsTheKindWordOnlyWhereColourTellsIt(t *testing.T) {
	for _, c := range []struct {
		cols  int
		style look.Style
		kind  bool
	}{
		{24, look.Colour, false}, {40, look.Colour, false}, {59, look.Colour, false}, {60, look.Colour, true},
		{40, look.Plain, true},
	} {
		r := menuRig(t, 40)
		r.update(tea.WindowSizeMsg{Width: c.cols, Height: 40})
		r.m.style = c.style
		r.typ("/cost")
		var row string
		for _, x := range strings.Split(ansi.Strip(r.m.View().Content), "\n") {
			if strings.Contains(x, "/cost") && strings.Contains(x, "▸") {
				row = x
			}
		}
		if row == "" || strings.Contains(row, "command") != c.kind || ansi.StringWidth(row) >= c.cols {
			t.Errorf("%d columns, kind word %v: %q", c.cols, c.kind, row)
		}
	}
}

func TestANameOfTwoKindsIsListedOnceForTheKindThatWins(t *testing.T) {
	r := menuRig(t, 30)
	writeFile(t, filepath.Join(r.config, "roles.toml"), "[cost]\nbrain = \"claude\"\n[claude]\nbrain = \"claude\"\n")
	r.set.Refresh()
	kinds := map[string][]look.Kind{}
	for _, it := range r.m.slashItems() {
		kinds[it.name] = append(kinds[it.name], it.kind)
	}
	if !slices.Equal(kinds["cost"], []look.Kind{look.KindCommand}) || !slices.Equal(kinds["claude"], []look.Kind{look.KindRole}) {
		t.Errorf("cost %v, claude %v", kinds["cost"], kinds["claude"])
	}
}
