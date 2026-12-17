package term

import (
	"bytes"
	"os"
)

// Bubble Tea redraws the view by erasing from its first cell to the end of the
// screen. When that cell is the screen's top left one, as after clear, tmux
// takes the erase for a clear and first copies the screen into its scrollback,
// which leaves a copy of the view there each time its height changes. safeErase
// is how Bubble Tea's own print path erases to avoid that: the row, then the
// rest from its second cell (docs/open-questions.md).
var (
	bareErase = []byte("\r\x1b[J")
	safeErase = []byte("\r\x1b[K\x1b[C\x1b[J\r")
)

// termOutput is the terminal as Bubble Tea writes to it. It has the methods of
// a term.File and no more, so that every byte passes through Write. A child
// process is given the file itself (lineExec), or it would get a pipe.
type termOutput struct{ file *os.File }

func (t termOutput) Write(p []byte) (int, error) {
	if _, err := t.file.Write(bytes.ReplaceAll(p, bareErase, safeErase)); err != nil {
		return 0, err
	}
	return len(p), nil
}

func (t termOutput) Read(p []byte) (int, error) { return t.file.Read(p) }
func (t termOutput) Close() error               { return t.file.Close() }
func (t termOutput) Fd() uintptr                { return t.file.Fd() }
