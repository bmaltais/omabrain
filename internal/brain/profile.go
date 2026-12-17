package brain

import (
	"embed"
	"fmt"
	"maps"
	"path/filepath"
	"slices"
	"strings"

	"github.com/BurntSushi/toml"
)

//go:embed profiles/*.toml
var shipped embed.FS

// Profile describes one agent CLI (docs/brains.md).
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

	// ModelEfforts lists the efforts of a model that takes others than Efforts
	// (an empty list: the model takes no effort word at all).
	ModelEfforts map[string][]string `toml:"model_efforts"`
	// Stdin is what the CLI reads on stdin: "stream-json" (one user line, as
	// claude takes it), "text" (the prompt as it is), or "" (nothing: the prompt
	// is in a file of Files).
	Stdin string `toml:"stdin"`
	// Files are written in the call's empty folder before the CLI starts: a path
	// relative to the folder, and its text with the holes {system} and {prompt}.
	Files map[string]string `toml:"files"`
	// PromptPrefix starts the prompt: a CLI that reads the prompt text itself
	// (grok runs `/name` as a skill) gets a first line that is no command.
	PromptPrefix string `toml:"prompt_prefix"`
	// EscapeAt puts U+2060 after every `@` in the prompt and the system text, and
	// takes it out of the answer: grok attaches any `@path` it finds.
	EscapeAt bool `toml:"escape_at"`
	// Env is set in the child's environment. CleanEnv starts it from nothing but
	// a few names (cleanEnvKeep) and EnvPass; without it the child inherits ours.
	Env      map[string]string `toml:"env"`
	CleanEnv bool              `toml:"clean_env"`
	EnvPass  []string          `toml:"env_pass"`
	// NoListCheck leaves out the first question of the tools-off self-check
	// (docs/brains.md): a CLI whose answer to "list your tools" is the model's
	// memory of them, not its real list, is judged by the `ls` question alone.
	NoListCheck bool `toml:"no_list_check"`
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
	switch p.Stdin {
	case "", "stream-json", "text":
	default:
		return Profile{}, fmt.Errorf("profile: unknown stdin %q (want stream-json, text or nothing)", p.Stdin)
	}
	for name := range p.Files {
		if !filepath.IsLocal(name) {
			return Profile{}, fmt.Errorf("profile: file %q must be a path inside the call's folder", name)
		}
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
	accepted := p.Efforts
	if only, ok := p.ModelEfforts[model]; ok {
		accepted = only
	}
	mapped, err := MapEffort(accepted, effort)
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
	holes := strings.NewReplacer("{exe}", exe, "{system}", p.escape(system), "{model}", model, "{effort}", mapped)
	argv := make([]string, len(words))
	for i, w := range words {
		argv[i] = holes.Replace(w)
		if len(argv[i]) > maxWord {
			return nil, fmt.Errorf("the system text is too long for one word of a command line")
		}
	}
	return argv, nil
}

// wordJoiner is U+2060, which EscapeAt puts after an `@`: it keeps the CLI from
// reading a mention, and reads as the path to the model.
const wordJoiner = "\u2060"

// escape puts the word joiner after every `@` that has none, and does nothing
// for a profile without EscapeAt.
func (p Profile) escape(s string) string {
	if !p.EscapeAt {
		return s
	}
	return strings.ReplaceAll(strings.ReplaceAll(s, "@"+wordJoiner, "@"), "@", "@"+wordJoiner)
}

// unescape takes the word joiner out of an answer.
func (p Profile) unescape(s string) string {
	if !p.EscapeAt {
		return s
	}
	return strings.ReplaceAll(s, wordJoiner, "")
}

// Prompt is the text the CLI is asked: the prefix, then the text with its
// mentions neutralized.
func (p Profile) Prompt(text string) string { return p.PromptPrefix + p.escape(text) }

// StdinText is what goes on the CLI's stdin for a prompt.
func (p Profile) StdinText(prompt string) (string, error) {
	switch p.Stdin {
	case "stream-json":
		return userLine(prompt)
	case "text":
		return prompt, nil
	}
	return "", nil
}

// FileTexts returns the files of the call's folder with their holes filled.
// The prompt is already escaped (Prompt); the system text is escaped here.
func (p Profile) FileTexts(system, prompt string) map[string]string {
	out := make(map[string]string, len(p.Files))
	holes := strings.NewReplacer("{system}", p.escape(system), "{prompt}", prompt)
	for name, tmpl := range p.Files {
		out[name] = holes.Replace(tmpl)
	}
	return out
}

// cleanEnvKeep are the names a clean environment keeps: what a CLI needs to
// find its program, its home and its account, and nothing that holds a key.
var cleanEnvKeep = []string{"PATH", "HOME", "USER", "LOGNAME", "LANG", "LC_ALL", "TMPDIR",
	"XDG_STATE_HOME", "XDG_CONFIG_HOME", "XDG_CACHE_HOME", "XDG_DATA_HOME", "XDG_RUNTIME_DIR"}

// Environ returns the child's environment for the parent's (os.Environ form).
// nil means the child inherits the parent's.
func (p Profile) Environ(parent []string) []string {
	if !p.CleanEnv && len(p.Env) == 0 {
		return nil
	}
	keep := append(slices.Clone(cleanEnvKeep), p.EnvPass...)
	var env []string
	for _, kv := range parent {
		name, _, _ := strings.Cut(kv, "=")
		if _, set := p.Env[name]; !set && (!p.CleanEnv || slices.Contains(keep, name)) {
			env = append(env, kv)
		}
	}
	for _, name := range slices.Sorted(maps.Keys(p.Env)) {
		env = append(env, name+"="+p.Env[name])
	}
	return env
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
