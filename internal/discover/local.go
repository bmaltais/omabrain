package discover

import (
	"encoding/json"
	"fmt"
	"net"
	"net/url"
	"sort"

	"github.com/bmaltais/omabrain/internal/brain"
)

// ParseStatus returns a brain for each text model of status.json that runs and
// listens on loopback: `omarchy-RECIPE`, an openai brain that sends the key
// file keyFile. A model that is stopped, not text, or reachable off this
// machine is not found.
func ParseStatus(data []byte, recipes Recipes, keyFile string) ([]brain.Spec, error) {
	var doc struct {
		Models map[string]struct {
			Kind     string `json:"kind"`
			Unit     string `json:"unit"`
			Endpoint string `json:"endpoint"`
			Ctx      int    `json:"ctx"`
		} `json:"models"`
	}
	if err := json.Unmarshal(data, &doc); err != nil {
		return nil, fmt.Errorf("status.json: %w", err)
	}
	var specs []brain.Spec
	for rid, m := range doc.Models {
		if !recipeRE.MatchString(rid) || m.Kind != "text" || m.Unit != "active" || !loopback(m.Endpoint) {
			continue
		}
		rec, _ := recipes(rid)
		specs = append(specs, brain.Spec{
			Name: "omarchy-" + rid, Kind: "openai", URL: m.Endpoint, Model: rid,
			Efforts: rec.Efforts, Does: does(rec.Vision), Context: max(m.Ctx, 0),
			Local: true, APIKeyFile: keyFile, Source: brain.SourceFound,
		})
	}
	sort.Slice(specs, func(i, j int) bool { return specs[i].Name < specs[j].Name })
	return specs, nil
}

// loopback reports whether an endpoint is an http address on this machine.
func loopback(endpoint string) bool {
	u, err := url.Parse(endpoint)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.User != nil {
		return false
	}
	host := u.Hostname()
	if host == "localhost" {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}
