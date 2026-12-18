package blend

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/bmaltais/omabrain/internal/act"
	"github.com/bmaltais/omabrain/internal/brain"
	"github.com/bmaltais/omabrain/internal/outcome"
	"github.com/bmaltais/omabrain/internal/route"
	"github.com/bmaltais/omabrain/internal/transcript"
)

// task is one task of a terminal: a folder, a watch and a brain whose answers
// each turn sets.
type task struct {
	t     *testing.T
	r     *rig
	dir   string
	watch *Watch
}

func newTask(t *testing.T) *task {
	r := newRig(t, spec("a"))
	return &task{t: t, r: r, dir: t.TempDir(), watch: r.set.NewWatch()}
}

// turn takes a request through the loop as the terminal does: a routed chooser
// attached to its record, with the task's watch. replies are the brain's
// answers, the last one repeated.
func (k *task) turn(request string, replies ...string) act.Turn {
	k.t.Helper()
	k.r.brains["a"].replies, k.r.brains["a"].seen = replies, nil
	ch, err := k.r.set.NewTurn(context.Background(), request, TurnOpts{Dir: k.dir, Watch: k.watch})
	if err != nil {
		k.t.Fatal(err)
	}
	rec := k.r.set.BeginRecord(context.Background(), transcript.Header{Request: request, Dir: k.dir}, nil, nil)
	loop := &act.Loop{Chooser: ch, Tools: act.FS{Root: k.dir}, Dir: k.dir}
	ch.Attach(rec, loop)
	turn, err := loop.Run(context.Background(), request)
	rec.End(context.Background(), turn, err)
	if err != nil {
		k.t.Fatal(err)
	}
	return turn
}

func (k *task) path(name string) string { return filepath.Join(k.dir, name) }

func (k *task) put(name, text string) {
	k.t.Helper()
	if err := os.WriteFile(k.path(name), []byte(text), 0o600); err != nil {
		k.t.Fatal(err)
	}
}

// laterLines are the evidence lines of the log, as "turn evidence" pairs in order.
func (k *task) laterLines() []string {
	var out []string
	for _, l := range k.r.lines() {
		if l.Result == outcome.Later {
			out = append(out, l.Turn+" "+string(l.Evidence))
		}
	}
	return out
}

// graded is the ids of the turns' graded lines, in order.
func (k *task) graded() []string {
	var out []string
	for _, l := range k.r.lines() {
		if l.Result != outcome.Later {
			out = append(out, l.Turn)
		}
	}
	return out
}

func write(path, text string) string {
	return `{"say":"x","actions":[{"kind":"write","path":"` + path + `","text":"` + text + `"}]}`
}

const done = `{"say":"done"}`

func TestAGradedLineNamesItsTurnAndItsTranscript(t *testing.T) {
	k := newTask(t)
	k.turn("add a file f.txt", write("f.txt", "1"), done)
	ids := k.graded()
	if len(ids) != 1 || ids[0] == "" {
		t.Fatalf("graded lines: %q", ids)
	}
	if _, err := os.Stat(filepath.Join(k.r.state, transcript.Dir, ids[0]+".jsonl")); err != nil {
		t.Errorf("the turn id is not a transcript's name: %v", err)
	}
}

func TestAShellBuildAfterAnEditSettlesIt(t *testing.T) {
	for _, tc := range []struct {
		exit int
		want outcome.Evidence
	}{{0, outcome.BuildOK}, {2, outcome.BuildFail}} {
		k := newTask(t)
		k.turn("add a file f.txt", write("f.txt", "1"), done)
		id := k.graded()[0]
		k.watch.Shell(k.dir, "echo hi", 0) // not a build
		if got := k.laterLines(); len(got) != 0 {
			t.Fatalf("a line that builds nothing gave %q", got)
		}
		k.watch.Shell(k.dir, "cd x && go test ./...", tc.exit)
		k.watch.Shell(k.dir, "make", 1-min(tc.exit, 1)) // the second build says nothing more
		want := []string{id + " " + string(tc.want)}
		if got := k.laterLines(); strings.Join(got, "|") != strings.Join(want, "|") {
			t.Errorf("exit %d: later lines %q, want %q", tc.exit, got, want)
		}
	}
}

func TestTheEvidenceLineHoldsNoTextAndTheLogStaysPrivate(t *testing.T) {
	k := newTask(t)
	k.turn("add a file f.txt", write("f.txt", "SECRET-CONTENT"), done)
	k.watch.Shell(k.dir, "go test", 0)
	data, _ := os.ReadFile(filepath.Join(k.r.state, LogName))
	if strings.Contains(string(data), "SECRET-CONTENT") || strings.Contains(string(data), "f.txt") {
		t.Errorf("the log holds the file:\n%s", data)
	}
	if fi, _ := os.Stat(filepath.Join(k.r.state, LogName)); fi.Mode().Perm() != 0o600 {
		t.Errorf("mode %v", fi.Mode().Perm())
	}
	if len(strings.Split(strings.TrimSpace(string(data)), "\n")) != 2 {
		t.Errorf("want the graded line and one later line:\n%s", data)
	}
}

func TestABuildInAFolderOfTheProjectCountsAndAnotherProjectDoesNot(t *testing.T) {
	k := newTask(t)
	k.turn("add a file f.txt", write("f.txt", "1"), done)
	k.watch.Shell(t.TempDir(), "go test", 1)
	if got := k.laterLines(); len(got) != 0 {
		t.Fatalf("a build elsewhere settled the turn: %q", got)
	}
	k.watch.Shell(filepath.Join(k.dir, "sub"), "go test", 0)
	if got := k.laterLines(); len(got) != 1 || !strings.HasSuffix(got[0], "build_ok") {
		t.Errorf("a build in a folder of the project: %q", got)
	}
}

func TestALaterTurnsBuildSettlesTheEarlierEdit(t *testing.T) {
	k := newTask(t)
	k.turn("add a file f.txt", write("f.txt", "1"), done)
	first := k.graded()[0]
	// The next turn only runs the tests, and they fail. It changed nothing, so
	// it does not end the following of the first.
	k.turn("run the tests", `{"actions":[{"kind":"run","cmd":"false # go test"}]}`, done)
	if got := k.laterLines(); len(got) != 1 || got[0] != first+" build_fail" {
		t.Errorf("later lines %q, want the first turn's build_fail", got)
	}
	// And the turn that ran them is graded by them: fail.
	if ls := k.r.lines(); ls[1].Result != outcome.Fail {
		t.Errorf("second line %+v", ls[1])
	}
}

func TestAChatBetweenDoesNotEndTheFollowing(t *testing.T) {
	k := newTask(t)
	k.turn("add a file f.txt", write("f.txt", "1"), done)
	first := k.graded()[0]
	k.turn("explain f.txt", `{"say":"it is a file"}`)
	k.watch.Shell(k.dir, "go test", 0)
	if got := k.laterLines(); len(got) != 1 || got[0] != first+" build_ok" {
		t.Errorf("later lines %q", got)
	}
}

func TestATurnThatChangedFilesEndsTheFollowingOfTheEarlierOnes(t *testing.T) {
	k := newTask(t)
	k.turn("add a file f.txt", write("f.txt", "1"), done)
	k.turn("add a file g.txt", write("g.txt", "2"), done)
	second := k.graded()[1]
	k.watch.Shell(k.dir, "go test", 0)
	if got := k.laterLines(); len(got) != 1 || got[0] != second+" build_ok" {
		t.Errorf("later lines %q, want the second turn's build_ok only", got)
	}
}

func TestATurnThatBuildsWhileItChangesFilesSettlesTheEarlierOneAndIsFollowed(t *testing.T) {
	k := newTask(t)
	k.turn("add a file f.txt", write("f.txt", "1"), done)
	k.turn("run the tests and add g.txt", `{"actions":[{"kind":"run","cmd":"true # go test"},{"kind":"write","path":"g.txt","text":"2"}]}`, done)
	ids := k.graded()
	if got := k.laterLines(); len(got) != 1 || got[0] != ids[0]+" build_ok" {
		t.Fatalf("later lines %q", got)
	}
	k.watch.Shell(k.dir, "go test", 1)
	if got := k.laterLines(); len(got) != 2 || got[1] != ids[1]+" build_fail" {
		t.Errorf("later lines %q", got)
	}
}

func TestAnEditThatIsUndoneIsRevertedAtTheNextRequest(t *testing.T) {
	k := newTask(t)
	k.put("a.txt", "old a")
	k.turn("change a.txt", write("a.txt", "new a")+"", done)
	k.turn("add a file b.txt", write("b.txt", "new b"), done)
	id := k.graded()[1]
	// The person undoes the second turn by hand.
	if err := os.Remove(k.path("b.txt")); err != nil {
		t.Fatal(err)
	}
	k.turn("explain it", `{"say":"fine"}`)
	if got := k.laterLines(); len(got) != 1 || got[0] != id+" reverted" {
		t.Errorf("later lines %q", got)
	}
	// A reverted turn has its answer: a later build says nothing more.
	k.watch.Shell(k.dir, "go test", 0)
	if got := k.laterLines(); len(got) != 1 {
		t.Errorf("a build after the revert wrote %q", got)
	}
}

func TestEveryFileMustBeBackForARevert(t *testing.T) {
	k := newTask(t)
	k.put("a.txt", "old a")
	k.put("b.txt", "old b")
	k.turn("change both files", `{"actions":[{"kind":"write","path":"a.txt","text":"new a"},{"kind":"write","path":"b.txt","text":"new b"}]}`, done)
	k.put("a.txt", "old a") // only one of the two
	k.turn("explain it", `{"say":"fine"}`)
	if got := k.laterLines(); len(got) != 0 {
		t.Errorf("a partial revert wrote %q", got)
	}
}

func TestARevertIsLookedAtOnceAtTheNextRequest(t *testing.T) {
	k := newTask(t)
	k.put("a.txt", "old a")
	k.turn("change a.txt", write("a.txt", "new a"), done)
	k.turn("explain it", `{"say":"fine"}`)
	k.put("a.txt", "old a") // too late: it was not undone at the next request
	k.turn("explain it again", `{"say":"fine"}`)
	if got := k.laterLines(); len(got) != 0 {
		t.Errorf("a late revert wrote %q", got)
	}
}

func TestAnEditThatChangedNothingIsNotFollowed(t *testing.T) {
	k := newTask(t)
	k.put("a.txt", "same")
	k.turn("change a.txt", write("a.txt", "same"), done) // the file is as it was
	k.turn("explain it", `{"say":"fine"}`)
	k.watch.Shell(k.dir, "go test", 0)
	if got := k.laterLines(); len(got) != 0 {
		t.Errorf("a turn that left the file alone has evidence %q", got)
	}
}

func TestATurnThatFailedOrWasNotGradedIsNotFollowed(t *testing.T) {
	k := newTask(t)
	// It changed a file and its own build failed: a fail, which no evidence can lower.
	k.turn("run the tests", `{"actions":[{"kind":"write","path":"f.txt","text":"1"},{"kind":"run","cmd":"false # go test"}]}`, done)
	k.watch.Shell(k.dir, "go test", 0)
	if got := k.laterLines(); len(got) != 0 {
		t.Errorf("later lines %q", got)
	}
}

func TestAResetForgetsTheTurns(t *testing.T) {
	k := newTask(t)
	k.turn("add a file f.txt", write("f.txt", "1"), done)
	k.watch.Reset()
	k.watch.Shell(k.dir, "go test", 0)
	if got := k.laterLines(); len(got) != 0 {
		t.Errorf("later lines %q", got)
	}
}

func TestATurnWithNoWatchIsGradedAndLeftAlone(t *testing.T) {
	r := newRig(t, spec("a"))
	r.brains["a"].replies = []string{write("f.txt", "1"), done}
	ch, err := r.set.NewTurn(context.Background(), "add a file f.txt", TurnOpts{})
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	rec := r.set.BeginRecord(context.Background(), transcript.Header{Dir: dir}, nil, nil)
	loop := &act.Loop{Chooser: ch, Tools: act.FS{Root: dir}, Dir: dir}
	ch.Attach(rec, loop)
	if _, err := loop.Run(context.Background(), "add a file f.txt"); err != nil {
		t.Fatal(err)
	}
	if ls := r.lines(); len(ls) != 1 || ls[0].Turn == "" {
		t.Errorf("lines %+v", ls)
	}
	var nilWatch *Watch
	nilWatch.Shell(dir, "go test", 0) // does nothing
	nilWatch.Reset()
}

func TestTheLaterLinesMoveTheGradeOfTheTurn(t *testing.T) {
	k := newTask(t)
	k.turn("add a file f.txt", write("f.txt", "1"), done)
	k.watch.Shell(k.dir, "go test", 1)
	ls := k.r.lines()
	if got := route.Value(ls[0], ls); got != 0.5 {
		t.Errorf("value %v, want 0.5", got)
	}
}

func TestEveryAttemptOfATurnCarriesItsId(t *testing.T) {
	k := newTask(t)
	k.turn("add a file f.txt", write("f.txt", "1"), done)
	if got := k.r.lines()[0]; got.Turn == "" || got.Result != outcome.OK {
		t.Errorf("line %+v", got)
	}
}

func TestAFailedTurnThatChangedFilesStillEndsTheFollowingOfTheEarlierOnes(t *testing.T) {
	k := newTask(t)
	k.turn("add a file f.txt", write("f.txt", "1"), done)
	// A build request that wrote a file and ran no build: a fail, and the code
	// changed under the first turn.
	k.turn("run the tests", `{"actions":[{"kind":"write","path":"g.txt","text":"2"},{"kind":"run","cmd":"echo hi"}]}`, done)
	k.watch.Shell(k.dir, "go test", 0)
	if got := k.laterLines(); len(got) != 0 {
		t.Errorf("later lines %q", got)
	}
}

func TestAFixOfAnEarlierTurnsFileCorrectsIt(t *testing.T) {
	k := newTask(t)
	k.turn("add a file f.txt", write("f.txt", "1"), done)
	first := k.graded()[0]
	k.turn("that is wrong, fix f.txt", write("f.txt", "2"), done)
	if got := k.laterLines(); len(got) != 1 || got[0] != first+" corrected" {
		t.Fatalf("later lines %q, want the first turn's corrected", got)
	}
	// Written once: the fix is followed in its place. A fix of another file
	// corrects nothing, and a fix of its file after that corrects it, once.
	k.turn("fix g.txt too", write("g.txt", "3"), done)
	k.turn("fix f.txt again", write("f.txt", "4"), done)
	if got := k.laterLines(); len(got) != 1 {
		t.Fatalf("later lines %q, want the first turn's corrected only", got)
	}
	k.turn("fix f.txt once more", write("f.txt", "5"), done)
	fourth := k.graded()[3]
	if got := k.laterLines(); len(got) != 2 || got[1] != fourth+" corrected" {
		t.Errorf("later lines %q, want one corrected for the first turn and one for the fourth", got)
	}
}

func TestARequestThatIsNotAFixCorrectsNothing(t *testing.T) {
	k := newTask(t)
	k.turn("add a file f.txt", write("f.txt", "1"), done)
	k.turn("now add the export flag to f.txt", write("f.txt", "2"), done)
	if got := k.laterLines(); len(got) != 0 {
		t.Errorf("an extension of the same file wrote %q", got)
	}
}

func TestAFixOfOtherFilesCorrectsNothing(t *testing.T) {
	k := newTask(t)
	k.turn("add a file f.txt", write("f.txt", "1"), done)
	k.turn("fix the bug in g.txt", write("g.txt", "2"), done)
	if got := k.laterLines(); len(got) != 0 {
		t.Errorf("a fix of other files wrote %q", got)
	}
}

func TestAFixThatChangedNothingCorrectsNothing(t *testing.T) {
	k := newTask(t)
	k.turn("add a file f.txt", write("f.txt", "1"), done)
	k.turn("fix f.txt, it is wrong", `{"say":"it looks right to me"}`)
	if got := k.laterLines(); len(got) != 0 {
		t.Errorf("a turn that changed nothing wrote %q", got)
	}
}

func TestAFixThatFailedStillCorrectsTheEarlierTurn(t *testing.T) {
	k := newTask(t)
	k.turn("add a file f.txt", write("f.txt", "1"), done)
	first := k.graded()[0]
	k.turn("fix f.txt, the build fails", `{"actions":[{"kind":"write","path":"f.txt","text":"2"},{"kind":"run","cmd":"false # go test"}]}`, done)
	got := k.laterLines()
	if len(got) < 1 || got[0] != first+" build_fail" && got[0] != first+" corrected" {
		t.Errorf("later lines %q", got)
	}
	n := 0
	for _, l := range got {
		if l == first+" corrected" {
			n++
		}
	}
	if n != 1 {
		t.Errorf("corrected written %d times in %q", n, got)
	}
}

func TestAFileANativeBrainEditsIsHashedBeforeItsEditRuns(t *testing.T) {
	k := newTask(t)
	k.put("a.txt", "before")
	k.put("b.txt", "same")
	turn := &Turn{opt: TurnOpts{Dir: k.dir, Watch: k.watch}}
	begin := func(kind, path, status string) {
		turn.beforeCall(act.ResultOf(brain.ToolCall{ID: path, Kind: kind, Paths: []string{path}, Status: status}, k.dir))
	}
	begin("edit", "a.txt", "pending")   // announced, awaiting the permission answer: hashed
	begin("read", "b.txt", "pending")   // no change of files
	begin("edit", "b.txt", "completed") // an ended call is too late to hash
	k.put("a.txt", "after")
	k.put("b.txt", "changed")
	if got := turn.changed(); len(got) != 1 || got[k.path("a.txt")] == "" {
		t.Errorf("changed = %v, want a.txt alone, with its hash from before", got)
	}
}
