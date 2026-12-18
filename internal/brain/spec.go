package brain

import (
	"fmt"
	"os"
	"regexp"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/BurntSushi/toml"
)

// Spec is the Brain of docs/data-model.md: everything the router and the
// transports need to know about one way to reach a model. It holds the name
// of a key's variable or file, never the key.
type Spec struct {
	Name    string        `toml:"name"`
	Kind    string        `toml:"kind"`
	Models  []string      `toml:"models"`
	Model   string        `toml:"model"`   // the default model
	Efforts []string      `toml:"efforts"` // efforts the brain accepts
	Effort  string        `toml:"effort"`  // the default effort
	Does    []string      `toml:"does"`    // "text", "vision"; empty means text
	Context int           `toml:"context"` // tokens; 0 means unknown
	Cost    Cost          `toml:"cost"`
	Local   bool          `toml:"local"`
	Timeout time.Duration `toml:"timeout"` // the longest wait for one answer; 0 means CallTimeout's default
	Source  string        `toml:"-"`       // SourceDeclared or SourceFound

	// agent-cli
	Profile string `toml:"profile"`
	Exe     string `toml:"exe"`
	// openai
	URL        string `toml:"url"`
	APIKeyEnv  string `toml:"api_key_env"`
	APIKeyFile string `toml:"api_key_file"`
	MaxTokens  int    `toml:"max_tokens"` // the cap on one answer's tokens; 0 means DefaultMaxTokens
	Format     string `toml:"format"`     // "text", "schema" or "tools"; "" means AnswerFormat's default
	Thinking   string `toml:"thinking"`   // "on" or "off"; "" means the default of ThinkingMode
	// command
	Command []string `toml:"command"`
}

// Where a brain came from.
const (
	SourceDeclared = "declared"
	SourceFound    = "found"
)

// Cost is a brain's relative cost of one call: one number, or one number for
// each model. Zero means free. A model with no entry in the table costs Default.
type Cost struct {
	Default  float64
	PerModel map[string]float64
}

// For returns the cost of a call on model.
func (c Cost) For(model string) float64 {
	if v, ok := c.PerModel[model]; ok {
		return v
	}
	return c.Default
}

// UnmarshalTOML reads a number or a table of model to number.
func (c *Cost) UnmarshalTOML(data any) error {
	switch v := data.(type) {
	case int64:
		*c = Cost{Default: float64(v)}
	case float64:
		*c = Cost{Default: v}
	case map[string]any:
		per := map[string]float64{}
		for model, x := range v {
			switch n := x.(type) {
			case int64:
				per[model] = float64(n)
			case float64:
				per[model] = n
			default:
				return fmt.Errorf("cost of %q must be a number", model)
			}
		}
		*c = Cost{PerModel: per}
	default:
		return fmt.Errorf("cost must be a number or a table of model to number")
	}
	if c.Default < 0 {
		return fmt.Errorf("cost must not be negative")
	}
	for model, n := range c.PerModel {
		if n < 0 {
			return fmt.Errorf("cost of %q must not be negative", model)
		}
	}
	return nil
}

// LocalTimeout is the longest wait for one answer of a local or paired openai
// brain. A 27B model on a shared GPU needs minutes, and a slow free brain is
// not a dead one.
const LocalTimeout = 10 * time.Minute

// AgentTimeout is the longest wait for one answer of an agent CLI. A frontier
// model writing a large answer at high effort can pass 3 minutes (a claude
// sonnet build turn at high effort did, and the turn fell to the weakest
// brain). A hung CLI is rare, and the loop has other guards (the repeat guard,
// the round limit, the person's cancel), so a long limit costs little.
const AgentTimeout = 10 * time.Minute

// CallTimeout is the longest wait for one answer: the spec's own `timeout`,
// else LocalTimeout for a local openai brain, else AgentTimeout for an agent
// CLI, else DefaultTimeout.
func (s Spec) CallTimeout() time.Duration {
	switch {
	case s.Timeout > 0:
		return s.Timeout
	case s.Kind == "openai" && s.Local:
		return LocalTimeout
	case s.Kind == "agent-cli":
		return AgentTimeout
	}
	return DefaultTimeout
}

// AnswerFormat is how an openai brain is asked for its answer: the spec's own
// `format`, else DefaultLocalFormat for a local or paired brain, else text. One
// function holds the rule, as CallTimeout does for the limit.
func (s Spec) AnswerFormat() string {
	switch {
	case s.Format != "":
		return s.Format
	case s.Kind == "openai" && s.Local:
		return DefaultLocalFormat
	}
	return FormatText
}

// ThinkingMode is the thinking switch of an openai brain: the spec's own
// `thinking`, else DefaultLocalThinking for a local or paired brain, else ""
// (the server decides).
func (s Spec) ThinkingMode() string {
	switch {
	case s.Thinking != "":
		return s.Thinking
	case s.Kind == "openai" && s.Local:
		return DefaultLocalThinking
	}
	return ""
}

// EffortScale returns the effort words a call can use for model. OpenAI and
// command brains with no declared limit take the shared scale; an agent CLI
// uses its profile, where an empty model override means no effort words.
func (s Spec) EffortScale(model string) ([]string, error) {
	switch s.Kind {
	case "agent-cli":
		p, err := LoadProfile(s.Profile)
		if err != nil {
			return nil, err
		}
		return p.EffortScale(model), nil
	case "openai":
		if s.ThinkingMode() == ThinkingOff {
			return nil, nil
		}
		if len(s.Efforts) > 0 {
			return s.Efforts, nil
		}
		return Efforts, nil
	case "command":
		if !hasEffortHole(s.Command) {
			return nil, nil
		}
		if len(s.Efforts) > 0 {
			return s.Efforts, nil
		}
		return Efforts, nil
	default:
		return nil, nil
	}
}

// Vision reports whether the brain takes images.
func (s Spec) Vision() bool { return slices.Contains(s.Does, "vision") }

var nameRE = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]*$`)

// Validate checks a spec: the name, the kind and the fields the kind needs and
// allows. It is pure; it opens no file and reads no key.
func (s Spec) Validate() error {
	if !nameRE.MatchString(s.Name) {
		return fmt.Errorf("brain name %q must be letters, digits, '.', '_' or '-'", s.Name)
	}
	def, ok := kinds[s.Kind]
	if !ok {
		return fmt.Errorf("brain %s: kind %q must be one of %s", s.Name, s.Kind, strings.Join(Kinds(), ", "))
	}
	for key := range s.kindFields() {
		if !slices.Contains(def.keys, key) {
			return fmt.Errorf("brain %s: %q is not a key of a %s brain (its own keys: %s)", s.Name, key, s.Kind, strings.Join(def.keys, ", "))
		}
	}
	for _, e := range append([]string{s.Effort}, s.Efforts...) {
		if e != "" && effortRank(e) < 0 {
			return fmt.Errorf("brain %s: unknown effort %q (want one of %v)", s.Name, e, Efforts)
		}
	}
	for _, d := range s.Does {
		if d != "text" && d != "vision" {
			return fmt.Errorf("brain %s: does %q must be text or vision", s.Name, d)
		}
	}
	if f := s.Format; f != "" && f != FormatText && f != FormatSchema && f != FormatTools {
		return fmt.Errorf("brain %s: format %q must be %s, %s or %s", s.Name, f, FormatText, FormatSchema, FormatTools)
	}
	if t := s.Thinking; t != "" && t != ThinkingOn && t != ThinkingOff {
		return fmt.Errorf("brain %s: thinking %q must be %s or %s", s.Name, t, ThinkingOn, ThinkingOff)
	}
	if s.Context < 0 || s.Timeout < 0 || s.MaxTokens < 0 {
		return fmt.Errorf("brain %s: context, timeout and max_tokens must not be negative", s.Name)
	}
	return def.validate(s)
}

// kindFields names the kind-specific keys that the spec sets.
func (s Spec) kindFields() map[string]bool {
	set := map[string]bool{}
	for key, on := range map[string]bool{
		"profile": s.Profile != "", "exe": s.Exe != "",
		"url": s.URL != "", "api_key_env": s.APIKeyEnv != "", "api_key_file": s.APIKeyFile != "", "max_tokens": s.MaxTokens != 0,
		"format": s.Format != "", "thinking": s.Thinking != "",
		"command": len(s.Command) > 0,
	} {
		if on {
			set[key] = true
		}
	}
	return set
}

// LoadDeclared reads brains.toml. A missing file declares nothing. An unknown
// key, a bad value or a repeated name is an error that names it; no error
// holds a key.
func LoadDeclared(path string) ([]Spec, error) {
	data, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return ParseDeclared(data)
}

// ParseDeclared reads the text of a brains.toml.
func ParseDeclared(data []byte) ([]Spec, error) {
	var doc struct {
		Brain []Spec `toml:"brain"`
	}
	md, err := toml.Decode(string(data), &doc)
	if err != nil {
		return nil, fmt.Errorf("brains.toml: %w", err)
	}
	if un := md.Undecoded(); len(un) > 0 {
		keys := make([]string, len(un))
		for i, k := range un {
			keys[i] = strings.TrimPrefix(k.String(), "brain.")
		}
		sort.Strings(keys)
		return nil, fmt.Errorf("brains.toml: unknown key %q (a [[brain]] table has: %s)", keys[0], strings.Join(declaredKeys, ", "))
	}
	seen := map[string]bool{}
	for i := range doc.Brain {
		s := &doc.Brain[i]
		if err := s.Validate(); err != nil {
			return nil, fmt.Errorf("brains.toml: %w", err)
		}
		if seen[s.Name] {
			return nil, fmt.Errorf("brains.toml: brain %s is declared twice", s.Name)
		}
		seen[s.Name] = true
		s.Source = SourceDeclared
	}
	return doc.Brain, nil
}

// declaredKeys lists every key a [[brain]] table takes, for the unknown-key error.
var declaredKeys = []string{"name", "kind", "models", "model", "efforts", "effort", "does", "context", "cost", "local", "timeout",
	"profile", "exe", "url", "api_key_env", "api_key_file", "max_tokens", "format", "thinking", "command"}

// DefaultWindow is the context window, in tokens, of a brain whose spec and
// profile name none. It is small on purpose: a loop that prunes for a window
// too small only cuts old results early, and one that assumes too much
// overflows the brain (docs/tool-loop.md, "Long turns").
const DefaultWindow = 32_000

// Window is the context window of the brain in tokens: the spec's own
// `context` when it has one (a found openai brain reports it), else its
// profile's `window` (claude: 200k), else DefaultWindow.
func (s Spec) Window() int {
	if s.Context > 0 {
		return s.Context
	}
	if s.Kind == "agent-cli" {
		if p, err := LoadProfile(s.Profile); err == nil && p.Window > 0 {
			return p.Window
		}
	}
	return DefaultWindow
}

// PromptLimit is the most tokens, as EstimateTokens counts them, of a record
// that one prompt of the brain shows the model in full: its profile's
// `prompt_bytes`, less a tenth for the words of the transcript around the
// messages; 0 for no limit (docs/brains.md, "Grok").
func (s Spec) PromptLimit() int {
	if s.Kind != "agent-cli" {
		return 0
	}
	p, err := LoadProfile(s.Profile)
	if err != nil {
		return 0
	}
	return p.PromptBytes * 9 / 10 / 4
}

// EstimateTokens is the size of text in tokens: bytes divided by four, rounded
// up. It is the one estimate omabrain uses (`/context`, the loop's pruning).
func EstimateTokens(text string) int { return (len(text) + 3) / 4 }
