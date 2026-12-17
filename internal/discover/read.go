package discover

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

// Env is where discovery reads. Home gives the file paths; the two commands
// and the program check are fields so that a test can replace them.
type Env struct {
	State   string // ~/.local/state/omarchy/agent-local
	Config  string // ~/.config/omarchy/agent-local
	Catalog string // /usr/share/omarchy-local-ai/recipes
	// Accounts returns the text of `omarchy agent account list --json`.
	Accounts func() ([]byte, error)
	// CopilotUsage returns the text of `omarchy-agent-usage-copilot --limits-only`:
	// Omarchy's account list has no Copilot.
	CopilotUsage func() ([]byte, error)
	// Network returns the text of `omarchy models network --json`, or of the network.json it writes.
	Network func() ([]byte, error)
	HaveExe func(string) bool
}

// DefaultEnv is this machine's Omarchy, with home as the home folder.
func DefaultEnv(home string) Env {
	state := filepath.Join(home, ".local", "state", "omarchy", "agent-local")
	return Env{
		State:        state,
		Config:       filepath.Join(home, ".config", "omarchy", "agent-local"),
		Catalog:      "/usr/share/omarchy-local-ai/recipes",
		Accounts:     func() ([]byte, error) { return run("omarchy", "agent", "account", "list", "--json") },
		CopilotUsage: func() ([]byte, error) { return run("omarchy-agent-usage-copilot", "--limits-only") },
		Network: func() ([]byte, error) {
			// The command asks every machine of the tailnet and takes about 4 s, so a
			// listing written in the last two minutes is used as it is.
			saved, readErr := os.ReadFile(filepath.Join(state, "network.json"))
			if readErr == nil && fresh(saved, time.Now(), 2*time.Minute) {
				return saved, nil
			}
			if out, err := run("omarchy", "models", "network", "--json"); err == nil {
				return out, nil
			}
			return saved, readErr
		},
		HaveExe: func(exe string) bool { _, err := exec.LookPath(exe); return err == nil },
	}
}

// run runs a program for at most 10 s, with no input, and returns its output.
func run(name string, args ...string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	return exec.CommandContext(ctx, name, args...).Output()
}

// Discover reads Omarchy's files and commands and returns what it found. A
// source that is absent finds nothing; one that fails to read or parse is a
// Problem, and the others still count. No key file is opened: a key file is
// only checked to exist.
func Discover(env Env) Found {
	f := Found{Headroom: map[string]Headroom{}}
	problem := func(what string, err error) { f.Problems = append(f.Problems, fmt.Sprintf("%s: %v", what, err)) }

	recipes := func(id string) (Recipe, bool) {
		if !recipeRE.MatchString(id) {
			return Recipe{}, false
		}
		data, err := os.ReadFile(filepath.Join(env.Catalog, id+".toml"))
		if err != nil {
			return Recipe{}, false
		}
		r, err := ParseRecipe(data)
		if err != nil {
			problem("recipe "+id, err)
			return Recipe{}, false
		}
		return r, true
	}

	// Models that run here.
	if data, err := os.ReadFile(filepath.Join(env.State, "status.json")); err == nil {
		key := filepath.Join(env.Config, "key")
		switch specs, err := ParseStatus(data, recipes, key); {
		case err != nil:
			problem("status.json", err)
		case !isFile(key) && len(specs) > 0:
			problem("local models", errors.New("they run, but "+key+" does not exist"))
		default:
			f.Brains = append(f.Brains, specs...)
		}
	} else if !errors.Is(err, fs.ErrNotExist) {
		problem("status.json", err)
	}

	// Models of paired machines.
	if paired, _ := filepath.Glob(filepath.Join(env.Config, "remotes", "*.json")); len(paired) > 0 {
		var net *Network
		if env.Network != nil {
			if data, err := env.Network(); err == nil {
				if net, err = ParseNetwork(data); err != nil {
					problem("network listing", err)
				}
			}
		}
		sort.Strings(paired)
		for _, path := range paired {
			name := strings.TrimSuffix(filepath.Base(path), ".json")
			data, err := os.ReadFile(path)
			if err != nil {
				problem("remotes/"+name+".json", err)
				continue
			}
			r, err := ParseRemote(name, data)
			if err != nil {
				problem("remotes/"+name+".json", err)
				continue
			}
			key := filepath.Join(env.Config, "remotes", name+".key")
			if !isFile(key) {
				problem("remotes/"+name+".json", errors.New(key+" does not exist"))
				continue
			}
			f.Brains = append(f.Brains, RemoteSpecs(r, key, recipes, net)...)
			f.Unpaired = append(f.Unpaired, UnpairedSpecs(r, recipes, net)...)
		}
	}

	// Signed-in agent CLIs.
	var acc Accounts
	if env.Accounts != nil {
		if data, err := env.Accounts(); err == nil {
			var perr error
			if acc, perr = ParseAccounts(data); perr != nil {
				problem("account list", perr)
			}
		}
	}
	if env.CopilotUsage != nil && env.HaveExe("copilot") {
		if data, err := env.CopilotUsage(); err == nil {
			cp, perr := ParseCopilotUsage(data)
			if perr != nil {
				problem("copilot usage", perr)
			}
			acc.Add(cp)
		}
	}
	if acc.Headroom != nil {
		f.Headroom = acc.Headroom
	}
	f.Brains = append(f.Brains, AgentSpecs(acc, env.HaveExe)...)
	valid := f.Brains[:0]
	for _, s := range f.Brains {
		if err := s.Validate(); err != nil {
			problem("found brain "+s.Name, err)
			continue
		}
		valid = append(valid, s)
	}
	f.Brains = valid
	return f
}

// isFile reports whether path exists as a file; it opens nothing.
func isFile(path string) bool {
	info, err := os.Stat(path)
	return err == nil && info.Mode().IsRegular()
}

// fresh reports whether a network listing was written within maxAge of now.
func fresh(listing []byte, now time.Time, maxAge time.Duration) bool {
	var doc struct {
		UpdatedMS int64 `json:"updated_ms"`
	}
	if json.Unmarshal(listing, &doc) != nil || doc.UpdatedMS <= 0 {
		return false
	}
	age := now.Sub(time.UnixMilli(doc.UpdatedMS))
	return age >= -maxAge && age <= maxAge
}
