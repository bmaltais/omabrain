package discover

import (
	"encoding/json"
	"fmt"
	"sort"

	"github.com/bmaltais/omabrain/internal/brain"
)

func sortStrings(s []string) { sort.Strings(s) }

// Remote is a pairing file of Omarchy: a machine whose models this one uses.
// The file's ssh field is not read.
type Remote struct {
	Host, DNS string
	Models    []string // the models this pairing connects; nil connects all the host shares
}

// ParseRemote reads remotes/NAME.json. The host in the file must be NAME, as
// Omarchy requires, and the dns a plain domain name.
func ParseRemote(name string, data []byte) (Remote, error) {
	var doc struct {
		Host   string   `json:"host"`
		DNS    string   `json:"dns"`
		Models []string `json:"models"`
	}
	if err := json.Unmarshal(data, &doc); err != nil {
		return Remote{}, fmt.Errorf("remotes/%s.json: %w", name, err)
	}
	if !hostRE.MatchString(name) || doc.Host != name || !dnsRE.MatchString(doc.DNS) {
		return Remote{}, fmt.Errorf("remotes/%s.json: not a pairing Omarchy accepts (host must be the file's name, dns a domain name)", name)
	}
	r := Remote{Host: name, DNS: doc.DNS}
	if doc.Models != nil {
		r.Models = []string{}
		for _, m := range doc.Models {
			if recipeRE.MatchString(m) {
				r.Models = append(r.Models, m)
			}
		}
	}
	return r, nil
}

// RemoteSpecs returns a brain `HOST-RECIPE` for each text model that a pairing
// connects. A model is text when its recipe in the catalog says so (a recipe
// with no kind is text); when the catalog has no such recipe, when the
// network listing says so; when neither says, it is left out. When the
// listing covers the host, a model the host does not run and share now is left
// out too, because a call to it would fail. net may be nil.
func RemoteSpecs(r Remote, keyFile string, recipes Recipes, net *Network) []brain.Spec {
	ids := r.Models
	if ids == nil {
		ids = net.Recipes(r.Host) // a pairing of the whole host connects what it shares
	}
	var specs []brain.Spec
	for _, rid := range ids {
		nm, listed := net.Model(r.Host, rid)
		if net.Knows(r.Host) && (!listed || !nm.Running) {
			continue
		}
		rec, inCatalog := recipes(rid)
		vision, ctx := rec.Vision, 0
		switch {
		case inCatalog:
			if listed {
				ctx = nm.Context
			}
		case listed:
			rec = Recipe{Kind: nm.Kind}
			vision, ctx = nm.Vision, nm.Context
		default:
			continue // no one says what it is
		}
		if rec.Kind != "text" {
			continue
		}
		specs = append(specs, brain.Spec{
			Name: r.Host + "-" + rid, Kind: "openai", URL: fmt.Sprintf("https://%s/local-ai/%s/v1", r.DNS, rid), Model: rid,
			Efforts: rec.Efforts, Does: does(vision), Context: ctx,
			Local: true, APIKeyFile: keyFile, Source: brain.SourceFound,
		})
	}
	return specs
}
