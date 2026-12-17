package blend

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/bmaltais/omabrain/internal/act"
	"github.com/bmaltais/omabrain/internal/discover"
	"github.com/bmaltais/omabrain/internal/transcript"
)

func TestARecordKeepsTheTranscriptWithoutTheSecretsOfTheEnvironment(t *testing.T) {
	t.Setenv("OMABRAIN_TEST_TOKEN", "tok-abcdef123456")
	r := newRig(t, spec("a"))
	r.brains["a"].replies = []string{`{"say":"I saw tok-abcdef123456"}`}
	request := "explain tok-abcdef123456"
	ch, err := r.set.NewTurn(context.Background(), request, TurnOpts{})
	if err != nil {
		t.Fatal(err)
	}
	root := t.TempDir()
	rec := r.set.BeginRecord(context.Background(), transcript.Header{Request: request, Dir: root, System: act.System}, func(s string) { t.Error(s) })
	loop := &act.Loop{Chooser: ch, Tools: act.FS{Root: root}, Dir: root, OnCall: rec.OnCall}
	turn, err := loop.Run(context.Background(), request)
	path, git := rec.End(context.Background(), turn, err)
	if err != nil {
		t.Fatal(err)
	}
	if git != nil {
		t.Errorf("the folder is not in a repository, git line = %q", git.Line())
	}
	if !strings.HasPrefix(path, filepath.Join(r.state, transcript.Dir)+string(filepath.Separator)) {
		t.Fatalf("path = %q, want a file under %s/%s", path, r.state, transcript.Dir)
	}
	data, rerr := os.ReadFile(path)
	if rerr != nil {
		t.Fatal(rerr)
	}
	if strings.Contains(string(data), "tok-abcdef123456") || strings.Count(string(data), `"type":"call"`) != 1 {
		t.Errorf("the transcript holds the secret, or not one call:\n%s", data)
	}
}

func TestARecordWithNoStateFolderKeepsNothing(t *testing.T) {
	s := Start(Options{Discover: func() discover.Found { return discover.Found{} }})
	rec := s.BeginRecord(context.Background(), transcript.Header{Dir: t.TempDir()}, nil)
	rec.OnCall(act.Call{})
	if path, _ := rec.End(context.Background(), act.Turn{}, nil); path != "" {
		t.Errorf("path = %q", path)
	}
}

// A home-folder repository holds omabrain's own state folder: what a turn
// writes there (the transcript, the outcome log) is not what it left.
func TestTheGitLineLeavesOutTheStateFolder(t *testing.T) {
	r := newRig(t, spec("a"))
	root := t.TempDir()
	r.state = filepath.Join(root, ".local", "state", "omabrain")
	r.start()
	var env []string
	for _, kv := range os.Environ() {
		if !strings.HasPrefix(kv, "GIT_") { // a hook's repository variables would point git elsewhere
			env = append(env, kv)
		}
	}
	env = append(env, "HOME="+t.TempDir(), "GIT_CONFIG_GLOBAL="+os.DevNull, "GIT_CONFIG_NOSYSTEM=1",
		"GIT_AUTHOR_NAME=T", "GIT_AUTHOR_EMAIL=t@example.com", "GIT_COMMITTER_NAME=T", "GIT_COMMITTER_EMAIL=t@example.com")
	for _, args := range [][]string{{"init", "-q", "-b", "main"}, {"commit", "-q", "--allow-empty", "-m", "first"}} {
		cmd := exec.Command("git", args...)
		cmd.Dir, cmd.Env = root, env
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	ch, err := r.set.NewTurn(context.Background(), "explain it", TurnOpts{})
	if err != nil {
		t.Fatal(err)
	}
	rec := r.set.BeginRecord(context.Background(), transcript.Header{Request: "explain it", Dir: root, System: act.System}, func(s string) { t.Error(s) })
	loop := &act.Loop{Chooser: ch, Tools: act.FS{Root: root}, Dir: root, OnCall: rec.OnCall}
	turn, err := loop.Run(context.Background(), "explain it")
	path, git := rec.End(context.Background(), turn, err)
	if err != nil || path == "" {
		t.Fatalf("path = %q, err = %v", path, err)
	}
	if git != nil {
		t.Errorf("only the state folder changed, git line = %q", git.Line())
	}
}
