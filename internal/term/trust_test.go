package term

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// gitDir is a repository with one commit, in an environment of its own: no
// global config, no signing, and none of the variables that would point git at
// the repository the tests run in.
func gitDir(t *testing.T) string {
	t.Helper()
	t.Setenv("HOME", t.TempDir())
	t.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	for _, k := range []string{"GIT_AUTHOR", "GIT_COMMITTER"} {
		t.Setenv(k+"_NAME", "T")
		t.Setenv(k+"_EMAIL", "t@example.com")
	}
	for _, k := range []string{"GIT_DIR", "GIT_INDEX_FILE", "GIT_WORK_TREE", "GIT_OBJECT_DIRECTORY", "GIT_COMMON_DIR", "GIT_PREFIX"} {
		t.Setenv(k, "") // restored at the end of the test, then unset for it
		os.Unsetenv(k)
	}
	dir := t.TempDir()
	writeFile(t, filepath.Join(dir, "notes.txt"), "teh\n")
	for _, args := range [][]string{{"init", "-q", "-b", "main"}, {"add", "-A"}, {"-c", "commit.gpgsign=false", "commit", "-q", "-m", "first"}} {
		cmd := exec.Command("git", args...)
		cmd.Dir = dir
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	return dir
}

func TestTheGitLineComesUnderTheFinalSayAndTranscriptNamesTheFile(t *testing.T) {
	dir := gitDir(t)
	b := &fakeBrain{replies: []string{
		`{"say":"Fixing it.","actions":[{"kind":"write","path":"notes.txt","text":"the\n"},{"kind":"run","cmd":"git add -A && git -c commit.gpgsign=false commit -q -m 'Fix the typo'"}],"more":true}`,
		`{"say":"Fixed and committed."}`,
	}}
	r := newRigCfg(t, map[string]*fakeBrain{"claude": b}, func(c *Config) { c.Dir = dir })

	r.run(r.enter("/transcript"))
	if !strings.Contains(r.text(), "no transcript yet") {
		t.Errorf("before any request: %q", r.printed)
	}
	r.printed = nil
	r.run(r.enter("fix the typo in notes.txt"))
	n := len(r.printed)
	if n < 2 || r.printed[n-2] != "▎\n▎ ● Fixed and committed." || !strings.HasSuffix(r.printed[n-1], "\n╰ git: 1 new commit (Fix the typo), nothing uncommitted") {
		t.Errorf("the git line must come right under the final say: %q", r.printed)
	}

	r.printed = nil
	r.run(r.enter("/transcript"))
	path := strings.TrimPrefix(r.printed[len(r.printed)-1], "│ ") // after the line's own echo
	if !strings.HasPrefix(path, filepath.Join(r.state, "transcripts")+string(filepath.Separator)) {
		t.Fatalf("/transcript printed %q", path)
	}
	data, err := os.ReadFile(path)
	if err != nil || strings.Count(string(data), `"type":"call"`) != 2 {
		t.Errorf("the transcript holds %d calls, err %v:\n%s", strings.Count(string(data), `"type":"call"`), err, data)
	}
}

func TestNoGitLineWhenTheFolderIsNotARepository(t *testing.T) {
	t.Setenv("GIT_CEILING_DIRECTORIES", filepath.Dir(t.TempDir()))
	b := &fakeBrain{replies: []string{`{"say":"hello"}`}}
	r := newRig(t, b)
	r.run(r.enter("say hello"))
	if strings.Contains(r.text(), "git:") {
		t.Errorf("printed %q", r.printed)
	}
}
