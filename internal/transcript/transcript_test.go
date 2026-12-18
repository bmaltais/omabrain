package transcript

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/bmaltais/omabrain/internal/act"
	"github.com/bmaltais/omabrain/internal/brain"
)

var now = time.Date(2026, 12, 17, 12, 0, 0, 0, time.UTC)

// lines reads the JSON lines of a transcript.
func lines(t *testing.T, path string) []map[string]any {
	t.Helper()
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	var out []map[string]any
	sc := bufio.NewScanner(f)
	sc.Buffer(nil, 1<<24)
	for sc.Scan() {
		var m map[string]any
		if err := json.Unmarshal(sc.Bytes(), &m); err != nil {
			t.Fatalf("not JSON: %q: %v", sc.Text(), err)
		}
		out = append(out, m)
	}
	return out
}

// seq is a brain that answers from a script and reports a replay on the call
// numbers it is told.
type seq struct {
	replies []string
	replay  map[int]bool
	n       int
}

func (s *seq) Ask(_ context.Context, _ brain.Request) (brain.Reply, error) {
	i := s.n
	s.n++
	r := brain.Reply{Text: s.replies[i], Model: "fake-1", TokensIn: 10, TokensOut: 5, CacheRead: 6, CacheWrite: 3, CostUSD: 0.25, Fresh: 1}
	if i == 0 || s.replay[i] {
		r.Fresh, r.Replayed = 0, i > 0
	}
	return r, nil
}

const secret = "sk-very-secret-value-123"

func TestATurnLeavesOneFileWithEveryCallAndNoKeyValue(t *testing.T) {
	state := t.TempDir()
	root := t.TempDir()
	secrets := act.Secrets(nil, []string{secret})
	w := Start(state, Header{Request: "use " + secret + " to read x.txt", Dir: root, System: "SYS"}, secrets, now, nil)
	b := &seq{replies: []string{
		"not json " + secret, // a repair
		`{"say":"reading","actions":[{"kind":"run","cmd":"echo ` + secret + `"}],"more":true}`,
		`{"say":"done"}`,
	}, replay: map[int]bool{1: true}}
	loop := &act.Loop{Chooser: &act.Fixed{Name: "fake", Brain: b, Model: "haiku"}, Tools: act.FS{Root: root}, Dir: root, OnCall: w.OnCall}
	turn, err := loop.Run(context.Background(), "use "+secret+" to read x.txt")
	w.End(turn, err)

	data, rerr := os.ReadFile(w.Path())
	if rerr != nil {
		t.Fatal(rerr)
	}
	if strings.Contains(string(data), secret) {
		t.Errorf("a key value is in the transcript:\n%s", data)
	}
	if !strings.Contains(string(data), "[redacted]") {
		t.Errorf("nothing was redacted, so the test proves nothing:\n%s", data)
	}
	got := lines(t, w.Path())
	var types, kinds []string
	for _, l := range got {
		types = append(types, l["type"].(string))
		if l["type"] == "call" {
			kinds = append(kinds, l["kind"].(string))
		}
	}
	if strings.Join(types, " ") != "start call call call end" || strings.Join(kinds, " ") != "round repair round" {
		t.Fatalf("lines = %v, kinds = %v", types, kinds)
	}
	repair := got[2]
	if repair["replayed"] != true || len(repair["sent"].([]any)) != 3 || repair["brain"] != "fake" || repair["model"] != "fake-1" ||
		repair["tokens_in"] != float64(10) || repair["cache_read"] != float64(6) || repair["cache_write"] != float64(3) || repair["cost"] != 0.25 || !strings.Contains(repair["raw"].(string), "reading") {
		t.Errorf("repair call = %v", repair)
	}
	if third := got[3]; len(third["sent"].([]any)) != 1 || third["replayed"] != false {
		t.Errorf("the next call sends only the newest message: %v", third)
	}
	if got[0]["system_bytes"] != float64(3) || got[0]["dir"] != root {
		t.Errorf("start = %v", got[0])
	}
	if end := got[4]; end["stop"] != "done" || end["rounds"] != float64(2) {
		t.Errorf("end = %v", end)
	}
}

func TestTheFileIsPrivate(t *testing.T) {
	state := t.TempDir()
	w := Start(state, Header{Request: "x"}, nil, now, nil)
	w.End(act.Turn{}, nil)
	for path, want := range map[string]os.FileMode{w.Path(): 0o600, filepath.Join(state, Dir): 0o700} {
		info, err := os.Stat(path)
		if err != nil || info.Mode().Perm() != want {
			t.Errorf("%s: %v, %v, want mode %o", path, info, err, want)
		}
	}
}

func TestTheNewest200FilesStay(t *testing.T) {
	state := t.TempDir()
	dir := filepath.Join(state, Dir)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	for i := range 205 {
		name := fmt.Sprintf("20261216-%06d-old.jsonl", i)
		if err := os.WriteFile(filepath.Join(dir, name), nil, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	other := filepath.Join(dir, "notes.txt") // not a transcript: left alone
	os.WriteFile(other, nil, 0o600)
	w := Start(state, Header{}, nil, now, nil)
	w.End(act.Turn{}, nil)
	entries, _ := os.ReadDir(dir)
	n := 0
	for _, e := range entries {
		if strings.HasSuffix(e.Name(), ".jsonl") {
			n++
		}
	}
	if n != Keep {
		t.Errorf("%d transcripts stay, want %d", n, Keep)
	}
	if _, err := os.Stat(filepath.Join(dir, "20261216-000000-old.jsonl")); !os.IsNotExist(err) {
		t.Errorf("the oldest file stays: %v", err)
	}
	if _, err := os.Stat(w.Path()); err != nil {
		t.Errorf("the new file was removed: %v", err)
	}
	if _, err := os.Stat(other); err != nil {
		t.Errorf("a file that is not a transcript was removed: %v", err)
	}
}

func TestNoStateFolderMeansNoTranscript(t *testing.T) {
	w := Start("", Header{}, nil, now, nil)
	w.OnCall(act.Call{})
	w.End(act.Turn{}, nil)
	if w.Path() != "" {
		t.Errorf("path = %q", w.Path())
	}
}

func TestAFolderThatCannotBeMadeIsToldOnceAndTheTurnGoesOn(t *testing.T) {
	blocker := filepath.Join(t.TempDir(), "file")
	os.WriteFile(blocker, nil, 0o600)
	var told []string
	w := Start(blocker, Header{}, nil, now, func(s string) { told = append(told, s) })
	w.OnCall(act.Call{})
	w.OnCall(act.Call{})
	w.End(act.Turn{}, nil)
	if len(told) != 1 || !strings.HasPrefix(told[0], "transcript: ") || w.Path() != "" {
		t.Errorf("told = %q, path = %q", told, w.Path())
	}
}

// MkdirAll leaves the mode of a folder that exists, so a folder made 0755 by
// an earlier version, or by hand, would keep every turn's text readable.
func TestAnExistingFolderBecomesPrivate(t *testing.T) {
	state := t.TempDir()
	dir := filepath.Join(state, Dir)
	if err := os.Mkdir(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(dir, 0o755); err != nil { // the umask may have cut it
		t.Fatal(err)
	}
	w := Start(state, Header{}, nil, now, func(s string) { t.Error(s) })
	w.End(act.Turn{}, nil)
	if info, err := os.Stat(dir); err != nil || info.Mode().Perm() != 0o700 {
		t.Errorf("folder: %v, %v, want mode 700", info, err)
	}
}

// A link in place of the folder could lead the files anywhere.
func TestALinkInPlaceOfTheFolderIsRefused(t *testing.T) {
	state, elsewhere := t.TempDir(), t.TempDir()
	if err := os.Symlink(elsewhere, filepath.Join(state, Dir)); err != nil {
		t.Fatal(err)
	}
	var told []string
	w := Start(state, Header{}, nil, now, func(s string) { told = append(told, s) })
	w.OnCall(act.Call{})
	w.End(act.Turn{}, nil)
	if entries, _ := os.ReadDir(elsewhere); len(entries) != 0 || w.Path() != "" {
		t.Errorf("files went through the link: %v, path = %q", entries, w.Path())
	}
	if len(told) != 1 || !strings.Contains(told[0], "link") {
		t.Errorf("told = %q", told)
	}
}

// A file name has the time in UTC, so a change of zone does not reorder files.
func TestTheFileNameIsInUTC(t *testing.T) {
	zone := time.FixedZone("far", 5*3600+1800)
	w := Start(t.TempDir(), Header{}, nil, now.In(zone), nil)
	w.End(act.Turn{}, nil)
	if got := filepath.Base(w.Path()); !strings.HasPrefix(got, "20261217-120000-") {
		t.Errorf("file name = %q, want one that starts 20261217-120000-", got)
	}
}

// A clock set back makes the new file sort oldest; it must not be the one removed.
func TestTheFileJustMadeIsNeverPruned(t *testing.T) {
	state := t.TempDir()
	dir := filepath.Join(state, Dir)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	for i := range Keep + 5 {
		name := fmt.Sprintf("20270101-%06d-future.jsonl", i)
		if err := os.WriteFile(filepath.Join(dir, name), nil, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	w := Start(state, Header{}, nil, now, nil)
	w.OnCall(act.Call{})
	w.End(act.Turn{}, nil)
	if data, err := os.ReadFile(w.Path()); err != nil || len(data) == 0 {
		t.Fatalf("the file being written was removed: %v", err)
	}
	entries, _ := os.ReadDir(dir)
	if len(entries) != Keep {
		t.Errorf("%d files stay, want %d", len(entries), Keep)
	}
}

func TestATruncatedCallIsMarkedInTheTranscript(t *testing.T) {
	w := Start(t.TempDir(), Header{Request: "x", Dir: t.TempDir()}, nil, now, nil)
	w.OnCall(act.Call{Time: now, Round: 1, Kind: act.CallRound, Brain: "fake", Raw: `{"say":"cut`, Truncated: true})
	w.OnCall(act.Call{Time: now, Round: 1, Kind: act.CallRepair, Brain: "fake", Raw: `{"say":"ok"}`})
	got := lines(t, w.Path())
	if got[1]["truncated"] != true {
		t.Errorf("the cut call: %v", got[1])
	}
	if _, ok := got[2]["truncated"]; ok {
		t.Errorf("a whole answer is marked truncated: %v", got[2])
	}
}

func TestCallLineHoldsTheFormatAndThinkingOfTheCall(t *testing.T) {
	w := Start(t.TempDir(), Header{Request: "x", Dir: t.TempDir()}, nil, now, nil)
	w.OnCall(act.Call{Time: now, Round: 1, Kind: act.CallRound, Brain: "fake", Raw: "{}", Format: brain.FormatTools, Thinking: brain.ThinkingOff})
	w.OnCall(act.Call{Time: now, Round: 2, Kind: act.CallRound, Brain: "fake", Raw: "{}"})
	got := lines(t, w.Path())
	if got[1]["format"] != "tools" || got[1]["thinking"] != "off" {
		t.Errorf("call = %v", got[1])
	}
	if _, ok := got[2]["format"]; ok {
		t.Errorf("a call with no format has one: %v", got[2])
	}
	if _, ok := got[2]["thinking"]; ok {
		t.Errorf("a call with no thinking switch has one: %v", got[2])
	}
}

// nativeFake is a native brain with one reply, and a failing second ask.
type nativeFake struct{ asks int }

func (*nativeFake) Native() bool { return true }

func (n *nativeFake) Ask(_ context.Context, req brain.Request) (brain.Reply, error) {
	n.asks++
	calls := []brain.ToolCall{
		{ID: "c1", Kind: "execute", Title: "echo " + secret, Input: "echo " + secret, Output: secret + "\n", Status: "completed", Exit: 0},
		{ID: "c2", Kind: "edit", Title: "apply_patch", Paths: []string{"/etc/x"}, Status: "failed", Denied: "outside the working folder: /etc/x"},
	}
	if n.asks == 1 {
		return brain.Reply{Text: "partly", Format: brain.FormatNative, Model: "m", Tools: calls, Unfinished: true}, nil
	}
	return brain.Reply{Tools: calls[:1]}, errors.New("the process was lost")
}

func TestEveryCallOfANativeBrainIsInTheTranscriptAlsoWhenItsAskFails(t *testing.T) {
	state, root := t.TempDir(), t.TempDir()
	w := Start(state, Header{Request: "go", Dir: root}, act.Secrets(nil, []string{secret}), now, nil)
	loop := &act.Loop{Chooser: &act.Fixed{Name: "fake", Brain: &nativeFake{}, Model: "m"}, Tools: act.FS{Root: root}, Dir: root, OnCall: w.OnCall}
	turn, err := loop.Run(context.Background(), "go")
	w.End(turn, err)
	data, _ := os.ReadFile(w.Path())
	if strings.Contains(string(data), secret) || !strings.Contains(string(data), "[redacted]") {
		t.Errorf("a key value is in the transcript, or nothing was redacted:\n%s", data)
	}
	got := lines(t, w.Path())
	if len(got) < 4 {
		t.Fatalf("lines = %v", got)
	}
	first, failed := got[1], got[2]
	tools := first["tools"].([]any)
	if len(tools) != 2 || tools[0].(map[string]any)["kind"] != "execute" || tools[0].(map[string]any)["exit"] != float64(0) || tools[0].(map[string]any)["output"] != "[redacted]\n" {
		t.Errorf("tools = %v", tools)
	}
	if denied := tools[1].(map[string]any); denied["denied"] != "outside the working folder: /etc/x" || denied["status"] != "failed" || denied["paths"].([]any)[0] != "/etc/x" || first["format"] != "native" {
		t.Errorf("the refused call = %v, format %v", denied, first["format"])
	}
	if failed["error"] == nil || len(failed["tools"].([]any)) != 1 {
		t.Errorf("a failed ask keeps the calls it made: %v", failed)
	}
}

func TestTheThinkingOfACallIsRedactedToo(t *testing.T) {
	w := Start(t.TempDir(), Header{Request: "go", Dir: t.TempDir()}, act.Secrets(nil, []string{secret}), now, nil)
	w.OnCall(act.Call{Time: now, Round: 1, Kind: act.CallRound, Brain: "fake", Raw: "{}", Thinking: "the key is " + secret})
	data, _ := os.ReadFile(w.Path())
	if strings.Contains(string(data), secret) || !strings.Contains(string(data), "the key is [redacted]") {
		t.Errorf("thinking is not redacted:\n%s", data)
	}
}
