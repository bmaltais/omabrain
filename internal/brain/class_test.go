package brain

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestDefaultCatalogClassesClaudeCopilotAndLocal(t *testing.T) {
	t.Parallel()
	c, err := DefaultCatalog()
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		spec          Spec
		model, expect string
	}{
		{Spec{Name: "claude-native"}, "haiku", ClassSmall},
		{Spec{Name: "claude-native"}, "sonnet", ClassLarge},
		{Spec{Name: "claude-native"}, "opus", ClassTop},
		{Spec{Name: "copilot"}, "gpt-6-luna", ClassSmall},
		{Spec{Name: "copilot"}, "gpt-6.1-terra", ClassMedium},
		{Spec{Name: "copilot-native", Model: "gpt-6-luna"}, "", ClassSmall}, // "" is the brain's default model
		{Spec{Name: "gx10-f5f4-qwen3.8-27b-tensorfold", Local: true}, "qwen3.8-27b-tensorfold", ClassMedium},
	} {
		if got, ok := c.Class(tc.spec, tc.model); !ok || got != tc.expect {
			t.Errorf("%s %q: class %q, %v; want %q", tc.spec.Name, tc.model, got, ok, tc.expect)
		}
	}
	// The local table serves local brains only, and a model with no class has none.
	if got, ok := c.Class(Spec{Name: "remote"}, "qwen3.8-27b-tensorfold"); ok {
		t.Errorf("a brain that is not local took the local table's class %q", got)
	}
	if got, ok := c.Class(Spec{Name: "copilot"}, "auto"); ok {
		t.Errorf("auto has the class %q", got)
	}
	// A class alone gives no price: a local model stays free.
	if p, ok := c.Price(Spec{Name: "omarchy-x", Local: true}, "qwen3.8-27b-tensorfold"); !ok || p.Source != "local" {
		t.Errorf("a class-only entry priced a local model: %+v, %v", p, ok)
	}
}

func TestClassOverrideIsMergedKeyByKey(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	path := filepath.Join(dir, CatalogFile)
	body := "[claude-native.\"sonnet\"]\nclass = \"medium\"\n[local.\"my-model\"]\nclass = \"top\"\n"
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	c, err := LoadCatalog(path)
	if err != nil {
		t.Fatal(err)
	}
	if got, _ := c.Class(Spec{Name: "claude-native"}, "sonnet"); got != ClassMedium {
		t.Errorf("sonnet class = %q, want the override medium", got)
	}
	if p, _ := c.Price(Spec{Name: "claude-native"}, "sonnet"); p.Dollars != 0.0366 {
		t.Errorf("the class override lost the price: %+v", p)
	}
	if got, _ := c.Class(Spec{Name: "x", Local: true}, "my-model"); got != ClassTop {
		t.Errorf("an owner's local model class = %q", got)
	}
	if _, err := mergeOver([]byte("[claude-native.\"x\"]\nclass = \"big\"\n")); err == nil || !strings.Contains(err.Error(), "small, medium, large, top") {
		t.Errorf("a class off the ladder: %v, want an error naming the ladder", err)
	}
}

func TestResolve(t *testing.T) {
	t.Parallel()
	c, err := mergeOver([]byte("[cloud.\"big\"]\nclass = \"large\"\n[cloud.\"mini\"]\nclass = \"small\"\n[near.\"mini\"]\nclass = \"small\"\n[near.\"mid\"]\nclass = \"medium\"\n"))
	if err != nil {
		t.Fatal(err)
	}
	specs := []Spec{
		{Name: "cloud", Model: "big", Models: []string{"big", "mini", "unclassed"}},
		{Name: "near", Model: "mid", Models: []string{"mini"}, Local: true},
		{Name: "plain", Model: "x"},
	}
	for selector, want := range map[string][]Arm{
		"small":  {{"cloud", "mini"}, {"near", "mini"}},
		"medium": {{"near", "mid"}},
		"large":  {{"cloud", "big"}},
		"local":  {{"near", "mid"}, {"near", "mini"}},   // a flag, whatever the class
		"mini":   {{"cloud", "mini"}, {"near", "mini"}}, // an exact model: every brain that lists it
		"x":      {{"plain", "x"}},
		"top":    nil,
		"nope":   nil,
	} {
		if got := c.Resolve(selector, specs, nil); !slices.Equal(got, want) {
			t.Errorf("Resolve(%q) = %v, want %v", selector, got, want)
		}
	}
	if got := c.SelectorsOf(specs, nil); !slices.Equal(got, []string{"small", "medium", "large", "local"}) {
		t.Errorf("SelectorsOf = %v", got)
	}
	err = c.NoArmsError("top", specs, nil)
	if err == nil || !strings.Contains(err.Error(), `"top"`) || !strings.Contains(err.Error(), "small, medium, large, local") {
		t.Errorf("an empty class: %v, want the classes that exist", err)
	}
	// A caller that says which arms a brain has is not bound to every listed model.
	first := func(s Spec) []Arm { return s.Arms()[:1] }
	if got := c.Resolve("small", specs, first); got != nil {
		t.Errorf("Resolve(small) over the first arm of each = %v, want none", got)
	}
	if got := c.Resolve("large", specs, first); !slices.Equal(got, []Arm{{"cloud", "big"}}) {
		t.Errorf("Resolve(large) over the first arm of each = %v", got)
	}
	if err := c.NoArmsError("top", nil, nil); err == nil || !strings.Contains(err.Error(), "catalog.toml") {
		t.Errorf("no class at all: %v", err)
	}
}
