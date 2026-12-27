package term

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/bmaltais/omabrain/internal/blend"
)

// clipRig is a terminal whose clipboard holds what clip says.
func clipRig(t *testing.T, data string, err error) (r *rig, reads *int) {
	t.Helper()
	r = newRig(t, &fakeBrain{})
	reads = new(int)
	r.m.clip = func(ctx context.Context) ([]byte, string, error) {
		*reads++
		if _, ok := ctx.Deadline(); !ok {
			t.Error("the clipboard is read with no deadline")
		}
		return []byte(data), "png", err
	}
	r.m.textPaste = func() tea.Msg { return tea.PasteMsg{Content: "copied words"} }
	return r, reads
}

// ctrlV presses Ctrl+V and returns the answer of the clipboard, not yet taken.
func ctrlV(r *rig) tea.Msg {
	r.t.Helper()
	cmd := r.press('v', tea.ModCtrl)
	if cmd == nil {
		r.t.Fatal("Ctrl+V gave no command")
	}
	return cmd()
}

func TestCtrlVPutsThePathOfThePictureInTheLine(t *testing.T) {
	r, _ := clipRig(t, "PNG", nil)
	r.typ("what is")
	answer := ctrlV(r)
	r.typ(" in") // typed while the clipboard was read
	r.update(answer)

	path := answer.(clipMsg).path
	if got, want := r.m.ta.Value(), "what is in "+path+" "; got != want {
		t.Errorf("line = %q, want %q", got, want)
	}
	if filepath.Dir(path) != filepath.Join(r.state, "images") || !savedImage.MatchString(filepath.Base(path)) {
		t.Errorf("path = %q", path)
	}
	info, err := os.Stat(path)
	if err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("file: %v, %v", info, err)
	}
	if data, _ := os.ReadFile(path); string(data) != "PNG" {
		t.Errorf("file holds %q", data)
	}
	if got := blend.NamedImage(r.m.ta.Value(), r.dir, ""); got != path {
		t.Errorf("the router reads %q", got)
	}
	if d := r.m.classify(path + " what is this"); d.Kind.String() != "brain" {
		t.Errorf("a line that starts with the path is %v", d.Kind)
	}
}

func TestThePathIsKeptApartFromTheTextAroundIt(t *testing.T) {
	r, _ := clipRig(t, "PNG", nil)
	r.typ("ab")
	r.press(tea.KeyLeft, 0)
	answer := ctrlV(r)
	r.update(answer)
	if got, want := r.m.ta.Value(), "a "+answer.(clipMsg).path+" b"; got != want {
		t.Errorf("line = %q, want %q", got, want)
	}
}

func TestAPathInAFolderWithASpaceIsQuoted(t *testing.T) {
	r, _ := clipRig(t, "PNG", nil)
	r.m.cfg.StateDir = filepath.Join(t.TempDir(), "my state")
	answer := ctrlV(r)
	r.update(answer)
	path := answer.(clipMsg).path
	if got := r.m.ta.Value(); got != "'"+path+"' " {
		t.Errorf("line = %q", got)
	}
	if got := blend.NamedImage(r.m.ta.Value(), r.dir, ""); got != path {
		t.Errorf("the router reads %q, want %q", got, path)
	}
}

func TestAnEmptyPasteLooksForAPicture(t *testing.T) {
	r, reads := clipRig(t, "PNG", nil)
	cmd := r.update(tea.PasteMsg{})
	if cmd == nil {
		t.Fatal("no command")
	}
	r.update(cmd())
	if *reads != 1 || !strings.Contains(r.m.ta.Value(), "omabrain-") {
		t.Errorf("reads = %d, line = %q", *reads, r.m.ta.Value())
	}
	r.m.ta.Reset()
	r.update(tea.PasteMsg{Content: "some text"})
	if *reads != 1 || r.m.ta.Value() != "some text" {
		t.Errorf("a paste with text: reads = %d, line = %q", *reads, r.m.ta.Value())
	}
}

func TestWithNoPictureCtrlVPastesTheText(t *testing.T) {
	r, _ := clipRig(t, "", errNoImage)
	paste := r.update(ctrlV(r))
	if paste == nil {
		t.Fatal("no text paste")
	}
	r.update(paste())
	if got := r.m.ta.Value(); got != "copied words" {
		t.Errorf("line = %q", got)
	}
	// An empty paste has no text to fall back to.
	cmd := r.update(tea.PasteMsg{})
	if after := r.update(cmd()); after != nil {
		t.Error("an empty paste with no picture pastes the text")
	}
}

func TestAPictureThatCannotBeReadIsSaid(t *testing.T) {
	r, _ := clipRig(t, "", errClipBig)
	r.update(ctrlV(r))
	if want := "the image on the clipboard is not pasted: it is larger than 20 MB"; !strings.Contains(r.flat(), want) || r.m.ta.Value() != "" {
		t.Errorf("printed %q, line %q", r.flat(), r.m.ta.Value())
	}
}

func TestAnAnswerThatArrivesWherePasteIsIgnoredIsDropped(t *testing.T) {
	r, reads := clipRig(t, "PNG", nil)
	r.typ("x")
	answer := ctrlV(r)
	r.press('r', tea.ModCtrl) // reverse search
	if cmd := r.update(answer); cmd != nil || r.m.ta.Value() != "x" {
		t.Errorf("line = %q", r.m.ta.Value())
	}
	r.press('v', tea.ModCtrl) // in the search it takes the match, and reads nothing
	r.press('r', tea.ModCtrl)
	if cmd := r.update(tea.PasteMsg{}); cmd != nil || *reads != 1 {
		t.Errorf("an empty paste in the search: reads = %d", *reads)
	}
}

// A running brain may not see, so a request that names a picture waits for a
// turn of its own.
func TestARequestWithAPictureIsNotSteeredIntoTheRunningTurn(t *testing.T) {
	r := newRig(t, &fakeBrain{})
	writeFile(t, filepath.Join(r.dir, "shot.png"), "x")
	r.m.running, r.m.steer = true, &steerBox{}
	for _, line := range []string{"what is in shot.png?", "and then stop"} {
		r.typ(line)
		r.press(tea.KeyEnter, 0)
		r.m.submitting = false
		r.m.ta.Reset()
	}
	var steered []string
	for _, l := range r.m.steer.take() {
		steered = append(steered, l.text)
	}
	if !slices.Equal(steered, []string{"and then stop"}) || len(r.m.queue) != 2 {
		t.Errorf("steered %q, queued %d", steered, len(r.m.queue))
	}
}

func TestOldSavedPicturesAreRemovedAndNothingElse(t *testing.T) {
	t.Parallel()
	state, outside := t.TempDir(), t.TempDir()
	dir := filepath.Join(state, "images")
	now := time.Now()
	old := now.Add(-8 * 24 * time.Hour)
	file := func(path string, when time.Time) string {
		writeFile(t, path, "x")
		if err := os.Chtimes(path, when, when); err != nil {
			t.Fatal(err)
		}
		return path
	}
	stale := file(filepath.Join(dir, "omabrain-20260101-000000-1.png"), old)
	keep := []string{
		file(filepath.Join(dir, "omabrain-20260101-000000-2.png"), now.Add(-6*24*time.Hour)),
		file(filepath.Join(dir, "holiday.png"), old),
		file(filepath.Join(dir, "omabrain-notes.txt"), old),
		file(filepath.Join(dir, "omabrain-20260101-000000-3.png", "inside"), old),
		file(filepath.Join(outside, "target.png"), old),
		filepath.Join(dir, "omabrain-20260101-000000-4.png"),
	}
	if err := os.Symlink(filepath.Join(outside, "target.png"), keep[len(keep)-1]); err != nil {
		t.Fatal(err)
	}
	if _, err := saveImage(state, []byte("x"), "png", now); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Lstat(stale); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("the old picture is still there: %v", err)
	}
	for _, path := range keep {
		if _, err := os.Lstat(path); err != nil {
			t.Errorf("%s is gone: %v", path, err)
		}
	}

	// A folder that is a link is not cleaned.
	linked := t.TempDir()
	other := file(filepath.Join(outside, "omabrain-20260101-000000-5.png"), old)
	if err := os.Symlink(outside, filepath.Join(linked, "images")); err != nil {
		t.Fatal(err)
	}
	if _, err := saveImage(linked, []byte("x"), "png", now); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(other); err != nil {
		t.Errorf("a picture was removed through a link: %v", err)
	}
}

// wlImage against a fake wl-paste: the first in PATH, so the real clipboard is
// never read.
func TestWlImage(t *testing.T) {
	bin := t.TempDir()
	t.Setenv("PATH", bin+":/usr/bin:/bin")
	fake := func(types, image string) {
		script := "#!/bin/sh\nif [ \"$1\" = --list-types ]; then " + types + "; else [ \"$1\" = --type ] || exit 2; " + image + "; fi\n"
		if err := os.WriteFile(filepath.Join(bin, "wl-paste"), []byte(script), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	read := func(limit time.Duration) (string, string, error) {
		ctx, cancel := context.WithTimeout(context.Background(), limit)
		defer cancel()
		data, ext, err := wlImage(ctx)
		return string(data), ext, err
	}
	for _, c := range []struct {
		name, types, image string
		data, ext          string
		err                error
	}{
		{"png is preferred", `printf 'image/jpeg\nimage/png\n'`, `printf '%s' "$2"`, "image/png", "png", nil},
		{"jpeg", `printf 'text/html\nimage/jpeg\n'`, `printf '%s' "$2"`, "image/jpeg", "jpg", nil},
		{"text only", `printf 'text/plain;charset=utf-8\n'`, `exit 1`, "", "", errNoImage},
		{"nothing copied", `exit 1`, `exit 1`, "", "", errNoImage},
		{"too big", `echo image/png`, `head -c 21000000 /dev/zero`, "", "", errClipBig},
	} {
		fake(c.types, c.image)
		data, ext, err := read(10 * time.Second)
		if data != c.data || (err == nil && ext != c.ext) || !errors.Is(err, c.err) {
			t.Errorf("%s: %q %q %v", c.name, data, ext, err)
		}
	}
	fake(`exec sleep 5`, `exit 1`)
	if _, _, err := read(50 * time.Millisecond); !errors.Is(err, errClipSlow) {
		t.Errorf("slow: %v", err)
	}
	fake(`echo image/png`, `exit 1`)
	if _, _, err := read(10 * time.Second); err == nil || errors.Is(err, errNoImage) {
		t.Errorf("a picture that cannot be read: %v", err)
	}
	t.Setenv("PATH", t.TempDir())
	if _, _, err := read(time.Second); !errors.Is(err, errNoImage) {
		t.Errorf("no wl-paste: %v", err)
	}
}
