package blend

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/bmaltais/omabrain/internal/brain"
	"github.com/bmaltais/omabrain/internal/route"
)

// picture writes a file named name in a new folder and returns both.
func picture(t *testing.T, name string) (dir, path string) {
	t.Helper()
	dir = t.TempDir()
	path = filepath.Join(dir, name)
	if err := os.WriteFile(path, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	return dir, path
}

func TestNamedImageIsAnExistingFile(t *testing.T) {
	t.Parallel()
	dir, path := picture(t, "shot.png")
	_, spaced := picture(t, "my shot.png")
	if err := os.Mkdir(filepath.Join(dir, "folder.png"), 0o700); err != nil {
		t.Fatal(err)
	}
	for text, want := range map[string]string{
		path + " what is this":            path,
		"what is in shot.png?":            path,
		"and (./shot.png).":               path,
		"see ~/shot.png":                  path,
		"see '" + spaced + "' now":        spaced,
		"gone.png and then shot.png":      path,
		"folder.png is a folder":          "",
		"gone.png":                        "",
		"https://example.com/shot.png ok": "",
		"no picture here":                 "",
	} {
		if got := NamedImage(text, dir, dir); got != want {
			t.Errorf("%q: %q, want %q", text, got, want)
		}
	}
	if got := NamedImage("~/shot.png", dir, ""); got != "" {
		t.Errorf("no home: %q", got)
	}
}

// seeing is a rig with the brains given; those named in native are native ones.
func seeing(t *testing.T, native []string, specs ...brain.Spec) *rig {
	t.Helper()
	r := newRig(t, specs...)
	r.custom = map[string]brain.Brain{}
	for _, name := range native {
		r.custom[name] = &nativeFake{fake{replies: []string{`{"say":"hello"}`}}}
	}
	r.set.Refresh()
	return r
}

func vision(s *brain.Spec) { s.Does = []string{route.NeedVision} }

func TestOnlyANativeBrainThatSeesTakesAnImage(t *testing.T) {
	t.Parallel()
	dir, path := picture(t, "shot.png")
	// "lister" lists vision but reads a file as text; "blind" is native and
	// lists none; "eye" is native and sees.
	r := seeing(t, []string{"blind", "eye"}, spec("blind"), spec("eye", vision), spec("lister", vision))
	for _, request := range []string{"what is in " + path, "what is in shot.png?"} {
		ch, err := r.set.NewTurn(context.Background(), request, TurnOpts{Dir: dir})
		if err != nil {
			t.Fatal(err)
		}
		if p, err := ch.Choose(); err != nil || p.Name != "eye" {
			t.Errorf("%q: pick = %+v, %v", request, p, err)
		}
	}
	if _, warns := r.told(); len(warns) != 0 {
		t.Errorf("with no pin nobody is passed over: %q", warns)
	}
}

func TestAPinThatCannotSeeSaysWhoTakesTheTurn(t *testing.T) {
	t.Parallel()
	_, path := picture(t, "shot.png")
	r := seeing(t, []string{"eye"}, spec("eye", vision), spec("lister", vision))
	ch, err := r.set.NewTurn(context.Background(), "what is in "+path, TurnOpts{Pin: "lister"})
	if err != nil {
		t.Fatal(err)
	}
	if p, err := ch.Choose(); err != nil || p.Name != "eye" || p.Why != "fallback" {
		t.Fatalf("pick = %+v, %v", p, err)
	}
	want := "lister cannot see images, so eye takes this turn: the request names " + path
	if _, warns := r.told(); !slices.Equal(warns, []string{want}) {
		t.Errorf("warns = %q, want %q", warns, want)
	}

	// Asked for alone, that brain takes the turn, and what it cannot do is said.
	ch, err = r.set.NewTurn(context.Background(), "what is in "+path, TurnOpts{Pin: "lister", NoFallback: true})
	if err != nil {
		t.Fatal(err)
	}
	if p, err := ch.Choose(); err != nil || p.Name != "lister" {
		t.Errorf("no fallback: %+v, %v", p, err)
	}
	if _, warns := r.told(); !slices.Contains(warns, unseenWarn("lister", path)) {
		t.Errorf("warns = %q", warns)
	}
}

func unseenWarn(name, path string) string {
	return name + " cannot see images and no brain that can may take this turn: it answers without seeing " + path
}

func TestTheBrainThatAnsweredLastIsPassedOverAloud(t *testing.T) {
	t.Parallel()
	_, path := picture(t, "shot.png")
	r := seeing(t, []string{"eye"}, spec("eye", vision), spec("blind"))
	w := r.set.NewWatch()
	w.answered("blind", "")
	ch, err := r.set.NewTurn(context.Background(), "what is in "+path, TurnOpts{Watch: w})
	if err != nil {
		t.Fatal(err)
	}
	if p, err := ch.Choose(); err != nil || p.Name != "eye" {
		t.Fatalf("pick = %+v, %v", p, err)
	}
	if _, warns := r.told(); len(warns) != 1 || !strings.HasPrefix(warns[0], "blind cannot see images, so eye takes") {
		t.Errorf("warns = %q", warns)
	}
}

// A request may only mention the picture ("resize logo.png"), so it is not
// lost when nobody sees: another brain takes it, and the person is told.
func TestWithNoBrainThatSeesAnotherTakesTheTurnAloud(t *testing.T) {
	t.Parallel()
	_, path := picture(t, "shot.png")
	for name, c := range map[string]struct {
		native []string
		opts   TurnOpts
	}{
		"none sees":    {nil, TurnOpts{Pin: "blind"}},
		"under --root": {[]string{"eye"}, TurnOpts{Confined: true}},
	} {
		r := seeing(t, c.native, spec("eye", vision), spec("blind"))
		if c.native == nil {
			r = seeing(t, nil, spec("blind"))
		}
		ch, err := r.set.NewTurn(context.Background(), "resize "+path, c.opts)
		if err != nil {
			t.Fatal(err)
		}
		if p, err := ch.Choose(); err != nil || p.Name != "blind" {
			t.Errorf("%s: pick = %+v, %v", name, p, err)
		}
		if _, warns := r.told(); !slices.Equal(warns, []string{unseenWarn("blind", path)}) {
			t.Errorf("%s: warns = %q", name, warns)
		}
	}
}

// The brain that sees fails: the next one takes the turn, and says it is blind.
func TestAFallbackFromABrainThatSeesIsAloud(t *testing.T) {
	t.Parallel()
	_, path := picture(t, "shot.png")
	r := seeing(t, []string{"eye"}, spec("eye", vision), spec("blind"))
	ch, err := r.set.NewTurn(context.Background(), "what is in "+path, TurnOpts{Pin: "blind"})
	if err != nil {
		t.Fatal(err)
	}
	if p, err := ch.Choose(); err != nil || p.Name != "eye" {
		t.Fatalf("pick = %+v, %v", p, err)
	}
	ch.tried = append(ch.tried, "eye")
	if p, err := ch.Choose(); err != nil || p.Name != "blind" {
		t.Fatalf("fallback = %+v, %v", p, err)
	}
	if _, warns := r.told(); len(warns) != 2 || warns[1] != unseenWarn("blind", path) {
		t.Errorf("warns = %q", warns)
	}
}

// A child turn whose prompt names a picture needs to see it too.
func TestAChildTurnThatNamesAnImageGoesToABrainThatSees(t *testing.T) {
	t.Parallel()
	dir, _ := picture(t, "shot.png")
	r := seeing(t, []string{"eye"}, spec("eye", vision), spec("blind"))
	ch, err := r.set.NewTurn(context.Background(), "describe shot.png\n\nTask description: look", TurnOpts{Dir: dir, Subagent: true})
	if err != nil {
		t.Fatal(err)
	}
	if p, err := ch.Choose(); err != nil || p.Name != "eye" {
		t.Errorf("pick = %+v, %v", p, err)
	}
}
