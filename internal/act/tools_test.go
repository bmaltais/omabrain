package act

import (
	"bytes"
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

func write(t *testing.T, root, name, text string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(root, name), []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestFSReadWrite(t *testing.T) {
	root := t.TempDir()
	fs := FS{Root: root}
	if out, err := fs.Write("sub/dir/a.txt", "one\ntwo\nthree\n"); err != nil || !strings.Contains(out, "14 bytes") {
		t.Fatalf("write: %q, %v", out, err)
	}
	if got, _ := fs.Read("sub/dir/a.txt", 0, 0); got != "one\ntwo\nthree" {
		t.Errorf("read all = %q", got)
	}
	if got, _ := fs.Read("sub/dir/a.txt", 2, 1); !strings.HasPrefix(got, "two") || !strings.Contains(got, "[1 more lines; read from 3]") {
		t.Errorf("read part = %q", got)
	}
	if _, err := fs.Read("sub/dir/a.txt", 9, 0); err == nil || !strings.Contains(err.Error(), "past the end") {
		t.Errorf("read past the end: %v", err)
	}
	if _, err := fs.Read("nope.txt", 0, 0); err == nil || strings.Contains(err.Error(), root) && !strings.Contains(err.Error(), "no such file") {
		t.Errorf("read missing: %v", err)
	}
	abs := filepath.Join(root, "abs.txt")
	if _, err := fs.Write(abs, "x"); err != nil {
		t.Fatal(err)
	}
	if data, _ := os.ReadFile(abs); string(data) != "x" {
		t.Error("an absolute path must be used as given")
	}
}

func TestFSReadIsBounded(t *testing.T) {
	root := t.TempDir()
	write(t, root, "big.txt", strings.Repeat(strings.Repeat("x", 100)+"\n", 5000))
	got, err := FS{Root: root}.Read("big.txt", 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) > MaxReadBytes+200 {
		t.Errorf("read returned %d bytes", len(got))
	}
	if !strings.Contains(got, "bytes cut") || !strings.Contains(got, "more lines; read from 2001") {
		t.Errorf("the cut is not announced: %q", got[len(got)-200:])
	}
}

func TestFSEdit(t *testing.T) {
	root := t.TempDir()
	fs := FS{Root: root}
	write(t, root, "a.txt", "alpha beta alpha")
	if _, err := fs.Edit("a.txt", "alpha", "x"); err == nil || !strings.Contains(err.Error(), "matches 2 times") {
		t.Errorf("two matches: %v", err)
	}
	if _, err := fs.Edit("a.txt", "gamma", "x"); err == nil || !strings.Contains(err.Error(), "not found") {
		t.Errorf("no match: %v", err)
	}
	if _, err := fs.Edit("a.txt", "", "x"); err == nil {
		t.Error("empty old must fail")
	}
	if _, err := fs.Edit("a.txt", "beta", ""); err != nil {
		t.Fatal(err)
	}
	if data, _ := os.ReadFile(filepath.Join(root, "a.txt")); string(data) != "alpha  alpha" {
		t.Errorf("file = %q", data)
	}
}

func TestFSRun(t *testing.T) {
	root := t.TempDir()
	fs := FS{Root: root}
	ctx := context.Background()
	if out, err := fs.Run(ctx, "pwd; echo err >&2; exit 3", "", 0); err != nil || !strings.HasPrefix(out, "exit 3\n") || !strings.Contains(out, root) || !strings.Contains(out, "err") {
		t.Errorf("run = %q, %v", out, err)
	}
	if err := os.Mkdir(filepath.Join(root, "d"), 0o755); err != nil {
		t.Fatal(err)
	}
	if out, _ := fs.Run(ctx, "pwd", "d", 0); !strings.Contains(out, filepath.Join(root, "d")) {
		t.Errorf("cwd ignored: %q", out)
	}
	start := time.Now()
	_, err := fs.Run(ctx, "echo started; sleep 30", "", 200*time.Millisecond)
	if err == nil || !strings.Contains(err.Error(), "timed out") || !strings.Contains(err.Error(), "started") {
		t.Errorf("timeout: %v", err)
	}
	if time.Since(start) > 5*time.Second {
		t.Error("the command was not killed")
	}
	out, _ := fs.Run(ctx, "head -c 200000 /dev/zero | tr '\\0' y", "", 0)
	if len(out) > MaxRunBytes+100 || !strings.Contains(out, "bytes cut") {
		t.Errorf("output not bounded: %d bytes", len(out))
	}
	cctx, cancel := context.WithCancel(ctx)
	cancel()
	if _, err := fs.Run(cctx, "sleep 30", "", 0); err == nil {
		t.Error("a cancelled context must fail the run")
	}
}

// A command that exits 0 while something it started still holds the output
// pipe succeeded, also when its time limit passes during the wait for the pipe.
func TestFSRunKeepsTheOutputWhenAChildHoldsThePipe(t *testing.T) {
	defer func(d time.Duration) { waitDelay = d }(waitDelay)
	waitDelay = 600 * time.Millisecond
	out, err := FS{Root: t.TempDir()}.Run(context.Background(), "sleep 5 & echo $!", "", 500*time.Millisecond)
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(out, "\n")
	if len(lines) != 3 || lines[0] != "exit 0" || lines[2] != heldPipeNote {
		t.Fatalf("run = %q", out)
	}
	pid, err := strconv.Atoi(lines[1])
	if err != nil {
		t.Fatalf("run = %q", out)
	}
	syscall.Kill(pid, syscall.SIGKILL)
}

func TestFSRunStreamsOutputWithoutChangingItsResult(t *testing.T) {
	var streamed bytes.Buffer
	fs := FS{Root: t.TempDir(), OnRunOutput: func(p []byte) { _, _ = streamed.Write(p) }}
	out, err := fs.Run(context.Background(), "printf 'building\\n'; printf 'done\\n'", "", 0)
	if err != nil {
		t.Fatal(err)
	}
	if got, want := out, "exit 0\nbuilding\ndone\n"; got != want {
		t.Errorf("run output = %q, want %q", got, want)
	}
	if got, want := streamed.String(), "building\ndone\n"; got != want {
		t.Errorf("streamed output = %q, want %q", got, want)
	}
}

func TestFSSearch(t *testing.T) {
	if _, err := exec.LookPath("rg"); err != nil {
		t.Skip("rg is not installed")
	}
	root := t.TempDir()
	write(t, root, "a.txt", "needle here\nnothing\n")
	write(t, root, "b.txt", "no match\n")
	fs := FS{Root: root}
	ctx := context.Background()
	out, err := fs.Search(ctx, "needle", "")
	if err != nil || !strings.Contains(out, "a.txt:1:needle here") {
		t.Errorf("search = %q, %v", out, err)
	}
	if out, _ := fs.Search(ctx, "absent", ""); out != "no matches" {
		t.Errorf("no match = %q", out)
	}
	if _, err := fs.Search(ctx, "(", ""); err == nil {
		t.Error("a bad regex must fail")
	}
	if out, _ := fs.Search(ctx, "match", "b.txt"); !strings.Contains(out, "b.txt:1") {
		t.Errorf("path ignored: %q", out)
	}
}

func TestResultLines(t *testing.T) {
	tests := []struct {
		res    Result
		line   string
		detail string
	}{
		{Result{Action: Read{Path: "a"}, Output: "x\ny"}, "read a: 2 lines", ""},
		{Result{Action: Edit{Path: "a"}, Output: "edited a"}, "edit a: ok", ""},
		{Result{Action: Write{Path: "a"}, Output: "wrote"}, "write a: ok", ""},
		{Result{Action: Search{Pattern: "p"}, Output: "a:1:p\nb:2:p"}, "search p: 2 matches", ""},
		{Result{Action: Search{Pattern: "p"}, Output: "no matches"}, "search p: no matches", ""},
		{Result{Action: Read{Path: "a"}, Output: "x"}, "read a: 1 line", ""},
		{Result{Action: Search{Pattern: "p"}, Output: "a:1:p"}, "search p: 1 match", ""},
		{Result{Action: Run{Cmd: "cat  a"}, Output: "exit 0\nhi\n"}, "run cat a: exit 0", "hi"},
		{Result{Action: Run{Cmd: "true"}, Output: "exit 0\n"}, "run true: exit 0", ""},
		{Result{Action: Edit{Path: "a"}, Err: "old text not found in a"}, "edit a: failed: old text not found in a", ""},
	}
	for _, tc := range tests {
		if got := tc.res.Line(); got != tc.line {
			t.Errorf("line = %q, want %q", got, tc.line)
		}
		if got := tc.res.Detail(10); got != tc.detail {
			t.Errorf("detail = %q, want %q", got, tc.detail)
		}
	}
	// The error and the summary of a long output come last, so the end is kept.
	long := Result{Action: Run{Cmd: "x"}, Output: "exit 1\na\nb\nc\nd\nFAIL\n"}
	if got, want := long.Detail(3), "… +2 lines\nc\nd\nFAIL"; got != want {
		t.Errorf("detail cut = %q, want %q", got, want)
	}
	if got, want := long.Detail(4), "… +1 line\nb\nc\nd\nFAIL"; got != want {
		t.Errorf("one hidden line = %q, want %q", got, want)
	}
}

// What is folded is the output made plain, so that the terminal and -p count
// the same hidden lines. The note of cut bytes is not one of them.
func TestTailOfARun(t *testing.T) {
	for _, tc := range []struct {
		output, want string
		max          int
	}{
		{"exit 0\n\x1b[?1049hmenu\nmore menu\n\x1b[?1049la\nb\n\n", "… +1 line\nb", 1},
		{"exit 0\na\n[... 9 bytes cut ...]\nb\nc\nd", "… +2 lines\nc\nd", 2},
	} {
		res := Result{Action: Run{Cmd: "x"}, Output: tc.output}
		if got := res.Detail(tc.max); got != tc.want {
			t.Errorf("detail of %q = %q, want %q", tc.output, got, tc.want)
		}
	}
}

func TestExitCodeOfARun(t *testing.T) {
	for _, tc := range []struct {
		res  Result
		want int
	}{
		{Result{Output: "exit 0\n"}, 0},
		{Result{Output: "exit 3\nboom"}, 3},
		{Result{Output: "3\n"}, -1},
		{Result{Output: "exit soon\n"}, -1},
		{Result{Err: "timed out after 1m0s"}, -1},
	} {
		if got := exitCode(tc.res); got != tc.want {
			t.Errorf("exit code of %q = %d, want %d", tc.res.Output, got, tc.want)
		}
	}
}

func TestResultFactsForTheTerminal(t *testing.T) {
	read := Result{Action: Read{Path: "a"}, Output: "x\ny\n[7 more lines; read from 3]"}
	if n, cut := read.Count(); n != 2 || cut {
		t.Errorf("a read in part = %d, %v", n, cut)
	}
	if got, want := read.Line(), "read a: 2 lines"; got != want {
		t.Errorf("line = %q, want %q", got, want)
	}
	found := Result{Action: Search{Pattern: "p"}, Output: "a:1:p\n[... 9 bytes cut ...]\nb:2:p"}
	if got, want := found.Line(), "search p: 2+ matches"; got != want {
		t.Errorf("a cut search = %q, want %q", got, want)
	}
	for _, tc := range []struct {
		old, size int64
		was       string
	}{{-1, 5, ""}, {18240, 570, "18,240 bytes, 96% removed"}, {4, 9, "4 bytes"}} {
		res := Result{Action: Write{Path: "a"}, Output: writeResult("a", tc.old, tc.size)}
		if was, ok := res.Replaced(); was != tc.was || ok != (tc.was != "") {
			t.Errorf("replaced %d -> %d: %q, %v", tc.old, tc.size, was, ok)
		}
	}
}

func TestWriteSaysWhenItReplacesAFile(t *testing.T) {
	root := t.TempDir()
	fs := FS{Root: root}
	for _, tc := range []struct {
		name          string
		before, after int // bytes; before -1 means no file yet
		want          string
	}{
		{"a new file", -1, 10, "wrote 10 bytes to f.go"},
		{"much smaller", 18240, 570, "replaced f.go: 18,240 bytes -> 570 bytes, 96% removed; use edit to change part of a file"},
		{"a cut under one percent", 100000, 99900, "replaced f.go: 100,000 bytes -> 99,900 bytes, <1% removed; use edit to change part of a file"},
		{"a new large file", -1, 12345, "wrote 12,345 bytes to f.go"},
		{"a little smaller", 1000, 900, "replaced f.go: 1,000 bytes -> 900 bytes, 10% removed; use edit to change part of a file"},
		{"emptied", 100, 0, "replaced f.go: 100 bytes -> 0 bytes, 100% removed; use edit to change part of a file"},
		{"the same size", 50, 50, "replaced f.go: 50 bytes -> 50 bytes; use edit to change part of a file"},
		{"larger", 50, 2000, "replaced f.go: 50 bytes -> 2,000 bytes; use edit to change part of a file"},
		{"an empty file grows", 0, 5, "replaced f.go: 0 bytes -> 5 bytes; use edit to change part of a file"},
	} {
		_ = os.Remove(filepath.Join(root, "f.go"))
		if tc.before >= 0 {
			if err := os.WriteFile(filepath.Join(root, "f.go"), []byte(strings.Repeat("x", tc.before)), 0o644); err != nil {
				t.Fatal(err)
			}
		}
		out, err := fs.Write("f.go", strings.Repeat("y", tc.after))
		if err != nil || out != tc.want {
			t.Errorf("%s: %q, %v; want %q", tc.name, out, err, tc.want)
		}
		if data, _ := os.ReadFile(filepath.Join(root, "f.go")); len(data) != tc.after {
			t.Errorf("%s: the file holds %d bytes, want %d", tc.name, len(data), tc.after)
		}
	}
}

func TestAWriteThatReplacesAFileShowsItsSizesToThePerson(t *testing.T) {
	fs := FS{Root: t.TempDir()}
	write := Write{Path: "f.go", Text: strings.Repeat("y", 570)}
	if err := os.WriteFile(filepath.Join(fs.Root, "f.go"), []byte(strings.Repeat("x", 18240)), 0o644); err != nil {
		t.Fatal(err)
	}
	res := Execute(context.Background(), fs, write)
	if got, want := res.Line(), "write f.go: replaced 18,240 bytes -> 570 bytes, 96% removed"; got != want {
		t.Errorf("line = %q, want %q", got, want)
	}
	// The brain still gets the advice; a new file stays "ok".
	if !strings.Contains(res.Feed(), "use edit to change part of a file") {
		t.Errorf("feed = %q", res.Feed())
	}
	if got := Execute(context.Background(), fs, Write{Path: "new.go", Text: "z"}).Line(); got != "write new.go: ok" {
		t.Errorf("a new file: %q", got)
	}
	// The terminal and -p print Round.Text, which holds the line.
	if text := (Round{Results: []Result{res}}).Text(); !strings.Contains(text, "write f.go: replaced 18,240 bytes -> 570 bytes, 96% removed") {
		t.Errorf("round text = %q", text)
	}
}
