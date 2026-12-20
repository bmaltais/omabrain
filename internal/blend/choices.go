package blend

import (
	"cmp"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/bmaltais/omabrain/internal/brain"
	"github.com/bmaltais/omabrain/internal/discover"
	"github.com/bmaltais/omabrain/internal/route"
)

// Selection is what /model asks of the next requests: a pin, which is a role
// or a brain, and a model for the pinned brain. The zero value is auto, where
// the router picks. They are the Pin and Model of TurnOpts.
type Selection struct{ Pin, Model string }

// Label is the selection as a person reads it: "auto", a role, a brain, or a
// brain and its model. A selector with no pin (a class, or "local") is shown
// as itself: the router still picks, inside its arms.
func (c Selection) Label() string {
	if c.Pin == "" {
		return cmp.Or(c.Model, "auto")
	}
	return strings.TrimSpace(c.Pin + " " + c.Model)
}

// pinKind says what name pins: "role", "brain", or "" for neither. A role wins
// over a brain of the same name. It is the one place that tells, for a turn's
// pin (NewTurn) and for /model (Select).
func (sn *snapshot) pinKind(name string) string {
	if _, ok := sn.roles[name]; ok {
		return "role"
	}
	if _, ok := sn.byName[name]; ok {
		return "brain"
	}
	return ""
}

// IsBrain says whether name pins a brain rather than a role. A role wins a
// clash, as it does for a turn's pin.
func (s *Set) IsBrain(name string) bool { return s.current().pinKind(name) == "brain" }

// IsSelector says whether name is a class or "local" that no role or brain
// takes: it selects a set of arms for a request (`/NAME text`, `--model`).
func (s *Set) IsSelector(name string) bool {
	return brain.IsSelector(name) && s.current().pinKind(name) == ""
}

// Select reads the name of `/model NAME`: a role or a brain (as `/NAME` pins
// it), a class or "local" (the router picks inside its arms), or a model that
// a brain lists, which pins the first brain found that lists it. "auto" is not
// read here; it clears the selection.
func (s *Set) Select(name string) (Selection, error) {
	snap := s.current()
	if snap.pinKind(name) != "" {
		return Selection{Pin: name}, nil
	}
	if brain.IsSelector(name) {
		if len(snap.catalog.Resolve(name, snap.specs, snap.routerArms)) == 0 {
			return Selection{}, snap.catalog.NoArmsError(name, snap.specs, snap.routerArms)
		}
		return Selection{Model: name}, nil
	}
	for _, spec := range snap.specs {
		if has(spec, name) {
			return Selection{Pin: spec.Name, Model: name}, nil
		}
	}
	return Selection{}, fmt.Errorf("%q: %w and no brain lists it as a model (known: auto, %s)%s", name, ErrUnknownPin, strings.Join(s.Names(), ", "), retiredNote(name))
}

// Choice is one row of the picker of /model: a brain and one model it can
// take, with its state as /brains tells it and its bench rating.
type Choice struct {
	Selection        // Model is "" for the brain's own default
	Brain     string // the brain as shown: a network brain "HOST-MODEL" shows as its host
	Label     string // the model as shown, "(default)" when the brain names none
	Class     string // the model's class in the catalog, "" when it has none
	State     string
	Headroom  string // short, as "weekly 1%"; "" when the account reports none
	Price     string // the catalog's price of a typical turn (a call times the log's mean rounds): "$0.55", "free", "~$0.0225" for an estimate, "-" when unknown
	Rating    string // "" when ratings.json has none
}

// Choices lists every brain and each model it lists, in the order the brains
// were found: a brain that lists no model has one row, at its default.
func (s *Set) Choices() []Choice {
	snap := s.current()
	now := s.opt.Now()
	recent := s.recent()
	down := route.DownBrains(recent, now)
	rounds := route.LogRounds(recent, now)
	ratings := loadRatings(s.opt.RatingsPath)
	var out []Choice
	for _, spec := range snap.specs {
		state, _ := brainState(snap, spec, down, now)
		shown, dflt := spec.Name, "(default)"
		if host, ok := strings.CutSuffix(spec.Name, "-"+spec.Model); ok && spec.Model != "" && host != "" {
			shown, dflt = host, spec.Model // a network brain is HOST-MODEL: its host, and the model it runs
		}
		models := spec.Models
		if len(models) == 0 {
			models = []string{""}
		}
		for _, m := range models {
			label := cmp.Or(m, dflt)
			price, known := snap.catalog.Price(spec, m)
			class, _ := snap.catalog.Class(spec, m)
			out = append(out, Choice{Selection: Selection{Pin: spec.Name, Model: m}, Brain: shown, Label: label, Class: class,
				State: state, Headroom: shortHeadroom(snap.headroom[spec.Name]), Price: priceText(price, known, rounds), Rating: ratings.text(spec.Name, m)})
		}
	}
	return out
}

// shortHeadroom is an account's use as "weekly 1%": the first word of its
// limit's label and the percent, or "" when the account reports nothing.
func shortHeadroom(h discover.Headroom) string {
	if h.Provider == "" && h.Label == "" && h.Percent == 0 && h.Threshold == 0 {
		return ""
	}
	word, _, _ := strings.Cut(strings.ToLower(strings.TrimSpace(h.Label)), " ")
	return strings.TrimSpace(fmt.Sprintf("%s %.0f%%", word, h.Percent))
}

// ratings are the bench results of omabrain-bench, read from one file.
type ratings []struct {
	Brain string `json:"brain"`
	Model string `json:"model"`
	Style string `json:"style"`
	Level int    `json:"level"`
}

// loadRatings reads the file at path. A file that is not there or cannot be
// read gives no ratings: it is optional.
func loadRatings(path string) ratings {
	if path == "" {
		return nil
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return nil
	}
	var r ratings
	if json.Unmarshal(data, &r) != nil {
		return nil
	}
	return r
}

// text is the rating of a brain and model as "standard 3 · worker 1", or "".
func (r ratings) text(brain, model string) string {
	var parts []string
	for _, e := range r {
		if e.Brain == brain && e.Model == model {
			parts = append(parts, fmt.Sprintf("%s %d", e.Style, e.Level))
		}
	}
	return strings.Join(parts, " · ")
}

// RatingsFile is the bench results file that DefaultOptions reads, under the
// home folder, and RatingsEnv the variable that names another one.
var RatingsFile = filepath.Join("github", "omabrain-bench-results", "ratings.json")

const RatingsEnv = "OMABRAIN_RATINGS"
