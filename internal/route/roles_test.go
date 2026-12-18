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
		{"a fallback that is a string", "[a]\nbrain = \"x\"\nfallback = \"y\"\n", "fallback must be an array of brain names"},
		{"a fallback with a number", "[a]\nbrain = \"x\"\nfallback = [\"y\", 3]\n", "array of brain names (strings)"},
		{"a fallback with an empty name", "[a]\nbrain = \"x\"\nfallback = [\"\"]\n", "array of brain names (strings)"},
		{"a fallback with no brain", "[a]\nfallback = [\"y\"]\n", "fallback list but no brain"},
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

func TestParseRolesFallback(t *testing.T) {
	got, err := ParseRoles([]byte(`
[build]
brain = "claude"
fallback = ["copilot", "grok", "not-a-brain-yet"]

[review]
brain = "claude"
fallback = []

[chat]
brain = "claude"
`))
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"copilot", "grok", "not-a-brain-yet"}; !reflect.DeepEqual(got["build"].Fallback, want) {
		t.Errorf("build fallback = %v", got["build"].Fallback)
	}
	if f := got["review"].Fallback; f == nil || len(f) != 0 {
		t.Errorf("an empty list must stay empty and not nil: %#v", f)
	}
	if got["chat"].Fallback != nil {
		t.Errorf("no key must stay nil: %#v", got["chat"].Fallback)
	}
}

func TestParseArms(t *testing.T) {
	data := []byte("[arms]\nclaude = [\"sonnet\", \"opus\"]\n\"gx10-a\" = []\n\n[build]\nbrain = \"claude\"\n")
	arms, err := ParseArms(data)
	if err != nil || len(arms) != 2 || len(arms["claude"]) != 2 || arms["claude"][1] != "opus" || len(arms["gx10-a"]) != 0 {
		t.Fatalf("arms = %v, err = %v", arms, err)
	}
	roles, err := ParseRoles(data)
	if err != nil || len(roles) != 1 || roles["build"].Brain != "claude" {
		t.Fatalf("[arms] is not a role: %v, %v", roles, err)
	}
	if arms, err := ParseArms([]byte("[build]\nbrain = \"a\"\n")); err != nil || arms != nil {
		t.Errorf("no table: %v, %v", arms, err)
	}
	for _, bad := range []string{"[arms]\nclaude = \"opus\"\n", "[arms]\nclaude = [1]\n", "[arms]\nclaude = [\"\"]\n", "arms = 3\n"} {
		if _, err := ParseArms([]byte(bad)); err == nil {
			t.Errorf("ParseArms(%q) is no error", bad)
		}
	}
}
