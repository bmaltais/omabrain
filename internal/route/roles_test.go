package route

import (
	"reflect"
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
		if !reflect.DeepEqual(got[k], w) {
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

func TestParseRolesEffortByBrain(t *testing.T) {
	got, err := ParseRoles([]byte(`
[build]
brain = "claude"
effort = "high"

[build.effort_by_brain]
"gx10-f5f4-qwen3.8-27b" = "low"
"plain" = "-"

[review.effort_by_brain]
local = "medium"
`))
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]Pin{
		"build":  {Brain: "claude", Effort: "high", EffortBy: map[string]string{"gx10-f5f4-qwen3.8-27b": "low", "plain": ""}},
		"review": {EffortBy: map[string]string{"local": "medium"}},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got %+v, want %+v", got, want)
	}
	for _, tc := range []struct{ role, brain, want string }{
		{"build", "claude", "high"},               // the default
		{"build", "gx10-f5f4-qwen3.8-27b", "low"}, // its own
		{"build", "plain", ""},                    // "-": the brain's own default
		{"review", "claude", ""},                  // no default, no entry
		{"review", "local", "medium"},
	} {
		if e := got[tc.role].EffortFor(tc.brain); e != tc.want {
			t.Errorf("%s on %s: effort %q, want %q", tc.role, tc.brain, e, tc.want)
		}
	}
}

func TestParseRolesEffortByBrainErrors(t *testing.T) {
	for name, text := range map[string]string{
		"a number for an effort":   "[a.effort_by_brain]\nx = 3\n",
		"effort_by_brain a string": "[a]\neffort_by_brain = \"low\"\n",
	} {
		if _, err := ParseRoles([]byte(text)); err == nil {
			t.Errorf("%s: want an error", name)
		}
	}
}

func TestParseRolesRefusesAnEffortNotOnTheScale(t *testing.T) {
	for name, tc := range map[string]struct{ text, want string }{
		"effort":          {"[build]\neffort = \"hgih\"\n", `role "build", key effort: unknown effort "hgih"`},
		"effort_by_brain": {"[build.effort_by_brain]\n\"gx10.qwen\" = \"hgih\"\n", `role "build", key effort_by_brain."gx10.qwen": unknown effort "hgih"`},
	} {
		_, err := ParseRoles([]byte(tc.text))
		if err == nil || !strings.Contains(err.Error(), tc.want) || !strings.Contains(err.Error(), "roles.toml") {
			t.Errorf("%s: err = %v, want %q", name, err, tc.want)
		}
	}
	// Every word of the scale, and "-", are accepted.
	text := "[a]\neffort = \"max\"\n[a.effort_by_brain]\nx = \"none\"\ny = \"-\"\nz = \"xhigh\"\n"
	if _, err := ParseRoles([]byte(text)); err != nil {
		t.Errorf("a valid table: %v", err)
	}
}
