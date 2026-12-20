package term

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/bmaltais/omabrain/internal/blend"
	"github.com/bmaltais/omabrain/internal/brain"
	"github.com/bmaltais/omabrain/internal/discover"
)

// view is the live area as plain text, one row each.
func (r *rig) view() []string { return strings.Split(ansi.Strip(r.m.View().Content), "\n") }

// status is the status line under the input.
func (r *rig) status() string { rows := r.view(); return rows[len(rows)-1] }

func pickerRig(t *testing.T) (*rig, map[string]*fakeBrain) {
	reply := `{"say":"ok"}`
	brains := map[string]*fakeBrain{"alpha": {replies: []string{reply, reply, reply}}, "beta": {replies: []string{reply, reply}}}
	r := newRigWith(t, brains)
	r.m.dir = "/w" // a short folder, so that the status line has room for every field
	r.update(tea.WindowSizeMsg{Width: 100, Height: 24})
	return r, brains
}

func TestModelOpensAPickerInTheLiveAreaNotTheScrollback(t *testing.T) {
	r, _ := pickerRig(t)
	r.run(r.enter("/model"))
	if r.m.picking == nil {
		t.Fatalf("no picker; printed %q", r.printed)
	}
	view := strings.Join(r.view(), "\n")
	for _, want := range []string{"pick a model", "prices are per turn", "▸✓ auto  choose next request; then pin if supported", "alpha", "beta", "haiku", "ready"} {
		if !strings.Contains(view, want) {
			t.Errorf("the picker lacks %q:\n%s", want, view)
		}
	}
	// The rows are in the live area: the scrollback has the echo of the line alone.
	if strings.Contains(r.text(), "choose next request") {
		t.Errorf("the picker was printed:\n%s", r.text())
	}
	r.press(tea.KeyEscape, 0)
	if r.m.picking != nil || strings.Contains(strings.Join(r.view(), "\n"), "pick a model") {
		t.Error("Esc left the picker open")
	}
}

func TestPickingARowPinsTheSessionAndTheStatusLineShowsIt(t *testing.T) {
	r, brains := pickerRig(t)
	r.run(r.enter("/model"))
	r.press(tea.KeyDown, 0)
	r.press(tea.KeyDown, 0) // auto, alpha haiku, beta haiku
	r.press(tea.KeyDown, 0) // the last row stays
	if r.m.picking.cur != 2 {
		t.Fatalf("cursor at %d", r.m.picking.cur)
	}
	r.press(tea.KeyUp, 0)
	r.run(r.update(tea.KeyPressMsg{Code: tea.KeyEnter}))
	if r.m.picking != nil || r.m.choice != (blend.Selection{Pin: "alpha", Model: "haiku"}) {
		t.Fatalf("choice = %+v, picking = %v", r.m.choice, r.m.picking)
	}
	if !strings.Contains(r.text(), "model: alpha haiku pinned for this session") || !strings.Contains(r.status(), "alpha haiku") {
		t.Errorf("printed %q\nstatus: %s", r.printed, r.status())
	}
	// The next requests go to that brain, with that model, until auto.
	r.run(r.enter("explain it"))
	if len(brains["alpha"].seen) != 1 || len(brains["beta"].seen) != 0 || brains["alpha"].seen[0].Model != "haiku" {
		t.Errorf("alpha saw %d, beta %d", len(brains["alpha"].seen), len(brains["beta"].seen))
	}
	// Reopened, the cursor starts on the current pick, marked.
	r.run(r.enter("/model"))
	if r.m.picking.cur != 1 || !strings.Contains(strings.Join(r.view(), "\n"), "▸✓ alpha") {
		t.Errorf("cursor %d:\n%s", r.m.picking.cur, strings.Join(r.view(), "\n"))
	}
	// auto clears the pin.
	r.press(tea.KeyUp, 0)
	r.run(r.update(tea.KeyPressMsg{Code: tea.KeyEnter}))
	if r.m.choice != (blend.Selection{}) || !strings.Contains(r.status(), "auto") || strings.Contains(r.status(), "alpha") {
		t.Errorf("choice = %+v\nstatus: %s", r.m.choice, r.status())
	}
	if !strings.Contains(r.text(), "model: auto") {
		t.Errorf("printed %q", r.printed)
	}
}

func TestCancellingThePickerKeepsThePin(t *testing.T) {
	r, _ := pickerRig(t)
	r.run(r.enter("/model beta"))
	r.run(r.enter("/model"))
	r.press(tea.KeyUp, 0)
	r.press(tea.KeyUp, 0)
	r.press('c', tea.ModCtrl)
	if r.m.picking != nil || r.m.choice.Pin != "beta" {
		t.Errorf("choice = %+v, picking = %v", r.m.choice, r.m.picking)
	}
	// Other keys do not reach the prompt while the picker is open.
	r.run(r.enter("/model"))
	r.typ("xyz")
	if r.m.ta.Value() != "" {
		t.Errorf("typed into the prompt: %q", r.m.ta.Value())
	}
}

func TestModelNamePinsDirectlyAndAutoClears(t *testing.T) {
	r, brains := pickerRig(t)
	r.run(r.enter("/model beta"))
	if r.m.choice.Pin != "beta" || !strings.Contains(r.status(), "beta") {
		t.Fatalf("choice = %+v, status %s", r.m.choice, r.status())
	}
	// A model that a brain lists pins that brain with it.
	r.run(r.enter("/model haiku"))
	if r.m.choice != (blend.Selection{Pin: "alpha", Model: "haiku"}) {
		t.Errorf("choice = %+v", r.m.choice)
	}
	r.run(r.enter("explain it"))
	// /NAME of one request replaces the session's pin whole, then it is back.
	r.run(r.enter("/beta explain it too"))
	r.run(r.enter("and again"))
	if len(brains["alpha"].seen) != 2 || len(brains["beta"].seen) != 1 {
		t.Errorf("alpha saw %d, beta %d", len(brains["alpha"].seen), len(brains["beta"].seen))
	}
	r.run(r.enter("/model auto"))
	if r.m.choice != (blend.Selection{}) {
		t.Errorf("choice = %+v", r.m.choice)
	}
	// An unknown name is told and changes nothing.
	r.run(r.enter("/model beta"))
	r.printed = nil
	r.run(r.enter("/model nosuch"))
	if r.m.choice.Pin != "beta" || !strings.Contains(r.text(), `"nosuch": not a role or a brain and no brain lists it as a model`) {
		t.Errorf("choice = %+v, printed %q", r.m.choice, r.printed)
	}
}

func TestAutoPinsAndContinuesTheFirstHeldCLI(t *testing.T) {
	r, brains := pickerRig(t)
	alpha := brains["alpha"]
	alpha.hold, alpha.model = true, "resolved-haiku"

	r.run(r.enter("first request"))
	firstSession := r.m.sessionID
	if r.m.choice != (blend.Selection{Pin: "alpha", Model: "haiku"}) ||
		r.m.sessionBrain != "alpha" || !alpha.Holds(firstSession) {
		t.Fatalf("the first held CLI was not pinned: choice=%+v brain=%q held=%v",
			r.m.choice, r.m.sessionBrain, alpha.Holds(firstSession))
	}

	r.run(r.enter("second request"))
	if len(alpha.seen) != 2 {
		t.Fatalf("alpha saw %d requests", len(alpha.seen))
	}
	second := alpha.seen[1]
	if second.Session != firstSession || !second.Continuation || len(second.Delta) != 1 ||
		second.Delta[0].Text != "second request" {
		t.Errorf("second call did not continue with only its new prompt: %+v", second)
	}

	r.run(r.enter("/clear"))
	if r.m.sessionID == firstSession || alpha.Holds(firstSession) || r.m.choice.Pin != "alpha" {
		t.Errorf("clear did not replace the live session while preserving the model pin: session=%q choice=%+v held=%v",
			r.m.sessionID, r.m.choice, alpha.Holds(firstSession))
	}
	r.run(r.enter("after clear"))
	if got := alpha.seen[2]; got.Session != r.m.sessionID || got.Continuation {
		t.Errorf("after clear call = %+v, want a fresh session", got)
	}
	r.set.Release(r.m.sessionID)
}

func TestAutoPinFollowsTheFallbackThatHoldsTheSession(t *testing.T) {
	r, brains := pickerRig(t)
	alpha, beta := brains["alpha"], brains["beta"]
	alpha.hold, alpha.model = true, "haiku"
	beta.hold, beta.model = true, "haiku"

	r.run(r.enter("first request"))
	session := r.m.sessionID
	if r.m.choice.Pin != "alpha" || !r.m.autoPin {
		t.Fatalf("initial auto pin = %+v, automatic=%v", r.m.choice, r.m.autoPin)
	}

	alpha.down = true
	r.run(r.enter("second request"))
	if r.m.choice.Pin != "beta" || !r.m.autoPin || r.m.sessionBrain != "beta" ||
		!beta.Holds(session) || alpha.Holds(session) {
		t.Fatalf("fallback was not pinned: choice=%+v automatic=%v session brain=%q alpha=%v beta=%v",
			r.m.choice, r.m.autoPin, r.m.sessionBrain, alpha.Holds(session), beta.Holds(session))
	}

	r.run(r.enter("third request"))
	if len(alpha.seen) != 2 || len(beta.seen) != 2 ||
		!beta.seen[1].Continuation || beta.seen[1].Session != session {
		t.Errorf("third request did not continue on fallback: alpha=%d beta=%+v",
			len(alpha.seen), beta.seen)
	}
	r.set.Release(session)
}

func TestChangingDirectoryResetsTheHeldCLI(t *testing.T) {
	r, brains := pickerRig(t)
	alpha := brains["alpha"]
	alpha.hold, alpha.model = true, "haiku"
	r.run(r.enter("first request"))
	oldSession := r.m.sessionID

	dir := filepath.Join(r.dir, "sub")
	if err := os.Mkdir(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	r.run(r.enter("cd " + dir))
	if r.m.dir != dir || r.m.sessionID == oldSession || alpha.Holds(oldSession) {
		t.Fatalf("cd did not reset the held CLI: dir=%q session=%q old=%q held=%v",
			r.m.dir, r.m.sessionID, oldSession, alpha.Holds(oldSession))
	}

	r.run(r.enter("second request"))
	got := alpha.seen[1]
	if got.Continuation || got.Session != r.m.sessionID ||
		!strings.Contains(got.Messages[0].Text, "Working folder: "+dir) ||
		!strings.Contains(got.Messages[0].Text, "first request") {
		t.Errorf("call after cd = %+v, want the new folder and task record replayed", got)
	}
	r.set.Release(r.m.sessionID)
}

func TestThePickerScrollsToFitAShortTerminalAndShowsRatings(t *testing.T) {
	brains := map[string]*fakeBrain{"a": {}, "b": {}, "c": {}, "d": {}, "e": {}, "f": {}, "g": {}, "h": {}}
	ratings := filepath.Join(t.TempDir(), "ratings.json")
	if err := os.WriteFile(ratings, []byte(`[{"brain":"h","model":"haiku","style":"standard","level":3}]`), 0o600); err != nil {
		t.Fatal(err)
	}
	r := newRigWith(t, brains)
	set := blend.Start(blend.Options{ConfigDir: r.config, StateDir: r.state, RatingsPath: ratings,
		Discover: func() discover.Found { return *r.found },
		NewBrain: func(s brain.Spec) (brain.Brain, error) { return brains[s.Name], nil }})
	if err := set.Wait(t.Context()); err != nil {
		t.Fatal(err)
	}
	r.m.cfg.Brains = set
	r.update(tea.WindowSizeMsg{Width: 100, Height: 10})
	r.run(r.enter("/model"))
	for range 9 {
		r.press(tea.KeyDown, 0)
	}
	rows := r.view()
	if len(rows) > 9 { // one row is spare under Height
		t.Errorf("the view has %d rows in a 10-row terminal:\n%s", len(rows), strings.Join(rows, "\n"))
	}
	if view := strings.Join(rows, "\n"); !strings.Contains(view, "▸  h") || !strings.Contains(view, "standard 3") || strings.Contains(view, "▸✓ auto") {
		t.Errorf("the last row is not shown with its rating:\n%s", view)
	}
}

func TestThePickerViewHoldsNoTab(t *testing.T) {
	r, _ := pickerRig(t)
	r.found.Headroom = map[string]discover.Headroom{"alpha": {Label: "Weekly", Percent: 3, Threshold: 95}}
	r.set.Refresh()
	r.run(r.enter("/model"))
	if v := r.m.View().Content; strings.Contains(v, "\t") || !strings.Contains(v, "ready  weekly 3%") {
		t.Errorf("the picker view:\n%q", v)
	}
}

// Whatever the list, its height and the cursor, the window shows the cursor, fills
// the room, and counts the rows it hides above and below.
func TestThePickerWindowKeepsTheCursorInViewAndCountsWhatIsHidden(t *testing.T) {
	for n := 1; n <= 30; n++ {
		for fit := 3; fit <= 12; fit++ {
			top := 0
			walk := make([]int, 0, 2*n)
			for c := 0; c < n; c++ {
				walk = append(walk, c)
			}
			for c := n - 2; c >= 0; c-- {
				walk = append(walk, c)
			}
			for _, cur := range walk {
				var slots, up, down int
				top, slots, up, down = window(n, fit, top, cur)
				if cur < top || cur >= top+slots || up+slots+down != min(n, fit) || (up == 1) != (top > 0) || (down == 1) != (top+slots < n) {
					t.Fatalf("n=%d fit=%d cur=%d: top=%d slots=%d up=%d down=%d", n, fit, cur, top, slots, up, down)
				}
			}
		}
	}
}

func TestAPickerTooTallForTheTerminalTellsHowManyRowsAreHidden(t *testing.T) {
	brains := map[string]*fakeBrain{}
	for _, n := range []string{"a", "b", "c", "d", "e", "f", "g", "h", "i", "j"} {
		brains[n] = &fakeBrain{}
	}
	r := newRigWith(t, brains)
	r.m.dir = "/w"
	r.update(tea.WindowSizeMsg{Width: 100, Height: 10}) // room for 4 rows: 11 rows of the list
	r.run(r.enter("/model"))
	first := strings.Join(r.view(), "\n")
	for _, want := range []string{"▸✓ auto", "↓ 8 more", "↑↓ move · enter pin · esc cancel"} {
		if !strings.Contains(first, want) {
			t.Errorf("at the start, lacks %q:\n%s", want, first)
		}
	}
	if strings.Contains(first, "↑") && strings.Contains(first, "↑ ") && strings.Contains(first, "more\n│ ▸✓") {
		t.Errorf("an up row at the top:\n%s", first)
	}
	for range 6 {
		r.press(tea.KeyDown, 0)
	}
	mid := strings.Join(r.view(), "\n")
	if !strings.Contains(mid, "↑ ") || !strings.Contains(mid, "↓ ") || !strings.Contains(mid, "▸  f") || len(r.view()) > 9 {
		t.Errorf("in the middle:\n%s", mid)
	}
	for range 9 {
		r.press(tea.KeyDown, 0)
	}
	if end := strings.Join(r.view(), "\n"); !strings.Contains(end, "▸  j") || strings.Count(end, " more") != 1 || !strings.Contains(end, "↑ 8 more") {
		t.Errorf("at the end:\n%s", end)
	}
}

// A long brain name is cut at 12 cells, and a network brain shows as its host
// and its model; the price follows the model, and the headroom comes before the rating, which a narrow
// terminal cuts first.
func TestPickerColumnsFitTheContent(t *testing.T) {
	rows := []blend.Choice{autoRow,
		{Selection: blend.Selection{Pin: "gx10-f5f4-inkling"}, Brain: "gx10-f5f4", Label: "inkling", State: "ready", Price: "free", Rating: "standard 3"},
		{Selection: blend.Selection{Pin: "a-very-long-brain-name", Model: "m"}, Brain: "a-very-long-brain-name", Label: "m", State: "ready", Price: "$0.0366", Headroom: "weekly 1%", Rating: "worker 2"}}
	got := rowLines(rows, blend.Selection{}, -1)
	want := []string{
		" ✓ auto  choose next request; then pin if supported",
		"   gx10-f5f4     inkling  free     ready             standard 3",
		"   a-very-long…  m        $0.0366  ready  weekly 1%  worker 2",
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("row %d = %q, want %q", i, got[i], want[i])
		}
	}
}

// The keys of the picker are on the status line of a narrow terminal, whatever
// the folder's name.
func TestThePickerKeysFitTheStatusLineOfANarrowTerminal(t *testing.T) {
	r, _ := pickerRig(t)
	r.m.dir = "/home/someone/github/a-project-with-a-long-name"
	r.update(tea.WindowSizeMsg{Width: 60, Height: 20})
	r.run(r.enter("/model"))
	if got := r.status(); !strings.Contains(got, "↑↓ move · enter pin · esc cancel") {
		t.Errorf("status line = %q", got)
	}
}

// A class is read by /model and by /NAME text: the router picks, only among its arms.
func TestAClassSelectsArmsForTheSessionAndForOneRequest(t *testing.T) {
	r, brains := pickerRig(t)
	if err := os.WriteFile(filepath.Join(r.config, brain.CatalogFile), []byte("[beta.\"haiku\"]\nclass = \"small\"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	for i := range r.found.Brains {
		r.found.Brains[i].Model = "haiku" // the default model is the one the catalog classes
	}
	r.set.Refresh()
	r.run(r.enter("/model small"))
	if r.m.choice != (blend.Selection{Model: "small"}) || !strings.Contains(r.status(), "small") {
		t.Fatalf("choice = %+v, status %s", r.m.choice, r.status())
	}
	r.run(r.enter("explain it"))
	if len(brains["beta"].seen) != 1 || len(brains["alpha"].seen) != 0 {
		t.Errorf("class small: alpha saw %d, beta %d; want beta alone; printed %q", len(brains["alpha"].seen), len(brains["beta"].seen), r.printed)
	}
	// A class with no arm is told, with the classes that exist, and changes nothing.
	r.printed = nil
	r.run(r.enter("/model large"))
	if r.m.choice.Model != "small" || !strings.Contains(r.text(), `"large" selects no arm (classes that exist: small)`) {
		t.Errorf("choice = %+v, printed %q", r.m.choice, r.printed)
	}
	// /NAME text takes a class for that request alone.
	r.run(r.enter("/model auto"))
	r.run(r.enter("/small explain it too"))
	if len(brains["beta"].seen) != 2 || len(brains["alpha"].seen) != 0 {
		t.Errorf("/small: alpha saw %d, beta %d", len(brains["alpha"].seen), len(brains["beta"].seen))
	}
	if r.m.choice != (blend.Selection{}) {
		t.Errorf("the class stuck: %+v", r.m.choice)
	}
	// The picker and /brains show the class.
	r.run(r.enter("/model"))
	if view := strings.Join(r.view(), "\n"); !strings.Contains(view, "small") {
		t.Errorf("the picker shows no class:\n%s", view)
	}
}
