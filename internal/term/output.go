package term

import (
	"bytes"
	"fmt"
	"os"
	"sync"

	xterm "github.com/charmbracelet/x/term"

	"github.com/bmaltais/omabrain/internal/look"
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

// refit is how many rows the next inline erase must climb above the cursor-up
// Bubble Tea already emits. A narrower window reflows the live frame before
// that erase, and the cursor-up is short by the rows the reflow inserted above
// the cursor (docs/decisions.md, 2026-12-19).
//
// shown is the frame last drawn. A drag delivers several sizes before that
// frame is drawn again, and each of them reflows the same shown frame, so the
// climb stays based on shown until a draw commits the next one.
type refit struct {
	mu             sync.Mutex
	extra          int
	frozen         bool
	shownW, nextW  []int
	shownX, shownY int
	nextX, nextY   int
}

// stage records the frame just built. Until a narrower window freezes it, that
// frame is the one on screen: the draw follows the build.
func (r *refit) stage(widths []int, x, y int) {
	if r == nil {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	r.nextW = append(r.nextW[:0], widths...)
	r.nextX, r.nextY = x, y
	if !r.frozen {
		r.shownW = append(r.shownW[:0], widths...)
		r.shownX, r.shownY = x, y
	}
}

// noteSize arms the climb for a width change. width is the width the frame
// will be drawn at and window the terminal's own: the rows on screen reflow at
// the window's width, and the drawn one is narrower by driftCols. Sizes that arrive before the
// redraw reflow the frozen frame, not a frame that was built and not drawn.
func (r *refit) noteSize(width, window, old int, sized bool) {
	if r == nil || !sized || width <= 0 || width == old {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if len(r.shownW) == 0 {
		return
	}
	r.frozen = true
	r.extra = reflowExtra(r.shownW, r.shownX, r.shownY, window)
}

// lift adds an armed climb to the frame erase in p. A write that is not that
// erase leaves the climb armed. A write that does erase the frame is the draw:
// the staged frame is then the one on screen.
func (r *refit) lift(p []byte) []byte {
	if r == nil {
		return p
	}
	r.mu.Lock()
	extra := r.extra
	r.mu.Unlock()
	out, climbed := p, false
	if extra > 0 {
		out, climbed = liftErase(p, extra)
	}
	drew := bytes.Contains(p, []byte("\x1b[J"))
	if !climbed && !drew {
		return p
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	// A size that arrived while this frame was being written keeps its climb,
	// and the frame it was computed from stays the one on screen.
	if r.extra == extra {
		if climbed {
			r.extra = 0
		}
		if drew && len(r.nextW) > 0 {
			r.shownW = append(r.shownW[:0], r.nextW...)
			r.shownX, r.shownY = r.nextX, r.nextY
			r.frozen = false
		}
	}
	if !climbed {
		return p
	}
	return out
}

// holdWide reports that p would draw the staged frame into a narrower
// terminal. The terminal wraps those rows as they arrive, and the next erase
// climbs only the reflow of a frame that fitted, so the wrapped pieces stay.
// cols is the terminal's width now, 0 when it is unknown.
func (r *refit) holdWide(p []byte, cols int) bool {
	if r == nil || cols <= 0 || !bytes.Contains(p, []byte("\x1b[J")) {
		return false
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, w := range r.nextW {
		if w > cols {
			return true
		}
	}
	return false
}

// pending is the climb still waiting, for tests.
func (r *refit) pending() int {
	if r == nil {
		return 0
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.extra
}

// reflowExtra is how many rows a window of cols columns inserts above the
// cursor when it reflows a frame. widths are the display widths of the frame's
// rows, and x, y is the cursor cell in that frame. Rows at or below the cursor
// do not move it. A window the rows already fit adds none.
func reflowExtra(widths []int, x, y, cols int) int {
	if cols <= 0 {
		return 0
	}
	if y < 0 {
		y = 0
	}
	if y > len(widths) {
		y = len(widths)
	}
	extra := 0
	for _, w := range widths[:y] {
		if w > cols {
			extra += (w+cols-1)/cols - 1
		}
	}
	// The cursor's own row wraps under it once the cursor cell passes the new
	// right edge. A cursor still on the first visual row adds nothing.
	if x >= cols {
		extra += x / cols
	}
	return extra
}

// liftErase adds extra to the cursor-up in front of the first frame erase in
// p. That erase, measured from Bubble Tea v2.4.1 on a resize, is a CR, an
// optional cursor-up (CSI A, where a bare CSI A means one row), then CSI J.
// The replacement then erases from the second cell, as safeErase does, so a
// climb that lands on the screen's origin does not scroll the screen away.
// It reports whether p held that erase.
func liftErase(p []byte, extra int) ([]byte, bool) {
	for i := 0; i+3 < len(p); i++ {
		if p[i] != '\r' || p[i+1] != 0x1b || p[i+2] != '[' {
			continue
		}
		up, end, ok := eraseUp(p, i+3)
		if !ok {
			continue
		}
		seq := fmt.Sprintf("\r\x1b[%dA\x1b[K\x1b[C\x1b[J\r", up+extra)
		out := make([]byte, 0, len(p)+len(seq))
		out = append(out, p[:i]...)
		out = append(out, seq...)
		out = append(out, p[end:]...)
		return out, true
	}
	return p, false
}

// eraseUp reads the cursor-up and the CSI J that follow the CSI introducer of
// a CR. p[k] is the first byte after "\r\x1b[". end is the index after the J.
func eraseUp(p []byte, k int) (up, end int, ok bool) {
	if k < len(p) && p[k] == 'J' {
		return 0, k + 1, true
	}
	n, digits := 0, false
	for k < len(p) && p[k] >= '0' && p[k] <= '9' {
		digits = true
		n = n*10 + int(p[k]-'0')
		k++
	}
	if k >= len(p) || p[k] != 'A' {
		return 0, 0, false
	}
	k++
	if !digits {
		n = 1
	}
	if k+2 >= len(p) || p[k] != 0x1b || p[k+1] != '[' || p[k+2] != 'J' {
		return 0, 0, false
	}
	return n, k + 3, true
}

// termOutput is the terminal as Bubble Tea writes to it. It has the methods of
// a term.File and no more, so that every byte passes through Write. A child
// process is given the file itself (lineExec), or it would get a pipe.
type termOutput struct {
	file  *os.File
	refit *refit
}

func (t termOutput) Write(p []byte) (int, error) {
	return t.write(p, kernelWidth(t.file.Fd()))
}

// write is Write with the terminal width already known. A frame wider than
// the terminal is not written: Bubble Tea redraws the whole frame on the next
// size, and this one is already stale. The caller is still told the write
// succeeded, which is what Bubble Tea requires of its output.
func (t termOutput) write(p []byte, cols int) (int, error) {
	if t.refit.holdWide(p, cols) {
		return len(p), nil
	}
	lifted := t.refit.lift(p)
	out := bytes.ReplaceAll(lifted, bareErase, safeErase)
	if _, err := t.file.Write(out); err != nil {
		return 0, err
	}
	return len(p), nil
}

// kernelWidth is the terminal width, or 0 when fd is not a terminal.
func kernelWidth(fd uintptr) int {
	w, _, err := xterm.GetSize(fd)
	if err != nil || w <= 0 {
		return 0
	}
	return w
}

// driftCols is the columns left free at the right of every row of the frame.
// The terminal reads a frame after the program wrote it, and a drag can narrow
// the window in between. A row as wide as the window wraps then, the wrapped
// rows are not in the erase's climb, and each one leaves a border behind.
// Measured with scripts/herdr-resize.sh (a drag of about 140 columns a second):
// none free left strays in every trial, 4 free in 2 of 6, 8 free in 1 of 25.
const driftCols = 8

// widthNow is the width to draw at. A signal can name a width the window has
// already left, and a frame of that width wraps. The kernel width wins when
// it is narrower; a wider kernel is left alone so a stale read cannot refuse
// a real grow. On a terminal (kernel known) driftCols stay free; with no
// terminal the reported width is used whole.
// windowWidth is the width the terminal itself has: the narrower of the
// signal and the kernel, or the signal when there is no terminal.
func windowWidth(reported, kernel int) int {
	if kernel > 0 && kernel < reported {
		return kernel
	}
	return reported
}

func widthNow(reported, kernel int) int {
	if kernel <= 0 {
		return reported
	}
	w := windowWidth(reported, kernel)
	// A window that can still hold the box keeps room for it.
	return max(w-driftCols, min(w, look.NarrowCols))
}

func (t termOutput) Read(p []byte) (int, error) { return t.file.Read(p) }
func (t termOutput) Close() error               { return t.file.Close() }
func (t termOutput) Fd() uintptr                { return t.file.Fd() }
