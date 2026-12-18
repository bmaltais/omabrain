package layer

import "testing"

func TestWithPutsAnotherBaseBeforeTheInstructionsAndSkills(t *testing.T) {
	for _, c := range []struct {
		name string
		p    Prompt
		want string
	}{
		{"a base, instructions and a catalog", Prompt{Text: "BASE\n\nrules\n\ncatalog", BaseBytes: 4}, "NEW\n\nrules\n\ncatalog"},
		{"no base", Prompt{Text: "rules\n\ncatalog"}, "NEW\n\nrules\n\ncatalog"},
		{"a base alone", Prompt{Text: "BASE", BaseBytes: 4}, "NEW"},
		{"nothing", Prompt{}, "NEW"},
	} {
		if got := c.p.With("NEW"); got != c.want {
			t.Errorf("%s: %q, want %q", c.name, got, c.want)
		}
	}
}
