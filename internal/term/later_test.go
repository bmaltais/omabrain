package term

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/bmaltais/omabrain/internal/blend"
	"github.com/bmaltais/omabrain/internal/outcome"
)

const (
	writeHello = `{"say":"Writing it.","actions":[{"kind":"write","path":"hello.txt","text":"hi\n"}]}`
	sayDone    = `{"say":"done."}`
)

// graded and later are the turn ids and the evidence of the rig's outcome log.
func (r *rig) evidence() (graded []string, later []string) {
	r.t.Helper()
	lines, err := outcome.Recent(filepath.Join(r.state, blend.LogName), 100)
	if err != nil {
		r.t.Fatal(err)
	}
	for _, l := range lines {
		if l.Result == outcome.Later {
			later = append(later, l.Turn+" "+string(l.Evidence))
		} else {
			graded = append(graded, l.Turn)
		}
	}
	return graded, later
}

func TestAShellBuildAfterAnEditIsLaterEvidence(t *testing.T) {
	b := &fakeBrain{replies: []string{writeHello, sayDone}}
	r := newRig(t, b)
	r.run(r.enter("add a file hello.txt"))
	graded, later := r.evidence()
	if len(graded) != 1 || graded[0] == "" || len(later) != 0 {
		t.Fatalf("graded %q, later %q", graded, later)
	}
	r.shellRuns("FAIL\r\n", exitWith("1"))
	r.run(r.enter("!go test ./..."))
	r.shellRuns("ok\r\n", nil)
	r.run(r.enter("!go test ./..."))
	if _, later := r.evidence(); len(later) != 1 || later[0] != graded[0]+" build_fail" {
		t.Errorf("later %q, want the first build's failure only", later)
	}
}

func TestALaterTurnsBuildIsLaterEvidence(t *testing.T) {
	// The second turn changes no file, so its stop is nudged once: the extra sayDone.
	b := &fakeBrain{replies: []string{writeHello, sayDone,
		`{"actions":[{"kind":"run","cmd":"true # go test"}]}`, sayDone, sayDone}}
	r := newRig(t, b)
	r.run(r.enter("add a file hello.txt"))
	r.run(r.enter("run the tests"))
	graded, later := r.evidence()
	if len(later) != 1 || later[0] != graded[0]+" build_ok" {
		t.Errorf("later %q, graded %q", later, graded)
	}
}

func TestAnEditUndoneByHandIsRevertedAtTheNextRequest(t *testing.T) {
	b := &fakeBrain{replies: []string{writeHello, sayDone, sayDone}}
	r := newRig(t, b)
	r.run(r.enter("add a file hello.txt"))
	if err := os.Remove(filepath.Join(r.dir, "hello.txt")); err != nil {
		t.Fatal(err)
	}
	r.run(r.enter("explain what you did"))
	graded, later := r.evidence()
	if len(later) != 1 || later[0] != graded[0]+" reverted" {
		t.Errorf("later %q, graded %q", later, graded)
	}
}

func TestClearEndsTheFollowing(t *testing.T) {
	b := &fakeBrain{replies: []string{writeHello, sayDone}}
	r := newRig(t, b)
	r.run(r.enter("add a file hello.txt"))
	r.run(r.enter("/clear"))
	r.shellRuns("ok\r\n", nil)
	r.run(r.enter("!go test ./..."))
	if _, later := r.evidence(); len(later) != 0 {
		t.Errorf("later %q after /clear", later)
	}
	if !strings.Contains(r.text(), "earlier requests are forgotten") {
		t.Errorf("printed %q", r.printed)
	}
}
