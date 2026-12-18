package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"math"
	"os"
	"path/filepath"
	"strings"

	"github.com/bmaltais/omabrain/internal/blend"
	"github.com/bmaltais/omabrain/internal/brain"
	"github.com/bmaltais/omabrain/internal/outcome"
	"github.com/bmaltais/omabrain/internal/replay"
	"github.com/bmaltais/omabrain/internal/route"
)

// runReplay is `omabrain replay`: it reads the outcome log (never writes it),
// replays a routing policy over it, and prints the report. No brain is asked.
func runReplay(args []string, stdout, stderr io.Writer, d deps) int {
	fl := flag.NewFlagSet("omabrain replay", flag.ContinueOnError)
	fl.SetOutput(stderr)
	logPath := fl.String("log", filepath.Join(d.options.StateDir, blend.LogName), "the outcome log to read, `PATH`")
	policy := fl.String("policy", replay.DefaultPolicy, "the policy to judge: "+strings.Join(replay.PolicyNames(), ", "))
	rolesPath := fl.String("roles", filepath.Join(d.options.ConfigDir, "roles.toml"), "the pins to replay under, `PATH` (a missing default file is no pins)")
	noPins := fl.Bool("no-pins", false, "replay with no role pinned, to see what the policy would pick on its own")
	seed := fl.Uint64("seed", 1, "the `seed` of the random draws, so a run repeats")
	if err := fl.Parse(args); err != nil {
		return 2
	}
	if fl.NArg() > 0 {
		fmt.Fprintln(stderr, "omabrain replay: no arguments, only flags")
		return 2
	}
	pol, ok := replay.Policies[*policy]
	if !ok {
		fmt.Fprintf(stderr, "omabrain replay: unknown policy %q (want one of %s)\n", *policy, strings.Join(replay.PolicyNames(), ", "))
		return 2
	}
	var roles map[string]route.Pin
	if !*noPins {
		data, err := os.ReadFile(*rolesPath)
		explicit := false
		fl.Visit(func(f *flag.Flag) { explicit = explicit || f.Name == "roles" })
		switch {
		case errors.Is(err, fs.ErrNotExist) && !explicit: // no roles.toml is no pins
		case err != nil:
			fmt.Fprintln(stderr, "omabrain replay:", err)
			return 1
		default:
			if roles, err = route.ParseRoles(data); err != nil {
				fmt.Fprintln(stderr, "omabrain replay:", err)
				return 1
			}
		}
	}
	if _, err := os.Stat(*logPath); err != nil {
		fmt.Fprintln(stderr, "omabrain replay:", err)
		return 1
	}
	lines, err := outcome.Recent(*logPath, math.MaxInt)
	if err != nil {
		fmt.Fprintln(stderr, "omabrain replay:", err)
		return 1
	}
	cat, err := brain.LoadCatalog(filepath.Join(d.options.ConfigDir, brain.CatalogFile))
	if err != nil { // the built-in prices still serve
		fmt.Fprintln(stderr, "omabrain replay:", err)
	}
	rep := replay.Run(lines, replay.Config{Policy: pol, PolicyName: *policy, Roles: roles, Seed: *seed, Window: blend.RecentLines, Prices: catalogPrices(cat)})
	fmt.Fprint(stdout, replay.Format(rep))
	return 0
}

// catalogPrices is the catalog as the replay reads it: a model of the log is
// the catalog's entry whose name it is, or is a dash-bounded part of
// ("claude-sonnet-5-5" is "sonnet"), as the router books a line to an arm.
func catalogPrices(cat brain.Catalog) func(brainName, model string) (float64, bool) {
	return func(brainName, model string) (float64, bool) {
		models := cat.Models(brainName)
		if k := route.MatchModel(models, model); k >= 0 {
			p, ok := cat.Price(brain.Spec{Name: brainName}, models[k])
			return p.Dollars, ok
		}
		return 0, false
	}
}
