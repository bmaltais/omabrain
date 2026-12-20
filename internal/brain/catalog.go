package brain

import (
	_ "embed"
	"fmt"
	"os"
	"sort"
	"strings"

	"github.com/BurntSushi/toml"
)

// The price catalog (roadmap 2.7, docs/routing.md "Prices"): what a typical
// call of a brain on a model is expected to cost, in US dollars, known before
// the first call. It is data: the embedded catalog.toml, and the owner's own
// file merged over it.

//go:embed catalog.toml
var defaultCatalog []byte

// CatalogFile is the owner's catalog, in the config folder.
const CatalogFile = "catalog.toml"

// Price is one catalog entry.
type Price struct {
	Dollars float64 // the expected cost of a typical call
	Source  string  // a URL, "estimate", "local" or "override"
	AsOf    string  // the date the source was read
	Note    string
}

// Catalog is the prices by brain and model.
type Catalog struct {
	prices  map[string]map[string]Price
	classes map[string]map[string]string // the class of a model, by brain (class.go)
}

// entry is one table of catalog.toml. A pointer says the key was written, so
// that an override of the price alone keeps the default's source.
type entry struct {
	Price  *float64 `toml:"price"`
	Source *string  `toml:"source"`
	AsOf   *string  `toml:"as_of"`
	Note   *string  `toml:"note"`
	Class  *string  `toml:"class"`
}

type rawCatalog map[string]map[string]entry

// parseRaw reads a catalog file; a key it does not know is an error.
func parseRaw(data []byte) (rawCatalog, error) {
	var shape map[string]any // the decoder lets a number stand for a table: say so
	if _, err := toml.Decode(string(data), &shape); err != nil {
		return nil, err
	}
	for brain, models := range shape {
		m, ok := models.(map[string]any)
		if !ok {
			return nil, fmt.Errorf("%q must be a table of models, as [%s.\"model\"]", brain, brain)
		}
		for model, e := range m {
			if _, ok := e.(map[string]any); !ok {
				return nil, fmt.Errorf("%s %q must be a table with a price or a class", brain, model)
			}
		}
	}
	var raw rawCatalog
	md, err := toml.Decode(string(data), &raw)
	if err != nil {
		return nil, err
	}
	if un := md.Undecoded(); len(un) > 0 {
		return nil, fmt.Errorf("unknown key %q (an entry has: price, source, as_of, note, class)", un[0].String())
	}
	return raw, nil
}

// merge lays over on raw, key by key.
func (raw rawCatalog) merge(over rawCatalog) {
	for brain, models := range over {
		if raw[brain] == nil {
			raw[brain] = map[string]entry{}
		}
		for model, o := range models {
			e := raw[brain][model]
			if o.Price != nil {
				e.Price = o.Price
			}
			if o.Source != nil {
				e.Source = o.Source
			}
			if o.AsOf != nil {
				e.AsOf = o.AsOf
			}
			if o.Note != nil {
				e.Note = o.Note
			}
			if o.Class != nil {
				e.Class = o.Class
			}
			raw[brain][model] = e
		}
	}
}

// build checks every entry and makes the catalog.
func (raw rawCatalog) build() (Catalog, error) {
	c := Catalog{prices: map[string]map[string]Price{}, classes: map[string]map[string]string{}}
	for brain, models := range raw {
		c.prices[brain] = map[string]Price{}
		for model, e := range models {
			if e.Class != nil {
				if !IsClass(*e.Class) {
					return Catalog{}, fmt.Errorf("%s %q: class %q is not one of %s", brain, model, *e.Class, strings.Join(Classes, ", "))
				}
				if c.classes[brain] == nil {
					c.classes[brain] = map[string]string{}
				}
				c.classes[brain][model] = *e.Class
			}
			switch {
			case e.Price == nil && e.Class != nil: // a class alone: the model is not priced here
				continue
			case e.Price == nil:
				return Catalog{}, fmt.Errorf("%s %q has no price", brain, model)
			case *e.Price < 0:
				return Catalog{}, fmt.Errorf("%s %q: the price must not be negative", brain, model)
			}
			p := Price{Dollars: *e.Price, Source: "override"}
			if e.Source != nil {
				p.Source = *e.Source
			}
			if e.AsOf != nil {
				p.AsOf = *e.AsOf
			}
			if e.Note != nil {
				p.Note = *e.Note
			}
			c.prices[brain][model] = p
		}
	}
	return c, nil
}

// DefaultCatalog is the catalog that ships with omabrain.
func DefaultCatalog() (Catalog, error) {
	raw, err := parseRaw(defaultCatalog)
	if err != nil {
		return Catalog{}, fmt.Errorf("catalog.toml (built in): %w", err)
	}
	return raw.build()
}

// LoadCatalog is the default catalog with the file at path merged over it. A
// file that is not there is no override. A file that cannot be read or is not
// valid gives the default catalog and an error that names the file, so a typo
// leaves the router with prices and the owner with a message.
func LoadCatalog(path string) (Catalog, error) {
	def, err := DefaultCatalog()
	if err != nil || path == "" {
		return def, err
	}
	data, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		return def, nil
	}
	if err != nil {
		return def, fmt.Errorf("%s: %w", CatalogFile, err)
	}
	merged, err := mergeOver(data)
	if err != nil {
		return def, fmt.Errorf("%s: %w", CatalogFile, err)
	}
	return merged, nil
}

// mergeOver is the default catalog with the override bytes laid over it.
func mergeOver(over []byte) (Catalog, error) {
	raw, err := parseRaw(defaultCatalog)
	if err != nil {
		return Catalog{}, err
	}
	o, err := parseRaw(over)
	if err != nil {
		return Catalog{}, err
	}
	raw.merge(o)
	return raw.build()
}

// Price is the catalog's price of a call of spec's brain on model ("" is the
// brain's default model). A local brain with no entry is free: its source is
// "local". Any other brain or model with no entry has no known price (false),
// which is not the same as free.
func (c Catalog) Price(spec Spec, model string) (Price, bool) {
	if model == "" {
		model = spec.Model
	}
	if p, ok := c.prices[spec.Name][model]; ok {
		return p, true
	}
	if spec.Local {
		return Price{Source: "local"}, true
	}
	return Price{}, false
}

// Models lists the models the catalog prices for a brain, sorted.
func (c Catalog) Models(brain string) []string {
	var out []string
	for model := range c.prices[brain] {
		out = append(out, model)
	}
	sort.Strings(out)
	return out
}

// Dollars formats a price as the screens show it: "free" for 0, four decimals
// under a dollar (a small model's call costs a fraction of a cent), else two.
func Dollars(v float64) string {
	switch {
	case v == 0:
		return "free"
	case v < 1:
		return fmt.Sprintf("$%.4f", v)
	}
	return fmt.Sprintf("$%.2f", v)
}
