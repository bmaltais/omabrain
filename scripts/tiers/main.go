// Command tiers holds omabrain's packages to the tier map in docs/tiers.json
// (issue #152, docs/architecture.md "Tiers"). It reads the real imports with
// one `go list` call, so no edge is written by hand, and reports upward edges,
// cycles, packages with no tier, purity breaks, reach breaks, and a table of how much each
// package is depended on. It changes no application code.
//
//	go run ./scripts/tiers            the report, and bin/tiers.html
//	go run ./scripts/tiers --check    only the failures; exit 1 on any
package main

import (
	"bytes"
	"cmp"
	"encoding/json"
	"flag"
	"fmt"
	"html"
	"io"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"text/tabwriter"
)

// junkNames are last path elements that tend to collect unrelated code.
var junkNames = []string{"common", "core", "util", "utils", "helpers", "misc", "shared", "base"}

// skipDown is how many tiers an edge must jump down to be listed as a skip.
const skipDown = 3

// Config is docs/tiers.json.
type Config struct {
	Tiers []struct {
		Tier     int      `json:"tier"`
		Name     string   `json:"name"`
		Packages []string `json:"packages"`
	} `json:"tiers"`
	Pure struct {
		Packages         []string `json:"packages"`
		ForbiddenImports []string `json:"forbidden_imports"`
	} `json:"pure"`
	Reach []ReachRule `json:"reach"`
}

// ReachRule says that no package in From may depend on a package in To,
// directly or through other packages, by production imports. Why is shown with
// each break.
type ReachRule struct {
	From []string `json:"from"`
	To   []string `json:"to"`
	Why  string   `json:"why"`
}

// ReachBreak is one From package that reaches one To package: Path is a
// shortest import path from From to To, both included.
type ReachBreak struct {
	Path []string `json:"path"`
	Why  string   `json:"why"`
}

// Pkg is one package as `go list` reports it. Paths have the module prefix
// removed. Imports are the internal production imports; Ext are all the others
// (standard library and third party), which only the purity check reads.
type Pkg struct {
	Path         string
	Imports      []string
	Ext          []string
	TestImports  []string
	XTestImports []string
	Lines, Files int
}

// Edge is one import: From imports To.
type Edge struct{ From, To string }

// Row is one line of the table of packages.
type Row struct {
	Package string   `json:"package"`
	Tier    *int     `json:"tier"`
	FanIn   int      `json:"fan_in"`
	Blast   int      `json:"blast_radius"`
	FanOut  int      `json:"fan_out"`
	Lines   int      `json:"lines"`
	Files   int      `json:"files"`
	Flags   []string `json:"flags,omitempty"`
}

// Report is everything the tool finds.
type Report struct {
	Tiers      map[int][]string `json:"tiers"`
	TierNames  map[int]string   `json:"tier_names"`
	Upward     []Edge           `json:"upward"`
	SameTier   []Edge           `json:"same_tier"`
	Cycles     [][]string       `json:"cycles"`
	Unlayered  []string         `json:"unlayered"`
	MultiTier  []string         `json:"multi_tier"`
	Missing    []string         `json:"missing"`
	Purity     []string         `json:"purity"`
	Reach      []ReachBreak     `json:"reach"`
	TestUpward []string         `json:"test_upward"`
	Skips      []string         `json:"skips"`
	Table      []Row            `json:"table"`
	Rules      []string         `json:"rules"`

	tier  map[string]int // the tier of each package that has one
	edges []Edge         // every production edge
}

// Failures is one line per problem that --check fails on.
func (r *Report) Failures() []string {
	var out []string
	for _, e := range r.Upward {
		out = append(out, fmt.Sprintf("upward edge: %s (tier %d) imports %s (tier %d)", e.From, r.tier[e.From], e.To, r.tier[e.To]))
	}
	for _, c := range r.Cycles {
		out = append(out, "cycle: "+strings.Join(c, " -> "))
	}
	for _, p := range r.Unlayered {
		out = append(out, "no tier: "+p)
	}
	for _, m := range r.MultiTier {
		out = append(out, "two tiers: "+m)
	}
	for _, p := range r.Missing {
		out = append(out, "config names a package that does not exist: "+p)
	}
	for _, p := range r.Purity {
		out = append(out, "purity break: "+p)
	}
	for _, b := range r.Reach {
		out = append(out, "reach break: "+b.Line())
	}
	return out
}

// Line is the path as `a -> b -> c`, then the rule's why.
func (b ReachBreak) Line() string {
	return strings.Join(b.Path, " -> ") + " (" + b.Why + ")"
}

// Analyze builds the report from packages and the tier map. It does no I/O.
func Analyze(pkgs []Pkg, cfg Config) *Report {
	r := &Report{Tiers: map[int][]string{}, TierNames: map[int]string{}, tier: map[string]int{}}
	byPath := map[string]*Pkg{}
	for i := range pkgs {
		byPath[pkgs[i].Path] = &pkgs[i]
	}

	// Tiers: first listing wins; a second one is reported.
	seen := map[string][]int{}
	for _, t := range cfg.Tiers {
		r.TierNames[t.Tier] = t.Name
		for _, p := range t.Packages {
			seen[p] = append(seen[p], t.Tier)
			if _, ok := byPath[p]; !ok {
				r.Missing = append(r.Missing, p)
			}
			if len(seen[p]) == 1 {
				r.tier[p] = t.Tier
			}
			r.Tiers[t.Tier] = append(r.Tiers[t.Tier], p)
		}
	}
	for _, p := range cfg.Pure.Packages {
		if _, ok := byPath[p]; !ok {
			r.Missing = append(r.Missing, p)
		}
	}
	for _, rule := range cfg.Reach {
		for _, p := range slices.Concat(rule.From, rule.To) {
			if _, ok := byPath[p]; !ok {
				r.Missing = append(r.Missing, p)
			}
		}
	}
	for p, ts := range seen {
		if len(ts) > 1 {
			r.MultiTier = append(r.MultiTier, fmt.Sprintf("%s in tiers %v", p, ts))
		}
	}
	for _, ps := range r.Tiers {
		slices.Sort(ps)
	}
	for _, p := range pkgs {
		if _, ok := seen[p.Path]; !ok {
			r.Unlayered = append(r.Unlayered, p.Path)
		}
	}

	// Production edges, split by direction.
	fanIn := map[string][]string{} // importee -> importers
	for _, p := range pkgs {
		for _, to := range p.Imports {
			if _, ok := byPath[to]; !ok {
				continue
			}
			r.edges = append(r.edges, Edge{p.Path, to})
			fanIn[to] = append(fanIn[to], p.Path)
			tf, okf := r.tier[p.Path]
			tt, okt := r.tier[to]
			switch {
			case !okf || !okt:
			case tf < tt:
				r.Upward = append(r.Upward, Edge{p.Path, to})
			case tf == tt:
				r.SameTier = append(r.SameTier, Edge{p.Path, to})
			case tf-tt >= skipDown:
				r.Skips = append(r.Skips, fmt.Sprintf("%s (tier %d) -> %s (tier %d): %d tiers", p.Path, tf, to, tt, tf-tt))
			}
		}
	}
	// Test-only edges that point upward.
	for _, p := range pkgs {
		for kind, list := range map[string][]string{"TestImports": p.TestImports, "XTestImports": p.XTestImports} {
			for _, to := range list {
				tf, okf := r.tier[p.Path]
				tt, okt := r.tier[to]
				if okf && okt && to != p.Path && tf < tt {
					r.TestUpward = append(r.TestUpward, fmt.Sprintf("%s (tier %d) imports %s (tier %d) in %s", p.Path, tf, to, tt, kind))
				}
			}
		}
	}
	r.Cycles = cycles(r.edges)
	r.Purity = purity(pkgs, cfg)
	r.Reach = reach(r.edges, cfg.Reach)

	sortEdges(r.Upward)
	sortEdges(r.SameTier)
	slices.Sort(r.Skips)
	slices.Sort(r.TestUpward)
	slices.Sort(r.Missing)
	slices.Sort(r.MultiTier)
	slices.Sort(r.Unlayered)
	r.table(pkgs, fanIn)
	return r
}

func sortEdges(es []Edge) {
	slices.SortFunc(es, func(a, b Edge) int {
		return cmp.Or(cmp.Compare(a.From, b.From), cmp.Compare(a.To, b.To))
	})
}

// purity lists the forbidden imports of the packages the docs call pure.
func purity(pkgs []Pkg, cfg Config) []string {
	pure := map[string]bool{}
	for _, p := range cfg.Pure.Packages {
		pure[p] = true
	}
	bad := map[string]bool{}
	for _, f := range cfg.Pure.ForbiddenImports {
		bad[f] = true
	}
	var out []string
	for _, p := range pkgs {
		if !pure[p.Path] {
			continue
		}
		for _, imp := range slices.Concat(p.Imports, p.Ext) {
			if bad[imp] {
				out = append(out, fmt.Sprintf("%s imports %s", p.Path, imp))
			}
		}
	}
	slices.Sort(out)
	return out
}

// reach checks the reach rules against the production edges. For each pair of
// a From and a To package it searches breadth-first, so the path it keeps is a
// shortest one; a package that reaches itself is not a break.
func reach(edges []Edge, rules []ReachRule) []ReachBreak {
	adj := map[string][]string{}
	for _, e := range edges {
		adj[e.From] = append(adj[e.From], e.To)
	}
	for _, to := range adj {
		slices.Sort(to) // the same shortest path every run
	}
	var out []ReachBreak
	for _, rule := range rules {
		for _, from := range rule.From {
			prev := map[string]string{from: ""}
			for queue := []string{from}; len(queue) > 0; queue = queue[1:] {
				for _, w := range adj[queue[0]] {
					if _, ok := prev[w]; !ok {
						prev[w] = queue[0]
						queue = append(queue, w)
					}
				}
			}
			for _, to := range rule.To {
				if _, ok := prev[to]; !ok || to == from {
					continue
				}
				var path []string
				for v := to; v != ""; v = prev[v] {
					path = append(path, v)
				}
				slices.Reverse(path)
				out = append(out, ReachBreak{Path: path, Why: rule.Why})
			}
		}
	}
	slices.SortFunc(out, func(a, b ReachBreak) int { return cmp.Compare(a.Line(), b.Line()) })
	return out
}

// cycles returns the strongly connected components of more than one package
// (Tarjan), each sorted, in order of their first member.
func cycles(edges []Edge) [][]string {
	adj := map[string][]string{}
	var nodes []string
	for _, e := range edges {
		for _, n := range []string{e.From, e.To} {
			if _, ok := adj[n]; !ok {
				adj[n] = nil
				nodes = append(nodes, n)
			}
		}
		adj[e.From] = append(adj[e.From], e.To)
	}
	slices.Sort(nodes)
	index := map[string]int{}
	low := map[string]int{}
	on := map[string]bool{}
	var stack []string
	var out [][]string
	next := 0
	var visit func(v string)
	visit = func(v string) {
		next++
		index[v], low[v] = next, next
		stack = append(stack, v)
		on[v] = true
		for _, w := range adj[v] {
			if index[w] == 0 {
				visit(w)
				low[v] = min(low[v], low[w])
			} else if on[w] {
				low[v] = min(low[v], index[w])
			}
		}
		if low[v] == index[v] {
			var comp []string
			for {
				w := stack[len(stack)-1]
				stack = stack[:len(stack)-1]
				on[w] = false
				comp = append(comp, w)
				if w == v {
					break
				}
			}
			if len(comp) > 1 {
				slices.Sort(comp)
				out = append(out, comp)
			}
		}
	}
	for _, n := range nodes {
		if index[n] == 0 {
			visit(n)
		}
	}
	slices.SortFunc(out, func(a, b []string) int { return cmp.Compare(a[0], b[0]) })
	return out
}

// table fills the table of packages and its flags.
func (r *Report) table(pkgs []Pkg, fanIn map[string][]string) {
	n := len(pkgs)
	lines := make([]int, n)
	for i, p := range pkgs {
		lines[i] = p.Lines
	}
	slices.SortFunc(lines, func(a, b int) int { return cmp.Compare(b, a) })
	quart := 0
	if n > 0 {
		quart = lines[(n+3)/4-1]
	}
	r.Rules = []string{
		"junk drawer: the last path element is one of " + strings.Join(junkNames, ", "),
		fmt.Sprintf("heavy hub: blast radius >= half of the other packages (>= %d of %d) and lines in the top quartile (>= %d, the %dth largest of %d)",
			(n)/2, n-1, quart, (n+3)/4, n),
	}
	for _, p := range pkgs {
		row := Row{Package: p.Path, FanIn: len(fanIn[p.Path]), FanOut: len(p.Imports), Lines: p.Lines, Files: p.Files}
		row.Blast = blast(p.Path, fanIn)
		if t, ok := r.tier[p.Path]; ok {
			row.Tier = &t
		}
		if slices.Contains(junkNames, path.Base(p.Path)) {
			row.Flags = append(row.Flags, "junk drawer")
		}
		if n > 1 && row.Blast*2 >= n-1 && p.Lines >= quart {
			row.Flags = append(row.Flags, "heavy hub")
		}
		r.Table = append(r.Table, row)
	}
	slices.SortFunc(r.Table, func(a, b Row) int {
		return cmp.Or(cmp.Compare(b.Blast, a.Blast), cmp.Compare(b.FanIn, a.FanIn), cmp.Compare(a.Package, b.Package))
	})
}

// blast counts the packages that import p, directly or through others.
func blast(p string, fanIn map[string][]string) int {
	seen := map[string]bool{p: true}
	todo := []string{p}
	for len(todo) > 0 {
		v := todo[len(todo)-1]
		todo = todo[:len(todo)-1]
		for _, u := range fanIn[v] {
			if !seen[u] {
				seen[u] = true
				todo = append(todo, u)
			}
		}
	}
	return len(seen) - 1
}

// Text writes the report.
func (r *Report) Text(w io.Writer) {
	fmt.Fprintln(w, "TIERS")
	for _, t := range sortedTiers(r.Tiers) {
		fmt.Fprintf(w, "  %d %s: %s\n", t, r.TierNames[t], strings.Join(r.Tiers[t], ", "))
	}
	section := func(title string, lines []string) {
		fmt.Fprintf(w, "\n%s (%d)\n", title, len(lines))
		for _, l := range lines {
			fmt.Fprintln(w, "  "+l)
		}
	}
	edgeLines := func(es []Edge, tiers bool) []string {
		var out []string
		for _, e := range es {
			if tiers {
				out = append(out, fmt.Sprintf("%s (tier %d) -> %s (tier %d)", e.From, r.tier[e.From], e.To, r.tier[e.To]))
			} else {
				out = append(out, e.From+" -> "+e.To)
			}
		}
		return out
	}
	var cyc []string
	for _, c := range r.Cycles {
		cyc = append(cyc, strings.Join(c, ", "))
	}
	fmt.Fprintln(w, "\nVIOLATIONS")
	section("upward edges (importer tier < imported tier)", edgeLines(r.Upward, true))
	section("cycles", cyc)
	section("packages with no tier", r.Unlayered)
	section("packages in two tiers", r.MultiTier)
	section("config packages that do not exist", r.Missing)
	section("purity breaks", r.Purity)
	var rb []string
	for _, b := range r.Reach {
		rb = append(rb, b.Line())
	}
	section("reach breaks (a package reaches one it must not, directly or through others)", rb)
	section("same-tier edges (allowed, shown)", edgeLines(r.SameTier, true))
	fmt.Fprintln(w, "\nWARNINGS")
	section("test-only upward edges", r.TestUpward)

	fmt.Fprintln(w, "\nPACKAGES (by blast radius, then fan-in)")
	tw := tabwriter.NewWriter(w, 2, 0, 2, ' ', 0)
	fmt.Fprintln(tw, "  package\ttier\tfan-in\tblast\tfan-out\tlines\tfiles\tflags")
	for _, row := range r.Table {
		tier := "-"
		if row.Tier != nil {
			tier = fmt.Sprint(*row.Tier)
		}
		fmt.Fprintf(tw, "  %s\t%s\t%d\t%d\t%d\t%d\t%d\t%s\n", row.Package, tier, row.FanIn, row.Blast, row.FanOut, row.Lines, row.Files, strings.Join(row.Flags, ", "))
	}
	tw.Flush()
	fmt.Fprintln(w, "  flag rules:")
	for _, rule := range r.Rules {
		fmt.Fprintln(w, "    "+rule)
	}
	section(fmt.Sprintf("skip-tier edges (jump down %d or more tiers; informational)", skipDown), r.Skips)
}

func sortedTiers(m map[int][]string) []int {
	var out []int
	for t := range m {
		out = append(out, t)
	}
	slices.Sort(out)
	return out
}

// goListPkg is the part of `go list -json` that is read.
type goListPkg struct {
	Dir, ImportPath string
	GoFiles         []string
	Imports         []string
	TestImports     []string
	XTestImports    []string
	Module          *struct{ Path string }
	Error           *goListErr
	DepsErrors      []*goListErr
}

// goListErr is one problem `go list -e` reports in a package's JSON.
type goListErr struct {
	ImportStack []string
	Pos, Err    string
}

// cycleErr is the text go list gives for an import cycle (Go 1.27: Err is
// "import cycle not allowed", the cycle is in ImportStack, and Imports still
// lists the edges). A cycle is a finding of this tool, so it is not a failure
// of Load; any other error is.
const cycleErr = "import cycle not allowed"

// loadErr returns the first problem of g that is not an import cycle.
func (g goListPkg) loadErr() *goListErr {
	for _, e := range append([]*goListErr{g.Error}, g.DepsErrors...) {
		if e != nil && !strings.HasPrefix(e.Err, cycleErr) {
			return e
		}
	}
	return nil
}

// Load runs `go list` in dir and returns its packages, module prefix removed.
// It uses -e so that an import cycle does not stop the audit: the packages of
// a cycle keep their edges and Analyze reports it. Any other package error (a
// syntax error in the imports, a missing package) fails Load.
func Load(dir string) ([]Pkg, error) {
	cmd := exec.Command("go", "list", "-e", "-deps=false", "-json", "./...")
	cmd.Dir = dir
	var out, errb bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errb
	if err := cmd.Run(); err != nil {
		return nil, fmt.Errorf("go list: %v\n%s", err, errb.String())
	}
	var raw []goListPkg
	dec := json.NewDecoder(&out)
	for dec.More() {
		var g goListPkg
		if err := dec.Decode(&g); err != nil {
			return nil, err
		}
		if e := g.loadErr(); e != nil {
			return nil, fmt.Errorf("go list: %s: %s %s", g.ImportPath, e.Pos, e.Err)
		}
		raw = append(raw, g)
	}
	if len(raw) == 0 || raw[0].Module == nil {
		return nil, fmt.Errorf("go list returned no packages")
	}
	mod := raw[0].Module.Path
	strip := func(p string) (string, bool) {
		if p == mod {
			return ".", true
		}
		return strings.CutPrefix(p, mod+"/")
	}
	internal := func(list []string) (in, ext []string) {
		for _, p := range list {
			if s, ok := strip(p); ok {
				in = append(in, s)
			} else {
				ext = append(ext, p)
			}
		}
		return in, ext
	}
	var pkgs []Pkg
	for _, g := range raw {
		path, _ := strip(g.ImportPath)
		p := Pkg{Path: path, Files: len(g.GoFiles)}
		p.Imports, p.Ext = internal(g.Imports)
		p.TestImports, _ = internal(g.TestImports)
		p.XTestImports, _ = internal(g.XTestImports)
		for _, f := range g.GoFiles {
			b, err := os.ReadFile(filepath.Join(g.Dir, f))
			if err != nil {
				return nil, err
			}
			p.Lines += bytes.Count(b, []byte("\n"))
		}
		pkgs = append(pkgs, p)
	}
	slices.SortFunc(pkgs, func(a, b Pkg) int { return cmp.Compare(a.Path, b.Path) })
	return pkgs, nil
}

func main() {
	cfgPath := flag.String("config", "docs/tiers.json", "the tier map")
	htmlPath := flag.String("html", "bin/tiers.html", "where to write the graph")
	check := flag.Bool("check", false, "print only the failures and exit 1 if there are any")
	asJSON := flag.Bool("json", false, "print the report as JSON instead of text")
	flag.Parse()
	if err := run(*cfgPath, *htmlPath, *check, *asJSON, os.Stdout); err != nil {
		fmt.Fprintln(os.Stderr, "tiers:", err)
		os.Exit(2)
	}
}

func run(cfgPath, htmlPath string, check, asJSON bool, stdout io.Writer) error {
	b, err := os.ReadFile(cfgPath)
	if err != nil {
		return err
	}
	var cfg Config
	if err := json.Unmarshal(b, &cfg); err != nil {
		return fmt.Errorf("%s: %v", cfgPath, err)
	}
	pkgs, err := Load(".")
	if err != nil {
		return err
	}
	r := Analyze(pkgs, cfg)
	if check {
		if !Verdict(r, stdout) {
			os.Exit(1)
		}
		return nil
	}
	if asJSON {
		enc := json.NewEncoder(stdout)
		enc.SetIndent("", "  ")
		if err := enc.Encode(r); err != nil {
			return err
		}
	} else {
		r.Text(stdout)
	}
	if err := os.MkdirAll(filepath.Dir(htmlPath), 0o755); err != nil {
		return err
	}
	return os.WriteFile(htmlPath, []byte(r.HTML()), 0o644)
}

// Verdict prints one line per failure and then the verdict. It reports whether
// the check passed.
func Verdict(r *Report, w io.Writer) bool {
	fails := r.Failures()
	for _, f := range fails {
		fmt.Fprintln(w, f)
	}
	if len(fails) > 0 {
		fmt.Fprintln(w, "tiers: FAILED")
		return false
	}
	fmt.Fprintln(w, "tiers: ok")
	return true
}

// HTML draws the graph as one standalone file: inline SVG, CSS and a small
// script, no outside resources. One row per tier, the top tier first; boxes in
// a row are sorted by name and evenly spaced.
func (r *Report) HTML() string {
	const boxW, boxH, rowH, pad = 150, 46, 120, 40
	tiers := sortedTiers(r.Tiers)
	rows := [][]string{} // top row first
	labels := []string{}
	for i := len(tiers) - 1; i >= 0; i-- {
		rows = append(rows, r.Tiers[tiers[i]])
		labels = append(labels, fmt.Sprintf("%d %s", tiers[i], r.TierNames[tiers[i]]))
	}
	if len(r.Unlayered) > 0 {
		rows = append(rows, r.Unlayered)
		labels = append(labels, "no tier")
	}
	width := 1200
	for _, row := range rows {
		width = max(width, len(row)*(boxW+30)+2*pad+120)
	}
	height := len(rows)*rowH + pad
	type pos struct{ x, y int }
	at := map[string]pos{}
	info := map[string]Row{}
	for _, row := range r.Table {
		info[row.Package] = row
	}
	for i, row := range rows {
		for j, p := range row {
			at[p] = pos{110 + (width-110)*(2*j+1)/(2*len(row)), pad + i*rowH + boxH/2}
		}
	}

	var b strings.Builder
	fmt.Fprintf(&b, `<!DOCTYPE html>
<html lang="en"><head><meta charset="utf-8"><title>omabrain tiers</title>
<style>
body{font:14px sans-serif;margin:16px;color:#222}
.band{fill:#f4f4f4}.band.odd{fill:#fafafa}
.label{font-size:13px;font-weight:bold;fill:#555}
.box{fill:#fff;stroke:#666}.box.bad{stroke:#c00;stroke-width:2}
text{font-size:11px;fill:#222}.name{font-size:12px;font-weight:bold}
.edge{fill:none;stroke:#999;stroke-width:1.2;opacity:.7}
.edge.same{stroke-dasharray:5 4}
.edge.up{stroke:#c00;stroke-width:3;opacity:1}
svg.dim .edge{opacity:.06}svg.dim .edge.hl{opacity:1;stroke-width:2.5}
svg.dim .edge.hl.up{stroke-width:4}
li.up,li.fail{color:#c00}
</style></head><body>
<h1>omabrain tiers</h1>
<p>Top tier first. Edges run from the importer to the imported package: grey downward, dashed same-tier, red and thick upward. Hover a box to follow its edges.</p>
<svg id="g" xmlns="http://www.w3.org/2000/svg" width="%d" height="%d" viewBox="0 0 %d %d">
<defs>
<marker id="a" viewBox="0 0 10 10" refX="9" refY="5" markerWidth="7" markerHeight="7" orient="auto"><path d="M0,0 L10,5 L0,10 z" fill="#999"/></marker>
<marker id="r" viewBox="0 0 10 10" refX="9" refY="5" markerWidth="5" markerHeight="5" orient="auto"><path d="M0,0 L10,5 L0,10 z" fill="#c00"/></marker>
</defs>
`, width, height, width, height)
	for i, l := range labels {
		cls := "band"
		if i%2 == 1 {
			cls += " odd"
		}
		fmt.Fprintf(&b, `<rect class="%s" x="0" y="%d" width="%d" height="%d"/><text class="label" x="8" y="%d">%s</text>`+"\n",
			cls, pad/2+i*rowH, width, rowH, pad/2+i*rowH+18, esc(l))
	}
	up := map[Edge]bool{}
	for _, e := range r.Upward {
		up[e] = true
	}
	same := map[Edge]bool{}
	for _, e := range r.SameTier {
		same[e] = true
	}
	for _, e := range r.edges {
		f, t := at[e.From], at[e.To]
		cls, marker := "edge", "a"
		switch {
		case up[e]:
			cls, marker = "edge up", "r"
		case same[e]:
			cls = "edge same"
		}
		var d string
		switch {
		case f.y == t.y:
			d = fmt.Sprintf("M%d,%d Q%d,%d %d,%d", f.x, f.y-boxH/2, (f.x+t.x)/2, f.y-boxH/2-30-abs(f.x-t.x)/6, t.x, t.y-boxH/2)
		case f.y < t.y:
			d = fmt.Sprintf("M%d,%d C%d,%d %d,%d %d,%d", f.x, f.y+boxH/2, f.x, (f.y+t.y)/2, t.x, (f.y+t.y)/2, t.x, t.y-boxH/2)
		default:
			d = fmt.Sprintf("M%d,%d C%d,%d %d,%d %d,%d", f.x, f.y-boxH/2, f.x, (f.y+t.y)/2, t.x, (f.y+t.y)/2, t.x, t.y+boxH/2)
		}
		fmt.Fprintf(&b, `<path class="%s" data-from="%s" data-to="%s" d="%s" marker-end="url(#%s)"/>`+"\n", cls, esc(e.From), esc(e.To), d, marker)
	}
	bad := map[string]bool{}
	for _, e := range r.Upward {
		bad[e.From], bad[e.To] = true, true
	}
	for _, row := range rows {
		for _, p := range row {
			q, in := at[p], info[p]
			cls := "box"
			if bad[p] {
				cls += " bad"
			}
			fmt.Fprintf(&b, `<g class="node" data-id="%s"><rect class="%s" x="%d" y="%d" width="%d" height="%d" rx="4"/>`, esc(p), cls, q.x-boxW/2, q.y-boxH/2, boxW, boxH)
			fmt.Fprintf(&b, `<text class="name" x="%d" y="%d" text-anchor="middle">%s</text>`, q.x, q.y-4, esc(strings.TrimPrefix(p, "internal/")))
			fmt.Fprintf(&b, `<text x="%d" y="%d" text-anchor="middle">%d lines, fan-in %d</text></g>`+"\n", q.x, q.y+12, in.Lines, in.FanIn)
		}
	}
	b.WriteString("</svg>\n<h2>Violations</h2>\n<ul>\n")
	fails := r.Failures()
	for _, f := range fails {
		fmt.Fprintf(&b, "<li class=\"fail\">%s</li>\n", esc(f))
	}
	if len(fails) == 0 {
		b.WriteString("<li>none</li>\n")
	}
	b.WriteString("</ul>\n<h2>Warnings</h2>\n<ul>\n")
	for _, w := range r.TestUpward {
		fmt.Fprintf(&b, "<li class=\"up\">test-only upward edge: %s</li>\n", esc(w))
	}
	for _, e := range r.SameTier {
		fmt.Fprintf(&b, "<li>same-tier edge: %s -&gt; %s</li>\n", esc(e.From), esc(e.To))
	}
	b.WriteString(`</ul>
<script>
var g=document.getElementById("g");
g.querySelectorAll(".node").forEach(function(n){
  n.addEventListener("mouseenter",function(){
    var id=n.dataset.id;g.classList.add("dim");
    g.querySelectorAll(".edge").forEach(function(e){
      if(e.dataset.from===id||e.dataset.to===id)e.classList.add("hl");
    });
  });
  n.addEventListener("mouseleave",function(){
    g.classList.remove("dim");
    g.querySelectorAll(".hl").forEach(function(e){e.classList.remove("hl")});
  });
});
</script>
</body></html>
`)
	return b.String()
}

func esc(s string) string { return html.EscapeString(s) }

func abs(n int) int { return max(n, -n) }
