package main

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// cfg has three tiers, and "low" and "mid" are pure.
func cfg() Config {
	var c Config
	err := json.Unmarshal([]byte(`{
		"tiers": [
			{"tier": 0, "name": "low", "packages": ["p/low"]},
			{"tier": 1, "name": "mid", "packages": ["p/mid"]},
			{"tier": 2, "name": "high", "packages": ["p/high"]}],
		"pure": {"packages": ["p/low", "p/mid"], "forbidden_imports": ["os"]}}`), &c)
	if err != nil {
		panic(err)
	}
	return c
}

func pkg(path string, imports ...string) Pkg {
	return Pkg{Path: path, Imports: imports, Lines: 10, Files: 1}
}

func TestCleanGraphPasses(t *testing.T) {
	t.Parallel()
	r := Analyze([]Pkg{pkg("p/low"), pkg("p/mid", "p/low"), pkg("p/high", "p/mid", "p/low")}, cfg())
	var out bytes.Buffer
	if !Verdict(r, &out) || out.String() != "tiers: ok\n" {
		t.Fatalf("want ok, got %q", out.String())
	}
}

func TestUpwardEdgeFailsCheck(t *testing.T) {
	t.Parallel()
	r := Analyze([]Pkg{pkg("p/low", "p/high"), pkg("p/mid"), pkg("p/high")}, cfg())
	if len(r.Upward) != 1 || r.Upward[0] != (Edge{"p/low", "p/high"}) {
		t.Fatalf("upward = %v", r.Upward)
	}
	var out bytes.Buffer
	if Verdict(r, &out) {
		t.Fatal("check should fail")
	}
	if !strings.Contains(out.String(), "upward edge: p/low (tier 0) imports p/high (tier 2)") || !strings.HasSuffix(out.String(), "tiers: FAILED\n") {
		t.Fatalf("output %q", out.String())
	}
}

func TestSameTierAndTestEdgesNeverFail(t *testing.T) {
	t.Parallel()
	c := cfg()
	c.Tiers[1].Packages = append(c.Tiers[1].Packages, "p/mid2")
	low := pkg("p/low")
	low.TestImports = []string{"p/high"}
	low.XTestImports = []string{"p/low", "p/mid"}
	r := Analyze([]Pkg{low, pkg("p/mid", "p/mid2"), pkg("p/mid2"), pkg("p/high")}, c)
	if len(r.SameTier) != 1 || len(r.TestUpward) != 2 {
		t.Fatalf("same %v, test upward %v", r.SameTier, r.TestUpward)
	}
	if f := r.Failures(); len(f) != 0 {
		t.Fatalf("failures %v", f)
	}
}

func TestCycle(t *testing.T) {
	t.Parallel()
	// Same tier on purpose, so only the cycle is reported.
	c := cfg()
	c.Tiers[1].Packages = []string{"p/mid", "p/a", "p/b"}
	r := Analyze([]Pkg{pkg("p/low"), pkg("p/mid", "p/a"), pkg("p/a", "p/b"), pkg("p/b", "p/a"), pkg("p/high")}, c)
	if len(r.Cycles) != 1 || !slices.Equal(r.Cycles[0], []string{"p/a", "p/b"}) {
		t.Fatalf("cycles = %v", r.Cycles)
	}
	if f := r.Failures(); len(f) != 1 || !strings.HasPrefix(f[0], "cycle:") {
		t.Fatalf("failures %v", f)
	}
}

func TestUnlayeredAndMissing(t *testing.T) {
	t.Parallel()
	r := Analyze([]Pkg{pkg("p/low"), pkg("p/mid"), pkg("p/extra", "p/low")}, cfg())
	if !slices.Equal(r.Unlayered, []string{"p/extra"}) || !slices.Equal(r.Missing, []string{"p/high"}) {
		t.Fatalf("unlayered %v, missing %v", r.Unlayered, r.Missing)
	}
	if len(r.Failures()) != 2 {
		t.Fatalf("failures %v", r.Failures())
	}
}

func TestTwoTiers(t *testing.T) {
	t.Parallel()
	c := cfg()
	c.Tiers[2].Packages = append(c.Tiers[2].Packages, "p/low")
	r := Analyze([]Pkg{pkg("p/low"), pkg("p/mid"), pkg("p/high")}, c)
	if len(r.MultiTier) != 1 || r.tier["p/low"] != 0 {
		t.Fatalf("multi %v, tier %d", r.MultiTier, r.tier["p/low"])
	}
}

func TestPurityBreak(t *testing.T) {
	t.Parallel()
	low := pkg("p/low")
	low.Ext = []string{"os", "time"}
	high := pkg("p/high", "p/low")
	high.Ext = []string{"os"} // not pure: allowed
	r := Analyze([]Pkg{low, pkg("p/mid"), high}, cfg())
	if !slices.Equal(r.Purity, []string{"p/low imports os"}) {
		t.Fatalf("purity = %v", r.Purity)
	}
	if len(r.Failures()) != 1 {
		t.Fatalf("failures %v", r.Failures())
	}
}

// reachCfg is cfg with the rule that p/low must not reach p/high.
func reachCfg() Config {
	c := cfg()
	c.Reach = []ReachRule{{From: []string{"p/low"}, To: []string{"p/high"}, Why: "keeps low independent"}}
	return c
}

func TestReachBreakThroughIntermediate(t *testing.T) {
	t.Parallel()
	c := reachCfg()
	c.Tiers[1].Packages = []string{"p/mid", "p/a", "p/b"}
	// Two ways from low to high: low -> mid -> a -> high is longer than low -> b -> high.
	r := Analyze([]Pkg{pkg("p/low", "p/mid", "p/b"), pkg("p/mid", "p/a"), pkg("p/a", "p/high"), pkg("p/b", "p/high"), pkg("p/high")}, c)
	want := []string{"p/low", "p/b", "p/high"}
	if len(r.Reach) != 1 || !slices.Equal(r.Reach[0].Path, want) {
		t.Fatalf("reach = %v", r.Reach)
	}
	var out bytes.Buffer
	if Verdict(r, &out) {
		t.Fatal("check should fail")
	}
	line := "reach break: p/low -> p/b -> p/high (keeps low independent)\n"
	if !strings.Contains(out.String(), line) || !strings.HasSuffix(out.String(), "tiers: FAILED\n") {
		t.Fatalf("output %q", out.String())
	}
	var text bytes.Buffer
	r.Text(&text)
	if !strings.Contains(text.String(), "reach breaks") || !strings.Contains(text.String(), "p/low -> p/b -> p/high (keeps low independent)") {
		t.Fatalf("report %q", text.String())
	}
	if !strings.Contains(r.HTML(), "p/low -&gt; p/b -&gt; p/high") {
		t.Error("the HTML does not list the break")
	}
}

func TestReachDirectEdgeIsABreak(t *testing.T) {
	t.Parallel()
	r := Analyze([]Pkg{pkg("p/low", "p/high"), pkg("p/mid"), pkg("p/high")}, reachCfg())
	if len(r.Reach) != 1 || !slices.Equal(r.Reach[0].Path, []string{"p/low", "p/high"}) {
		t.Fatalf("reach = %v", r.Reach)
	}
}

func TestReachClean(t *testing.T) {
	t.Parallel()
	// high reaches low, which the rule allows; low does not reach high.
	c := reachCfg()
	c.Reach = append(c.Reach, ReachRule{From: []string{"p/mid"}, To: []string{"p/mid"}, Why: "itself is no break"})
	r := Analyze([]Pkg{pkg("p/low"), pkg("p/mid", "p/low"), pkg("p/high", "p/mid", "p/low")}, c)
	var out bytes.Buffer
	if !Verdict(r, &out) || out.String() != "tiers: ok\n" || len(r.Reach) != 0 {
		t.Fatalf("want ok, got %q, reach %v", out.String(), r.Reach)
	}
}

func TestReachRuleNamingAMissingPackage(t *testing.T) {
	t.Parallel()
	c := reachCfg()
	c.Reach[0].To = []string{"p/gone"}
	r := Analyze([]Pkg{pkg("p/low"), pkg("p/mid"), pkg("p/high")}, c)
	if !slices.Equal(r.Missing, []string{"p/gone"}) || len(r.Failures()) != 1 {
		t.Fatalf("missing %v, failures %v", r.Missing, r.Failures())
	}
}

func TestBlastRadius(t *testing.T) {
	t.Parallel()
	// high -> mid -> low, and high -> low: low is reached by both, once.
	r := Analyze([]Pkg{pkg("p/low"), pkg("p/mid", "p/low"), pkg("p/high", "p/mid", "p/low")}, cfg())
	got := map[string][2]int{}
	for _, row := range r.Table {
		got[row.Package] = [2]int{row.FanIn, row.Blast}
	}
	want := map[string][2]int{"p/low": {2, 2}, "p/mid": {1, 1}, "p/high": {0, 0}}
	for p, w := range want {
		if got[p] != w {
			t.Errorf("%s: fan-in, blast = %v, want %v", p, got[p], w)
		}
	}
	if r.Table[0].Package != "p/low" {
		t.Errorf("table not sorted by blast radius: %v", r.Table[0])
	}
}

func TestFlags(t *testing.T) {
	t.Parallel()
	low := pkg("util/common")
	low.Lines = 500
	r := Analyze([]Pkg{low, pkg("p/mid", "util/common"), pkg("p/high", "p/mid")}, cfg())
	for _, row := range r.Table {
		if row.Package == "util/common" && !slices.Equal(row.Flags, []string{"junk drawer", "heavy hub"}) {
			t.Errorf("flags = %v", row.Flags)
		}
	}
}

func TestHTMLIsStandaloneAndMarksUpward(t *testing.T) {
	t.Parallel()
	r := Analyze([]Pkg{pkg("p/low", "p/high"), pkg("p/mid"), pkg("p/high")}, cfg())
	h := r.HTML()
	if !strings.Contains(h, `class="edge up"`) || strings.Contains(h, "http://") && !strings.Contains(h, "w3.org") {
		t.Error("upward edge missing or external resource")
	}
	if strings.Contains(h, "<script src") || strings.Contains(h, "<link") {
		t.Error("external resource")
	}
}

// writeModule makes a module "ex" in a temp folder from path -> source.
func writeModule(t *testing.T, files map[string]string) string {
	t.Helper()
	dir := t.TempDir()
	files["go.mod"] = "module ex\n\ngo 1.21\n"
	for name, src := range files {
		p := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(src), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

// A real import cycle must not stop the audit: Load keeps its edges, the cycle
// is reported, and the check fails with the verdict that main turns into exit 1.
func TestLoadKeepsRealImportCycle(t *testing.T) {
	t.Parallel()
	dir := writeModule(t, map[string]string{
		"a/a.go": "package a\n\nimport _ \"ex/b\"\n",
		"b/b.go": "package b\n\nimport _ \"ex/a\"\n",
	})
	pkgs, err := Load(dir)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	var c Config
	if err := json.Unmarshal([]byte(`{"tiers": [{"tier": 0, "name": "all", "packages": ["a", "b"]}]}`), &c); err != nil {
		t.Fatal(err)
	}
	r := Analyze(pkgs, c)
	if len(r.Cycles) != 1 || !slices.Equal(r.Cycles[0], []string{"a", "b"}) {
		t.Fatalf("cycles = %v (pkgs %v)", r.Cycles, pkgs)
	}
	var out bytes.Buffer
	if Verdict(r, &out) {
		t.Fatal("check should fail on a cycle")
	}
	if !strings.Contains(out.String(), "cycle:") || !strings.HasSuffix(out.String(), "tiers: FAILED\n") {
		t.Fatalf("output %q", out.String())
	}
}

// Any other package error still fails Load, so a broken tree never passes.
func TestLoadFailsOnOtherPackageErrors(t *testing.T) {
	t.Parallel()
	cases := map[string]string{
		"syntax error":    "package a\n\nimport (\n",
		"missing package": "package a\n\nimport _ \"nope.invalid/x\"\n",
	}
	for name, src := range cases {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			dir := writeModule(t, map[string]string{"a/a.go": src})
			if _, err := Load(dir); err == nil {
				t.Fatal("Load returned no error")
			}
		})
	}
}
