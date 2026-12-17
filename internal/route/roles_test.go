package route

import (
	"strings"
	"testing"
)

func TestParseRoles(t *testing.T) {
	got, err := ParseRoles([]byte(`
[build]
brain = "claude"
model = "sonnet"
effort = "high"

[chat]
brain = "-"
effort = "low"

[review]
brain = "local"

[empty]
`))
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]Pin{
		"build":  {Brain: "claude", Model: "sonnet", Effort: "high"},
		"chat":   {Effort: "low"},
		"review": {Brain: "local"},
		"empty":  {},
	}
	if len(got) != len(want) {
		t.Fatalf("got %v", got)
	}
	for k, w := range want {
		if got[k] != w {
			t.Errorf("role %s: got %+v, want %+v", k, got[k], w)
		}
	}
}

func TestParseRolesErrors(t *testing.T) {
	tests := []struct{ name, text, want string }{
		{"an unknown effort", "[a]\neffort = \"hgih\"\n", `unknown effort "hgih"`},
		{"a model with no brain", "[a]\nmodel = \"x\"\n", "pins a model but no brain"},
		{"a model with a dash brain", "[a]\nbrain = \"-\"\nmodel = \"x\"\n", "pins a model but no brain"},
		{"an unknown key", "[a]\nbrian = \"x\"\n", "unknown key"},
		{"not TOML", "[a\n", "roles:"},
		{"a bare key is not a role", "brain = \"x\"\n", "roles:"},
	}
	for _, tc := range tests {
		_, err := ParseRoles([]byte(tc.text))
		if err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: got %v, want %q", tc.name, err, tc.want)
		}
	}
	if got, err := ParseRoles(nil); err != nil || len(got) != 0 {
		t.Errorf("empty file: %v, %v", got, err)
	}
}
