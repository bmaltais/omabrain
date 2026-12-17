package act

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/bmaltais/omabrain/internal/brain"
)

// toolServer is a fake tools server: it answers each request with the next
// body of its script and keeps what it was sent.
type toolServer struct {
	*httptest.Server
	mu     sync.Mutex
	bodies []map[string]any
}

func newToolServer(t *testing.T, replies ...string) *toolServer {
	t.Helper()
	ts := &toolServer{}
	ts.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		ts.mu.Lock()
		ts.bodies = append(ts.bodies, body)
		n := len(ts.bodies) - 1
		ts.mu.Unlock()
		if n >= len(replies) {
			http.Error(w, "the script ran out", http.StatusInternalServerError)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(replies[n]))
	}))
	t.Cleanup(ts.Close)
	return ts
}

// toolsLoop is a loop whose brain is a real local openai brain (format tools)
// on the fake server, over a folder with files.
func toolsLoop(t *testing.T, ts *toolServer, files map[string]string) *Loop {
	t.Helper()
	root := t.TempDir()
	for name, text := range files {
		if err := os.WriteFile(filepath.Join(root, name), []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	b, err := brain.New(brain.Spec{Name: "local", Kind: "openai", URL: ts.URL + "/v1", Model: "m", Local: true, Timeout: 5 * time.Second})
	if err != nil {
		t.Fatal(err)
	}
	return &Loop{Chooser: &Fixed{Name: "local", Brain: b, Model: "m"}, Tools: FS{Root: root}, Dir: root}
}

func chatBody(content, finish string, calls ...string) string {
	msg := map[string]any{"content": content}
	if len(calls) > 0 {
		var list []map[string]any
		for i := 0; i+1 < len(calls); i += 2 {
			list = append(list, map[string]any{"id": "x", "type": "function", "function": map[string]any{"name": calls[i], "arguments": calls[i+1]}})
		}
		msg["tool_calls"] = list
	}
	out, _ := json.Marshal(map[string]any{"choices": []any{map[string]any{"message": msg, "finish_reason": finish}}, "usage": map[string]int{"prompt_tokens": 5, "completion_tokens": 5}})
	return string(out)
}

func roleList(msgs []any) string {
	roles := make([]string, len(msgs))
	for i, m := range msgs {
		roles[i], _ = m.(map[string]any)["role"].(string)
	}
	return strings.Join(roles, ",")
}

// A file whose lines look like the loop's own result numbers must stay in its
// own call's tool message.
func TestToolsResultWithANumberedListStaysWithItsCall(t *testing.T) {
	ts := newToolServer(t,
		chatBody("Reading.", "tool_calls", "read", `{"path":"README.md"}`, "read", `{"path":"other.txt"}`),
		chatBody("Done.", "stop"))
	loop := toolsLoop(t, ts, map[string]string{"README.md": "Setup\n1. Clone\n2. Install\n3. Run\n", "other.txt": "UNRELATED\n"})
	turn, err := loop.Run(context.Background(), "read both")
	if err != nil || turn.Stop != StopDone {
		t.Fatalf("turn = %+v, err = %v", turn, err)
	}
	msgs := ts.bodies[1]["messages"].([]any)
	var tools []map[string]any
	for _, m := range msgs {
		if mm := m.(map[string]any); mm["role"] == "tool" {
			tools = append(tools, mm)
		}
	}
	if len(tools) != 2 {
		t.Fatalf("roles = %s", roleList(msgs))
	}
	first, second := tools[0]["content"].(string), tools[1]["content"].(string)
	if !strings.Contains(first, "2. Install") || !strings.Contains(first, "3. Run") || strings.Contains(first, "UNRELATED") {
		t.Errorf("the first call's result = %q", first)
	}
	if !strings.Contains(second, "UNRELATED") || strings.Contains(second, "Install") {
		t.Errorf("the second call's result = %q", second)
	}
}

// A repair after an answer with calls is a chat the server accepts: a tool
// message for each call first, then the user's refusal as a user message.
func TestToolsRepairAfterCallsIsToolResultsThenAUserMessage(t *testing.T) {
	ts := newToolServer(t,
		chatBody("Writing.", "tool_calls", "read", `{"path":"a.txt"}`, "write", `{"path":"b.txt"}`),
		chatBody("Fixed.", "tool_calls", "read", `{"path":"a.txt"}`),
		chatBody("Done.", "stop"))
	loop := toolsLoop(t, ts, map[string]string{"a.txt": "A\n"})
	turn, err := loop.Run(context.Background(), "go")
	if err != nil || turn.Stop != StopDone || turn.Rounds[0].Repairs != 1 {
		t.Fatalf("turn = %+v, err = %v", turn, err)
	}
	msgs := ts.bodies[1]["messages"].([]any)
	if got := roleList(msgs); got != "system,user,assistant,tool,tool,user" {
		t.Fatalf("roles = %s", got)
	}
	last := msgs[len(msgs)-1].(map[string]any)["content"].(string)
	if !strings.Contains(last, "refused") || !strings.Contains(last, "Call the functions again") {
		t.Errorf("repair = %q", last)
	}
	for _, m := range msgs[3:5] {
		if c := m.(map[string]any)["content"].(string); strings.Contains(c, "refused") {
			t.Errorf("a tool message holds the repair text: %q", c)
		}
	}
}

// twoBrains is a chooser that serves its brains in order.
type twoBrains struct {
	picks []Pick
	n     int
}

func (c *twoBrains) Choose() (Pick, error) {
	if c.n >= len(c.picks) {
		return Pick{}, os.ErrNotExist
	}
	c.n++
	return c.picks[c.n-1], nil
}
func (*twoBrains) Failed(Pick, Attempt, error) error  { return nil }
func (*twoBrains) Finished(Pick, Attempt, Turn) error { return nil }

// The text of the results message follows the format of the brain that is
// asked, not of the brain that made the round.
func TestToolsBrainAfterATextBrainGetsTheFunctionContinueLine(t *testing.T) {
	ts := newToolServer(t, chatBody("Done.", "stop"))
	loop := toolsLoop(t, ts, map[string]string{"a.txt": "A\n"})
	tools := loop.Chooser.(*Fixed)
	text := &scripted{replies: []string{`{"say":"reading","actions":[{"kind":"read","path":"a.txt"}],"more":true}`}}
	loop.Chooser = &twoBrains{picks: []Pick{{Name: "text", Brain: text}, {Name: "local", Brain: tools.Brain, Model: "m"}}}
	turn, err := loop.Run(context.Background(), "go")
	if err != nil || turn.Stop != StopDone {
		t.Fatalf("turn = %+v, err = %v", turn, err)
	}
	msgs := ts.bodies[0]["messages"].([]any)
	if got := roleList(msgs); got != "system,user,assistant,tool,user" {
		t.Fatalf("roles = %s", got)
	}
	for _, m := range msgs {
		if c, _ := m.(map[string]any)["content"].(string); strings.Contains(c, "JSON object") && m.(map[string]any)["role"] != "system" {
			t.Errorf("a message tells the functions brain to write JSON: %q", c)
		}
	}
	if c := msgs[4].(map[string]any)["content"].(string); !strings.Contains(c, "call the next functions") {
		t.Errorf("continue line = %q", c)
	}
}
