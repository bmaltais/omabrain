package brain

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

// Tests of the login copy and its lock (private.go): a fake grok that writes
// its login file in the private home the way a refresh does.

// refreshingGrok is a fake grok that runs `body` after it has the home folder
// at hand ($GROK_HOME), then answers with a tool-free stream unless body ends it.
func refreshingGrok(t *testing.T, body string) string {
	t.Helper()
	exe := filepath.Join(t.TempDir(), "fakegrok")
	script := "#!/bin/sh\ncase \"$1\" in --version) echo v; exit 0;; esac\n" + body + "\ncat " + streamPath("grok-answer.jsonl") + "\n"
	if err := os.WriteFile(exe, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	return exe
}

// personsGrokHome makes the person's grok folder with a login of mode 0640.
func personsGrokHome(t *testing.T) (home, auth string) {
	t.Helper()
	home = t.TempDir()
	auth = filepath.Join(home, "auth.json")
	if err := os.WriteFile(auth, []byte(`{"old":1}`), 0o640); err != nil {
		t.Fatal(err)
	}
	t.Setenv("GROK_HOME", home)
	return home, auth
}

func readFile(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func TestARefreshOfAGrokThatWasKilledIsCopiedBackWhenItIsWhole(t *testing.T) {
	tool := `echo '{"type":"tool_call","subtype":"started","call_id":"x","tool_call":{"shellToolCall":{}}}'`
	cases := []struct {
		name, body string
		want       string
		wantErr    func(error) bool
	}{
		{"timed out after a whole refresh", `echo '{"refreshed":true}' > "$GROK_HOME/auth.json"; sleep 30`, `{"refreshed":true}` + "\n", IsDown},
		{"stopped for tool use after a whole refresh", `echo '{"refreshed":true}' > "$GROK_HOME/auth.json"; ` + tool + `; sleep 30`, `{"refreshed":true}` + "\n",
			func(err error) bool { return errors.Is(err, ErrToolUse) }},
		{"killed in the middle of the write: part of a file is not copied", `printf '{"refre' > "$GROK_HOME/auth.json"; sleep 30`, `{"old":1}`, IsDown},
		{"a file that is not an object is not copied", `echo 'null' > "$GROK_HOME/auth.json"; sleep 30`, `{"old":1}`, IsDown},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, auth := personsGrokHome(t)
			b := newGrok(t, refreshingGrok(t, tc.body))
			b.Timeout = 500 * time.Millisecond // each case ends by this timeout; a slow machine needs it to start the fake first
			if _, err := b.Ask(context.Background(), Single("", "hi")); err == nil || !tc.wantErr(err) {
				t.Errorf("err = %v", err)
			}
			if got := readFile(t, auth); got != tc.want {
				t.Errorf("login = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestALoginThatIsALinkIsWrittenThroughAndKeepsItsTargetsMode(t *testing.T) {
	home := t.TempDir()
	dotfiles := t.TempDir()
	target := filepath.Join(dotfiles, "grok-auth.json")
	if err := os.WriteFile(target, []byte(`{"old":1}`), 0o640); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(home, "auth.json")
	if err := os.Symlink(target, link); err != nil {
		t.Fatal(err)
	}
	t.Setenv("GROK_HOME", home)
	b := newGrok(t, refreshingGrok(t, `echo '{"refreshed":true}' > "$GROK_HOME/auth.json"`))
	if _, err := b.Ask(context.Background(), Single("", "hi")); err != nil {
		t.Fatal(err)
	}
	if fi, err := os.Lstat(link); err != nil || fi.Mode()&os.ModeSymlink == 0 {
		t.Errorf("the link was replaced: %v, %v", fi, err)
	}
	if got := readFile(t, target); got != `{"refreshed":true}`+"\n" {
		t.Errorf("target = %q, want the refreshed login", got)
	}
	if fi, _ := os.Stat(target); fi.Mode().Perm() != 0o640 {
		t.Errorf("target mode = %v, want 0640 kept", fi.Mode().Perm())
	}
	if entries, _ := os.ReadDir(dotfiles); len(entries) != 1 {
		t.Errorf("the target's folder holds %d entries, want only the login (no temporary file)", len(entries))
	}
}

func TestGrokCallsRunOneAtATime(t *testing.T) {
	personsGrokHome(t)
	rec := filepath.Join(t.TempDir(), "rec")
	// Each call records its start and its end; with the lock held across the call,
	// the log reads start, end, start, end, ...
	exe := refreshingGrok(t, `echo start >> `+rec+`; sleep 0.05; echo end >> `+rec)
	var wg sync.WaitGroup
	for range 3 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, err := newGrok(t, exe).Ask(context.Background(), Single("", "hi")); err != nil {
				t.Error(err)
			}
		}()
	}
	wg.Wait()
	lines := strings.Fields(readFile(t, rec))
	if len(lines) != 6 {
		t.Fatalf("log = %v, want 3 calls", lines)
	}
	for i, l := range lines {
		if want := []string{"start", "end"}[i%2]; l != want {
			t.Fatalf("log = %v: calls overlapped (a refresh would be made twice from one refresh token)", lines)
		}
	}
}

func TestAWaitForTheLoginLockEndsWithTheCallsTimeOrItsContext(t *testing.T) {
	personsGrokHome(t)
	hold, err := (Profile{Exe: "grok", Login: []LoginFile{{}}}).lockLogin(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	defer hold()
	b := newGrok(t, refreshingGrok(t, ""))
	b.Timeout = 60 * time.Millisecond
	start := time.Now()
	if _, err := b.Ask(context.Background(), Single("", "hi")); !IsDown(err) || time.Since(start) > 2*time.Second {
		t.Errorf("err = %v after %s, want down after about the call's time", err, time.Since(start))
	}
	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()
	b.Timeout = time.Minute
	if _, err := b.Ask(ctx, Single("", "hi")); !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("err = %v, want the context's error", err)
	}
}

// A home that outlives its calls must not keep a login whose source is gone
// (the person signed out), and the copy is replaced whole.
func TestAStaleLoginCopyIsRemovedWhenItsSourceIsGone(t *testing.T) {
	home := t.TempDir()
	prof := Profile{Private: map[string]string{"HOME": "home"},
		Login: []LoginFile{{From: []string{"$SRC"}, File: "auth.json", Into: "home"}}}
	src := t.TempDir()
	if err := os.WriteFile(filepath.Join(src, "auth.json"), []byte(`{"a":1}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := prof.preparePrivate(home, []string{"SRC=" + src}); err != nil {
		t.Fatal(err)
	}
	dst := filepath.Join(home, "home", "auth.json")
	if b, err := os.ReadFile(dst); err != nil || string(b) != `{"a":1}` {
		t.Fatalf("copy = %q, %v", b, err)
	}
	if _, err := os.Stat(dst + ".tmp"); err == nil {
		t.Error("a temp file was left behind")
	}
	if _, err := prof.preparePrivate(home, []string{"SRC=" + t.TempDir()}); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(dst); err == nil {
		t.Error("the copy of a login whose source is gone stayed")
	}
}
