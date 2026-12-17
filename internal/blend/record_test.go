package blend

import (
	"context"
	"os"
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
	rec := r.set.BeginRecord(transcript.Header{Request: request, Dir: root, System: act.System}, func(s string) { t.Error(s) })
	loop := &act.Loop{Chooser: ch, Tools: act.FS{Root: root}, Dir: root, OnCall: rec.OnCall}
	turn, err := loop.Run(context.Background(), request)
	path, git := rec.End(turn, err)
	if err != nil {
		t.Fatal(err)
	}
	if git != "" {
		t.Errorf("the folder is not in a repository, git line = %q", git)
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
	rec := s.BeginRecord(transcript.Header{Dir: t.TempDir()}, nil)
	rec.OnCall(act.Call{})
	if path, _ := rec.End(act.Turn{}, nil); path != "" {
		t.Errorf("path = %q", path)
	}
}
