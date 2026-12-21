package brain

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// TestMain gives the tests state, cache and runtime folders of their own, so
// that no test writes the login lock or a call folder into the real ones.
func TestMain(m *testing.M) {
	if rec := os.Getenv(fakeNativeEnv); rec != "" {
		runFakeNative(rec) // the test binary is the fake native CLI (native_fake_test.go)
	}
	root, err := os.MkdirTemp("", "omabrain-brain-test-")
	if err != nil {
		panic(err)
	}
	for _, name := range []string{"XDG_STATE_HOME", "XDG_CACHE_HOME", "XDG_RUNTIME_DIR"} {
		dir := filepath.Join(root, name)
		if err := os.Mkdir(dir, 0o700); err != nil {
			panic(err)
		}
		os.Setenv(name, dir)
	}
	code := m.Run()
	os.RemoveAll(root)
	os.Exit(code)
}

// streamPath is the absolute path of a recorded stream.
func streamPath(name string) string {
	p, _ := filepath.Abs(filepath.Join("..", "..", "testdata", "streams", name))
	return p
}

func fixture(t *testing.T, name string) []byte {
	t.Helper()
	data, err := os.ReadFile(streamPath(name))
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func TestParseClaudeNative(t *testing.T) {
	reply, err := parseClaudeNative(fixture(t, "claude-answer.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	if want := `{"say":"hello","actions":[],"more":false}`; reply.Text != want {
		t.Errorf("text = %q, want %q", reply.Text, want)
	}
	if reply.Model != "claude-haiku-5-5" {
		t.Errorf("model = %q", reply.Model)
	}
	if reply.TokensIn != 2+628 || reply.TokensOut != 20 || reply.CacheWrite != 628 || reply.CacheRead != 0 {
		t.Errorf("tokens = %d in (%d read, %d written), %d out", reply.TokensIn, reply.CacheRead, reply.CacheWrite, reply.TokensOut)
	}
	if reply.CostUSD != 0.0001358 {
		t.Errorf("cost = %v", reply.CostUSD)
	}
	if reply.Window != 1_000_000 {
		t.Errorf("window = %d, want the result's modelUsage contextWindow", reply.Window)
	}
}

func TestParseClaudeNativeWindowComesFromTheModelThatAnswered(t *testing.T) {
	mk := func(usage string) []byte {
		return []byte(`{"type":"system","model":"m-a","tools":[]}` + "\n" +
			`{"type":"result","result":"x","usage":{},"modelUsage":` + usage + `}` + "\n")
	}
	for _, c := range []struct {
		name, usage string
		want        int
	}{
		{"none reported", `{}`, 0},
		{"one model", `{"m-a":{"contextWindow":200000}}`, 200_000},
		{"the one that answered of two", `{"m-b":{"contextWindow":1000000},"m-a":{"contextWindow":200000}}`, 200_000},
		{"two, none named", `{"m-b":{"contextWindow":1000000},"m-c":{"contextWindow":200000}}`, 0},
		{"not a number", `{"m-a":{"contextWindow":"big"}}`, 0},
	} {
		reply, err := parseClaudeNative(mk(c.usage))
		if err != nil || reply.Window != c.want {
			t.Errorf("%s: window = %d, err = %v, want %d", c.name, reply.Window, err, c.want)
		}
	}
}

func TestParseClaudeNativeFailures(t *testing.T) {
	tests := []struct {
		name string
		out  string
		is   error
		part string
	}{
		{"no result", `{"type":"system","subtype":"init","tools":[]}` + "\n", ErrNoResult, ""},
		{"empty output", "", ErrNoResult, ""},
		{"CLI error result", string(fixture(t, "claude-error.jsonl")), nil, "Invalid API key"},
		{"junk lines are skipped", "not json\n" + `{"type":"result","is_error":true,"result":"x"}` + "\n", nil, "failure: x"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			_, err := parseClaudeNative([]byte(tc.out))
			if err == nil {
				t.Fatal("want an error")
			}
			if tc.is != nil && !errors.Is(err, tc.is) {
				t.Errorf("err = %v, want %v", err, tc.is)
			}
			if !strings.Contains(err.Error(), tc.part) {
				t.Errorf("err = %q, want it to hold %q", err, tc.part)
			}
		})
	}
}

func TestAProfileNamesItsDialect(t *testing.T) {
	load := func(lines ...string) error {
		_, err := ParseProfile([]byte("exe = \"copilot\"\nargv = [\"{exe}\"]\nchecks = [\"q\"]\n" + strings.Join(lines, "\n")))
		return err
	}
	if err := load(`dialect = "acp"`, "live = true"); err != nil {
		t.Fatalf("copilot over acp must load: %v", err)
	}
	_, err := ParseProfile([]byte("exe = \"x\"\nargv = [\"{exe}\"]\nchecks = [\"q\"]\ndialect = \"acp\"\nlive = true\n"))
	if err == nil || !strings.Contains(err.Error(), "no reader") {
		t.Errorf("an acp CLI that is not grok, agy or copilot: err = %v", err)
	}
	for name, tc := range map[string]struct {
		lines []string
		want  string
	}{
		"an unknown dialect":             {[]string{`dialect = "nope"`}, `unknown dialect "nope"`},
		"the old parser key":             {[]string{`dialect = "acp"`, `parser = "copilot-acp"`}, "parser"},
		"the old stdin of a dialect":     {[]string{`stdin = "acp"`}, `unknown stdin "acp"`},
		"a dialect and a stdin":          {[]string{`dialect = "claude"`, `stdin = "text"`}, "stdin"},
		"a tools-off CLI with no reader": {[]string{`dialect = "claude"`}, "no reader"},
		"an unknown field":               {[]string{`dialect = "acp"`, "bogus = 1"}, "bogus"},
	} {
		if err := load(tc.lines...); err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: err = %v, want it to hold %q", name, err, tc.want)
		}
	}
}

func TestMapEffort(t *testing.T) {
	all := []string{"low", "medium", "high", "xhigh", "max"}
	tests := []struct {
		name     string
		accepted []string
		want     string
		got      string
	}{
		{"no request", all, "", ""},
		{"below all accepted: the lowest", all, "none", "low"},
		{"minimal: the lowest", all, "minimal", "low"},
		{"exact", all, "high", "high"},
		{"top", all, "max", "max"},
		{"between: down, never up", []string{"low", "xhigh"}, "high", "low"},
		{"medium between low and xhigh", []string{"low", "xhigh"}, "medium", "low"},
		{"above all accepted: the highest", []string{"low", "medium"}, "max", "medium"},
		{"unordered list", []string{"xhigh", "low", "high"}, "xhigh", "xhigh"},
		{"unordered list, between", []string{"xhigh", "low"}, "high", "low"},
		{"no efforts listed", nil, "high", ""},
	}
	for _, tc := range tests {
		got, err := MapEffort(tc.accepted, tc.want)
		if err != nil || got != tc.got {
			t.Errorf("%s: MapEffort(%v, %q) = %q, %v; want %q", tc.name, tc.accepted, tc.want, got, err, tc.got)
		}
	}
	if _, err := MapEffort(all, "ludicrous"); err == nil {
		t.Error("an unknown effort must fail")
	}
}

func TestClaudeNativeProfileCommand(t *testing.T) {
	p, err := LoadProfile("claude-native")
	if err != nil {
		t.Fatal(err)
	}
	argv, err := p.Command("/bin/claude", "SYS", "haiku", "minimal")
	if err != nil {
		t.Fatal(err)
	}
	got := strings.Join(argv, "\x00")
	for _, want := range []string{
		"/bin/claude\x00-p\x00--append-system-prompt\x00SYS",
		"--permission-prompt-tool\x00stdio",
		"--setting-sources\x00",
		"--input-format\x00stream-json",
		"--model\x00haiku",
		"--effort\x00low",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("argv lacks %q: %q", want, argv)
		}
	}
	bare, _ := p.Command("claude", "S", "", "")
	if joined := strings.Join(bare, " "); strings.Contains(joined, "--model") || strings.Contains(joined, "--effort") {
		t.Errorf("no model or effort given, yet argv has them: %v", bare)
	}
}

// fakeCLI writes a script that plays a recorded stream and records what it was
// given. It returns the script's path and the folder of the records.
func fakeCLI(t *testing.T, body string) (exe, rec string) {
	t.Helper()
	dir := t.TempDir()
	rec = filepath.Join(dir, "rec")
	if err := os.Mkdir(rec, 0o755); err != nil {
		t.Fatal(err)
	}
	exe = filepath.Join(dir, "fakeclaude")
	script := "#!/bin/sh\npwd > " + rec + "/cwd\nprintf '%s\\n' \"$@\" > " + rec + "/argv\ncat > " + rec + "/stdin\n" + body
	if err := os.WriteFile(exe, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	return exe, rec
}

func newFake(t *testing.T, exe string) *AgentCLI {
	t.Helper()
	b := newStreamCLI(t, "claude")
	b.Exe = exe
	b.Timeout = 5 * time.Second
	return b
}

func TestAgentCLIAskRunsInAnEmptyFolderAndReadsTheAnswer(t *testing.T) {
	exe, rec := fakeCLI(t, "cat "+streamPath("claude-answer.jsonl")+"\n")
	reply, err := newFake(t, exe).Ask(context.Background(), Request{System: "SYS", Messages: []Message{{Role: User, Text: "PROMPT"}}, Model: "haiku", Effort: "low"})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(reply.Text, `"say":"hello"`) {
		t.Errorf("text = %q", reply.Text)
	}
	cwd, _ := os.ReadFile(filepath.Join(rec, "cwd"))
	if got := strings.TrimSpace(string(cwd)); !strings.Contains(got, "/brain-") {
		t.Errorf("ran in %q, want a temp folder of its own", got)
	}
	if _, err := os.Stat(strings.TrimSpace(string(cwd))); !os.IsNotExist(err) {
		t.Errorf("the temp folder was not removed: %v", err)
	}
	stdin, _ := os.ReadFile(filepath.Join(rec, "stdin"))
	if !strings.Contains(string(stdin), `"text":"PROMPT"`) || !strings.HasSuffix(string(stdin), "\n") {
		t.Errorf("stdin = %q", stdin)
	}
	argv, _ := os.ReadFile(filepath.Join(rec, "argv"))
	if !strings.Contains(string(argv), "--tools\n\n--no-session-persistence") {
		t.Errorf("the tool lock is missing from argv: %q", argv)
	}
}

func TestAgentCLIFailureKinds(t *testing.T) {
	t.Run("missing exe is down", func(t *testing.T) {
		_, err := newFake(t, filepath.Join(t.TempDir(), "nope")).Ask(context.Background(), Single("", "x"))
		if !IsDown(err) {
			t.Errorf("err = %v, want down", err)
		}
	})
	t.Run("crash with no output is down", func(t *testing.T) {
		exe, _ := fakeCLI(t, "echo boom >&2\nexit 3\n")
		_, err := newFake(t, exe).Ask(context.Background(), Single("", "x"))
		if !IsDown(err) || !strings.Contains(err.Error(), "boom") {
			t.Errorf("err = %v, want down with stderr", err)
		}
	})
	t.Run("timeout is down", func(t *testing.T) {
		exe, _ := fakeCLI(t, "sleep 30\n")
		b := newFake(t, exe)
		b.Timeout = 200 * time.Millisecond
		start := time.Now()
		_, err := b.Ask(context.Background(), Single("", "x"))
		if !IsDown(err) || !strings.Contains(err.Error(), "timed out") {
			t.Errorf("err = %v, want down by timeout", err)
		}
		if time.Since(start) > 5*time.Second {
			t.Error("the child was not killed")
		}
	})
	t.Run("a CLI error result is a bad answer, not down", func(t *testing.T) {
		exe, _ := fakeCLI(t, "cat "+streamPath("claude-error.jsonl")+"\nexit 1\n")
		_, err := newFake(t, exe).Ask(context.Background(), Single("", "x"))
		var ae *AnswerError
		if IsDown(err) || !errors.As(err, &ae) {
			t.Errorf("err = %v, want a bad answer", err)
		}
	})
	t.Run("a tool event is a bad answer that names the lock", func(t *testing.T) {
		exe, _ := fakeCLI(t, "cat "+streamPath("claude-tool-use.jsonl")+"\n")
		_, err := newFake(t, exe).Ask(context.Background(), Single("", "x"))
		if !errors.Is(err, ErrToolUse) || IsDown(err) {
			t.Errorf("err = %v, want ErrToolUse", err)
		}
	})
	t.Run("cancel returns the context error", func(t *testing.T) {
		exe, _ := fakeCLI(t, "sleep 30\n")
		ctx, cancel := context.WithCancel(context.Background())
		go func() { time.Sleep(100 * time.Millisecond); cancel() }()
		_, err := newFake(t, exe).Ask(ctx, Single("", "x"))
		if !errors.Is(err, context.Canceled) {
			t.Errorf("err = %v", err)
		}
	})
}

func TestParseClaudeNativeReportsARefusalStopReason(t *testing.T) {
	for stop, want := range map[string]bool{"refusal": true, "end_turn": false, "": false} {
		out := `{"type":"result","subtype":"success","is_error":false,"result":"","stop_reason":"` + stop + `"}` + "\n"
		reply, err := parseClaudeNative([]byte(out))
		if err != nil || reply.Refused != want {
			t.Errorf("stop_reason %q: refused=%v err=%v", stop, reply.Refused, err)
		}
	}
}

// A call that names no model must not run the CLI's own default model (Opus
// for claude): the profile's default_model goes on the command line.
func TestAgentCLIAskWithNoModelRunsTheProfilesDefault(t *testing.T) {
	exe, rec := fakeCLI(t, "cat "+streamPath("claude-answer.jsonl")+"\n")
	b := newFake(t, exe)
	if b.Profile.DefaultModel != "sonnet" {
		t.Fatalf("the claude profile's default_model = %q, want sonnet", b.Profile.DefaultModel)
	}
	for _, tc := range []struct{ chosen, want string }{{"", "sonnet"}, {"opus", "opus"}} {
		if _, err := b.Ask(context.Background(), Request{Messages: []Message{{Role: User, Text: "x"}}, Model: tc.chosen}); err != nil {
			t.Fatal(err)
		}
		if got := strings.Join(recorded(t, rec, "argv"), " "); !strings.Contains(got, "--model "+tc.want) {
			t.Errorf("model %q: argv = %q, want --model %s", tc.chosen, got, tc.want)
		}
	}
}
