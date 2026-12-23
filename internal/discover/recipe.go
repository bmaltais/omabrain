// Package discover builds the brains that Omarchy offers, from its own files
// and commands (docs/brains.md, "Discovery"). The parsers are pure functions of
// file contents; read.go is the one place that touches the machine.
package discover

import (
	"fmt"
	"regexp"
	"slices"

	"github.com/BurntSushi/toml"

	"github.com/bmaltais/omabrain/internal/modelfact"
)

var (
	recipeRE = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,62}$`)
	hostRE   = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?$`)
	dnsRE    = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?(\.[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?)+$`)
)

// Recipe is what a catalog recipe says about a model that a brain needs.
type Recipe struct {
	Kind    string   // text, image, music, video or voice; an absent kind is text
	Vision  bool     // the recipe's input lists image
	Efforts []string // reasoning_efforts: the only efforts its chat template takes
}

// Recipes looks a recipe up by id.
type Recipes func(id string) (Recipe, bool)

// ParseRecipe reads the fields of a recipe file that discovery uses.
func ParseRecipe(data []byte) (Recipe, error) {
	var doc struct {
		Kind             string   `toml:"kind"`
		Input            []string `toml:"input"`
		ReasoningEfforts []string `toml:"reasoning_efforts"`
	}
	if _, err := toml.Decode(string(data), &doc); err != nil {
		return Recipe{}, fmt.Errorf("recipe: %w", err)
	}
	r := Recipe{Kind: doc.Kind, Vision: slices.Contains(doc.Input, "image")}
	if r.Kind == "" {
		r.Kind = "text"
	}
	for _, e := range doc.ReasoningEfforts {
		if slices.Contains(modelfact.Efforts, e) {
			r.Efforts = append(r.Efforts, e)
		}
	}
	return r, nil
}

// does returns the brain's input kinds.
func does(vision bool) []string {
	if vision {
		return []string{"text", "vision"}
	}
	return []string{"text"}
}
