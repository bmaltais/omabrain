package brain

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestParseDeclared(t *testing.T) {
	specs, err := ParseDeclared([]byte(`
[[brain]]
name = "claude"
kind = "agent-cli"
profile = "claude-native"
model = "sonnet"
effort = "low"
does = ["text", "vision"]
cost = { sonnet = 3, haiku = 1 }
timeout = "90s"

[[brain]]
name = "gx10-qwen"
kind = "openai"
url = "https://gx10.example.ts.net/local-ai/qwen/v1"
api_key_file = "~/keys/gx10"
model = "qwen"
efforts = ["low", "high"]
context = 131072
cost = 0
local = true

[[brain]]
name = "tool"
kind = "command"
command = ["mytool", "--model", "{model}"]
cost = 2.5
`))
	if err != nil {
		t.Fatal(err)
	}
	if len(specs) != 3 {
		t.Fatalf("got %d specs", len(specs))
	}
	c, o, cmd := specs[0], specs[1], specs[2]
	if c.Source != SourceDeclared || c.Timeout != 90*time.Second || !c.Vision() || c.Cost.For("haiku") != 1 || c.Cost.For("opus") != 0 {
		t.Errorf("claude spec = %+v", c)
	}
	if o.URL == "" || o.APIKeyFile != "~/keys/gx10" || !o.Local || o.Context != 131072 || o.Cost.For("qwen") != 0 {
		t.Errorf("openai spec = %+v", o)
	}
	if cmd.Cost.For("x") != 2.5 || len(cmd.Command) != 3 {
		t.Errorf("command spec = %+v", cmd)
	}
}

func TestParseDeclaredRefuses(t *testing.T) {
	tests := []struct{ name, toml, part string }{
		{"unknown key", "[[brain]]\nname = \"a\"\nkind = \"command\"\ncommand = [\"x\"]\nmodle = \"x\"\n", `unknown key "modle"`},
		{"a stored key is not a key", "[[brain]]\nname = \"a\"\nkind = \"openai\"\nurl = \"http://x/v1\"\nmodel = \"m\"\napi_key = \"sk-secret\"\n", `unknown key "api_key"`},
		{"unknown kind", "[[brain]]\nname = \"a\"\nkind = \"grpc\"\n", `kind "grpc"`},
		{"missing name", "[[brain]]\nkind = \"command\"\ncommand = [\"x\"]\n", "brain name"},
		{"key of another kind", "[[brain]]\nname = \"a\"\nkind = \"agent-cli\"\nprofile = \"claude\"\nurl = \"http://x\"\n", `"url" is not a key of a agent-cli`},
		{"repeated name", "[[brain]]\nname = \"a\"\nkind = \"command\"\ncommand = [\"x\"]\n[[brain]]\nname = \"a\"\nkind = \"command\"\ncommand = [\"y\"]\n", "declared twice"},
		{"openai without a url", "[[brain]]\nname = \"a\"\nkind = \"openai\"\nmodel = \"m\"\n", "needs a url"},
		{"url with a user", "[[brain]]\nname = \"a\"\nkind = \"openai\"\nurl = \"https://u:pw@x/v1\"\nmodel = \"m\"\n", "no user"},
		{"both key sources", "[[brain]]\nname = \"a\"\nkind = \"openai\"\nurl = \"http://x/v1\"\nmodel = \"m\"\napi_key_env = \"K\"\napi_key_file = \"f\"\n", "not both"},
		{"bad effort", "[[brain]]\nname = \"a\"\nkind = \"command\"\ncommand = [\"x\"]\neffort = \"loud\"\n", `unknown effort "loud"`},
		{"negative cost", "[[brain]]\nname = \"a\"\nkind = \"command\"\ncommand = [\"x\"]\ncost = -1\n", "negative"},
		{"command without argv", "[[brain]]\nname = \"a\"\nkind = \"command\"\n", "needs a command"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			_, err := ParseDeclared([]byte(tc.toml))
			if err == nil || !strings.Contains(err.Error(), tc.part) {
				t.Fatalf("err = %v, want it to hold %q", err, tc.part)
			}
			if strings.Contains(err.Error(), "sk-secret") {
				t.Errorf("the error echoes a secret: %v", err)
			}
		})
	}
}

func TestLoadDeclaredMissingFile(t *testing.T) {
	specs, err := LoadDeclared(filepath.Join(t.TempDir(), "brains.toml"))
	if err != nil || specs != nil {
		t.Fatalf("got %v, %v; a missing file declares nothing", specs, err)
	}
}

func TestNewAgentCLIKind(t *testing.T) {
	b, err := New(Spec{Name: "claude2", Kind: "agent-cli", Profile: "claude-native", Exe: "/nonexistent/claude", Model: "haiku"})
	if err != nil {
		t.Fatal(err)
	}
	// The exe override is used, so the call is down, not a bad answer.
	if _, err := b.Ask(context.Background(), Request{Messages: []Message{{Role: User, Text: "hi"}}}); !IsDown(err) {
		t.Errorf("err = %v, want a down error", err)
	}
	if _, err := New(Spec{Name: "x", Kind: "agent-cli", Profile: "nope"}); err == nil {
		t.Error("an unknown profile must be refused")
	}
}

func TestNewAppliesDefaults(t *testing.T) {
	dir := t.TempDir()
	script := filepath.Join(dir, "echoargs")
	if err := os.WriteFile(script, []byte("#!/bin/sh\ncat >/dev/null\necho \"$1|$2\"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	b, err := New(Spec{Name: "c", Kind: "command", Command: []string{script, "{model}", "{effort}"}, Model: "m1", Effort: "low", Cost: Cost{Default: 2}})
	if err != nil {
		t.Fatal(err)
	}
	r, err := b.Ask(context.Background(), Request{System: "sys", Messages: []Message{{Role: User, Text: "hi"}}})
	if err != nil {
		t.Fatal(err)
	}
	if r.Text != "m1|low" || r.Model != "m1" || r.Effort != "low" || r.CostUSD != 2 {
		t.Errorf("reply = %+v", r)
	}
	r, _ = b.Ask(context.Background(), Request{Messages: []Message{{Role: User, Text: "hi"}}, Model: "m2", Effort: "high"})
	if r.Text != "m2|high" {
		t.Errorf("an explicit model and effort win: %q", r.Text)
	}
}

func TestCommandFailures(t *testing.T) {
	dir := t.TempDir()
	write := func(name, body string) string {
		p := filepath.Join(dir, name)
		if err := os.WriteFile(p, []byte("#!/bin/sh\n"+body+"\n"), 0o755); err != nil {
			t.Fatal(err)
		}
		return p
	}
	tests := []struct {
		name   string
		cmd    []string
		timout time.Duration
		down   bool
	}{
		{"missing program", []string{"/nonexistent/prog"}, 0, true},
		{"exit 1", []string{write("fail", "echo oops >&2; exit 1")}, 0, true},
		{"empty answer", []string{write("empty", "true")}, 0, false},
		{"timeout", []string{write("slow", "sleep 5")}, 50 * time.Millisecond, true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			b, err := New(Spec{Name: "c", Kind: "command", Command: tc.cmd, Timeout: tc.timout})
			if err != nil {
				t.Fatal(err)
			}
			_, err = b.Ask(context.Background(), Request{Messages: []Message{{Role: User, Text: "hi"}}})
			if err == nil || IsDown(err) != tc.down {
				t.Errorf("err = %v, down = %v", err, tc.down)
			}
		})
	}
}

func TestWindowIsTheSpecsThenTheProfilesThenTheDefault(t *testing.T) {
	cases := []struct {
		name string
		spec Spec
		want int
	}{
		{"openai that reports its window", Spec{Kind: "openai", Context: 131072}, 131072},
		{"openai that reports none", Spec{Kind: "openai"}, DefaultWindow},
		{"claude, by its profile", Spec{Kind: "agent-cli", Profile: "claude-native"}, 200_000},
		{"the spec wins over the profile", Spec{Kind: "agent-cli", Profile: "claude-native", Context: 100_000}, 100_000},
		{"a profile that is not shipped", Spec{Kind: "agent-cli", Profile: "nope"}, DefaultWindow},
		{"a command brain", Spec{Kind: "command"}, DefaultWindow},
	}
	for _, c := range cases {
		if got := c.spec.Window(); got != c.want {
			t.Errorf("%s: %d, want %d", c.name, got, c.want)
		}
	}
	if DefaultWindow != 32_000 {
		t.Errorf("DefaultWindow = %d", DefaultWindow)
	}
}

func TestPromptLimitIsTheProfilesPromptBytesLessATenthInTokens(t *testing.T) {
	for _, c := range []struct {
		spec Spec
		want int
	}{
		{Spec{Kind: "agent-cli", Profile: "grok-native"}, 99000 * 9 / 10 / 4},
		{Spec{Kind: "agent-cli", Profile: "claude-native"}, 0},
		{Spec{Kind: "agent-cli", Profile: "nope"}, 0},
		{Spec{Kind: "openai"}, 0},
	} {
		if got := c.spec.PromptLimit(); got != c.want {
			t.Errorf("%s/%s: %d, want %d", c.spec.Kind, c.spec.Profile, got, c.want)
		}
	}
}

func TestEstimateTokensIsBytesOverFourRoundedUp(t *testing.T) {
	for text, want := range map[string]int{"": 0, "a": 1, "abcd": 1, "abcde": 2, strings.Repeat("x", 400): 100} {
		if got := EstimateTokens(text); got != want {
			t.Errorf("EstimateTokens(%d bytes) = %d, want %d", len(text), got, want)
		}
	}
}

func TestCallTimeout(t *testing.T) {
	tests := []struct {
		name string
		spec Spec
		want time.Duration
	}{
		{"its own wins", Spec{Kind: "openai", Local: true, Timeout: 90 * time.Second}, 90 * time.Second},
		{"a local openai brain", Spec{Kind: "openai", Local: true}, LocalTimeout},
		{"a hosted openai brain", Spec{Kind: "openai"}, DefaultTimeout},
		{"an agent CLI waits 10 minutes", Spec{Kind: "agent-cli", Local: true}, AgentTimeout},
		{"an agent CLI with its own", Spec{Kind: "agent-cli", Timeout: time.Minute}, time.Minute},
		{"a command keeps the default", Spec{Kind: "command"}, DefaultTimeout},
	}
	for _, tc := range tests {
		if got := tc.spec.CallTimeout(); got != tc.want {
			t.Errorf("%s: %v, want %v", tc.name, got, tc.want)
		}
	}
}

func TestAnAgentCLIWaitsTenMinutesUnlessItSetsTimeout(t *testing.T) {
	for _, tc := range []struct {
		timeout, want time.Duration
	}{{0, 10 * time.Minute}, {time.Minute, time.Minute}} {
		b, err := New(Spec{Name: "c", Kind: "agent-cli", Profile: "claude-native", Timeout: tc.timeout})
		if err != nil {
			t.Fatal(err)
		}
		cli, ok := As[*AgentCLI](b)
		if !ok {
			t.Fatal("not an agent CLI")
		}
		if got := cli.timeout(); got != tc.want {
			t.Errorf("timeout %v: call limit %v, want %v", tc.timeout, got, tc.want)
		}
	}
}

func TestParseDeclaredTimeoutAndMaxTokens(t *testing.T) {
	specs, err := ParseDeclared([]byte(`
[[brain]]
name = "gx10"
kind = "openai"
url = "http://gx10:8888/v1"
model = "qwen"
local = true
timeout = "20m"
max_tokens = 8000
`))
	if err != nil {
		t.Fatal(err)
	}
	if s := specs[0]; s.CallTimeout() != 20*time.Minute || s.MaxTokens != 8000 {
		t.Errorf("spec = %+v", s)
	}
	for name, text := range map[string]string{
		"max_tokens on an agent CLI": "[[brain]]\nname = \"c\"\nkind = \"agent-cli\"\nprofile = \"claude\"\nmax_tokens = 5\n",
		"a negative max_tokens":      "[[brain]]\nname = \"o\"\nkind = \"openai\"\nurl = \"http://x/v1\"\nmodel = \"m\"\nmax_tokens = -1\n",
		"a negative timeout":         "[[brain]]\nname = \"o\"\nkind = \"openai\"\nurl = \"http://x/v1\"\nmodel = \"m\"\ntimeout = \"-5s\"\n",
	} {
		if _, err := ParseDeclared([]byte(text)); err == nil {
			t.Errorf("%s: want an error", name)
		}
	}
}
