package act

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// tree is a scratch folder with the root of a confinement, a sibling whose
// name starts with the root's, and a folder elsewhere.
type tree struct {
	base, root, sibling, other string
}

func newTree(t *testing.T) tree {
	t.Helper()
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	tr := tree{base, filepath.Join(base, "root"), filepath.Join(base, "root2"), filepath.Join(base, "other")}
	for _, d := range []string{tr.root, tr.sibling, tr.other} {
		if err := os.Mkdir(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	write(t, tr.sibling, "secret.txt", "sibling\n")
	write(t, tr.other, "data.txt", "other\n")
	write(t, tr.root, "in.txt", "in\n")
	return tr
}

// keepGoConfigOut moves the config folder out of HOME, for a test that points
// HOME at its own tree: NewConfine runs `go env`, and the go command writes its
// telemetry counters under the config folder, maybe after it has exited, so
// they landed in the tree and failed its removal (issue 31). The new folder is
// one that TestMain removes, and it ignores a failure.
func keepGoConfigOut(t *testing.T) {
	t.Helper()
	cfg, err := os.MkdirTemp(os.Getenv("XDG_CACHE_HOME"), "config-")
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("XDG_CONFIG_HOME", cfg)
}

func (tr tree) fs(t *testing.T, allowRead ...string) FS {
	t.Helper()
	c, err := NewConfine(tr.root, allowRead)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(c.Close)
	return FS{Root: c.Root, Confine: c}
}

func TestConfinedPathsAreResolvedBeforeTheyAreJudged(t *testing.T) {
	tr := newTree(t)
	for name, link := range map[string][2]string{
		"link-out":      {"out", tr.other},                                 // a folder link that points out
		"link-file":     {"file-out", filepath.Join(tr.other, "data.txt")}, // a file link that points out
		"link-dangling": {"dangling", filepath.Join(tr.other, "not-yet")},  // a link to what does not exist yet
		"link-sibling":  {"sib", tr.sibling},
		"link-in":       {"inside", filepath.Join(tr.root, "sub")}, // a link that stays in
	} {
		if err := os.Symlink(link[1], filepath.Join(tr.root, link[0])); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
	}
	if err := os.Mkdir(filepath.Join(tr.root, "sub"), 0o755); err != nil {
		t.Fatal(err)
	}
	c := tr.fs(t).Confine
	cases := []struct {
		name, path string
		write, ok  bool
	}{
		{"relative", "in.txt", true, true},
		{"a file that does not exist yet", "new/deep/file.go", true, true},
		{"absolute inside", filepath.Join(tr.root, "in.txt"), true, true},
		{"the root itself", ".", true, true},
		{"dotdot that stays in", "sub/../in.txt", true, true},
		{"link that stays in", "inside/x.txt", true, true},
		{"dotdot out", "../other/data.txt", true, false},
		{"dotdot out, deep", "sub/../../other/new.txt", true, false},
		{"absolute outside", filepath.Join(tr.other, "data.txt"), true, false},
		{"sibling named like the root", filepath.Join(tr.sibling, "secret.txt"), true, false},
		{"sibling by dotdot", "../root2/secret.txt", true, false},
		{"folder link out", "out/data.txt", true, false},
		{"folder link out, new file", "out/new.txt", true, false},
		{"file link out", "file-out", true, false},
		{"dangling link out", "dangling", true, false},
		{"link to the sibling", "sib/secret.txt", true, false},
		{"root of the filesystem", "/", true, false},
		{"read inside", "in.txt", false, true},
		{"read outside", "../other/data.txt", false, false},
		{"read sibling", "../root2/secret.txt", false, false},
		{"read through a link out", "out/data.txt", false, false},
	}
	for _, tc := range cases {
		var err error
		if tc.write {
			_, err = c.Inside(tc.path)
		} else {
			_, err = c.Readable(tc.path)
		}
		if tc.ok && err != nil {
			t.Errorf("%s (%s): refused: %v", tc.name, tc.path, err)
		}
		if !tc.ok && (err == nil || !strings.Contains(err.Error(), "outside the work root "+tr.root+": refused")) {
			t.Errorf("%s (%s): err = %v, want a refusal", tc.name, tc.path, err)
		}
	}
}

func TestAllowReadOpensReadsOnly(t *testing.T) {
	tr := newTree(t)
	if err := os.Symlink(tr.other, filepath.Join(tr.root, "out")); err != nil {
		t.Fatal(err)
	}
	f := tr.fs(t, tr.other, filepath.Join(tr.sibling, "secret.txt"))
	for _, p := range []string{filepath.Join(tr.other, "data.txt"), "out/data.txt", filepath.Join(tr.sibling, "secret.txt")} {
		if got, err := f.Read(p, 0, 0); err != nil || got == "" {
			t.Errorf("read %s: %q, %v", p, got, err)
		}
	}
	// The file is allowed, not its folder, and a name that starts with an
	// allowed one is not allowed.
	write(t, tr.sibling, "secret.txt2", "no\n")
	write(t, tr.base, "other2.txt", "no\n")
	for _, p := range []string{filepath.Join(tr.sibling, "secret.txt2"), filepath.Join(tr.base, "other2.txt"), filepath.Join(tr.other, "..", "other2.txt")} {
		if _, err := f.Read(p, 0, 0); err == nil || !strings.Contains(err.Error(), "refused") {
			t.Errorf("read %s: %v, want a refusal", p, err)
		}
	}
	// An allowed path is never writable, by edit or write.
	if _, err := f.Write(filepath.Join(tr.other, "data.txt"), "x"); err == nil || !strings.Contains(err.Error(), "refused") {
		t.Errorf("write to an allowed-read path: %v", err)
	}
	if _, err := f.Edit(filepath.Join(tr.other, "data.txt"), "other", "x"); err == nil || !strings.Contains(err.Error(), "refused") {
		t.Errorf("edit of an allowed-read path: %v", err)
	}
	if data, _ := os.ReadFile(filepath.Join(tr.other, "data.txt")); string(data) != "other\n" {
		t.Errorf("the file changed: %q", data)
	}
}

func TestConfinedActionsRefuseAndTouchNothingOutside(t *testing.T) {
	tr := newTree(t)
	if err := os.Symlink(tr.other, filepath.Join(tr.root, "out")); err != nil {
		t.Fatal(err)
	}
	f := tr.fs(t)
	ctx := context.Background()
	outside := filepath.Join(tr.other, "data.txt")
	for _, a := range []Action{
		Write{Path: outside, Text: "x"},
		Write{Path: "../other/new.txt", Text: "x"},
		Write{Path: "out/new.txt", Text: "x"},
		Write{Path: filepath.Join(tr.base, "made", "new.txt"), Text: "x"},
		Edit{Path: "out/data.txt", Old: "other", New: "x"},
		Edit{Path: "../root2/secret.txt", Old: "sibling", New: "x"},
		Read{Path: outside},
		Read{Path: "../root2/secret.txt"},
		Search{Pattern: "other", Path: tr.other},
		Search{Pattern: "other", Path: "out"},
		Run{Cmd: "true", Cwd: "../other"},
	} {
		res := Execute(ctx, f, a)
		if res.OK() || !strings.Contains(res.Err, "outside the work root "+tr.root+": refused") {
			t.Errorf("%s %s: %+v, want a refusal", a.Kind(), Target(a), res)
		}
		if line := res.Line(); !strings.Contains(line, "failed: outside the work root") {
			t.Errorf("the person's line does not show it: %q", line)
		}
	}
	if data, _ := os.ReadFile(outside); string(data) != "other\n" {
		t.Errorf("outside file = %q", data)
	}
	for _, p := range []string{filepath.Join(tr.other, "new.txt"), filepath.Join(tr.base, "made")} {
		if _, err := os.Lstat(p); err == nil {
			t.Errorf("%s was made", p)
		}
	}
	if data, _ := os.ReadFile(filepath.Join(tr.sibling, "secret.txt")); string(data) != "sibling\n" {
		t.Errorf("sibling file = %q", data)
	}
}

func TestConfinedActionsWorkInsideTheRoot(t *testing.T) {
	tr := newTree(t)
	f := tr.fs(t)
	ctx := context.Background()
	if res := Execute(ctx, f, Write{Path: "pkg/new.txt", Text: "one\ntwo\n"}); !res.OK() || !strings.Contains(res.Output, "wrote 8 bytes to pkg/new.txt") {
		t.Errorf("write: %+v", res)
	}
	if res := Execute(ctx, f, Write{Path: "top.txt", Text: "t"}); !res.OK() {
		t.Errorf("write at the top of the root: %+v", res)
	}
	if res := Execute(ctx, f, Edit{Path: "pkg/new.txt", Old: "two", New: "2"}); !res.OK() || res.Output != "edited pkg/new.txt" {
		t.Errorf("edit: %+v", res)
	}
	if res := Execute(ctx, f, Read{Path: filepath.Join(tr.root, "pkg", "new.txt")}); !res.OK() || res.Output != "one\n2" {
		t.Errorf("read: %+v", res)
	}
	if res := Execute(ctx, f, Search{Pattern: "one"}); !res.OK() || !strings.Contains(res.Output, "new.txt:1:one") {
		t.Errorf("search: %+v", res)
	}
}

// confinedRun runs line through a confined FS of tr.root.
func confinedRun(t *testing.T, f FS, line string) (string, error) {
	t.Helper()
	if f.Confine.NoRun != "" {
		t.Skip(f.Confine.NoRun)
	}
	return f.Run(context.Background(), line, "", 20*time.Second)
}

// TestConfinedRunCannotWriteOutsideTheRoot is the enforcement: the kernel, not
// a look at the line, keeps the command in. Every target is a scratch folder.
func TestConfinedRunCannotWriteOutsideTheRoot(t *testing.T) {
	tr := newTree(t)
	if err := os.Symlink(tr.other, filepath.Join(tr.root, "out")); err != nil {
		t.Fatal(err)
	}
	// The folders are allowed for reading, so that /tmp's own emptiness does
	// not make the refusals look better than they are: they are there, and read-only.
	f := tr.fs(t, tr.other, tr.sibling)
	for _, line := range []string{
		"touch " + filepath.Join(tr.other, "x"),
		"echo hi > " + filepath.Join(tr.other, "data.txt"),
		"touch " + filepath.Join(tr.sibling, "x"),
		"touch out/x",              // through a link
		"sh -c 'touch ../other/x'", // a child process
		"rm " + filepath.Join(tr.other, "data.txt"),
		"mkdir " + filepath.Join(tr.base, "made"),
		"mv in.txt " + filepath.Join(tr.other, "in.txt"),         // moving out
		"ln " + filepath.Join(tr.other, "data.txt") + " in-link", // a hard link in
		"ln -s x " + filepath.Join(tr.other, "link"),
		"echo hi >> " + filepath.Join(tr.base, "root2", "secret.txt"),
		"touch /var/tmp/omabrain-confine-test-never-made",
		"chmod 000 " + filepath.Join(tr.other, "data.txt"), // a change of mode is a change too
		"touch -c " + filepath.Join(tr.other, "data.txt"),  // and of times
		"echo x > /tmp/omabrain-confine-test-never-made",   // /tmp is not the scratch folder
	} {
		out, err := confinedRun(t, f, line)
		if err != nil || strings.HasPrefix(out, "exit 0\n") {
			t.Errorf("%q: out=%q err=%v, want a non-zero exit", line, out, err)
		}
	}
	for p, want := range map[string]string{
		filepath.Join(tr.other, "data.txt"):     "other\n",
		filepath.Join(tr.sibling, "secret.txt"): "sibling\n",
		filepath.Join(tr.root, "in.txt"):        "in\n",
	} {
		if data, _ := os.ReadFile(p); string(data) != want {
			t.Errorf("%s = %q, want %q", p, data, want)
		}
	}
	for _, p := range []string{filepath.Join(tr.other, "x"), filepath.Join(tr.sibling, "x"), filepath.Join(tr.base, "made"),
		filepath.Join(tr.other, "link"), filepath.Join(tr.root, "in-link"), "/var/tmp/omabrain-confine-test-never-made", "/tmp/omabrain-confine-test-never-made"} {
		if _, err := os.Lstat(p); err == nil {
			t.Errorf("%s exists", p)
		}
	}
}

func TestConfinedRunWritesInTheRootAndTheScratchFolderAndReadsAnywhere(t *testing.T) {
	tr := newTree(t)
	f := tr.fs(t)
	out, err := confinedRun(t, f, "pwd; echo made > new.txt && mkdir -p a/b && echo deep > a/b/c && echo tmp > $TMPDIR/t && cat $TMPDIR/t && "+
		"head -c 4 /etc/passwd && echo && echo dev > /dev/null && sh -c 'echo child > from-child.txt'")
	if err != nil || out != "exit 0\n"+tr.root+"\ntmp\nroot\n" {
		t.Fatalf("out=%q err=%v", out, err)
	}
	for p, want := range map[string]string{"new.txt": "made\n", "a/b/c": "deep\n", "from-child.txt": "child\n"} {
		if data, _ := os.ReadFile(filepath.Join(tr.root, p)); string(data) != want {
			t.Errorf("%s = %q, want %q", p, data, want)
		}
	}
	if !strings.HasPrefix(f.Confine.Scratch, os.TempDir()) {
		t.Errorf("scratch = %q", f.Confine.Scratch)
	}
	// A folder named with cwd is judged too; one inside works.
	if out, err := f.Run(context.Background(), "pwd", "a/b", 5*time.Second); err != nil || out != "exit 0\n"+filepath.Join(tr.root, "a/b")+"\n" {
		t.Errorf("cwd: %q, %v", out, err)
	}
}

func TestConfinedRunIsRefusedWhenItCannotBeEnforced(t *testing.T) {
	tr := newTree(t)
	f := tr.fs(t)
	f.Confine.NoRun = "bubblewrap (bwrap) is not installed"
	res := Execute(context.Background(), f, Run{Cmd: "touch " + filepath.Join(tr.other, "x")})
	if res.OK() || !strings.Contains(res.Err, "run is refused under --root: bubblewrap (bwrap) is not installed") {
		t.Errorf("result = %+v", res)
	}
	if _, err := os.Lstat(filepath.Join(tr.other, "x")); err == nil {
		t.Error("the command ran")
	}
}

func TestUnconfinedFSKeepsFullAccess(t *testing.T) {
	tr := newTree(t)
	f := FS{Root: tr.root}
	if _, err := f.Write(filepath.Join(tr.other, "new.txt"), "x"); err != nil {
		t.Errorf("write: %v", err)
	}
	if out, err := f.Run(context.Background(), "touch "+filepath.Join(tr.other, "ran"), "", 0); err != nil || out != "exit 0\n" {
		t.Errorf("run: %q, %v", out, err)
	}
}

func TestNewConfineChecksItsArguments(t *testing.T) {
	tr := newTree(t)
	if _, err := NewConfine(filepath.Join(tr.root, "nope"), nil); err == nil {
		t.Error("a missing root")
	}
	if _, err := NewConfine(filepath.Join(tr.root, "in.txt"), nil); err == nil || !strings.Contains(err.Error(), "not a folder") {
		t.Errorf("a file as root: %v", err)
	}
	// A root given through a link is the real folder, so the sibling check
	// and the refusal message use one name.
	link := filepath.Join(tr.base, "link-root")
	if err := os.Symlink(tr.root, link); err != nil {
		t.Fatal(err)
	}
	c, err := NewConfine(link, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	if c.Root != tr.root {
		t.Errorf("root = %q, want %q", c.Root, tr.root)
	}
	if _, err := c.Inside(filepath.Join(link, "in.txt")); err != nil {
		t.Errorf("a path through the link: %v", err)
	}
	if c.Scratch != "" {
		c.Close()
		if _, err := os.Stat(c.Scratch); err == nil {
			t.Error("Close left the scratch folder")
		}
	}
}

func TestConfinedRunTimeoutEndsTheWholeCommand(t *testing.T) {
	t.Parallel()
	tr := newTree(t)
	f := tr.fs(t)
	if f.Confine.NoRun != "" {
		t.Skip(f.Confine.NoRun)
	}
	mark := filepath.Join(tr.root, "late")
	start := time.Now()
	_, err := f.Run(context.Background(), "(sleep 0.6; touch late) & sleep 30", "", 200*time.Millisecond)
	if err == nil || !strings.Contains(err.Error(), "timed out") || time.Since(start) > 2*time.Second {
		t.Fatalf("err = %v after %s", err, time.Since(start))
	}
	time.Sleep(time.Second)
	if _, err := os.Lstat(mark); err == nil {
		t.Error("a child of the command outlived its timeout")
	}
}

// TestAFolderSwappedForALinkAfterTheCheckCannotRedirectAWrite is the race:
// the path is judged, and then a command (or the worker's other process) swaps
// a folder of it for a link that points out. The hook runs between the two.
func TestAFolderSwappedForALinkAfterTheCheckCannotRedirectAWrite(t *testing.T) {
	tr := newTree(t)
	f := tr.fs(t)
	sub := filepath.Join(tr.root, "sub")
	if err := os.Mkdir(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	write(t, sub, "f.txt", "inside\n")
	write(t, tr.other, "f.txt", "inside\n")
	swap := func() {
		if err := os.RemoveAll(sub); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(tr.other, sub); err != nil {
			t.Fatal(err)
		}
	}
	f.Confine.afterCheck = swap
	if _, err := f.Write("sub/new.txt", "x"); err == nil {
		t.Error("write through the swapped link succeeded")
	}
	if _, err := os.Lstat(filepath.Join(tr.other, "new.txt")); err == nil {
		t.Error("the write landed outside the root")
	}
	// Edit reads and writes: both go through the root.
	os.Remove(sub)
	if err := os.Mkdir(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	write(t, sub, "f.txt", "inside\n")
	if _, err := f.Edit("sub/f.txt", "inside", "changed"); err == nil {
		t.Error("edit through the swapped link succeeded")
	}
	if data, _ := os.ReadFile(filepath.Join(tr.other, "f.txt")); string(data) != "inside\n" {
		t.Errorf("the file outside = %q", data)
	}
	// With no swap the same actions work, and a link that stays inside is followed.
	f.Confine.afterCheck = nil
	os.Remove(sub)
	if err := os.Mkdir(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("sub", filepath.Join(tr.root, "alias")); err != nil {
		t.Fatal(err)
	}
	if out, err := f.Write("alias/deep/new.txt", "x"); err != nil || !strings.Contains(out, "wrote 1 bytes") {
		t.Errorf("write through an inside link: %q, %v", out, err)
	}
	if data, _ := os.ReadFile(filepath.Join(sub, "deep", "new.txt")); string(data) != "x" {
		t.Errorf("the file = %q", data)
	}
}

// The brain's path is judged by where it really is, and search must look
// there: "out/../in.txt" is root/in.txt to the judgement, which folds the ..
// before it follows a link, and base/in.txt to the kernel, which follows the link first.
func TestSearchLooksWhereThePathWasJudgedToBe(t *testing.T) {
	tr := newTree(t)
	if err := os.Symlink(tr.other, filepath.Join(tr.root, "out")); err != nil {
		t.Fatal(err)
	}
	write(t, tr.base, "in.txt", "outside-only\n")
	f := tr.fs(t)
	for _, p := range []string{"out/../in.txt", tr.root + "/out/../in.txt"} {
		out, err := f.Search(context.Background(), "outside-only", p)
		if err != nil || out != "no matches" {
			t.Errorf("search in %s: %q, %v, want no matches", p, out, err)
		}
	}
	// A search inside shows paths as before: relative to the root.
	write(t, tr.root, "found.txt", "needle\n")
	if out, err := f.Search(context.Background(), "needle", "."); err != nil || out != "./found.txt:1:needle\n" {
		t.Errorf("search: %q, %v", out, err)
	}
}

func TestNewConfineRefusesRootsThatAreTheWholeMachineOrTheHome(t *testing.T) {
	tr := newTree(t)
	home := filepath.Join(tr.base, "home")
	if err := os.MkdirAll(filepath.Join(home, "work"), 0o755); err != nil {
		t.Fatal(err)
	}
	homeLink := filepath.Join(tr.base, "home-link")
	if err := os.Symlink(home, homeLink); err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", homeLink)
	keepGoConfigOut(t)
	for _, root := range []string{"/", home, homeLink, tr.base, home + "/.."} {
		if c, err := NewConfine(root, nil); err == nil || !strings.Contains(err.Error(), "--root "+root) {
			if c != nil {
				c.Close()
			}
			t.Errorf("root %s: err = %v, want a refusal", root, err)
		}
	}
	c, err := NewConfine(filepath.Join(home, "work"), nil)
	if err != nil {
		t.Fatalf("a folder inside the home: %v", err)
	}
	c.Close()
}
