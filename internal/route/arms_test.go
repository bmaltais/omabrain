package route

import (
	"testing"
	"time"

	"github.com/bmaltais/omabrain/internal/outcome"
)

// copilot is a brain with three arms; "luna" is its default model.
func copilot() Candidate {
	return Candidate{Name: "copilot", Model: "luna", Models: []string{"luna", "codex", "sonnet"}}
}

// armLines is n lines of copilot on model in the test's cell, or in another
// task when elsewhere is set.
func armLines(model string, res outcome.Result, n int, task string) []outcome.Line {
	var ls []outcome.Line
	for range n {
		l := o("copilot", res, 0, 0)
		l.Model, l.Task, l.Time = model, task, now
		ls = append(ls, l)
	}
	return ls
}

func TestArmOfMatchesAModelToItsArm(t *testing.T) {
	c := Candidate{Name: "claude", Model: "sonnet", Models: []string{"sonnet", "opus", "haiku"}}
	for model, want := range map[string]int{
		"": 0, "sonnet": 0, "opus": 1, "haiku": 2,
		"claude-sonnet-5-5": 0, "claude-opus-5-5": 1, "claude-haiku-5": 2, // a CLI names the model by its long id
		"gpt-6": -1,
	} {
		if got := c.ArmOf(model); got != want {
			t.Errorf("ArmOf(%q) = %d, want %d", model, got, want)
		}
	}
	// The longest arm name wins, and an exact name wins over both.
	c = Candidate{Name: "copilot", Models: []string{"claude-sonnet-5", "claude-sonnet-5.5", "sonnet"}}
	if got := c.ArmOf("claude-sonnet-5.5"); got != 1 {
		t.Errorf("exact name: %d, want 1", got)
	}
	if got := c.ArmOf("claude-sonnet-5-preview"); got != 0 {
		t.Errorf("longest part: %d, want 0", got)
	}
	// One arm takes every model: a brain with no list keeps its whole record.
	if got := (Candidate{Name: "a"}).ArmOf("anything"); got != 0 {
		t.Errorf("a brain with no list: %d, want 0", got)
	}
}

func TestAnArmShrinksToItsBrainsRecord(t *testing.T) {
	c := copilot()
	// luna fails everywhere; codex has no line of its own in the cell.
	lines := append(armLines("luna", outcome.Fail, 10, "build"), armLines("luna", outcome.Fail, 10, "edit")...)
	i := in([]Candidate{c}, lines...)
	i.Task = "build"
	recs := armRecords(i, c, "", nil)
	// codex: the cell is empty; the rest is luna's 20 fails at SiblingWeight, 10: m = 1/12.
	near(t, "codex mean", recs[1].beta().Mean(), 1.0/12)
	// luna: its cell of 10 fails stays out of its own prior; the rest is the 10 edit fails: m = 1/12.
	near(t, "luna alpha", recs[0].beta().Alpha, PriorWeight*(1.0/12))
	near(t, "luna beta", recs[0].beta().Beta, PriorWeight*(11.0/12)+10)
	// Lines of copilot with no model are the default model's: luna's.
	for k := range lines {
		lines[k].Model = ""
	}
	i = in([]Candidate{c}, lines...)
	i.Task = "build"
	if recs := armRecords(i, c, "", nil); recs[0].cell.n != 10 || recs[1].cell.n != 0 {
		t.Errorf("a line with no model: luna's cell has %v tries, codex's %v", recs[0].cell.n, recs[1].cell.n)
	}
	// A brain with a thin record does not drag a good arm down for good: ten passes win the prior back.
	good := armLines("codex", outcome.OK, 10, "build")
	i = in([]Candidate{c}, append(armLines("luna", outcome.Fail, 10, "build"), good...)...)
	i.Task = "build"
	recs = armRecords(i, c, "", nil)
	if lo, hi := recs[0].beta().Mean(), recs[1].beta().Mean(); hi < 0.8 || lo > 0.2 {
		t.Errorf("after 10 and 10: luna %.2f, codex %.2f", lo, hi)
	}
}

func TestPinOfABrainAloneChoosesAmongItsArms(t *testing.T) {
	c := copilot()
	roles := map[string]Pin{"chat": {Brain: "copilot"}}
	// luna has failed in this cell, and codex has passed: the pin keeps the
	// brain, and the router picks codex, or now and then explores the untried
	// sonnet, but never the arm that fails.
	chose := map[string]int{}
	lines := append(armLines("luna", outcome.Fail, 30, "build"), armLines("codex", outcome.OK, 30, "build")...)
	for rnd := range 20 {
		i := in([]Candidate{c, {Name: "other"}}, lines...)
		i.Task, i.Roles, i.Rand = "build", roles, rnd
		ch, err := Pick(i)
		if err != nil {
			t.Fatal(err)
		}
		if ch.Brain != "copilot" || ch.Model == "luna" || ch.Why != "pinned" {
			t.Fatalf("rand %d: %+v, want copilot on codex or sonnet, pinned", rnd, ch)
		}
		chose[ch.Model]++
	}
	if chose["codex"] < 15 {
		t.Errorf("codex took %d of 20 picks: %v", chose["codex"], chose)
	}
	// A pin with a model is exact, as before.
	roles["chat"] = Pin{Brain: "copilot", Model: "luna"}
	i := in([]Candidate{c}, lines...)
	i.Task, i.Roles = "build", roles
	if ch, _ := Pick(i); ch.Model != "luna" || ch.Why != "pinned" {
		t.Errorf("pinned model: %+v", ch)
	}
	// A brain with one arm keeps the default: the model is left empty.
	roles["chat"] = Pin{Brain: "solo"}
	i = in([]Candidate{{Name: "solo", Model: "m"}}, lines...)
	i.Task, i.Roles = "build", roles
	if ch, _ := Pick(i); ch.Model != "" || ch.Why != "pinned" {
		t.Errorf("one arm: %+v", ch)
	}
}

func TestStickyKeepsTheArm(t *testing.T) {
	c := copilot()
	lines := append(armLines("luna", outcome.OK, 20, "edit"), armLines("codex", outcome.OK, 20, "edit")...)
	for rnd := range 20 {
		i := in([]Candidate{c}, lines...)
		i.Rand, i.Sticky, i.StickyModel = rnd, "copilot", "codex"
		ch, err := Pick(i)
		if err != nil {
			t.Fatal(err)
		}
		if ch.Model != "codex" || ch.Why != "sticky" {
			t.Fatalf("rand %d: %+v, want codex sticky", rnd, ch)
		}
	}
}

func TestArmsOfABrainShareItsDownAndHeadroom(t *testing.T) {
	c := copilot()
	c.Blocked = true
	if _, err := Pick(in([]Candidate{c})); err == nil {
		t.Error("a blocked brain has no arm left")
	}
	d := armLines("luna", outcome.Down, 1, "edit")
	d[0].Time = now.Add(-time.Second)
	if _, err := Pick(in([]Candidate{copilot()}, d...)); err == nil {
		t.Error("a brain that is down has no arm left")
	}
}

func TestEffortShrinksFromTheArmToItsEffortLevel(t *testing.T) {
	c := copilot()
	c.Effort = "medium"
	// codex passes 10 of 10 at low effort in the cell, and has nothing at high.
	var lines []outcome.Line
	for _, l := range armLines("codex", outcome.OK, 10, "build") {
		l.Effort = "low"
		lines = append(lines, l)
	}
	i := in([]Candidate{c}, lines...)
	i.Task = "build"
	at := func(effort string) record { return armRecords(i, c, effort, nil)[1] }
	// At low the lines are the cell; at high they are the arm's other efforts, the prior of a cell with no try.
	near(t, "low cell", at("low").cell.n, 10)
	near(t, "high cell", at("high").cell.n, 0)
	near(t, "high other", at("high").other.n, 10)
	// m1 = 1/2 (nothing else of the brain); m2 = (2*0.5 + 10) / 12.
	near(t, "high mean", at("high").beta().Mean(), (PriorWeight*0.5+10)/(PriorWeight+10))
	// Low's own cell is not counted twice: the same prior as with no line.
	near(t, "low mean", at("low").beta().Mean(), (PriorWeight*0.5+10)/(PriorWeight+10))
	// No effort asked is the brain's default, medium: lines at medium and lines with none are one level.
	lines[0].Effort, lines[1].Effort = "medium", ""
	i = in([]Candidate{c}, lines...)
	i.Task = "build"
	near(t, "default effort cell", armRecords(i, c, "", nil)[1].cell.n, 2)
	// The pin's effort picks the level the draw is made at, and a Choice still carries it.
	i.Roles = map[string]Pin{"chat": {Effort: "high"}}
	if ch, err := Pick(i); err != nil || ch.Effort != "high" {
		t.Errorf("choice = %+v, %v", ch, err)
	}
}

func TestABrainTooSmallForThePromptIsLeftOutUnlessNoneFits(t *testing.T) {
	small := Candidate{Name: "small", Window: 100_000}
	big := Candidate{Name: "big", Window: 1_000_000}
	unknown := Candidate{Name: "unknown"}
	lines := many("small", outcome.OK, 30) // the record favours small
	pick := func(prompt int, cs ...Candidate) string {
		i := in(cs, lines...)
		i.Prompt = prompt
		ch, err := Pick(i)
		if err != nil {
			t.Fatal(err)
		}
		return ch.Brain
	}
	// 60 % of 100k is 60k: a prompt of 60k fits, one token more does not.
	if got := pick(60_000, small, big); got != "small" {
		t.Errorf("a prompt at 60%% of the window: %q, want small", got)
	}
	for rnd := range 10 {
		i := in([]Candidate{small, big}, lines...)
		i.Prompt, i.Rand = 60_001, rnd
		if ch, _ := Pick(i); ch.Brain != "big" {
			t.Fatalf("rand %d: %q, want big: small would prune at once", rnd, ch.Brain)
		}
	}
	// An unknown window is never a reason to leave a brain out.
	if got := pick(500_000, unknown, big); got == "" {
		t.Error("no pick")
	}
	i := in([]Candidate{small, unknown}, lines...)
	i.Prompt = 900_000
	if ch, _ := Pick(i); ch.Brain != "unknown" {
		t.Errorf("unknown window with a huge prompt: %q", ch.Brain)
	}
	// When none fits, the largest window takes the turn.
	if got := pick(5_000_000, small, big, Candidate{Name: "mid", Window: 500_000}); got != "big" {
		t.Errorf("no window fits: %q, want the largest", got)
	}
	// No estimate leaves everything in.
	if got := pick(0, small, big); got != "small" {
		t.Errorf("no prompt size: %q", got)
	}
	// A pin wins over the window, as over every filter.
	i = in([]Candidate{small, big}, lines...)
	i.Prompt, i.Roles = 900_000, map[string]Pin{"chat": {Brain: "small"}}
	if ch, _ := Pick(i); ch.Brain != "small" {
		t.Errorf("pinned: %q", ch.Brain)
	}
}
