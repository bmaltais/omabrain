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
	for _, want := range []string{"pick a model", "▸✓ auto  omabrain picks per request", "alpha", "beta", "haiku", "ready"} {
		if !strings.Contains(view, want) {
			t.Errorf("the picker lacks %q:\n%s", want, view)
		}
	}
	// The rows are in the live area: the scrollback has the echo of the line alone.
	if strings.Contains(r.text(), "omabrain picks per request") {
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
	if v := r.m.View().Content; strings.Contains(v, "\t") || !strings.Contains(v, "ready  Weekly 3% (limit 95%)") {
		t.Errorf("the picker view:\n%q", v)
	}
}
