package route

import (
	"testing"

	"github.com/bmaltais/omabrain/internal/outcome"
)

// priced is copilot's three arms with a catalog price for each.
func priced() Candidate {
	c := copilot()
	c.Prices = map[string]float64{"luna": 0.002, "codex": 0.04, "sonnet": 0.0366}
	return c
}

// costed is n lines of copilot on model in the test's cell, each costing cost.
func costed(model string, n int, cost float64) []outcome.Line {
	ls := armLines(model, outcome.OK, n, "edit")
	for i := range ls {
		ls[i].Cost = cost
	}
	return ls
}

func TestCatalogPriceIsAnArmsCostUntilItHasCalls(t *testing.T) {
	c := priced()
	// No calls: the catalog price, whatever the other arms of the brain have cost.
	i := in([]Candidate{c}, costed("luna", 6, 5)...) // a sibling that cost 5 a call
	recs := armRecords(i, c, "", nil)
	near(t, "codex with no call", recs[1].dollars(0.04, true), 0.04)

	// Two calls of 0.20 on its own: the prior counts as 2 pseudo-calls at the price.
	i = in([]Candidate{c}, append(costed("codex", 2, 0.20), costed("luna", 6, 5)...)...)
	recs = armRecords(i, c, "", nil)
	near(t, "codex after 2 calls", recs[1].dollars(0.04, true), (0.4+2*0.04)/4)

	// Many calls: the measured average takes over.
	i = in([]Candidate{c}, costed("codex", 98, 0.20)...)
	recs = armRecords(i, c, "", nil)
	near(t, "codex after 98 calls", recs[1].dollars(0.04, true), (98*0.2+2*0.04)/100)

	// An arm with its calls in another task starts there, also blended with the price.
	elsewhere := costed("codex", 3, 0.30)
	for k := range elsewhere {
		elsewhere[k].Task = "build"
	}
	i = in([]Candidate{c}, elsewhere...)
	recs = armRecords(i, c, "", nil)
	near(t, "codex elsewhere", recs[1].dollars(0.04, true), (0.9+2*0.04)/5)

	// No catalog price: the record alone, as before (a sibling's calls count, at half weight).
	i = in([]Candidate{c}, costed("luna", 6, 5)...)
	recs = armRecords(i, c, "", nil)
	cost, _ := recs[1].means()
	near(t, "unpriced", recs[1].dollars(0, false), cost)
}

func TestPriceBreaksTheTieOfUnmeasuredArms(t *testing.T) {
	// Two arms nobody has tried: the priced cheap one has the lower cost term, so it wins a mean pick.
	c := priced()
	i := in([]Candidate{c})
	i.Task = "edit"
	got, err := PickMean(i)
	if err != nil {
		t.Fatal(err)
	}
	if got.Model != "luna" {
		t.Errorf("an untried brain at equal belief: picked %q, want the cheapest arm luna", got.Model)
	}
}

func TestByPriceOrdersArmsCheapestFirst(t *testing.T) {
	c := priced()
	d := Candidate{Name: "claude", Prices: map[string]float64{"": 0.0366}} // one arm, the default model
	e := Candidate{Name: "mystery"}                                        // no price, no calls
	got := ByPrice(in([]Candidate{e, c, d}), Pin{})
	var names []string
	for _, p := range got {
		names = append(names, p.Brain+"/"+p.Model)
	}
	want := []string{"copilot/luna", "copilot/sonnet", "claude/", "copilot/codex", "mystery/"}
	if len(names) != len(want) {
		t.Fatalf("got %v, want %v", names, want)
	}
	for k := range want {
		if names[k] != want[k] {
			t.Fatalf("got %v, want %v", names, want)
		}
	}
	if got[len(got)-1].Known {
		t.Error("an arm with no price and no calls is known")
	}
	// Measured calls reorder: the cheap-by-catalog codex that turns out to cost 1 a call moves up the price list.
	i := in([]Candidate{c}, costed("codex", 40, 1)...)
	i.Task = "edit"
	got = ByPrice(i, Pin{})
	if last := got[len(got)-1]; last.Model != "codex" || !last.Known {
		t.Errorf("after 40 calls at 1 dollar the dearest arm is %v, want codex", last)
	}
}
