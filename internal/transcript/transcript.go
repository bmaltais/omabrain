// Package transcript writes one JSON-lines file for each turn: every call to a
// brain, with what it was sent that it had not seen and what it answered, so
// that a report of what a turn did can be checked against what the brain was
// really told and said (docs/data-model.md, "Transcript").
//
// The files hold file contents and command output, which already go to the
// brains. They stay on this machine, private to the user, and every value that
// act.Secrets finds is replaced by [redacted] before it is written.
package transcript

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/bmaltais/omabrain/internal/act"
	"github.com/bmaltais/omabrain/internal/brain"
)

// Dir is the folder of the files, in the state folder.
const Dir = "transcripts"

// NameTime is the layout of the time, in UTC, that starts a file's name.
const NameTime = "20060102-150405"

// Keep is how many files stay: the newest. A turn's file is a few hundred KB.
const Keep = 200

// Latest is the transcript in stateDir that was written last; "" when there is
// none, or no stateDir.
func Latest(stateDir string) string {
	if stateDir == "" {
		return ""
	}
	dir := filepath.Join(stateDir, Dir)
	entries, err := os.ReadDir(dir) // by name, so by start time
	if err != nil {
		return ""
	}
	path, at := "", time.Time{}
	for _, e := range entries {
		info, err := e.Info()
		if err != nil || e.IsDir() || !strings.HasSuffix(e.Name(), ".jsonl") || info.ModTime().Before(at) {
			continue
		}
		path, at = filepath.Join(dir, e.Name()), info.ModTime()
	}
	return path
}

// Header is what a transcript says of its turn before the first call.
type Header struct {
	Request string
	Dir     string // the working folder
	System  string // the system text; the file holds its size and a short hash
	// Confined says the turn ran with --root: Dir is its work root. AllowRead
	// lists the extra paths it could read.
	Confined  bool
	AllowRead []string
}

// Writer writes the file of one turn. A nil Writer writes nothing, so a caller
// with no state folder needs no check.
type Writer struct {
	path    string
	secrets []string
	notice  func(string)

	mu     sync.Mutex
	f      *os.File
	failed bool
}

// Start creates the turn's file in stateDir/transcripts (mode 0600 in a 0700
// folder), removes the oldest files past Keep, and writes the first line.
// secrets are the values to redact (act.Secrets). notice, when set, hears the
// first failure to write; the turn goes on without a transcript. With no
// stateDir, Start returns nil.
func Start(stateDir string, h Header, secrets []string, now time.Time, notice func(string)) *Writer {
	if stateDir == "" {
		return nil
	}
	w := &Writer{secrets: secrets, notice: notice}
	dir := filepath.Join(stateDir, Dir)
	f, err := Create(dir, now, ".jsonl")
	if err != nil {
		w.fail(err)
		return w
	}
	w.f, w.path = f, f.Name()
	prune(dir, Keep, filepath.Base(w.path))
	sum := sha256.Sum256([]byte(h.System))
	start := map[string]any{"type": "start", "time": now, "dir": h.Dir, "request": w.redact(h.Request),
		"system_bytes": len(h.System), "system_sha256": hex.EncodeToString(sum[:6])}
	if h.Confined {
		start["root"] = h.Dir
		start["allow_read"] = h.AllowRead
	}
	w.write(start)
	return w
}

// Path is the file of the turn; "" when there is none.
func (w *Writer) Path() string {
	if w == nil {
		return ""
	}
	return w.path
}

type sentMsg struct {
	Role brain.Role `json:"role"`
	Text string     `json:"text"`
}

// OnCall writes one call. It is the loop's act.Loop.OnCall.
func (w *Writer) OnCall(c act.Call) {
	if w == nil {
		return
	}
	sent := make([]sentMsg, len(c.Sent))
	for i, m := range c.Sent {
		sent[i] = sentMsg{m.Role, w.redact(m.Text)}
	}
	line := map[string]any{"type": "call", "time": c.Time, "round": c.Round, "kind": c.Kind,
		"brain": c.Brain, "model": c.Model, "effort": c.Effort, "replayed": c.Replayed,
		"sent": sent, "raw": w.redact(c.Raw), "error": w.redact(c.Err), "secs": round3(c.Secs),
		"tokens_in": c.TokensIn, "tokens_out": c.TokensOut, "cost": c.CostUSD}
	if c.CacheRead > 0 || c.CacheWrite > 0 { // the split of tokens_in; the rest of it is new input
		line["cache_read"], line["cache_write"] = c.CacheRead, c.CacheWrite
	}
	if c.Truncated {
		line["truncated"] = true
	}
	if c.Format != "" {
		line["format"] = c.Format
	}
	if c.Thinking != "" {
		line["thinking"] = w.redact(c.Thinking)
	}
	if len(c.Tools) > 0 { // what a native brain did with its own tools, call by call, outputs whole
		line["tools"] = w.tools(c.Tools)
	}
	w.write(line)
}

// tools are the calls of a native brain's call, secrets redacted.
func (w *Writer) tools(calls []brain.ToolCall) []map[string]any {
	out := make([]map[string]any, len(calls))
	for i, c := range calls {
		t := map[string]any{"id": c.ID, "kind": c.Kind, "title": w.redact(c.Title), "status": c.Status,
			"input": w.redact(c.Input), "output": w.redact(c.Output), "secs": round3(c.Took.Seconds())}
		if len(c.Paths) > 0 {
			t["paths"] = c.Paths
		}
		if c.Denied != "" {
			t["denied"] = c.Denied
		}
		if c.Kind == "execute" {
			t["exit"] = c.Exit
		}
		for k, v := range t {
			if s, ok := v.(string); ok && s == "" {
				delete(t, k)
			}
		}
		out[i] = t
	}
	return out
}

// End writes the last line, how the turn ended, and closes the file.
func (w *Writer) End(t act.Turn, err error) {
	if w == nil {
		return
	}
	end := map[string]any{"type": "end", "stop": t.Stop, "rounds": len(t.Rounds), "brain": t.Brain, "model": t.Model,
		"tokens_in": t.TokensIn, "tokens_out": t.TokensOut, "cost": t.CostUSD}
	if err != nil {
		end["error"] = w.redact(err.Error())
	}
	w.write(end)
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.f != nil {
		w.f.Close()
		w.f = nil
	}
}

func (w *Writer) redact(s string) string { return act.Redact(s, w.secrets) }

func round3(f float64) float64 { return float64(int(f*1000+0.5)) / 1000 }

// write appends one line, empty fields left out, in one write.
func (w *Writer) write(line map[string]any) {
	for k, v := range line {
		if s, ok := v.(string); ok && s == "" {
			delete(line, k)
		}
	}
	data, err := json.Marshal(line)
	w.mu.Lock()
	defer w.mu.Unlock()
	if err == nil && w.f != nil {
		_, err = w.f.Write(append(data, '\n'))
	}
	if err != nil {
		w.failLocked(err)
	}
}

func (w *Writer) fail(err error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.failLocked(err)
}

func (w *Writer) failLocked(err error) {
	if !w.failed && w.notice != nil {
		w.notice("transcript: " + err.Error())
	}
	w.failed = true
}

// Create makes the folder (0700) and a new file in it (0600) that ends in ext.
// The name starts with the time in UTC, so the names sort oldest first whatever the zone.
// A folder that exists is made 0700 too (MkdirAll leaves its mode), unless it
// is a link: the files hold what the brains were sent, and a link could lead
// them anywhere.
func Create(dir string, now time.Time, ext string) (*os.File, error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	info, err := os.Lstat(dir)
	switch {
	case err != nil:
		return nil, err
	case !info.IsDir():
		return nil, fmt.Errorf("%s is a link, not a folder", dir)
	}
	if err := os.Chmod(dir, 0o700); err != nil {
		return nil, err
	}
	f, err := os.CreateTemp(dir, now.UTC().Format(NameTime)+"-*"+ext)
	if err != nil {
		return nil, fmt.Errorf("cannot create a file: %w", err)
	}
	return f, nil
}

// prune removes the oldest .jsonl files of dir until keep remain. It never
// removes the file named current, the one just made: with a clock set back,
// that file can sort oldest.
func prune(dir string, keep int, current string) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return
	}
	var names []string
	for _, e := range entries {
		if !e.IsDir() && strings.HasSuffix(e.Name(), ".jsonl") {
			names = append(names, e.Name())
		}
	}
	sort.Strings(names)
	excess := len(names) - keep
	for _, name := range names {
		if excess <= 0 {
			return
		}
		if name != current {
			os.Remove(filepath.Join(dir, name))
			excess--
		}
	}
}
