package blend

import (
	"strings"
	"testing"

	"github.com/bmaltais/omabrain/internal/brain"
)

func remote(s *brain.Spec) { s.Local = false }

func TestCandidatesCarryTheCatalogPriceOfEachArm(t *testing.T) {
	r := newRig(t, spec("claude-native", remote, withModels("sonnet", "sonnet", "opus", "haiku")), spec("gx10-qwen", withModels("qwen", "qwen")))
	sn := r.set.current()
	c := sn.candidate(sn.byName["claude-native"])
	if c.Prices["opus"] <= c.Prices["sonnet"] || c.Prices["haiku"] <= 0 || c.Prices["haiku"] >= c.Prices["sonnet"] {
		t.Errorf("claude prices = %v, want haiku < sonnet < opus", c.Prices)
	}
	// A local brain with one arm is free at its default model.
	g := sn.candidate(sn.byName["gx10-qwen"])
	if p, ok := g.Prices[""]; !ok || p != 0 {
		t.Errorf("a local brain's default arm: %v, %v; want free", p, ok)
	}
}

func TestTheOwnersCatalogOverridesAPriceAndABadOneIsReported(t *testing.T) {
	r := newRig(t, spec("claude-native", remote, withModels("sonnet", "sonnet", "opus")))
	r.write(brain.CatalogFile, "[claude-native.\"opus\"]\nprice = 0.5\n")
	r.set.Refresh()
	sn := r.set.current()
	if got := sn.candidate(sn.byName["claude-native"]).Prices["opus"]; got != 0.5 {
		t.Errorf("opus = %v, want the owner's 0.5", got)
	}
	r.write(brain.CatalogFile, "[claude-native.\"opus\"]\nprice = -1\n")
	r.set.Refresh()
	if errs := r.set.ConfigErrors(); len(errs) != 1 || !strings.Contains(errs[0], "catalog.toml") {
		t.Errorf("config errors = %v", errs)
	}
	sn = r.set.current()
	if got := sn.candidate(sn.byName["claude-native"]).Prices["opus"]; got <= 0 || got == 0.5 {
		t.Errorf("after a bad file opus = %v, want the default price", got)
	}
}

func TestChoicesShowEachModelsPrice(t *testing.T) {
	r := newRig(t, spec("claude-native", remote, listing("opus", "haiku", "mystery")), spec("gx10"))
	var got []string
	for _, c := range r.set.Choices() {
		got = append(got, c.Label+"|"+c.Price)
	}
	// Per turn: a call's price times the 15 rounds a turn is expected to take with no log.
	want := []string{"opus|$1.10", "haiku|$0.0301", "mystery|-", "(default)|free"}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Errorf("prices:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

func TestChoicesPriceATurnByTheLogsRounds(t *testing.T) {
	r := newRig(t, spec("claude-native", remote, listing("opus", "haiku")))
	l := pass("claude-native", "chat", 4)
	for i := range l {
		l[i].Rounds = 30
	}
	r.log(l...)
	var got []string
	for _, c := range r.set.Choices() {
		got = append(got, c.Label+"|"+c.Price)
	}
	// 30 rounds a turn in the log: twice the no-log prices.
	want := []string{"opus|$2.20", "haiku|$0.0603"}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Errorf("prices:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

func TestBrainsReportListsEachArmWithItsPriceAndRecord(t *testing.T) {
	r := newRig(t, spec("claude-native", remote, withModels("sonnet", "sonnet", "opus", "haiku")), spec("gx10"))
	l := pass("claude-native", "chat", 2)
	for i := range l {
		l[i].Model, l[i].Cost = "claude-opus-5-5", 0.40 // a long id: it counts for the arm opus
	}
	r.log(l...)
	arms := r.set.Parts().Arms
	for _, want := range []string{"ARM", "PRICE/TURN", "TURNS", "MEAN COST/TURN", "claude-native/sonnet", "$0.5490", "claude-native/opus", "$1.10", "claude-native/haiku", "$0.0301", "gx10", "free"} {
		if !strings.Contains(arms, want) {
			t.Errorf("the arms table lacks %q:\n%s", want, arms)
		}
	}
	for _, line := range strings.Split(arms, "\n") {
		if strings.HasPrefix(line, "claude-native/opus") && !(strings.Contains(line, " 2 ") && strings.Contains(line, "$0.4000")) {
			t.Errorf("opus line = %q, want 2 calls and a mean cost of $0.4000", line)
		}
	}
	rep := r.set.Report()
	if !strings.Contains(rep, "claude-native/opus") {
		t.Error("Report leaves the arms out")
	}
	if !strings.Contains(rep, "PRICE/TURN is the catalog's price of a call times 15 rounds") {
		t.Errorf("Report does not say what PRICE/TURN is:\n%s", rep)
	}
}
