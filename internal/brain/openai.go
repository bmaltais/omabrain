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
	"slices"
	"strings"
	"sync/atomic"
	"time"
	"unicode"

	"github.com/bmaltais/omabrain/internal/modelfact"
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
	format   string // the answer format asked for: FormatText, FormatSchema or FormatTools
	thinking string // the thinking switch asked for: ThinkingOff, ThinkingOn or ""
	// The server has refused a parameter in a 400 that names it, and gets no
	// more of it: reasoning_effort, the format, the thinking switch.
	noEffort, noFormat, noThinking atomic.Bool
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
		keyEnv: s.APIKeyEnv, keyFile: s.APIKeyFile, format: s.AnswerFormat(), thinking: s.ThinkingMode(),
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
			Content   string     `json:"content"`
			ToolCalls []toolCall `json:"tool_calls"`
		} `json:"message"`
		FinishReason string `json:"finish_reason"`
	} `json:"choices"`
	Usage struct {
		PromptTokens     int `json:"prompt_tokens"`
		CompletionTokens int `json:"completion_tokens"`
	} `json:"usage"`
}

// callOpts is what one request asks beyond the messages. A server that refuses
// one of them has it taken out (see send).
type callOpts struct {
	effort   string // reasoning_effort
	format   string // FormatText, FormatSchema or FormatTools
	thinking string // ThinkingOff, ThinkingOn or ""
}

// Ask sends one chat completion. The effort goes as reasoning_effort, the
// answer format as response_format or tools, and the thinking switch as
// chat_template_kwargs.enable_thinking. A server that refuses one of them in a
// 400 that names it is asked again without it, and not asked with it again:
// the Reply then names the effort "-", or the format "text". An answer that the
// output cap cut off with nothing in it is asked once more with thinking off,
// but only by a brain whose thinking is "on": a brain with no switch is not
// asked twice (docs/brains.md). A transport failure is a *DownError, a bad answer an
// *AnswerError.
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

	opts := callOpts{effort: effort, format: b.format, thinking: b.thinking}
	if req.Protocol == nil || b.noFormat.Load() {
		opts.format = FormatText
	}
	if b.noEffort.Load() || opts.thinking == ThinkingOff {
		opts.effort = "" // thinking off leaves no effort to set
	}
	if b.noThinking.Load() {
		opts.thinking = ""
	}
	got, status, body, err := b.exchange(callCtx, key, req, &opts)
	var tokensIn, tokensOut int
	if err == nil && status == http.StatusOK && emptyAtCap(got) && opts.thinking == ThinkingOn {
		// The model thought until the cap and said nothing: ask once more with
		// thinking off. Only a brain that was set to think does this: a hosted
		// brain has no switch (its thinking is "") and a second call would only
		// cost the cap again. The first call's tokens still count.
		tokensIn, tokensOut = got.Usage.PromptTokens, got.Usage.CompletionTokens
		opts.thinking, opts.effort = ThinkingOff, ""
		got, status, body, err = b.exchange(callCtx, key, req, &opts)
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
	if len(got.Choices) == 0 {
		return Reply{}, &AnswerError{Brain: b.name, Reason: "the answer is not a chat completion"}
	}
	choice := got.Choices[0]
	text := choice.Message.Content
	nothing := strings.TrimSpace(text) == "" && len(choice.Message.ToolCalls) == 0
	if opts.format == FormatTools && !nothing {
		switch {
		case len(choice.Message.ToolCalls) > 0:
			// The content is `say`, whatever the server sent with it.
			text = answerText(text, choice.Message.ToolCalls)
		case choice.FinishReason == "length":
			// An answer the cap cut is not a final say: it goes back as it is,
			// so that the loop asks for it again.
		default:
			// A model that ignored the functions and wrote the JSON object
			// itself (fenced, or after a few words) gave that object; plain
			// words and no call are the turn's last say.
			if obj, ok := AnswerJSON(text); ok {
				text = obj
			} else {
				text = answerText(text, nil)
			}
		}
	}
	tokensIn += got.Usage.PromptTokens
	tokensOut += got.Usage.CompletionTokens
	if nothing {
		reason := fmt.Sprintf("empty answer (finish %q, %d tokens out)", choice.FinishReason, tokensOut)
		if choice.FinishReason == "length" && opts.thinking == ThinkingOff {
			reason += ", also with thinking off"
		}
		return Reply{}, &AnswerError{Brain: b.name, Reason: reason}
	}
	model := got.Model
	if model == "" {
		model = req.Model
	}
	reply := Reply{Text: text, Model: model, Truncated: choice.FinishReason == "length", TokensIn: tokensIn, TokensOut: tokensOut, CostUSD: b.cost.For(req.Model), Format: opts.format, Thinking: opts.thinking}
	switch {
	case opts.effort != "":
		reply.Effort = opts.effort
	case effort != "":
		reply.Effort = EffortDropped
	}
	return reply, nil
}

// emptyAtCap reports whether the answer is nothing, cut off by the output cap:
// a model that thought until the limit.
func emptyAtCap(got chatReply) bool {
	if len(got.Choices) == 0 {
		return false
	}
	c := got.Choices[0]
	return c.FinishReason == "length" && strings.TrimSpace(c.Message.Content) == "" && len(c.Message.ToolCalls) == 0
}

// exchange makes the call, and again when the server refuses a parameter it
// names in a 400: each refusal takes that parameter out of opts and out of the
// brain's later calls. It returns the decoded reply when the status is 200 and
// the body is a chat completion.
func (b *OpenAI) exchange(ctx context.Context, key string, req Request, opts *callOpts) (chatReply, int, []byte, error) {
	for {
		status, body, err := b.post(ctx, key, req, *opts)
		if err != nil {
			return chatReply{}, status, body, err
		}
		if status == http.StatusBadRequest {
			low := bytes.ToLower(body)
			switch {
			case opts.effort != "" && bytes.Contains(low, []byte("reasoning_effort")):
				b.noEffort.Store(true)
				opts.effort = ""
				continue
			case opts.format != FormatText && refusesFormat(body):
				b.noFormat.Store(true)
				opts.format = FormatText
				continue
			case opts.thinking != "" && containsAny(low, "chat_template_kwargs", "enable_thinking"):
				b.noThinking.Store(true)
				opts.thinking = ""
				continue
			}
		}
		var got chatReply
		if status == http.StatusOK && json.Unmarshal(body, &got) != nil {
			got = chatReply{} // not a chat completion: Ask says so
		}
		return got, status, body, nil
	}
}

// formatParams are the request fields that carry the answer format.
var formatParams = []string{"response_format", "json_schema", "tools", "tool_choice"}

// refusalWords are what a server says when it does not take a parameter.
var refusalWords = []string{"unsupported", "not supported", "unrecognized", "unknown", "unexpected", "extra inputs", "extra fields", "not permitted", "not implemented"}

// refusesFormat reports whether a 400 body is the server refusing the format
// parameters: its error names one of them as the parameter, or names one and
// says that it does not take it. A 400 about the messages, which may talk of
// tools and functions too, is not this: it would switch the brain to text for
// good over an error that the history, not the format, caused.
func refusesFormat(body []byte) bool {
	var e struct {
		Error struct {
			Param string `json:"param"`
		} `json:"error"`
	}
	if json.Unmarshal(body, &e) == nil && slices.Contains(formatParams, e.Error.Param) {
		return true
	}
	low := bytes.ToLower(body)
	return containsWord(low, formatParams...) && containsAny(low, refusalWords...)
}

// containsWord reports whether low holds one of the words as a whole word:
// "tools" is found in `param: tools`, not in `tool_calls`.
func containsWord(low []byte, words ...string) bool {
	isWord := func(c byte) bool { return c == '_' || c >= 'a' && c <= 'z' || c >= '0' && c <= '9' }
	for _, w := range words {
		for from := 0; ; {
			i := bytes.Index(low[from:], []byte(w))
			if i < 0 {
				break
			}
			i += from
			end := i + len(w)
			if (i == 0 || !isWord(low[i-1])) && (end == len(low) || !isWord(low[end])) {
				return true
			}
			from = i + 1
		}
	}
	return false
}

func containsAny(low []byte, words ...string) bool {
	for _, w := range words {
		if bytes.Contains(low, []byte(w)) {
			return true
		}
	}
	return false
}

// outputCap is the max_tokens of one call: the brain's cap, cut to what the
// window leaves after the prompt (estimated, as the loop estimates it), and not
// below MinMaxTokens. A server rejects a request whose prompt and cap together
// pass its window, so a small-window brain must not be sent the full cap. The
// prompt is the system text as sent and the format's field (the tools or the
// schema), as well as the messages.
func (b *OpenAI) outputCap(system, format string, msgs []Message) int {
	used := modelfact.EstimateTokens(system) + modelfact.EstimateTokens(format)
	for _, m := range msgs {
		used += modelfact.EstimateTokens(m.Text)
	}
	return max(min(b.maxToks, b.window-used), MinMaxTokens)
}

// post makes one request and returns the status and the body.
func (b *OpenAI) post(ctx context.Context, key string, req Request, o callOpts) (int, []byte, error) {
	system := req.System
	if o.format == FormatTools {
		system = req.Protocol.toolsSystem(system)
	}
	var msgs any
	if o.format == FormatTools {
		msgs = toolMessages(system, req.Messages)
	} else {
		list := make([]map[string]string, 0, len(req.Messages)+1)
		if system != "" {
			list = append(list, map[string]string{"role": "system", "content": system})
		}
		for _, m := range req.Messages {
			list = append(list, map[string]string{"role": string(m.Role), "content": m.Text})
		}
		msgs = list
	}
	payload := map[string]any{"model": req.Model, "messages": msgs, "stream": false}
	if o.effort != "" {
		payload["reasoning_effort"] = o.effort
	}
	switch o.format {
	case FormatSchema:
		payload["response_format"] = map[string]any{"type": "json_schema", "json_schema": map[string]any{"name": "answer", "strict": true, "schema": req.Protocol.Schema}}
	case FormatTools:
		tools := make([]map[string]any, len(req.Protocol.Tools))
		for i, t := range req.Protocol.Tools {
			tools[i] = map[string]any{"type": "function", "function": map[string]any{"name": t.Name, "description": t.Description, "parameters": t.Parameters}}
		}
		payload["tools"] = tools
	}
	var formatJSON []byte
	for _, key := range []string{"tools", "response_format"} {
		if v, ok := payload[key]; ok {
			formatJSON, _ = json.Marshal(v)
		}
	}
	payload["max_tokens"] = b.outputCap(system, string(formatJSON), req.Messages)
	switch o.thinking {
	case ThinkingOff:
		payload["chat_template_kwargs"] = map[string]any{"enable_thinking": false}
	case ThinkingOn:
		payload["chat_template_kwargs"] = map[string]any{"enable_thinking": true}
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
