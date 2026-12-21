// Package outcome is the outcome log of docs/data-model.md: one JSON line for
// each brain call, with who answered and what came of it. The router scores
// brains from it. A line holds no prompt text and no answer text, ever.
package outcome

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"time"
)

// Result says what came of one brain call.
type Result string

const (
	OK        Result = "ok"        // the turn passed its quality signal
	Fail      Result = "fail"      // the brain answered, and the turn did not pass
	Down      Result = "down"      // the transport failed: the brain was not reached
	Corrected Result = "corrected" // the person corrected an earlier answer; takes a pass back
	Later     Result = "later"     // evidence about an earlier turn, found after it ended (Evidence)
	// Asked is a call outside the loop (`omabrain retro`) that reached its brain.
	// Nothing grades it, so the router learns nothing from it.
	Asked Result = "asked"
)

// Evidence is what a "later" line says of the turn it names (docs/routing.md,
// "Later evidence"). A turn is named by its Turn id.
type Evidence string

const (
	BuildOK        Evidence = "build_ok"   // the first build or test after the turn passed
	BuildFail      Evidence = "build_fail" // ... failed
	Reverted       Evidence = "reverted"   // at the next request, every file the turn changed was back as it was before
	CorrectedLater Evidence = "corrected"  // the person corrected the answer
)

// WhyStopped is the why of the fail line of a build or edit turn that the
// person stopped after act.StopMinRounds rounds with no file changed. It is
// not a pick of the router, so a replay does not count it as exploration.
const WhyStopped = "stopped"

// Line is one line of outcomes.jsonl.
type Line struct {
	Time   time.Time `json:"time"`
	Role   string    `json:"role"`
	Task   string    `json:"task"`
	Brain  string    `json:"brain"`
	Model  string    `json:"model,omitempty"`
	Effort string    `json:"effort,omitempty"`
	Result Result    `json:"result"`
	// Turn names the turn: a graded line of a turn that a transcript was kept
	// for carries the transcript's name, and a "later" line the turn it is
	// about. Left out on lines from before turn ids, which count as they did.
	Turn string `json:"turn,omitempty"`
	// Why is why the router picked the brain: "pinned", "fallback", "sticky"
	// or "sampled" (router v2), or WhyStopped on a fail line. Left out on lines from before it, and on
	// "later" lines. A replay counts exploration from it.
	Why       string   `json:"why,omitempty"`
	Evidence  Evidence `json:"evidence,omitempty"` // set on a "later" line
	Secs      float64  `json:"secs"`
	TokensIn  int      `json:"tokens_in,omitempty"`
	TokensOut int      `json:"tokens_out,omitempty"`
	Cost      float64  `json:"cost"`
	// What the brain's part of the turn took, so a turn that went through
	// repairs or restarts shows it: the rounds it answered, the corrected
	// answers it was asked for, and the times its live process was started
	// again and sent the record. Left out when 0.
	Rounds   int `json:"rounds,omitempty"`
	Repairs  int `json:"repairs,omitempty"`
	Restarts int `json:"restarts,omitempty"`
}

// Append writes one line to the log at path, creating the folder and the file.
// The line goes out in a single write on a file opened for appending, so two
// omabrain processes do not tear each other's lines.
func Append(path string, l Line) error { return appendJSON(path, l) }

// AppendLater appends the later evidence e about turn: a line that holds the
// time, the result "later", the turn and the evidence, and no more. Old lines
// are never rewritten.
func AppendLater(path, turn string, e Evidence, at time.Time) error {
	return appendJSON(path, struct {
		Time     time.Time `json:"time"`
		Result   Result    `json:"result"`
		Turn     string    `json:"turn"`
		Evidence Evidence  `json:"evidence"`
	}{at, Later, turn, e})
}

func appendJSON(path string, v any) error {
	b, err := json.Marshal(v)
	if err != nil {
		return fmt.Errorf("outcome: %w", err)
	}
	b = append(b, '\n')
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return fmt.Errorf("outcome: %w", err)
	}
	f, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		return fmt.Errorf("outcome: %w", err)
	}
	_, err = f.Write(b)
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return fmt.Errorf("outcome: %w", err)
	}
	return nil
}

// chunk is how many bytes Recent reads from the end of the log at a time.
const chunk = 64 << 10

// Recent returns the last n lines of the log at path, oldest first. It reads
// the file from its end, a chunk at a time, and stops once it has n lines, so
// the size of a long log does not matter. A missing file is an empty log. A
// line that is not valid JSON (a write cut short by a crash) is skipped and
// does not count toward n.
func Recent(path string, n int) ([]Line, error) {
	if n <= 0 {
		return nil, nil
	}
	f, err := os.Open(path)
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("outcome: %w", err)
	}
	defer f.Close()
	fi, err := f.Stat()
	if err != nil {
		return nil, fmt.Errorf("outcome: %w", err)
	}
	return recent(f, fi.Size(), n)
}

// recent is Recent over any ReaderAt of the given size, so a test can count
// the bytes read.
func recent(f io.ReaderAt, size int64, n int) ([]Line, error) {
	var buf []byte // the tail read so far; it may start in the middle of a line
	pos := size
	for {
		atStart := pos == 0
		lines := parseTail(buf, atStart)
		if len(lines) >= n || atStart {
			if len(lines) > n {
				lines = lines[len(lines)-n:]
			}
			return lines, nil
		}
		step := int64(chunk)
		if step > pos {
			step = pos
		}
		pos -= step
		head := make([]byte, step, step+int64(len(buf)))
		if _, err := f.ReadAt(head, pos); err != nil {
			return nil, fmt.Errorf("outcome: %w", err)
		}
		buf = append(head, buf...)
	}
}

// parseTail decodes the lines of buf. Unless buf starts at the start of the
// file, its first line may be cut, so it is left out.
func parseTail(buf []byte, atStart bool) []Line {
	var out []Line
	for i, raw := range bytes.Split(buf, []byte{'\n'}) {
		if i == 0 && !atStart {
			continue
		}
		if len(bytes.TrimSpace(raw)) == 0 {
			continue
		}
		var l Line
		if json.Unmarshal(raw, &l) != nil {
			continue
		}
		out = append(out, l)
	}
	return out
}
