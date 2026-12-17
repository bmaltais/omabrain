package discover

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"
)

// NetModel is one model of `omarchy models network --json`: a model that a
// paired or pairable machine runs and shares now.
type NetModel struct {
	Host, Recipe string
	Kind         string
	Vision       bool
	Context      int
	Running      bool // its unit is active and its host is not offline
	Paired       bool // this machine connects it
}

// Network is the listing of shared models, by host.
type Network struct {
	hosts  map[string]bool     // hosts the listing knows
	Models map[string]NetModel // "host/recipe"
}

// ParseNetwork reads the output of `omarchy models network --json`, or the
// network.json that holds the same listing.
func ParseNetwork(data []byte) (*Network, error) {
	var doc struct {
		Hosts  map[string]json.RawMessage `json:"hosts"`
		Models map[string]struct {
			Host    string   `json:"host"`
			Recipe  string   `json:"recipe"`
			Kind    string   `json:"kind"`
			Input   []string `json:"input"`
			Ctx     int      `json:"ctx"`
			Unit    string   `json:"unit"`
			Offline string   `json:"offline"`
			Paired  bool     `json:"paired"`
		} `json:"models"`
	}
	if err := json.Unmarshal(data, &doc); err != nil {
		return nil, fmt.Errorf("network listing: %w", err)
	}
	n := &Network{hosts: map[string]bool{}, Models: map[string]NetModel{}}
	for h := range doc.Hosts {
		n.hosts[h] = true
	}
	for id, m := range doc.Models {
		if !hostRE.MatchString(m.Host) || !recipeRE.MatchString(m.Recipe) {
			continue
		}
		vision := false
		for _, in := range m.Input {
			vision = vision || in == "image"
		}
		n.Models[id] = NetModel{Host: m.Host, Recipe: m.Recipe, Kind: m.Kind, Vision: vision, Context: max(m.Ctx, 0),
			Running: m.Unit == "active" && m.Offline == "", Paired: m.Paired}
	}
	return n, nil
}

// Knows reports whether the listing covers host, so that a model it does not
// list is known to be not shared now.
func (n *Network) Knows(host string) bool { return n != nil && n.hosts[host] }

// Model returns the entry of a model of host.
func (n *Network) Model(host, recipe string) (NetModel, bool) {
	if n == nil {
		return NetModel{}, false
	}
	m, ok := n.Models[host+"/"+recipe]
	return m, ok
}

// Recipes returns the recipe ids of host that this machine connects, sorted.
func (n *Network) Recipes(host string) []string {
	var ids []string
	if n == nil {
		return nil
	}
	for _, m := range n.Models {
		if m.Host == host && m.Paired {
			ids = append(ids, m.Recipe)
		}
	}
	sortStrings(ids)
	return ids
}

// Shared returns the models of host in the listing, paired or not, sorted by recipe.
func (n *Network) Shared(host string) []NetModel {
	var out []NetModel
	if n == nil {
		return nil
	}
	for _, m := range n.Models {
		if m.Host == host {
			out = append(out, m)
		}
	}
	slices.SortFunc(out, func(a, b NetModel) int { return strings.Compare(a.Recipe, b.Recipe) })
	return out
}
