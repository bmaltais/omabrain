package term

import (
	"bufio"
	"os"
	"path/filepath"
	"strings"

	"github.com/bmaltais/omabrain/internal/blend"
)

// maxHistory is how many lines the history keeps.
const maxHistory = 1000

// History is the lines typed before, oldest first, kept in a file so the next
// session has them. A line with newlines is stored with "\n" escaped, so each
// entry takes one line of the file.
type History struct {
	path    string // "" keeps the history in memory only
	entries []string
	pos     int    // where Up and Down are; len(entries) means the new line
	draft   string // what was typed before the first Up
}

// HistoryPath is the file of the history: $XDG_STATE_HOME/omabrain/history,
// or ~/.local/state/omabrain/history (blend.XDGDir). It is "" when there is no
// state folder.
func HistoryPath(getenv func(string) string, home string) string {
	dir := blend.XDGDir(getenv, home, "XDG_STATE_HOME", filepath.Join(".local", "state"))
	if dir == "" {
		return ""
	}
	return filepath.Join(dir, "history")
}

// LoadHistory reads the file at path; a missing file is an empty history.
func LoadHistory(path string) *History {
	h := &History{path: path}
	if path != "" {
		if f, err := os.Open(path); err == nil {
			sc := bufio.NewScanner(f)
			sc.Buffer(make([]byte, 0, 64*1024), 1024*1024)
			for sc.Scan() {
				if line := unescape(sc.Text()); line != "" {
					h.entries = append(h.entries, line)
				}
			}
			f.Close()
		}
	}
	if len(h.entries) > maxHistory {
		h.entries = h.entries[len(h.entries)-maxHistory:]
	}
	h.pos = len(h.entries)
	return h
}

// Add records a line that was run. A blank line, and a line equal to the last
// one, are not kept. It appends to the file; a write error is returned, and
// the line stays in memory.
func (h *History) Add(line string) error {
	h.pos = len(h.entries)
	h.draft = ""
	if strings.TrimSpace(line) == "" || (len(h.entries) > 0 && h.entries[len(h.entries)-1] == line) {
		return nil
	}
	h.entries = append(h.entries, line)
	if len(h.entries) > maxHistory {
		h.entries = h.entries[1:]
	}
	h.pos = len(h.entries)
	if h.path == "" {
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(h.path), 0o700); err != nil {
		return err
	}
	f, err := os.OpenFile(h.path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	defer f.Close()
	_, err = f.WriteString(escape(line) + "\n")
	return err
}

// Prev is the line before the current one; current is what is in the prompt
// now, kept as the draft the first time. It reports false at the oldest line.
func (h *History) Prev(current string) (string, bool) {
	if h.pos == 0 {
		return "", false
	}
	if h.pos == len(h.entries) {
		h.draft = current
	}
	h.pos--
	return h.entries[h.pos], true
}

// Next is the line after the current one, and at the end the draft. It
// reports false when the prompt already holds the new line.
func (h *History) Next() (string, bool) {
	if h.pos >= len(h.entries) {
		return "", false
	}
	h.pos++
	if h.pos == len(h.entries) {
		return h.draft, true
	}
	return h.entries[h.pos], true
}

// Search finds the newest line that contains query, looking from the entry
// before from (the length of the history starts at the newest). It returns
// the entry's number and text.
func (h *History) Search(query string, from int) (int, string, bool) {
	if query == "" {
		return 0, "", false
	}
	if from > len(h.entries) {
		from = len(h.entries)
	}
	for i := from - 1; i >= 0; i-- {
		if strings.Contains(h.entries[i], query) {
			return i, h.entries[i], true
		}
	}
	return 0, "", false
}

// Len is the number of lines kept.
func (h *History) Len() int { return len(h.entries) }

func escape(s string) string {
	s = strings.ReplaceAll(s, `\`, `\\`)
	return strings.ReplaceAll(s, "\n", `\n`)
}

func unescape(s string) string {
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		if s[i] == '\\' && i+1 < len(s) {
			i++
			if s[i] == 'n' {
				b.WriteByte('\n')
				continue
			}
		}
		b.WriteByte(s[i])
	}
	return b.String()
}
