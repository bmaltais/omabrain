package brain

import (
	"embed"
	"fmt"
	"strings"

	"github.com/BurntSushi/toml"
)

//go:embed profiles/*.toml
var shipped embed.FS

// Profile describes one agent CLI (docs/brains.md). Fields the first slice
// does not use (env, files, stdin) are left out until a profile needs them.
type Profile struct {
	Exe        string   `toml:"exe"`
	Parser     string   `toml:"parser"`
	Live       bool     `toml:"live"`
	Vision     bool     `toml:"vision"`
	Argv       []string `toml:"argv"`
	ToolsOff   []string `toml:"tools_off"`
	Format     []string `toml:"format"`
	ModelArgv  []string `toml:"model_argv"`
	EffortArgv []string `toml:"effort_argv"`
	Efforts    []string `toml:"efforts"`
	Models     []string `toml:"models"`
	Cheapest   string   `toml:"cheapest"` // the model of the tools-off self-check; "" for the CLI's own
	// DefaultModel is the model of a call that names none (no pin, no --model,
	// no model in the brain's spec). With none set, the CLI would run its own
	// default, which omabrain does not choose; a profile with a `model_argv`
	// should set one (docs/brains.md, "Which model runs").
	DefaultModel string `toml:"default_model"`
	Window       int    `toml:"window"` // the CLI's context window in tokens; 0 means unknown
}

// ParseProfile reads a profile from TOML and checks that its parser exists
// and that it holds no word that would let the CLI act.
func ParseProfile(data []byte) (Profile, error) {
	var p Profile
	md, err := toml.Decode(string(data), &p)
	if err != nil {
		return Profile{}, fmt.Errorf("profile: %w", err)
	}
	if un := md.Undecoded(); len(un) > 0 {
		return Profile{}, fmt.Errorf("profile: unknown field %q", un[0].String())
	}
	if p.Exe == "" || len(p.Argv) == 0 {
		return Profile{}, fmt.Errorf("profile: exe and argv are required")
	}
	if _, ok := parsers[p.Parser]; !ok {
		return Profile{}, fmt.Errorf("profile: unknown parser %q", p.Parser)
	}
	return p, nil
}

// LoadProfile returns a shipped profile by name, such as "claude".
func LoadProfile(name string) (Profile, error) {
	data, err := shipped.ReadFile("profiles/" + name + ".toml")
	if err != nil {
		return Profile{}, fmt.Errorf("no shipped profile %q", name)
	}
	return ParseProfile(data)
}

// Command builds the command of one call: the profile's argv, its tool lock, its
// output words, then the model and the effort when they are given. exe fills
// the {exe} hole. The prompt is not on the command line; it goes on stdin.
func (p Profile) Command(exe, system, model, effort string) ([]string, error) {
	mapped, err := MapEffort(p.Efforts, effort)
	if err != nil {
		return nil, err
	}
	words := append(append(append([]string{}, p.Argv...), p.ToolsOff...), p.Format...)
	if model != "" {
		words = append(words, p.ModelArgv...)
	}
	if mapped != "" {
		words = append(words, p.EffortArgv...)
	}
	holes := strings.NewReplacer("{exe}", exe, "{system}", system, "{model}", model, "{effort}", mapped)
	argv := make([]string, len(words))
	for i, w := range words {
		argv[i] = holes.Replace(w)
		if len(argv[i]) > maxWord {
			return nil, fmt.Errorf("the system text is too long for one word of a command line")
		}
	}
	return argv, nil
}

// maxWord is the longest word a command line takes (Linux: 128 KB).
const maxWord = 131_000

// ShippedProfiles returns the names of the shipped profiles, sorted.
func ShippedProfiles() []string {
	entries, _ := shipped.ReadDir("profiles")
	var names []string
	for _, e := range entries {
		if name, ok := strings.CutSuffix(e.Name(), ".toml"); ok {
			names = append(names, name)
		}
	}
	return names
}
