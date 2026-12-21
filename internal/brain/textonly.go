package brain

import (
	"embed"
	"errors"
	"fmt"
	"io/fs"
)

// A text-only form is how a native brain is asked for words alone, with nothing
// to act with (docs/brains.md, "Text-only forms"): a profile of its own in
// profiles/textonly, named for the native profile it stands in for. Only
// blend.AskText (`omabrain retro`) builds one. A turn never does.
//
//go:embed profiles/textonly/*.toml
var textShipped embed.FS

// LoadTextOnly returns the text-only form of the profile named name, and false
// when it has none.
func LoadTextOnly(name string) (Profile, bool, error) {
	data, err := textShipped.ReadFile("profiles/textonly/" + name + ".toml")
	if errors.Is(err, fs.ErrNotExist) {
		return Profile{}, false, nil
	}
	if err != nil {
		return Profile{}, false, err
	}
	p, err := ParseProfile(data)
	if err == nil && p.Native() {
		err = fmt.Errorf("profile: the text-only form of %s is native", name)
	}
	return p, err == nil, err
}

// textForm is a brain that can be asked for words alone in another form.
type textForm interface{ TextOnly() (Brain, bool) }

// TextOnly is the text-only form of b, with the model and the effort that b's
// spec sets; false when b has none.
func TextOnly(b Brain) (Brain, bool) {
	if d, ok := b.(withDefaults); ok {
		form, ok := TextOnly(d.Brain)
		if !ok {
			return nil, false
		}
		return withDefaults{form, d.model, d.effort}, true
	}
	if f, ok := b.(textForm); ok {
		return f.TextOnly()
	}
	return nil, false
}

// TextOnly is the brain of the profile's text-only form.
func (b *AgentCLI) TextOnly() (Brain, bool) {
	if !b.Profile.Native() {
		return nil, false
	}
	p, ok, err := LoadTextOnly(b.profileName)
	if err != nil || !ok {
		return nil, false
	}
	return &AgentCLI{Name: b.Name, Profile: p, Exe: b.Exe, Timeout: b.Timeout, ProbeLimit: b.ProbeLimit}, true
}

// ResidualRisk says what a text-only form of a CLI that cannot turn its tools
// off still cannot rule out; "" for any other brain.
func ResidualRisk(b Brain) string {
	if r, ok := As[interface{ ResidualRisk() string }](b); ok {
		return r.ResidualRisk()
	}
	return ""
}

// ResidualRisk is the profile's (ResidualRisk).
func (b *AgentCLI) ResidualRisk() string { return b.Profile.ResidualRisk }
