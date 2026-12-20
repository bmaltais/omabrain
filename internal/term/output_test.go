package term

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/bmaltais/omabrain/internal/look"
)

func TestTermOutput(t *testing.T) {
	f, err := os.Create(filepath.Join(t.TempDir(), "tty"))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	in := "a\x1b[A\r\x1b[Jb\x1b[J"
	// The caller is told of its own bytes, not of those written.
	if n, err := (termOutput{file: f}).Write([]byte(in)); n != len(in) || err != nil {
		t.Fatalf("Write = %d, %v; want %d, nil", n, err, len(in))
	}
	got, err := os.ReadFile(f.Name())
	if want := "a\x1b[A\r\x1b[K\x1b[C\x1b[J\rb\x1b[J"; string(got) != want || err != nil {
		t.Errorf("written %q, %v; want %q", got, err, want)
	}
}

// The resize erase measured from Bubble Tea v2.4.1 is a CR, a cursor-up, and
// CSI J. A narrower window has already wrapped the rows above the cursor, so
// the up count grows by those rows and the erase starts at the second cell.
func TestTheResizeEraseClimbsTheReflowedRows(t *testing.T) {
	in := "\x1b[?2026h\r\x1b[A\x1b[J" + "box" + "\r\x1b[2A\x1b[4C\x1b[?2026l"
	got, ok := liftErase([]byte(in), 1)
	want := "\x1b[?2026h\r\x1b[2A\x1b[K\x1b[C\x1b[J\r" + "box" + "\r\x1b[2A\x1b[4C\x1b[?2026l"
	if !ok || string(got) != want {
		t.Fatalf("ok=%v got %q, want %q", ok, got, want)
	}
	got, ok = liftErase([]byte("\r\x1b[3A\x1b[Jrest"), 2)
	if !ok || string(got) != "\r\x1b[5A\x1b[K\x1b[C\x1b[J\rrest" {
		t.Fatalf("numbered up: ok=%v got %q", ok, got)
	}
	// The print-path erase is not a resize erase, and neither is a cursor-up
	// that does not erase.
	if _, ok := liftErase(safeErase, 4); ok {
		t.Fatal("the safe erase was taken for a resize")
	}
	if _, ok := liftErase([]byte("\r\x1b[2A\x1b[4C"), 1); ok {
		t.Fatal("a cursor move with no erase was climbed")
	}
}

func TestReflowExtraCountsOnlyRowsAboveTheCursor(t *testing.T) {
	// One full-width border above the cursor wraps once at 60 and twice at 30.
	if got := reflowExtra([]int{80, 80, 80, 20}, 4, 1, 60); got != 1 {
		t.Errorf("80 to 60: %d, want 1", got)
	}
	if got := reflowExtra([]int{80, 80, 80, 20}, 4, 1, 30); got != 2 {
		t.Errorf("80 to 30: %d, want 2", got)
	}
	// Two full-width rows above the cursor, and the cursor itself past the edge.
	if got := reflowExtra([]int{80, 80, 80}, 70, 2, 40); got != 1+1+1 {
		t.Errorf("two rows and the cursor: %d, want 3", got)
	}
	if got := reflowExtra([]int{80, 80}, 4, 1, 100); got != 0 {
		t.Errorf("a wider window: %d, want 0", got)
	}
	if got := reflowExtra(nil, 4, 1, 40); got != 0 {
		t.Errorf("no frame: %d, want 0", got)
	}
}

// A drag reports several widths before the frame is drawn again. Each of them
// reflows the frame that is on screen, and the draw then commits the new one.
func TestADragClimbsTheFrameThatIsOnScreen(t *testing.T) {
	f, err := os.Create(filepath.Join(t.TempDir(), "tty"))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	r := &refit{}
	out := termOutput{file: f, refit: r}
	r.stage([]int{80, 80, 80, 20}, 4, 1)
	r.noteSize(60, 60, 80, true)
	if r.pending() != 1 {
		t.Fatalf("first size climbed %d, want 1", r.pending())
	}
	// Built at 60, not drawn. The next size still reflows the 80-column frame.
	r.stage([]int{60, 60, 60, 20}, 4, 1)
	r.noteSize(30, 30, 60, true)
	if got := r.pending(); got != 2 {
		t.Fatalf("second size climbed %d, want 2", got)
	}
	frame := []byte("\x1b[?2026h\r\x1b[A\x1b[Jbox")
	if n, err := out.Write(frame); n != len(frame) || err != nil {
		t.Fatalf("Write = %d, %v", n, err)
	}
	if r.pending() != 0 {
		t.Fatal("the draw left the climb armed")
	}
	got, err := os.ReadFile(f.Name())
	want := "\x1b[?2026h\r\x1b[3A\x1b[K\x1b[C\x1b[J\rbox"
	if string(got) != want || err != nil {
		t.Fatalf("written %q, %v; want %q", got, err, want)
	}
	// The drawn frame is the staged 60-column one only after this write; a
	// query does not draw it, and does not spend a climb.
	r.noteSize(50, 50, 60, true)
	q := []byte("\x1b[?2026$p")
	if _, err := out.Write(q); err != nil {
		t.Fatal(err)
	}
	if r.pending() == 0 {
		t.Fatal("a query spent the climb")
	}
}

func TestWidthNowKeepsTheNarrowerMeasure(t *testing.T) {
	if got := widthNow(79, 40); got != 40-driftCols {
		t.Errorf("a signal behind the kernel: %d, want %d", got, 40-driftCols)
	}
	if got := widthNow(40, 80); got != 40-driftCols {
		t.Errorf("a stale wide kernel: %d, want %d", got, 40-driftCols)
	}
	if got := widthNow(40, 0); got != 40 {
		t.Errorf("an unknown kernel: %d, want 40", got)
	}
}

// A row as wide as the window wraps when the window narrows by one column
// between the write and the terminal's read. The drawn width leaves room.
func TestWidthNowLeavesRoomForADrag(t *testing.T) {
	if got := widthNow(100, 100); got > 100-2 {
		t.Errorf("drawn at %d of 100 columns: a one-column drag wraps it", got)
	}
	if got := widthNow(3, 3); got != 3 {
		t.Errorf("a tiny window gave %d columns, want 3", got)
	}
	if got := widthNow(34, 34); got != look.NarrowCols {
		t.Errorf("a window just over the narrow limit gave %d, want %d (still boxed)", got, look.NarrowCols)
	}
}

// The rows on screen reflow at the window's width, not the drawn one. A frame
// drawn driftCols short of a 100-column window wraps nothing when the window
// goes to 99, so no climb is armed: a climb with nothing to undo erases history.
func TestNarrowingWithinTheMarginClimbsNothing(t *testing.T) {
	r := &refit{}
	drawn := 100 - driftCols
	r.stage([]int{drawn, drawn, drawn, 40}, 4, 1)
	r.noteSize(99-driftCols, 99, drawn, true)
	if got := r.pending(); got != 0 {
		t.Errorf("a one-column narrowing armed a climb of %d rows", got)
	}
	r.noteSize(60-driftCols, 60, drawn, true)
	if r.pending() == 0 {
		t.Error("a narrowing past the margin armed no climb")
	}
}

// A drag delivers a width the window has already left. Writing that frame
// wraps every row, and the next erase cannot climb them.
func TestAFrameWiderThanTheTerminalIsNotWritten(t *testing.T) {
	f, err := os.Create(filepath.Join(t.TempDir(), "tty"))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	r := &refit{}
	out := termOutput{file: f, refit: r}
	r.stage([]int{80, 80, 80, 20}, 4, 1)
	r.noteSize(40, 40, 80, true)
	frame := []byte("\x1b[?2026h\r\x1b[A\x1b[Jbox")
	if n, err := out.write(frame, 40); n != len(frame) || err != nil {
		t.Fatalf("Write = %d, %v", n, err)
	}
	got, err := os.ReadFile(f.Name())
	if len(got) != 0 || err != nil {
		t.Fatalf("a 80-column frame was written to a 40-column terminal: %q, %v", got, err)
	}
	if r.pending() == 0 {
		t.Fatal("holding the frame spent the climb")
	}
	// The same bytes fit a terminal that is still 80, and the climb is applied.
	if n, err := out.write(frame, 80); n != len(frame) || err != nil {
		t.Fatalf("fitting write = %d, %v", n, err)
	}
	got, err = os.ReadFile(f.Name())
	if string(got) != "\x1b[?2026h\r\x1b[2A\x1b[K\x1b[C\x1b[J\rbox" || err != nil {
		t.Fatalf("fitting write %q, %v", got, err)
	}
}
