package demo

import (
	"context"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/bmaltais/omabrain/internal/act"
	"github.com/bmaltais/omabrain/internal/blend"
	"github.com/bmaltais/omabrain/internal/transcript"
)

func TestTheScriptPlaysInTheScratchHomeAlone(t *testing.T) {
	// The person's home and temp folder, which the demo must leave empty.
	person, temp := t.TempDir(), t.TempDir()
	t.Setenv("HOME", person)
	t.Setenv("XDG_STATE_HOME", person+"/state")
	t.Setenv("XDG_CONFIG_HOME", person+"/config")
	t.Setenv("TMPDIR", temp)
	d, err := New(0)
	if err != nil {
		t.Fatal(err)
	}
	restore := d.Isolate()
	defer restore()

	ctx := context.Background()
	set := blend.Start(d.Options(os.Getenv))
	var notices []string
	turn := func(request string) (act.Turn, string) {
		chooser, err := set.NewTurn(ctx, request, blend.TurnOpts{})
		if err != nil {
			t.Fatal(err)
		}
		rec := set.BeginRecord(ctx, transcript.Header{Request: request, Dir: d.Dir}, func(s string) { t.Error(s) }, nil)
		loop := &act.Loop{Chooser: chooser, Tools: act.FS{Root: d.Dir}, Dir: d.Dir, OnCall: rec.OnCall,
			OnNotice: func(s string) { notices = append(notices, s) }}
		turn, err := loop.Run(ctx, request)
		if err != nil {
			t.Fatal(err)
		}
		path, git := rec.End(ctx, turn, err)
		if !strings.HasPrefix(path, d.Home+"/") {
			t.Errorf("transcript %q is not in the scratch home", path)
		}
		return turn, git.Line()
	}
	played, git := turn("please fix the test")

	if want := []string{"claude failed (rate limited), trying grok..."}; !slices.Equal(notices, want) {
		t.Errorf("notices %q, want %q", notices, want)
	}
	var lines []string
	for _, r := range played.Rounds {
		for _, res := range r.Results {
			lines = append(lines, res.Line())
		}
	}
	want := []string{
		"read greet.sh: 4 lines",
		"search greet: ",
		"run ./test.sh: exit 1",
		"edit greet.sh: ok",
		"run ./test.sh: exit 0",
		"run git commit -q -a -m 'Fix the default greeting'",
		"write NOTES.md: ok",
	}
	if len(lines) != len(want) {
		t.Fatalf("actions %q, want %q", lines, want)
	}
	for i := range want {
		if !strings.HasPrefix(lines[i], want[i]) {
			t.Errorf("action %d is %q, want %q", i, lines[i], want[i])
		}
	}
	// The runs that must show folded output have more lines than are shown.
	if len(played.Rounds) == 4 {
		for _, res := range []act.Result{played.Rounds[1].Results[0], played.Rounds[2].Results[1]} {
			if !strings.HasPrefix(res.Detail(act.DetailLines), "… +") {
				t.Errorf("no long output: %q", res.Output)
			}
		}
	}
	if want := "git: 1 new commit (Fix the default greeting), 1 file uncommitted"; git != want {
		t.Errorf("git line %q, want %q", git, want)
	}

	next, _ := turn("and now?")
	if say := next.Rounds[0].Answer.Say; say != "end of demo" {
		t.Errorf("a later turn says %q", say)
	}

	for _, dir := range []string{person, temp} {
		entries, err := os.ReadDir(dir)
		if err != nil {
			t.Fatal(err)
		}
		for _, e := range entries {
			if !strings.HasPrefix(e.Name(), "omabrain-demo-") {
				t.Errorf("the demo wrote %s outside its scratch home", e.Name())
			}
		}
	}
	if err := d.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(d.Home); !os.IsNotExist(err) {
		t.Errorf("Close left %s: %v", d.Home, err)
	}
}
