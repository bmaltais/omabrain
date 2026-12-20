package discover

import (
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/bmaltais/omabrain/internal/brain"
)

func fixture(t *testing.T, rel ...string) []byte {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(append([]string{"..", "..", "testdata", "omarchy"}, rel...)...))
	if err != nil {
		t.Fatal(err)
	}
	return data
}

// catalog serves the fixture recipes.
func catalog(t *testing.T) Recipes {
	return func(id string) (Recipe, bool) {
		data, err := os.ReadFile(filepath.Join("..", "..", "testdata", "omarchy", "catalog", id+".toml"))
		if err != nil {
			return Recipe{}, false
		}
		r, err := ParseRecipe(data)
		if err != nil {
			t.Fatal(err)
		}
		return r, true
	}
}

func names(specs []brain.Spec) []string {
	var out []string
	for _, s := range specs {
		out = append(out, s.Name)
	}
	return out
}

func TestParseRecipe(t *testing.T) {
	tests := []struct {
		name, toml string
		want       Recipe
	}{
		{"no kind is text", `input = ["text"]`, Recipe{Kind: "text"}},
		{"vision from input", `input = ["text", "image"]`, Recipe{Kind: "text", Vision: true}},
		{"efforts kept, unknown dropped", `reasoning_efforts = ["low", "ludicrous", "high"]`, Recipe{Kind: "text", Efforts: []string{"low", "high"}}},
		{"an image model", `kind = "image"`, Recipe{Kind: "image"}},
		{"a recipe's other tables are ignored", "[[variant]]\nctx = 1\n[sampling]\ntemperature = 1.0\n", Recipe{Kind: "text"}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, err := ParseRecipe([]byte(tc.toml))
			if err != nil || !reflect.DeepEqual(got, tc.want) {
				t.Errorf("got %+v, %v; want %+v", got, err, tc.want)
			}
		})
	}
	if _, err := ParseRecipe([]byte("= not toml")); err == nil {
		t.Error("bad TOML must fail")
	}
}

func TestParseStatus(t *testing.T) {
	specs, err := ParseStatus(fixture(t, "state", "status.json"), catalog(t), "/cfg/key")
	if err != nil {
		t.Fatal(err)
	}
	// Running text models on loopback only: not the stopped one, the voice one,
	// the one on the LAN, or the one with a path in its name.
	if got, want := names(specs), []string{"omarchy-no-recipe-text", "omarchy-qwen-small", "omarchy-qwen-vision"}; !slices.Equal(got, want) {
		t.Fatalf("found %v, want %v", got, want)
	}
	small := specs[1]
	want := brain.Spec{Name: "omarchy-qwen-small", Kind: "openai", URL: "http://127.0.0.1:11440/v1", Model: "qwen-small",
		Efforts: []string{"low", "high", "xhigh"}, Does: []string{"text"}, Context: 32768, Local: true, APIKeyFile: "/cfg/key", Source: brain.SourceFound}
	if !reflect.DeepEqual(small, want) {
		t.Errorf("small = %+v\nwant   %+v", small, want)
	}
	if !specs[2].Vision() || specs[2].URL != "http://[::1]:11441/v1" {
		t.Errorf("vision spec = %+v", specs[2])
	}
	if specs[0].Efforts != nil || specs[0].Vision() {
		t.Errorf("a model with no recipe has no capabilities: %+v", specs[0])
	}
	for _, s := range specs {
		if err := s.Validate(); err != nil {
			t.Errorf("%s: %v", s.Name, err)
		}
	}
	if _, err := ParseStatus([]byte("{"), catalog(t), "k"); err == nil {
		t.Error("bad JSON must fail")
	}
}

func TestLoopback(t *testing.T) {
	for url, want := range map[string]bool{
		"http://127.0.0.1:1/v1": true, "http://[::1]:1/v1": true, "http://localhost:1/v1": true, "http://127.5.5.5/v1": true,
		"http://192.168.1.5:1/v1": false, "https://box.example.ts.net/v1": false, "http://u:p@127.0.0.1/v1": false,
		"ftp://127.0.0.1/": false, "": false, "http://127.0.0.1.evil.example/v1": false,
	} {
		if got := loopback(url); got != want {
			t.Errorf("loopback(%q) = %v, want %v", url, got, want)
		}
	}
}

func TestParseRemote(t *testing.T) {
	r, err := ParseRemote("box", fixture(t, "config", "remotes", "box.json"))
	if err != nil || r.Host != "box" || r.DNS != "box.example.ts.net" || len(r.Models) != 5 {
		t.Fatalf("got %+v, %v", r, err)
	}
	if r, err := ParseRemote("whole", fixture(t, "config", "remotes", "whole.json")); err != nil || r.Models != nil {
		t.Errorf("a pairing with no models list keeps Models nil: %+v, %v", r, err)
	}
	for _, name := range []string{"wrongname", "baddns"} {
		if _, err := ParseRemote(name, fixture(t, "config", "remotes", name+".json")); err == nil {
			t.Errorf("%s must be refused", name)
		}
	}
	if _, err := ParseRemote("box", []byte("[")); err == nil {
		t.Error("bad JSON must fail")
	}
}

func TestRemoteSpecs(t *testing.T) {
	net, err := ParseNetwork(fixture(t, "network.json"))
	if err != nil {
		t.Fatal(err)
	}
	box, _ := ParseRemote("box", fixture(t, "config", "remotes", "box.json"))
	whole, _ := ParseRemote("whole", fixture(t, "config", "remotes", "whole.json"))
	tests := []struct {
		name string
		r    Remote
		net  *Network
		want []string
	}{
		// big-text: not in the catalog, the listing says text. in-catalog-text: the catalog
		// says text. pic: image. stopped: the host does not run it. mystery: nobody says.
		{"with the listing", box, net, []string{"box-big-text", "box-in-catalog-text"}},
		// Without a listing only the catalog can say, so big-text and mystery are left out.
		{"without the listing", box, nil, []string{"box-in-catalog-text"}},
		{"a whole-host pairing takes what the listing connects", whole, net, []string{"whole-shared-one"}},
		{"a whole-host pairing with no listing finds nothing", whole, nil, nil},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := RemoteSpecs(tc.r, "/cfg/remotes/"+tc.r.Host+".key", catalog(t), tc.net)
			if !slices.Equal(names(got), tc.want) {
				t.Fatalf("found %v, want %v", names(got), tc.want)
			}
			for _, s := range got {
				if s.Kind != "openai" || !s.Local || s.Source != brain.SourceFound || s.Cost.For(s.Model) != 0 ||
					s.URL != "https://"+tc.r.DNS+"/local-ai/"+s.Model+"/v1" || !strings.HasSuffix(s.APIKeyFile, tc.r.Host+".key") {
					t.Errorf("spec = %+v", s)
				}
				if err := s.Validate(); err != nil {
					t.Error(err)
				}
			}
		})
	}
	got := RemoteSpecs(box, "k", catalog(t), net)
	if !got[0].Vision() || got[0].Context != 131072 {
		t.Errorf("capabilities come from the listing when the catalog has no recipe: %+v", got[0])
	}
	if !got[1].Vision() || got[1].Context != 65536 {
		t.Errorf("a catalog recipe gives vision, the listing the context: %+v", got[1])
	}
}

func TestParseNetworkKnows(t *testing.T) {
	net, err := ParseNetwork(fixture(t, "network.json"))
	if err != nil {
		t.Fatal(err)
	}
	if !net.Knows("box") || net.Knows("elsewhere") || (*Network)(nil).Knows("box") {
		t.Error("Knows reports the hosts of the listing")
	}
	if got := net.Recipes("whole"); !slices.Equal(got, []string{"shared-one"}) {
		t.Errorf("Recipes = %v; a model that is not connected is not listed", got)
	}
	if _, err := ParseNetwork([]byte("x")); err == nil {
		t.Error("bad JSON must fail")
	}
}

func TestParseAccounts(t *testing.T) {
	acc, err := ParseAccounts(fixture(t, "accounts.json"))
	if err != nil {
		t.Fatal(err)
	}
	if !acc.SignedIn["claude"] || acc.SignedIn["codex"] || !acc.SignedIn["grok"] {
		t.Errorf("signed in = %v", acc.SignedIn)
	}
	if _, has := acc.Headroom["codex"]; has {
		t.Error("a provider with no signed-in account has no headroom")
	}
	h := acc.Headroom["claude"]
	reset := time.Date(2026, 12, 20, 7, 0, 0, 0, time.UTC)
	if h.Percent != 96.5 || h.Threshold != 95 || h.Label != "Weekly (7-day)" || !h.ResetsAt.Equal(reset) {
		t.Errorf("claude headroom (the active account, its highest limit) = %+v", h)
	}
	if !h.Over(reset.Add(-time.Hour)) || h.Over(reset.Add(time.Hour)) {
		t.Error("over until it resets")
	}
	if g := acc.Headroom["grok"]; g.Over(reset.Add(-time.Hour)) || g.Threshold != 90 {
		t.Errorf("grok = %+v", g)
	}
	if (Headroom{Percent: 99}).Over(time.Now()) {
		t.Error("no threshold means never over")
	}
	if _, err := ParseAccounts([]byte("{}")); err == nil {
		t.Error("an object is not an account list")
	}
}

func TestParseCopilotUsage(t *testing.T) {
	acc, err := ParseCopilotUsage(fixture(t, "copilot-usage.json"))
	if err != nil {
		t.Fatal(err)
	}
	h := acc.Headroom["copilot"]
	reset := time.Date(2026, 12, 31, 19, 0, 0, 0, time.FixedZone("", -5*3600))
	if !acc.SignedIn["copilot"] || h.Label != "Monthly allowance" || h.Percent != 0.156 || h.Threshold != 95 || !h.ResetsAt.Equal(reset) {
		t.Errorf("accounts = %+v", acc)
	}
	if h.Over(reset.Add(-time.Hour)) {
		t.Error("0.156 percent used is not over")
	}
	if off, _ := ParseCopilotUsage([]byte(`{"ready":false}`)); off.SignedIn["copilot"] || len(off.Headroom) != 0 {
		t.Errorf("a report that is not ready finds nothing: %+v", off)
	}
	if _, err := ParseCopilotUsage([]byte("x")); err == nil {
		t.Error("bad JSON must fail")
	}
}

func TestDiscoverOffersCopilotFromItsUsageReport(t *testing.T) {
	home := t.TempDir()
	env := Env{State: home, Config: home, Catalog: home, HaveExe: func(exe string) bool { return exe == "copilot" },
		CopilotUsage: func() ([]byte, error) { return fixture(t, "copilot-usage.json"), nil }}
	f := Discover(env)
	if got := names(f.Brains); !slices.Equal(got, []string{"copilot-native", "copilot"}) || f.Headroom["copilot"].Percent != 0.156 {
		t.Errorf("found %v, headroom %+v", got, f.Headroom)
	}
	env.HaveExe = func(string) bool { return false }
	if f := Discover(env); len(f.Brains) != 0 {
		t.Errorf("no copilot program, no brain: %v", names(f.Brains))
	}
}

func TestAgentSpecsOfCopilotNeedsItsProgram(t *testing.T) {
	var acc Accounts
	cp, _ := ParseCopilotUsage(fixture(t, "copilot-usage.json"))
	acc.Add(cp)
	got := AgentSpecs(acc, func(exe string) bool { return exe == "copilot" })
	if len(got) != 2 || got[0].Name != "copilot-native" || got[1].Name != "copilot" || got[0].Validate() != nil || got[1].Validate() != nil || got[1].Does == nil {
		t.Fatalf("found %+v", got)
	}
	if got := AgentSpecs(acc, func(string) bool { return false }); len(got) != 0 {
		t.Errorf("copilot without its program is not found: %v", names(got))
	}
}

func TestAgentSpecs(t *testing.T) {
	acc, _ := ParseAccounts(fixture(t, "accounts.json"))
	specs := AgentSpecs(acc, func(string) bool { return true })
	// codex is not signed in, and no codex profile ships; claude and grok are and do (their native profiles sign in as they do).
	if got := names(specs); !slices.Equal(got, []string{"claude-native", "claude", "grok-native", "grok"}) {
		t.Fatalf("found %v", got)
	}
	if g := specs[3]; g.Profile != "grok" || g.Vision() || !slices.Contains(g.Models, "grok-4.7") || g.Validate() != nil {
		t.Errorf("grok spec = %+v", g)
	}
	if n := specs[0]; n.Profile != "claude-native" || !n.Vision() || n.Validate() != nil || !slices.Equal(n.Models, specs[1].Models) {
		t.Errorf("claude-native spec = %+v", n)
	}
	c := specs[1]
	if c.Kind != "agent-cli" || c.Profile != "claude" || !c.Vision() || c.Local || c.Source != brain.SourceFound || len(c.Efforts) == 0 || len(c.Models) == 0 {
		t.Errorf("spec = %+v", c)
	}
	if err := c.Validate(); err != nil {
		t.Error(err)
	}
	if got := AgentSpecs(acc, func(string) bool { return false }); len(got) != 0 {
		t.Errorf("a CLI that is not installed is not found: %v", names(got))
	}
	if got := AgentSpecs(Accounts{}, func(string) bool { return true }); len(got) != 0 {
		t.Errorf("a CLI that is not signed in is not found: %v", names(got))
	}
}

func TestAgentSpecsFindsAgyWhenSignedInAndInstalled(t *testing.T) {
	// Omarchy's account list names agy's sign-in `agy`; the one profile that ships for it is native, with the model families of `agy models` as its models.
	acc, err := ParseAccounts([]byte(`[{"provider":"agy","accounts":[{"active":true,"signedIn":true}]}]`))
	if err != nil {
		t.Fatal(err)
	}
	specs := AgentSpecs(acc, func(exe string) bool { return exe == "agy" })
	if got := names(specs); !slices.Equal(got, []string{"agy-native"}) {
		t.Fatalf("found %v", got)
	}
	if s := specs[0]; s.Kind != "agent-cli" || s.Profile != "agy-native" || s.Vision() || !slices.Equal(s.Models, []string{"gemini-helium", "gemini-4-hydrogen"}) || s.Validate() != nil {
		t.Errorf("spec = %+v", s)
	}
	if got := AgentSpecs(acc, func(string) bool { return false }); len(got) != 0 {
		t.Errorf("without agy on PATH: %v", names(got))
	}
}

func TestMerge(t *testing.T) {
	declared := []brain.Spec{{Name: "claude", Kind: "agent-cli", Profile: "claude", Source: brain.SourceDeclared, Model: "opus"}, {Name: "mine"}}
	found := []brain.Spec{{Name: "claude", Source: brain.SourceFound}, {Name: "omarchy-x", Source: brain.SourceFound}}
	got := Merge(declared, found)
	if !slices.Equal(names(got), []string{"claude", "mine", "omarchy-x"}) {
		t.Fatalf("got %v", names(got))
	}
	if got[0].Source != brain.SourceDeclared || got[0].Model != "opus" {
		t.Errorf("the declared brain must win: %+v", got[0])
	}
	if len(Merge(nil, nil)) != 0 {
		t.Error("nothing merges to nothing")
	}
}

// TestDiscoverFixtureTree runs the thin reader over a copy of the fixtures in a
// scratch home, with fake key files that the test writes.
func TestDiscoverFixtureTree(t *testing.T) {
	home := t.TempDir()
	env := Env{
		State: filepath.Join(home, "state"), Config: filepath.Join(home, "config"), Catalog: filepath.Join("..", "..", "testdata", "omarchy", "catalog"),
		Accounts: func() ([]byte, error) { return fixture(t, "accounts.json"), nil },
		Network:  func() ([]byte, error) { return fixture(t, "network.json"), nil },
		HaveExe:  func(string) bool { return true },
		// Copilot is not asked for here: the tree test keeps its list of brains.
	}
	copyTree := func(src, dst string) {
		if err := os.MkdirAll(dst, 0o755); err != nil {
			t.Fatal(err)
		}
		entries, _ := os.ReadDir(filepath.Join("..", "..", "testdata", "omarchy", src))
		for _, e := range entries {
			if e.IsDir() {
				continue
			}
			if err := os.WriteFile(filepath.Join(dst, e.Name()), fixture(t, src, e.Name()), 0o600); err != nil {
				t.Fatal(err)
			}
		}
	}
	copyTree("state", env.State)
	copyTree(filepath.Join("config", "remotes"), filepath.Join(env.Config, "remotes"))

	// No key files yet: nothing that needs a key is found, and each says why.
	f := Discover(env)
	if got := names(f.Brains); !slices.Equal(got, []string{"claude-native", "claude", "grok-native", "grok"}) {
		t.Errorf("without keys found %v", got)
	}
	if len(f.Problems) < 3 {
		t.Errorf("problems = %v", f.Problems)
	}

	for _, p := range []string{"key", "remotes/box.key", "remotes/whole.key", "remotes/baddns.key", "remotes/wrongname.key"} {
		if err := os.WriteFile(filepath.Join(env.Config, p), []byte("sk-fake-not-a-key\n"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	f = Discover(env)
	want := []string{"omarchy-no-recipe-text", "omarchy-qwen-small", "omarchy-qwen-vision", "box-big-text", "box-in-catalog-text", "whole-shared-one", "claude-native", "claude", "grok-native", "grok"}
	if !slices.Equal(names(f.Brains), want) {
		t.Errorf("found %v, want %v", names(f.Brains), want)
	}
	// Only a text model that runs and is shared, and that no pairing connects, is told.
	if want := []Unpaired{{"whole", "not-connected"}}; !slices.Equal(f.Unpaired, want) {
		t.Errorf("unpaired = %v, want %v", f.Unpaired, want)
	}
	if f.Headroom["claude"].Percent != 96.5 {
		t.Errorf("headroom = %+v", f.Headroom)
	}
	// baddns and wrongname are refused by name, with no content.
	if len(f.Problems) != 2 {
		t.Errorf("problems = %v", f.Problems)
	}
	for _, p := range f.Problems {
		if strings.Contains(p, "sk-fake") {
			t.Errorf("a problem holds key text: %s", p)
		}
	}
	for _, s := range f.Brains {
		if s.Kind == "openai" && !strings.HasPrefix(s.APIKeyFile, env.Config) {
			t.Errorf("%s key file = %s", s.Name, s.APIKeyFile)
		}
	}
}

func TestDiscoverNothing(t *testing.T) {
	home := t.TempDir()
	f := Discover(Env{State: home, Config: home, Catalog: home})
	if len(f.Brains) != 0 || len(f.Problems) != 0 {
		t.Errorf("an empty machine finds nothing: %+v", f)
	}
}

func TestFresh(t *testing.T) {
	now := time.UnixMilli(1_790_000_100_000)
	for _, tc := range []struct {
		name, listing string
		want          bool
	}{
		{"a minute old", `{"updated_ms": 1790000040000}`, true},
		{"an hour old", `{"updated_ms": 1789996500000}`, false},
		{"far in the future", `{"updated_ms": 1790009999000}`, false},
		{"no stamp", `{}`, false},
		{"not json", `x`, false},
	} {
		if got := fresh([]byte(tc.listing), now, 2*time.Minute); got != tc.want {
			t.Errorf("%s: got %v", tc.name, got)
		}
	}
}
