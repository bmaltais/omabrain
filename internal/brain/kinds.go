package brain

import (
	"context"
	"fmt"
	"net/url"
	"regexp"
	"sort"
)

// Brain is what a brain answers to: one request in, one reply out. Every kind
// of Spec builds one (docs/brains.md).
type Brain interface {
	Ask(ctx context.Context, req Request) (Reply, error)
}

// kindDef is one row of the kind registry: the kind's own keys, its checks, and
// its constructor. The table is the one place that names the kinds.
type kindDef struct {
	keys     []string
	validate func(Spec) error
	build    func(Spec) (Brain, error)
}

var kinds = map[string]kindDef{
	"agent-cli": {[]string{"profile", "exe"}, validateAgentCLI, buildAgentCLI},
	"openai":    {[]string{"url", "api_key_env", "api_key_file", "max_tokens", "format", "thinking"}, validateOpenAI, buildOpenAI},
	"command":   {[]string{"command"}, validateCommand, buildCommand},
}

// Kinds returns the kind names, sorted.
func Kinds() []string {
	names := make([]string, 0, len(kinds))
	for k := range kinds {
		names = append(names, k)
	}
	sort.Strings(names)
	return names
}

// New builds the brain of a spec. A request that leaves the model or the effort
// empty gets the spec's own default.
func New(s Spec) (Brain, error) {
	if err := s.Validate(); err != nil {
		return nil, err
	}
	b, err := kinds[s.Kind].build(s)
	if err != nil {
		return nil, fmt.Errorf("brain %s: %w", s.Name, err)
	}
	return withDefaults{b, s.Model, s.Effort}, nil
}

// withDefaults fills the model and the effort a request leaves empty.
type withDefaults struct {
	Brain
	model, effort string
}

// Unwrap returns the brain that the defaults wrap.
func (d withDefaults) Unwrap() Brain { return d.Brain }

func (d withDefaults) Ask(ctx context.Context, req Request) (Reply, error) {
	if req.Model == "" {
		req.Model = d.model
	}
	if req.Effort == "" {
		req.Effort = d.effort
	}
	return d.Brain.Ask(ctx, req)
}

func validateAgentCLI(s Spec) error {
	if s.Profile == "" {
		return fmt.Errorf("brain %s: an agent-cli brain needs a profile", s.Name)
	}
	return nil
}

func buildAgentCLI(s Spec) (Brain, error) {
	b, err := NewAgentCLI(s.Profile)
	if err != nil {
		return nil, err
	}
	b.Name, b.Exe, b.Timeout = s.Name, s.Exe, s.Timeout
	return b, nil
}

var envRE = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)

func validateOpenAI(s Spec) error {
	u, err := url.Parse(s.URL)
	switch {
	case s.URL == "":
		return fmt.Errorf("brain %s: an openai brain needs a url", s.Name)
	case err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "":
		return fmt.Errorf("brain %s: url must be an http or https address", s.Name)
	case u.User != nil || u.RawQuery != "" || u.Fragment != "":
		// A key belongs in api_key_env or api_key_file, not in the address.
		return fmt.Errorf("brain %s: url must hold no user, query or fragment", s.Name)
	case s.APIKeyEnv != "" && s.APIKeyFile != "":
		return fmt.Errorf("brain %s: set api_key_env or api_key_file, not both", s.Name)
	case s.APIKeyEnv != "" && !envRE.MatchString(s.APIKeyEnv):
		return fmt.Errorf("brain %s: api_key_env must be the name of a variable", s.Name)
	case s.Model == "" && len(s.Models) == 0:
		return fmt.Errorf("brain %s: an openai brain needs a model or models", s.Name)
	}
	return nil
}

func validateCommand(s Spec) error {
	if len(s.Command) == 0 || s.Command[0] == "" {
		return fmt.Errorf("brain %s: a command brain needs a command (an argv list)", s.Name)
	}
	return nil
}

// As finds the capability T (Releaser, ToolChecker) in b or in the brains it
// wraps.
func As[T any](b Brain) (T, bool) {
	for b != nil {
		if t, ok := b.(T); ok {
			return t, true
		}
		u, ok := b.(interface{ Unwrap() Brain })
		if !ok {
			break
		}
		b = u.Unwrap()
	}
	var zero T
	return zero, false
}

// Releaser is a brain that keeps state for a session (a live process): Release
// ends it.
type Releaser interface {
	Release(session string)
}

// Release ends what b keeps for the session, when it keeps anything.
func Release(b Brain, session string) {
	if r, ok := As[Releaser](b); ok {
		r.Release(session)
	}
}

// Holder is a brain that keeps state for a session (a live process, a saved
// session): a call on a session it holds sends only what is new.
type Holder interface {
	Holds(session string) bool
}

// Holds reports whether b keeps state for the session. A brain that keeps none
// holds nothing, and every call sends the whole record.
func Holds(b Brain, session string) bool {
	h, ok := As[Holder](b)
	return ok && h.Holds(session)
}
