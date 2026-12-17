package blend

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/bmaltais/omabrain/internal/brain"
	"github.com/bmaltais/omabrain/internal/discover"
)

func listing(models ...string) func(*brain.Spec) {
	return func(s *brain.Spec) { s.Models = models }
}

func TestSelectReadsARoleABrainOrAModelAndNothingElse(t *testing.T) {
	r := newRig(t, spec("claude", listing("opus", "sonnet")), spec("grok", listing("grok-4")), spec("plain"))
	r.write("roles.toml", "[review]\nbrain = \"grok\"\n")
	r.set.Refresh()
	for name, want := range map[string]Selection{
		"review": {Pin: "review"},                  // a role
		"grok":   {Pin: "grok"},                    // a brain
		"opus":   {Pin: "claude", Model: "opus"},   // a model pins the brain that lists it
		"sonnet": {Pin: "claude", Model: "sonnet"}, // whichever it lists
		"grok-4": {Pin: "grok", Model: "grok-4"},
		"plain":  {Pin: "plain"},
	} {
		if got, err := r.set.Select(name); err != nil || got != want {
			t.Errorf("Select(%q) = %+v, %v; want %+v", name, got, err, want)
		}
	}
	_, err := r.set.Select("nosuch")
	if !errors.Is(err, ErrUnknownPin) || !strings.Contains(err.Error(), "known: auto, claude, grok, plain, review") {
		t.Errorf("Select(nosuch) = %v", err)
	}
	// The pin of a turn and of /model are read by one function: a name that
	// pins a turn is the same name that /model reads as a pin.
	for _, name := range []string{"review", "grok", "claude"} {
		sel, _ := r.set.Select(name)
		if _, err := r.set.NewTurn(t.Context(), "x", TurnOpts{Pin: sel.Pin}); err != nil {
			t.Errorf("NewTurn pinned to %q: %v", name, err)
		}
	}
}

func TestChoicesListEachBrainAndModelWithItsStateAndRating(t *testing.T) {
	ratings := filepath.Join(t.TempDir(), "ratings.json")
	if err := os.WriteFile(ratings, []byte(`[
		{"brain":"gx10","model":"","style":"standard","level":3},
		{"brain":"gx10","model":"","style":"worker","level":1},
		{"brain":"claude","model":"opus","style":"standard","level":2}]`), 0o600); err != nil {
		t.Fatal(err)
	}
	r := newRig(t, spec("claude", listing("opus", "haiku")), spec("gx10"))
	r.set = Start(Options{ConfigDir: r.config, StateDir: r.state, RatingsPath: ratings, Now: r.set.opt.Now,
		Discover: r.set.opt.Discover, NewBrain: r.set.opt.NewBrain})
	if err := r.set.Wait(t.Context()); err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, c := range r.set.Choices() {
		got = append(got, strings.Join([]string{c.Pin, c.Model, c.Label, c.State, c.Rating}, "|"))
	}
	want := []string{"claude|opus|opus|ready|standard 2", "claude|haiku|haiku|ready|", "gx10||(default)|ready|standard 3 · worker 1"}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Errorf("choices:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

func TestChoicesWithNoRatingsFileHaveNoRating(t *testing.T) {
	r := newRig(t, spec("claude", listing("opus")))
	for _, path := range []string{"", filepath.Join(t.TempDir(), "none.json")} {
		r.set.opt.RatingsPath = path
		if c := r.set.Choices(); len(c) != 1 || c[0].Rating != "" {
			t.Errorf("path %q: %+v", path, c)
		}
	}
	bad := filepath.Join(t.TempDir(), "bad.json")
	_ = os.WriteFile(bad, []byte("not json"), 0o600)
	r.set.opt.RatingsPath = bad
	if c := r.set.Choices(); len(c) != 1 || c[0].Rating != "" {
		t.Errorf("a file that is not JSON: %+v", c)
	}
}

// A network brain is HOST-MODEL: it shows as its host and the model it runs,
// and still pins by its whole name. An account's headroom is told short.
func TestChoicesShowANetworkBrainAsItsHostAndModelAndHeadroomShort(t *testing.T) {
	r := newRig(t,
		spec("gx10-f5f4-inkling-2-mini-tensorfold", func(s *brain.Spec) { s.Model = "inkling-2-mini-tensorfold" }),
		spec("claude", listing("opus")), spec("copilot", listing("auto")))
	r.found.Headroom = map[string]discover.Headroom{
		"claude":  {Label: "Weekly (7-day)", Percent: 1.4, Threshold: 95},
		"copilot": {Label: "Monthly allowance", Percent: 0, Threshold: 95},
	}
	r.set.Refresh()
	var got []string
	for _, c := range r.set.Choices() {
		got = append(got, strings.Join([]string{c.Brain, c.Label, c.Pin, c.Model, c.Headroom}, "|"))
	}
	want := []string{"gx10-f5f4|inkling-2-mini-tensorfold|gx10-f5f4-inkling-2-mini-tensorfold||",
		"claude|opus|claude|opus|weekly 1%", "copilot|auto|copilot|auto|monthly 0%"}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Errorf("choices:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}
