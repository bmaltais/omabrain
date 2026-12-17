package brain

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

const fakeKey = "sk-fake-test-key-123"

// chatServer is a fake chat completions server. handle gets each decoded body
// and the Authorization header, and returns the status and the body to send.
type chatServer struct {
	*httptest.Server
	mu     sync.Mutex
	bodies []map[string]any
	auths  []string
}

func newChatServer(t *testing.T, handle func(n int, body map[string]any) (int, string)) *chatServer {
	t.Helper()
	cs := &chatServer{}
	cs.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/chat/completions" || r.Method != http.MethodPost {
			http.NotFound(w, r)
			return
		}
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		cs.mu.Lock()
		cs.bodies = append(cs.bodies, body)
		cs.auths = append(cs.auths, r.Header.Get("Authorization"))
		n := len(cs.bodies)
		cs.mu.Unlock()
		status, out := handle(n, body)
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		_, _ = w.Write([]byte(out))
	}))
	t.Cleanup(cs.Close)
	return cs
}

const okBody = `{"model":"qwen-x","choices":[{"message":{"content":"hello"},"finish_reason":"stop"}],"usage":{"prompt_tokens":12,"completion_tokens":3}}`

func keyFile(t *testing.T) string {
	p := filepath.Join(t.TempDir(), "k")
	if err := os.WriteFile(p, []byte(fakeKey+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

func openaiBrain(t *testing.T, cs *chatServer, mod func(*Spec)) Brain {
	t.Helper()
	s := Spec{Name: "t", Kind: "openai", URL: cs.URL + "/v1", Model: "qwen", APIKeyFile: keyFile(t), Cost: Cost{Default: 0.5}, Timeout: 2 * time.Second}
	if mod != nil {
		mod(&s)
	}
	b, err := New(s)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func TestOpenAISuccess(t *testing.T) {
	cs := newChatServer(t, func(int, map[string]any) (int, string) { return 200, okBody })
	b := openaiBrain(t, cs, nil)
	r, err := b.Ask(context.Background(), Request{System: "be brief", Messages: []Message{{Role: User, Text: "hi"}}, Effort: "low"})
	if err != nil {
		t.Fatal(err)
	}
	if r.Text != "hello" || r.Model != "qwen-x" || r.TokensIn != 12 || r.TokensOut != 3 || r.Effort != "low" || r.CostUSD != 0.5 {
		t.Errorf("reply = %+v", r)
	}
	body := cs.bodies[0]
	msgs := body["messages"].([]any)
	if body["model"] != "qwen" || body["reasoning_effort"] != "low" || body["stream"] != false || len(msgs) != 2 {
		t.Errorf("body = %v", body)
	}
	if first := msgs[0].(map[string]any); first["role"] != "system" || first["content"] != "be brief" {
		t.Errorf("first message = %v", first)
	}
	if cs.auths[0] != "Bearer "+fakeKey {
		t.Errorf("Authorization = %q", cs.auths[0])
	}
}

func TestOpenAINoSystemNoEffort(t *testing.T) {
	cs := newChatServer(t, func(int, map[string]any) (int, string) { return 200, okBody })
	b := openaiBrain(t, cs, nil)
	r, err := b.Ask(context.Background(), Request{Messages: []Message{{Role: User, Text: "hi"}}})
	if err != nil {
		t.Fatal(err)
	}
	if _, has := cs.bodies[0]["reasoning_effort"]; has || r.Effort != "" || len(cs.bodies[0]["messages"].([]any)) != 1 {
		t.Errorf("body = %v, effort = %q", cs.bodies[0], r.Effort)
	}
}

func TestOpenAIEffortMapsToAcceptedList(t *testing.T) {
	for _, tc := range []struct {
		accepted  []string
		ask, sent string
	}{
		{[]string{"low", "high", "xhigh"}, "medium", "low"},
		{[]string{"low", "xhigh"}, "high", "low"}, // never up to xhigh
		{[]string{"low", "xhigh"}, "xhigh", "xhigh"},
		{[]string{"low", "high"}, "minimal", "low"}, // below all: the lowest
	} {
		cs := newChatServer(t, func(int, map[string]any) (int, string) { return 200, okBody })
		b := openaiBrain(t, cs, func(s *Spec) { s.Efforts = tc.accepted })
		r, err := b.Ask(context.Background(), Request{Messages: []Message{{Role: User, Text: "hi"}}, Effort: tc.ask})
		if err != nil {
			t.Fatal(err)
		}
		if cs.bodies[0]["reasoning_effort"] != tc.sent || r.Effort != tc.sent {
			t.Errorf("%v asked %s: sent %v, reported %q; want %s", tc.accepted, tc.ask, cs.bodies[0]["reasoning_effort"], r.Effort, tc.sent)
		}
	}
}

func TestOpenAINoListSendsEffortAsAsked(t *testing.T) {
	cs := newChatServer(t, func(int, map[string]any) (int, string) { return 200, okBody })
	b := openaiBrain(t, cs, nil)
	if _, err := b.Ask(context.Background(), Request{Messages: []Message{{Role: User, Text: "hi"}}, Effort: "high"}); err != nil {
		t.Fatal(err)
	}
	if cs.bodies[0]["reasoning_effort"] != "high" {
		t.Errorf("sent %v", cs.bodies[0]["reasoning_effort"])
	}
}

func TestOpenAIRetriesWithoutReasoningEffort(t *testing.T) {
	cs := newChatServer(t, func(n int, body map[string]any) (int, string) {
		if _, has := body["reasoning_effort"]; has {
			return 400, `{"error":{"message":"unknown parameter: reasoning_effort"}}`
		}
		return 200, okBody
	})
	b := openaiBrain(t, cs, nil)
	r, err := b.Ask(context.Background(), Request{Messages: []Message{{Role: User, Text: "hi"}}, Effort: "low"})
	if err != nil {
		t.Fatal(err)
	}
	if len(cs.bodies) != 2 || r.Effort != EffortDropped || r.Text != "hello" {
		t.Errorf("calls = %d, reply = %+v", len(cs.bodies), r)
	}
	// The brain remembers: the next call does not send it at all.
	if _, err := b.Ask(context.Background(), Request{Messages: []Message{{Role: User, Text: "again"}}, Effort: "low"}); err != nil {
		t.Fatal(err)
	}
	if len(cs.bodies) != 3 {
		t.Errorf("calls = %d, want 3 (no second probe)", len(cs.bodies))
	}
	if _, has := cs.bodies[2]["reasoning_effort"]; has {
		t.Error("the third call still sent reasoning_effort")
	}
}

func TestOpenAIOther400IsNotRetried(t *testing.T) {
	cs := newChatServer(t, func(int, map[string]any) (int, string) { return 400, `{"error":"messages is required"}` })
	b := openaiBrain(t, cs, nil)
	_, err := b.Ask(context.Background(), Request{Messages: []Message{{Role: User, Text: "hi"}}, Effort: "low"})
	var ae *AnswerError
	if !errors.As(err, &ae) || len(cs.bodies) != 1 {
		t.Errorf("err = %v, calls = %d", err, len(cs.bodies))
	}
}

func TestOpenAIStatusErrors(t *testing.T) {
	tests := []struct {
		status int
		down   bool
	}{{401, false}, {404, false}, {429, true}, {500, true}, {503, true}}
	for _, tc := range tests {
		cs := newChatServer(t, func(int, map[string]any) (int, string) {
			// A hostile server echoes the key it was sent.
			return tc.status, `{"error":"bad key ` + fakeKey + `"}`
		})
		b := openaiBrain(t, cs, nil)
		_, err := b.Ask(context.Background(), Request{Messages: []Message{{Role: User, Text: "hi"}}})
		if err == nil || IsDown(err) != tc.down {
			t.Errorf("status %d: err = %v, down = %v", tc.status, err, tc.down)
			continue
		}
		if strings.Contains(err.Error(), fakeKey) {
			t.Errorf("status %d: the error holds the key: %v", tc.status, err)
		}
	}
}

func TestOpenAIRefusesRedirect(t *testing.T) {
	var hits int
	other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { hits++ }))
	defer other.Close()
	cs := newChatServer(t, func(int, map[string]any) (int, string) { return 200, okBody })
	redirecting := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, other.URL+"/steal", http.StatusTemporaryRedirect)
	}))
	defer redirecting.Close()
	b := openaiBrain(t, cs, func(s *Spec) { s.URL = redirecting.URL + "/v1" })
	_, err := b.Ask(context.Background(), Request{Messages: []Message{{Role: User, Text: "hi"}}})
	var ae *AnswerError
	if !errors.As(err, &ae) || !strings.Contains(err.Error(), "redirect") {
		t.Errorf("err = %v", err)
	}
	if hits != 0 {
		t.Error("the redirect was followed")
	}
}

func TestOpenAITimeoutIsDown(t *testing.T) {
	release := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-release:
		case <-r.Context().Done():
		}
	}))
	defer srv.Close()
	defer close(release)
	b, err := New(Spec{Name: "t", Kind: "openai", URL: srv.URL + "/v1", Model: "m", Timeout: 50 * time.Millisecond})
	if err != nil {
		t.Fatal(err)
	}
	_, err = b.Ask(context.Background(), Request{Messages: []Message{{Role: User, Text: "hi"}}})
	if !IsDown(err) || !strings.Contains(err.Error(), "timed out") {
		t.Errorf("err = %v", err)
	}
}

func TestOpenAICancelReturnsContextError(t *testing.T) {
	release := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-release:
		case <-r.Context().Done():
		}
	}))
	defer srv.Close()
	defer close(release)
	b, _ := New(Spec{Name: "t", Kind: "openai", URL: srv.URL + "/v1", Model: "m"})
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := b.Ask(ctx, Request{Messages: []Message{{Role: User, Text: "hi"}}}); !errors.Is(err, context.Canceled) {
		t.Errorf("err = %v, want context.Canceled", err)
	}
}

func TestOpenAIConnectionRefusedIsDown(t *testing.T) {
	srv := httptest.NewServer(http.NotFoundHandler())
	url := srv.URL
	srv.Close()
	b, _ := New(Spec{Name: "t", Kind: "openai", URL: url + "/v1", Model: "m"})
	if _, err := b.Ask(context.Background(), Request{Messages: []Message{{Role: User, Text: "hi"}}}); !IsDown(err) {
		t.Errorf("err = %v, want down", err)
	}
}

func TestOpenAIBadAnswers(t *testing.T) {
	tests := []struct{ name, body, part string }{
		{"empty content", `{"choices":[{"message":{"content":"  "},"finish_reason":"length"}],"usage":{"completion_tokens":900}}`, "empty answer (finish \"length\", 1800 tokens out), also with thinking off"},
		{"empty content, not cut", `{"choices":[{"message":{"content":"  "},"finish_reason":"stop"}],"usage":{"completion_tokens":9}}`, "empty answer (finish \"stop\", 9 tokens out)"},
		{"null content", `{"choices":[{"message":{"content":null}}]}`, "empty answer"},
		{"no choices", `{"choices":[]}`, "not a chat completion"},
		{"not json", `<html>`, "not a chat completion"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			cs := newChatServer(t, func(int, map[string]any) (int, string) { return 200, tc.body })
			b := openaiBrain(t, cs, nil)
			_, err := b.Ask(context.Background(), Request{Messages: []Message{{Role: User, Text: "hi"}}})
			var ae *AnswerError
			if !errors.As(err, &ae) || !strings.Contains(err.Error(), tc.part) {
				t.Errorf("err = %v, want an answer error holding %q", err, tc.part)
			}
		})
	}
}

func TestOpenAIKeySources(t *testing.T) {
	t.Run("env var", func(t *testing.T) {
		t.Setenv("OMABRAIN_TEST_KEY", fakeKey)
		cs := newChatServer(t, func(int, map[string]any) (int, string) { return 200, okBody })
		b := openaiBrain(t, cs, func(s *Spec) { s.APIKeyFile, s.APIKeyEnv = "", "OMABRAIN_TEST_KEY" })
		if _, err := b.Ask(context.Background(), Request{Messages: []Message{{Role: User, Text: "hi"}}}); err != nil || cs.auths[0] != "Bearer "+fakeKey {
			t.Errorf("err = %v, auth = %q", err, cs.auths)
		}
	})
	t.Run("unset env var names the variable", func(t *testing.T) {
		cs := newChatServer(t, func(int, map[string]any) (int, string) { return 200, okBody })
		b := openaiBrain(t, cs, func(s *Spec) { s.APIKeyFile, s.APIKeyEnv = "", "OMABRAIN_TEST_UNSET" })
		_, err := b.Ask(context.Background(), Request{Messages: []Message{{Role: User, Text: "hi"}}})
		if !IsDown(err) || !strings.Contains(err.Error(), "OMABRAIN_TEST_UNSET") || len(cs.bodies) != 0 {
			t.Errorf("err = %v, calls = %d", err, len(cs.bodies))
		}
	})
	t.Run("missing file names the path", func(t *testing.T) {
		cs := newChatServer(t, func(int, map[string]any) (int, string) { return 200, okBody })
		b := openaiBrain(t, cs, func(s *Spec) { s.APIKeyFile = "/nonexistent/key" })
		if _, err := b.Ask(context.Background(), Request{Messages: []Message{{Role: User, Text: "hi"}}}); !IsDown(err) || !strings.Contains(err.Error(), "/nonexistent/key") {
			t.Errorf("err = %v", err)
		}
	})
	t.Run("a file read at call time", func(t *testing.T) {
		cs := newChatServer(t, func(int, map[string]any) (int, string) { return 200, okBody })
		p := keyFile(t)
		b := openaiBrain(t, cs, func(s *Spec) { s.APIKeyFile = p })
		_ = os.WriteFile(p, []byte("sk-rotated\n"), 0o600)
		if _, err := b.Ask(context.Background(), Request{Messages: []Message{{Role: User, Text: "hi"}}}); err != nil || cs.auths[0] != "Bearer sk-rotated" {
			t.Errorf("err = %v, auth = %q", err, cs.auths)
		}
	})
	t.Run("no key sends no header", func(t *testing.T) {
		cs := newChatServer(t, func(int, map[string]any) (int, string) { return 200, okBody })
		b := openaiBrain(t, cs, func(s *Spec) { s.APIKeyFile = "" })
		if _, err := b.Ask(context.Background(), Request{Messages: []Message{{Role: User, Text: "hi"}}}); err != nil || cs.auths[0] != "" {
			t.Errorf("err = %v, auth = %q", err, cs.auths)
		}
	})
}

func TestOpenAISendsTheMessagesAsTheyAre(t *testing.T) {
	cs := newChatServer(t, func(int, map[string]any) (int, string) { return 200, okBody })
	b := openaiBrain(t, cs, nil)
	_, err := b.Ask(context.Background(), Request{System: "sys", Session: "ignored", Messages: []Message{
		{Role: User, Text: "request"}, {Role: Assistant, Text: `{"more":true}`}, {Role: User, Text: "results"}}})
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, m := range cs.bodies[0]["messages"].([]any) {
		m := m.(map[string]any)
		got = append(got, m["role"].(string)+":"+m["content"].(string))
	}
	want := []string{"system:sys", "user:request", `assistant:{"more":true}`, "user:results"}
	if strings.Join(got, "|") != strings.Join(want, "|") {
		t.Errorf("messages = %q, want %q", got, want)
	}
	// A request with no user message to answer is refused before any call.
	if _, err := b.Ask(context.Background(), Request{Messages: []Message{{Role: User, Text: "a"}, {Role: Assistant, Text: "b"}}}); err == nil || len(cs.bodies) != 1 {
		t.Errorf("err = %v, calls = %d", err, len(cs.bodies))
	}
}

func TestOpenAIEachBrainHasItsOwnTimeout(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-time.After(300 * time.Millisecond):
			_, _ = w.Write([]byte(okBody))
		case <-r.Context().Done():
		}
	}))
	defer srv.Close()
	ask := func(timeout time.Duration) error {
		b, err := New(Spec{Name: "t", Kind: "openai", URL: srv.URL + "/v1", Model: "m", Timeout: timeout})
		if err != nil {
			t.Fatal(err)
		}
		_, err = b.Ask(context.Background(), Request{Messages: []Message{{Role: User, Text: "hi"}}})
		return err
	}
	if err := ask(100 * time.Millisecond); !IsDown(err) || !strings.Contains(err.Error(), "timed out") {
		t.Errorf("a short limit: err = %v, want down (timed out)", err)
	}
	if err := ask(5 * time.Second); err != nil {
		t.Errorf("a long limit on the same slow server: err = %v", err)
	}
}

func TestOpenAILocalBrainWaitsLongerByDefault(t *testing.T) {
	for _, tc := range []struct {
		name  string
		local bool
		want  time.Duration
	}{{"local", true, LocalTimeout}, {"remote", false, DefaultTimeout}} {
		b, err := New(Spec{Name: "t", Kind: "openai", URL: "http://127.0.0.1:1/v1", Model: "m", Local: tc.local})
		if err != nil {
			t.Fatal(err)
		}
		oa, ok := As[*OpenAI](b)
		if !ok {
			t.Fatalf("%s: not an OpenAI brain", tc.name)
		}
		if oa.timeout != tc.want {
			t.Errorf("%s: timeout = %v, want %v", tc.name, oa.timeout, tc.want)
		}
	}
}

func TestOpenAISendsAnOutputCap(t *testing.T) {
	for _, tc := range []struct {
		name string
		set  int
		want float64
	}{{"the default", 0, DefaultMaxTokens}, {"the brain's own", 4000, 4000}} {
		cs := newChatServer(t, func(int, map[string]any) (int, string) { return 200, okBody })
		b := openaiBrain(t, cs, func(s *Spec) { s.MaxTokens = tc.set })
		if _, err := b.Ask(context.Background(), Request{Messages: []Message{{Role: User, Text: "hi"}}}); err != nil {
			t.Fatal(err)
		}
		if got, _ := cs.bodies[0]["max_tokens"].(float64); got != tc.want {
			t.Errorf("%s: max_tokens = %v, want %v", tc.name, cs.bodies[0]["max_tokens"], tc.want)
		}
	}
}

func TestOpenAICapIsCutToWhatTheWindowLeaves(t *testing.T) {
	for _, tc := range []struct {
		name   string
		window int
		prompt int // bytes of the user message; 4 bytes are 1 token
		system int // bytes of the system text
		cap    int
		want   float64
	}{
		{"a roomy window keeps the cap", 32000, 40, 0, 16384, 16384},
		{"a small window cuts it", 8192, 4 * 3000, 0, 16384, 8192 - 3000},
		{"the system text counts too", 8192, 4 * 3000, 4 * 2000, 16384, 8192 - 5000},
		{"a cap under the room is kept", 8192, 4 * 3000, 0, 2000, 2000},
		{"a full window keeps the floor", 4096, 4 * 5000, 0, 16384, MinMaxTokens},
	} {
		cs := newChatServer(t, func(int, map[string]any) (int, string) { return 200, okBody })
		b := openaiBrain(t, cs, func(s *Spec) { s.Context, s.MaxTokens = tc.window, tc.cap })
		if _, err := b.Ask(context.Background(), Request{System: strings.Repeat("abcd", tc.system/4), Messages: []Message{{Role: User, Text: strings.Repeat("abcd", tc.prompt/4)}}}); err != nil {
			t.Fatal(err)
		}
		if got, _ := cs.bodies[0]["max_tokens"].(float64); got != tc.want {
			t.Errorf("%s: max_tokens = %v, want %v", tc.name, cs.bodies[0]["max_tokens"], tc.want)
		}
	}
}

func TestOpenAIAnAnswerCutByTheCapIsMarkedTruncated(t *testing.T) {
	body := `{"model":"q","choices":[{"message":{"content":"{\"say\":\"cut"},"finish_reason":"length"}],"usage":{"prompt_tokens":5,"completion_tokens":16384}}`
	cs := newChatServer(t, func(n int, _ map[string]any) (int, string) {
		if n == 1 {
			return 200, body
		}
		return 200, okBody
	})
	b := openaiBrain(t, cs, nil)
	r, err := b.Ask(context.Background(), Request{Messages: []Message{{Role: User, Text: "hi"}}})
	if err != nil || !r.Truncated || r.Text == "" {
		t.Fatalf("reply = %+v, err = %v", r, err)
	}
	if r, err = b.Ask(context.Background(), Request{Messages: []Message{{Role: User, Text: "hi"}}}); err != nil || r.Truncated {
		t.Errorf("a whole answer: %+v, err = %v", r, err)
	}
}
