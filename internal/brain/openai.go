package brain

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
	"sync/atomic"
	"time"
	"unicode"
)

// OpenAI is a brain that calls an OpenAI-compatible chat completions server.
// It sends one non-streaming request per call. It reads the bearer key when it
// calls and keeps it nowhere; no error, log or Reply holds it.
type OpenAI struct {
	name     string
	url      string // the full chat completions address
	efforts  []string
	cost     Cost
	timeout  time.Duration
	maxToks  int
	window   int // the context window in tokens: prompt and answer together
	keyEnv   string
	keyFile  string
	client   *http.Client
	noEffort atomic.Bool // the server has refused reasoning_effort
}

const maxReply = 8 << 20 // bytes of answer read

// DefaultMaxTokens caps the tokens of one answer when a brain sets none. A
// thinking model with no cap can generate without end, and a server goes on
// after the client has hung up (docs/brains.md).
const DefaultMaxTokens = 16384

// MinMaxTokens is the least cap a call sends, however full the window is: an
// answer shorter than this is no answer. A server that still refuses the call
// for length says so, and the brain fails the usual way.
const MinMaxTokens = 1024

func buildOpenAI(s Spec) (Brain, error) {
	return &OpenAI{
		name:    s.Name,
		url:     strings.TrimRight(s.URL, "/") + "/chat/completions",
		efforts: s.Efforts, cost: s.Cost, timeout: s.CallTimeout(), maxToks: cmp.Or(s.MaxTokens, DefaultMaxTokens), window: s.Window(),
		keyEnv: s.APIKeyEnv, keyFile: s.APIKeyFile,
		client: &http.Client{
			// A redirect could send the key to another host; refuse it.
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		},
	}, nil
}

type chatReply struct {
	Model   string `json:"model"`
	Choices []struct {
		Message struct {
			Content string `json:"content"`
		} `json:"message"`
		FinishReason string `json:"finish_reason"`
	} `json:"choices"`
	Usage struct {
		PromptTokens     int `json:"prompt_tokens"`
		CompletionTokens int `json:"completion_tokens"`
	} `json:"usage"`
}

// Ask sends one chat completion. The effort goes as reasoning_effort; a server
// that refuses it in a 400 is asked again without it, once, and not asked with
// it again; the Reply then names the effort "-". A transport failure is a
// *DownError, a bad answer an *AnswerError.
func (b *OpenAI) Ask(ctx context.Context, req Request) (Reply, error) {
	if err := req.validate(b.name); err != nil {
		return Reply{}, err
	}
	effort, err := ResolveEffort(b.efforts, req.Effort)
	if err != nil {
		return Reply{}, &AnswerError{Brain: b.name, Reason: err.Error()}
	}
	key, err := b.key()
	if err != nil {
		return Reply{}, &DownError{b.name, err.Error()}
	}
	timeout := b.timeout
	callCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	sent := effort
	if b.noEffort.Load() {
		sent = ""
	}
	status, body, err := b.post(callCtx, key, req, sent)
	if err == nil && sent != "" && status == http.StatusBadRequest && bytes.Contains(bytes.ToLower(body), []byte("reasoning_effort")) {
		b.noEffort.Store(true)
		sent = ""
		status, body, err = b.post(callCtx, key, req, "")
	}
	if err != nil {
		if ctx.Err() != nil {
			return Reply{}, ctx.Err()
		}
		if errors.Is(callCtx.Err(), context.DeadlineExceeded) {
			return Reply{}, &DownError{b.name, fmt.Sprintf("timed out after %s", timeout)}
		}
		return Reply{}, &DownError{b.name, scrub(err.Error(), key)}
	}
	switch {
	case status >= 300 && status < 400:
		return Reply{}, &AnswerError{Brain: b.name, Reason: fmt.Sprintf("HTTP %d: refusing to follow a redirect", status)}
	case status >= 500 || status == http.StatusTooManyRequests:
		return Reply{}, &DownError{b.name, fmt.Sprintf("HTTP %d: %s", status, scrub(truncate(string(body), 200), key))}
	case status != http.StatusOK:
		return Reply{}, &AnswerError{Brain: b.name, Reason: fmt.Sprintf("HTTP %d: %s", status, scrub(truncate(string(body), 200), key))}
	}
	var got chatReply
	if json.Unmarshal(body, &got) != nil || len(got.Choices) == 0 {
		return Reply{}, &AnswerError{Brain: b.name, Reason: "the answer is not a chat completion"}
	}
	text := got.Choices[0].Message.Content
	if strings.TrimSpace(text) == "" {
		return Reply{}, &AnswerError{Brain: b.name, Reason: fmt.Sprintf("empty answer (finish %q, %d tokens out)", got.Choices[0].FinishReason, got.Usage.CompletionTokens)}
	}
	model := got.Model
	if model == "" {
		model = req.Model
	}
	reply := Reply{Text: text, Model: model, Truncated: got.Choices[0].FinishReason == "length", TokensIn: got.Usage.PromptTokens, TokensOut: got.Usage.CompletionTokens, CostUSD: b.cost.For(req.Model)}
	switch {
	case sent != "":
		reply.Effort = sent
	case effort != "":
		reply.Effort = EffortDropped
	}
	return reply, nil
}

// outputCap is the max_tokens of one call: the brain's cap, cut to what the
// window leaves after the prompt (estimated, as the loop estimates it), and not
// below MinMaxTokens. A server rejects a request whose prompt and cap together
// pass its window, so a small-window brain must not be sent the full cap.
func (b *OpenAI) outputCap(req Request) int {
	used := EstimateTokens(req.System)
	for _, m := range req.Messages {
		used += EstimateTokens(m.Text)
	}
	return max(min(b.maxToks, b.window-used), MinMaxTokens)
}

// post makes one request and returns the status and the body.
func (b *OpenAI) post(ctx context.Context, key string, req Request, effort string) (int, []byte, error) {
	msgs := make([]map[string]string, 0, len(req.Messages)+1)
	if req.System != "" {
		msgs = append(msgs, map[string]string{"role": "system", "content": req.System})
	}
	for _, m := range req.Messages {
		msgs = append(msgs, map[string]string{"role": string(m.Role), "content": m.Text})
	}
	payload := map[string]any{"model": req.Model, "messages": msgs, "stream": false, "max_tokens": b.outputCap(req)}
	if effort != "" {
		payload["reasoning_effort"] = effort
	}
	data, err := json.Marshal(payload)
	if err != nil {
		return 0, nil, err
	}
	hr, err := http.NewRequestWithContext(ctx, http.MethodPost, b.url, bytes.NewReader(data))
	if err != nil {
		return 0, nil, err
	}
	hr.Header.Set("Content-Type", "application/json")
	if key != "" {
		hr.Header.Set("Authorization", "Bearer "+key)
	}
	resp, err := b.client.Do(hr)
	if err != nil {
		return 0, nil, err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxReply))
	return resp.StatusCode, body, err
}

// key reads the bearer key now: from the variable, or from the file. A brain
// with neither sends none. An error names the variable or the file, not the key.
func (b *OpenAI) key() (string, error) { return readKey(b.keyEnv, b.keyFile) }

// KeyValue is the value of a brain's key, read from its api_key_env or
// api_key_file; "" when it has neither. It never leaves the process.
func KeyValue(s Spec) (string, error) { return readKey(s.APIKeyEnv, s.APIKeyFile) }

func readKey(keyEnv, keyFile string) (string, error) {
	switch {
	case keyEnv != "":
		if k := os.Getenv(keyEnv); k != "" {
			return k, nil
		}
		return "", fmt.Errorf("environment variable %s is not set", keyEnv)
	case keyFile != "":
		data, err := os.ReadFile(expandHome(keyFile))
		if err != nil {
			return "", fmt.Errorf("the key file %s cannot be read", keyFile)
		}
		k := strings.TrimSpace(string(data))
		if k == "" || len(k) > 4096 || strings.IndexFunc(k, func(r rune) bool { return !unicode.IsPrint(r) }) >= 0 {
			return "", fmt.Errorf("the key file %s does not hold one key on one line", keyFile)
		}
		return k, nil
	}
	return "", nil
}

// scrub removes a key from text that may echo it.
func scrub(s, key string) string {
	if key == "" {
		return s
	}
	return strings.ReplaceAll(s, key, "[key]")
}

func expandHome(p string) string {
	if strings.HasPrefix(p, "~/") {
		if home, err := os.UserHomeDir(); err == nil {
			return home + p[1:]
		}
	}
	return p
}
