package brain

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestDefaultCatalogCoversTheDefaultArms(t *testing.T) {
	t.Parallel()
	c, err := DefaultCatalog()
	if err != nil {
		t.Fatal(err)
	}
	for brain, models := range map[string][]string{
		"claude-native":  {"sonnet", "opus", "haiku"},
		"copilot":        {"gpt-6-luna", "gpt-5.3-codex", "claude-sonnet-5.5"},
		"copilot-native": {"gpt-6-luna"},
		"grok-native":    {"grok-4.7"},
	} {
		for _, m := range models {
			p, ok := c.Price(Spec{Name: brain}, m)
			if !ok || p.Dollars <= 0 || p.Source == "" || p.AsOf == "" {
				t.Errorf("%s %s: %+v, %v: want a price, a source and a date", brain, m, p, ok)
			}
		}
	}
	// The native default arm is the same Copilot account on the same model, so
	// its price is copilot's to the last key.
	n, ok := c.Price(Spec{Name: "copilot-native"}, "gpt-6-luna")
	p, okc := c.Price(Spec{Name: "copilot"}, "gpt-6-luna")
	if !ok || !okc {
		t.Fatalf("copilot-native and copilot gpt-6-luna: %v, %v: both want a price", ok, okc)
	}
	if n.Dollars != p.Dollars || n.Source != p.Source || n.AsOf != p.AsOf || n.Note != p.Note {
		t.Errorf("copilot-native gpt-6-luna %+v against copilot's %+v: want the same price, source, date and note", n, p)
	}
	// The order the arms must have: a smaller model costs less.
	price := func(b, m string) float64 { p, _ := c.Price(Spec{Name: b}, m); return p.Dollars }
	if !(price("claude-native", "haiku") < price("claude-native", "sonnet") && price("claude-native", "sonnet") < price("claude-native", "opus")) {
		t.Error("claude-native's arms are not ordered haiku < sonnet < opus")
	}
	// A model nobody priced is unknown, not free.
	if _, ok := c.Price(Spec{Name: "copilot"}, "no-such-model"); ok {
		t.Error("an unknown model has a price")
	}
}

func TestLocalBrainsAreFreeWithoutAnEntry(t *testing.T) {
	t.Parallel()
	c, _ := DefaultCatalog()
	p, ok := c.Price(Spec{Name: "gx10-qwen", Local: true, Model: "qwen"}, "qwen")
	if !ok || p.Dollars != 0 || p.Source != "local" {
		t.Errorf("a local brain: %+v, %v; want free, source local", p, ok)
	}
	// A brain that is not local and has no entry is unknown.
	if _, ok := c.Price(Spec{Name: "openrouter-x", Model: "x"}, "x"); ok {
		t.Error("a remote brain with no entry has a price")
	}
}

func TestOverrideIsMergedKeyByKey(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	path := filepath.Join(dir, "catalog.toml")
	over := `
[copilot."gpt-5.3-codex"]
price = 0.5
[claude-native."opus"]
note = "my note"
[copilot."my-model"]
price = 0.01
`
	if err := os.WriteFile(path, []byte(over), 0o600); err != nil {
		t.Fatal(err)
	}
	c, err := LoadCatalog(path)
	if err != nil {
		t.Fatal(err)
	}
	def, _ := DefaultCatalog()
	p, _ := c.Price(Spec{Name: "copilot"}, "gpt-5.3-codex")
	d, _ := def.Price(Spec{Name: "copilot"}, "gpt-5.3-codex")
	if p.Dollars != 0.5 || p.Source != d.Source || p.AsOf != d.AsOf {
		t.Errorf("price overridden, source and date kept: %+v against %+v", p, d)
	}
	o, _ := c.Price(Spec{Name: "claude-native"}, "opus")
	do, _ := def.Price(Spec{Name: "claude-native"}, "opus")
	if o.Dollars != do.Dollars || o.Note != "my note" {
		t.Errorf("a note alone changes the note only: %+v", o)
	}
	n, ok := c.Price(Spec{Name: "copilot"}, "my-model")
	if !ok || n.Dollars != 0.01 || n.Source != "override" {
		t.Errorf("a new entry: %+v, %v; want its price and source override", n, ok)
	}
	// Nothing else moved.
	if g, _ := c.Price(Spec{Name: "grok-native"}, "grok-4.7"); g.Dollars == 0 {
		t.Error("the default entries are gone")
	}
}

func TestMissingOverrideIsTheDefaultAndABadOneIsAnError(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	c, err := LoadCatalog(filepath.Join(dir, "none.toml"))
	if err != nil {
		t.Fatalf("a missing override: %v", err)
	}
	if _, ok := c.Price(Spec{Name: "grok-native"}, "grok-4.7"); !ok {
		t.Error("a missing override left no default")
	}
	for name, body := range map[string]string{
		"toml":        "[copilot\nprice = 1",
		"negative":    "[copilot.\"x\"]\nprice = -1",
		"unknown":     "[copilot.\"x\"]\nprice = 1\ncolor = \"red\"",
		"no price":    "[copilot.\"x\"]\nsource = \"estimate\"",
		"not a table": "copilot = 3",
		"bad class":   "[copilot.\"x\"]\nprice = 1\nclass = \"huge\"",
	} {
		path := filepath.Join(dir, name+".toml")
		if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
		got, err := LoadCatalog(path)
		if err == nil || !strings.Contains(err.Error(), CatalogFile) {
			t.Errorf("%s: error %v, want one naming the file", name, err)
		}
		// The default still serves: a bad owner file must not leave the router with no prices.
		if _, ok := got.Price(Spec{Name: "grok-native"}, "grok-4.7"); !ok {
			t.Errorf("%s: the default is lost", name)
		}
	}
}
