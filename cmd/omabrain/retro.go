package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/bmaltais/omabrain/internal/act"
	"github.com/bmaltais/omabrain/internal/blend"
	"github.com/bmaltais/omabrain/internal/brain"
	"github.com/bmaltais/omabrain/internal/outcome"
	"github.com/bmaltais/omabrain/internal/retro"
	"github.com/bmaltais/omabrain/internal/transcript"
)

const (
	// digestBytes caps what the brain is sent: about 20,000 tokens, which fits a
	// local brain's window with room to answer.
	digestBytes = 80 << 10
	retroRole   = "retro"
	retroDir    = "retro" // the reports, in the state folder
)

// runRetro is `omabrain retro`: it reads the transcripts of the last days, asks
// one brain with no tools (agy: contained) for proposals, and prints and saves what passes the
// check (docs/retro.md). It applies nothing.
func runRetro(ctx context.Context, args []string, stdout, stderr io.Writer, d deps) int {
	fl := flag.NewFlagSet("omabrain retro", flag.ContinueOnError)
	fl.SetOutput(stderr)
	days := fl.Int("days", 7, "read the turns of the last `N` days")
	model := fl.String("model", "", "ask only among these: a `SELECTOR` (small, medium, large, top, local, or a model)")
	if err := fl.Parse(args); err != nil {
		return 2
	}
	if fl.NArg() > 0 || *days < 1 {
		fmt.Fprintln(stderr, "omabrain retro: no arguments, only flags, and --days of 1 or more")
		return 2
	}
	tell := func(s string) { fmt.Fprintln(stderr, "omabrain:", act.Plain(s, false)) }
	state := d.options.StateDir
	if state == "" {
		tell("retro: there is no state folder, so there are no transcripts")
		return 1
	}
	now := time.Now()
	if d.options.Now != nil {
		now = d.options.Now()
	}
	paths, err := transcriptsSince(filepath.Join(state, transcript.Dir), now.AddDate(0, 0, -*days))
	if err != nil {
		tell("retro: " + err.Error())
		return 1
	}
	// A turn run in a temporary folder was a trial: what failed there is no
	// pattern of the person's work.
	found := len(paths)
	paths = slices.DeleteFunc(paths, func(path string) bool { return under(startDir(path), d.temps) })
	skipped := found - len(paths)
	if len(paths) == 0 {
		if skipped > 0 {
			fmt.Fprintf(stdout, "No turns in the last %d days outside temporary folders (%d skipped).\n", *days, skipped)
		} else {
			fmt.Fprintf(stdout, "No turns in the last %d days.\n", *days)
		}
		return 0
	}

	d.options.Oneshot = true // as -p: no check of an arm runs in the background
	set := blend.Start(d.options)
	defer set.Close()
	for _, e := range set.ConfigErrors() {
		tell("config: " + e)
	}
	set.Notes(tell, tell)
	if err := set.Wait(ctx); err != nil { // the brains' keys are known after it
		tell(err.Error())
		return 1
	}
	secrets := act.Secrets(os.Environ(), set.Keys())
	lines, err := outcome.Recent(filepath.Join(state, blend.LogName), math.MaxInt)
	if err != nil {
		tell("retro: no grades: " + err.Error())
	}
	builder := retro.NewBuilder(retro.Grades(lines), secrets, digestBytes)
	leftOut := 0
	for i, path := range paths {
		turn, err := readTurn(path)
		if err != nil {
			tell("retro: " + err.Error())
			continue
		}
		if !builder.Add(turn) {
			leftOut = len(paths) - i
			break
		}
	}
	digest := builder.Digest(leftOut)
	if digest.Turns == 0 {
		tell("retro: no transcript of the last days can be read")
		return 1
	}

	var checked retro.Checked
	accept := func(answer string) (err error) {
		checked, err = retro.Check(answer, digest.IDs)
		return err
	}
	got, err := set.AskText(ctx, retroRole, *model, retro.Prompt, digest.Text, accept, tell)
	if err != nil {
		tell("retro: " + err.Error())
		if errors.Is(err, brain.ErrNoArms) {
			return 2
		}
		return 1
	}
	report := act.Redact(retro.Format(retro.Summary{Turns: digest.Turns, Days: *days, Bytes: len(digest.Text), LeftOut: leftOut, Skipped: skipped,
		Brain: strings.Trim(got.Pick.Name+"/"+got.Reply.Model, "/"), Secs: got.Secs, Cost: got.Reply.CostUSD}, checked), secrets)
	fmt.Fprint(stdout, report)
	path, err := saveReport(filepath.Join(state, retroDir), now, report)
	if err != nil {
		tell("retro: the report cannot be saved: " + err.Error())
		return 1
	}
	tell("report " + path)
	return 0
}

// transcriptsSince are the transcripts of dir that started at cutoff or later,
// the newest first. A file's name starts with that time.
func transcriptsSince(dir string, cutoff time.Time) ([]string, error) {
	entries, err := os.ReadDir(dir) // by name, so oldest first
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var paths []string
	for _, e := range slices.Backward(entries) {
		name := e.Name()
		if !e.Type().IsRegular() || !strings.HasSuffix(name, ".jsonl") || len(name) < len(transcript.NameTime) {
			continue
		}
		if at, err := time.Parse(transcript.NameTime, name[:len(transcript.NameTime)]); err == nil && !at.Before(cutoff) {
			paths = append(paths, filepath.Join(dir, name))
		}
	}
	return paths, nil
}

// startDir is the working folder that the first line of a transcript names; ""
// when it cannot be read. The rest of the file is not read.
func startDir(path string) string {
	f, err := os.Open(path)
	if err != nil {
		return "" // readTurn says why
	}
	defer f.Close()
	var start struct{ Dir string }
	_ = json.NewDecoder(f).Decode(&start) // a line cut short names no folder
	return start.Dir
}

// under reports whether dir is one of roots or below one.
func under(dir string, roots []string) bool {
	return slices.ContainsFunc(roots, func(root string) bool {
		rel, err := filepath.Rel(root, dir)
		return err == nil && filepath.IsLocal(rel)
	})
}

func readTurn(path string) (retro.Turn, error) {
	f, err := os.Open(path)
	if err != nil {
		return retro.Turn{}, err
	}
	defer f.Close()
	return retro.ReadTurn(f, strings.TrimSuffix(filepath.Base(path), ".jsonl"))
}

// saveReport writes report to a new private file of dir.
func saveReport(dir string, now time.Time, report string) (string, error) {
	f, err := transcript.Create(dir, now, ".md")
	if err != nil {
		return "", err
	}
	_, err = f.WriteString(report)
	return f.Name(), errors.Join(err, f.Close())
}
