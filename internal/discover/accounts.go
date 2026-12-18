package discover

import (
	"encoding/json"
	"fmt"
	"slices"
	"time"

	"github.com/bmaltais/omabrain/internal/brain"
)

// Headroom is how close one provider's account is to its limit: the data the
// router needs to drop a brain whose account is spent (docs/routing.md).
type Headroom struct {
	Provider  string
	Label     string    // the limit that is highest, such as "Weekly (7-day)"
	Percent   float64   // that limit's use, 0 to 100
	Threshold float64   // Omarchy's threshold for the provider, in percent
	ResetsAt  time.Time // when that limit resets; zero when unknown
}

// Over reports whether the account is at or past its threshold and has not
// reset yet.
func (h Headroom) Over(now time.Time) bool {
	return h.Threshold > 0 && h.Percent >= h.Threshold && (h.ResetsAt.IsZero() || now.Before(h.ResetsAt))
}

// Use is how much of the threshold the account has used, from 0 to 1: 0 when
// no threshold is known, 1 at the threshold or past it. The router prices a
// subscription's last drops by it.
func (h Headroom) Use() float64 {
	if h.Threshold <= 0 {
		return 0
	}
	return min(max(h.Percent/h.Threshold, 0), 1)
}

// Accounts is what `omarchy agent account list --json` says, cut to what the
// router uses. It keeps no e-mail, organisation or home.
type Accounts struct {
	SignedIn map[string]bool     // providers with a signed-in account
	Headroom map[string]Headroom // by provider, for the account in use
}

// ParseAccounts reads the output of `omarchy agent account list --json`. Per
// provider it uses the active account when that is signed in, else the first
// signed-in account.
func ParseAccounts(data []byte) (Accounts, error) {
	var providers []struct {
		Provider  string  `json:"provider"`
		Threshold float64 `json:"threshold"`
		Accounts  []struct {
			Active   bool `json:"active"`
			SignedIn bool `json:"signedIn"`
			Limits   []struct {
				Label    string  `json:"label"`
				Percent  float64 `json:"percent"`
				ResetsAt string  `json:"resetsAt"`
			} `json:"limits"`
		} `json:"accounts"`
	}
	if err := json.Unmarshal(data, &providers); err != nil {
		return Accounts{}, fmt.Errorf("account list: %w", err)
	}
	out := Accounts{SignedIn: map[string]bool{}, Headroom: map[string]Headroom{}}
	for _, p := range providers {
		pick := -1
		for i, a := range p.Accounts {
			if a.SignedIn && (pick < 0 || a.Active && !p.Accounts[pick].Active) {
				pick = i
			}
		}
		if pick < 0 || !recipeRE.MatchString(p.Provider) {
			continue
		}
		h := Headroom{Provider: p.Provider, Threshold: p.Threshold}
		for _, l := range p.Accounts[pick].Limits {
			if l.Percent >= h.Percent && (h.Label == "" || l.Percent > h.Percent) {
				h.Label, h.Percent = l.Label, l.Percent
				h.ResetsAt, _ = time.Parse(time.RFC3339Nano, l.ResetsAt)
			}
		}
		out.SignedIn[p.Provider] = true
		out.Headroom[p.Provider] = h
	}
	return out, nil
}

// copilotThreshold is the percent of the monthly allowance at which Copilot
// counts as spent: Omarchy's usage report for it names none, and its other
// providers use 95.
const copilotThreshold = 95

// ParseCopilotUsage reads the output of `omarchy-agent-usage-copilot
// --limits-only` into the Copilot entry of the accounts: signed in when the
// report says `ready`, with the highest limit as its headroom. Omarchy's
// `agent account list` does not know Copilot. The report's account name is
// not kept.
func ParseCopilotUsage(data []byte) (Accounts, error) {
	var doc struct {
		Ready  bool `json:"ready"`
		Limits []struct {
			Label    string  `json:"label"`
			Percent  float64 `json:"percent"`
			ResetsAt string  `json:"resetsAt"`
		} `json:"limits"`
	}
	if err := json.Unmarshal(data, &doc); err != nil {
		return Accounts{}, fmt.Errorf("copilot usage: %w", err)
	}
	out := Accounts{SignedIn: map[string]bool{}, Headroom: map[string]Headroom{}}
	if !doc.Ready {
		return out, nil
	}
	h := Headroom{Provider: "copilot", Threshold: copilotThreshold}
	for _, l := range doc.Limits {
		if l.Percent >= h.Percent && (h.Label == "" || l.Percent > h.Percent) {
			h.Label, h.Percent = l.Label, l.Percent
			h.ResetsAt, _ = time.Parse(time.RFC3339Nano, l.ResetsAt)
		}
	}
	out.SignedIn["copilot"], out.Headroom["copilot"] = true, h
	return out, nil
}

// Add puts the providers of other in a.
func (a *Accounts) Add(other Accounts) {
	if a.SignedIn == nil {
		a.SignedIn, a.Headroom = map[string]bool{}, map[string]Headroom{}
	}
	for p, ok := range other.SignedIn {
		a.SignedIn[p] = ok
	}
	for p, h := range other.Headroom {
		a.Headroom[p] = h
	}
}

// AgentSpecs returns one agent-cli brain for each shipped profile whose CLI
// is signed in and installed (haveExe says whether a program is on PATH). The
// brain's name is the profile's. Its cost is left 0: the CLI reports the real
// cost of each call.
func AgentSpecs(acc Accounts, haveExe func(string) bool) []brain.Spec {
	var specs []brain.Spec
	for _, name := range brain.ShippedProfiles() {
		p, err := brain.LoadProfile(name)
		if err != nil || !acc.SignedIn[p.Provider(name)] || !haveExe(p.Exe) {
			continue
		}
		specs = append(specs, brain.Spec{
			Name: name, Kind: "agent-cli", Profile: name,
			Models: slices.Clone(p.Models), Efforts: slices.Clone(p.Efforts), Does: does(p.Vision),
			Source: brain.SourceFound,
		})
	}
	return specs
}
