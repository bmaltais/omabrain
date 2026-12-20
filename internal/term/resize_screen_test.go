package term

import (
	"fmt"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
)

// A boxed prompt in a real terminal. The resize erase is what this exercises:
// the unit tests check the bytes, and this checks the screen they leave.
type boxChild struct {
	w, h  int
	sized bool
	fit   *refit
}

func (m boxChild) Init() tea.Cmd { return nil }

func (m boxChild) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		kernel := kernelWidth(os.Stdout.Fd())
		window := windowWidth(msg.Width, kernel)
		msg.Width = widthNow(msg.Width, kernel)
		m.fit.noteSize(msg.Width, window, m.w, m.sized)
		m.w = msg.Width
		m.h = msg.Height
		was := m.sized
		m.sized = true
		if was {
			return m, settleSize(msg.Width, msg.Height)
		}
	case tea.KeyMsg:
		if msg.String() == "q" {
			return m, tea.Quit
		}
	}
	return m, nil
}

func (m boxChild) View() tea.View {
	cols := m.w
	if cols < 4 {
		cols = 80
	}
	inner := max(cols-4, 1)
	rule := strings.Repeat("─", inner+2)
	top := "\x1b[34m╭" + rule + "╮\x1b[m"
	text := "› hello"
	pad := max(inner-len(text), 0)
	mid := "\x1b[34m│\x1b[m " + text + strings.Repeat(" ", pad) + " \x1b[34m│\x1b[m"
	bot := "\x1b[34m╰" + rule + "╯\x1b[m"
	status := "✻ omabrain · ready"
	rows := []string{top, mid, bot, status}
	v := tea.NewView(strings.Join(rows, "\n"))
	v.Cursor = &tea.Cursor{X: 4, Y: 1}
	widths := make([]int, len(rows))
	for i, row := range rows {
		widths[i] = len([]rune(stripANSI(row)))
	}
	m.fit.stage(widths, v.Cursor.X, v.Cursor.Y)
	return v
}

func stripANSI(s string) string {
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		if s[i] == 0x1b && i+1 < len(s) && s[i+1] == '[' {
			i += 2
			for i < len(s) && s[i] != 'm' {
				i++
			}
			continue
		}
		b.WriteByte(s[i])
	}
	return b.String()
}

func runResizeChild() {
	fit := &refit{}
	p := tea.NewProgram(boxChild{fit: fit}, tea.WithOutput(termOutput{file: os.Stdout, refit: fit}))
	_, _ = p.Run()
}

// The box stays one box when the window narrows, including a one-column drag.
func TestTheBoxScalesWhenTheWindowNarrows(t *testing.T) {
	if _, err := exec.LookPath("tmux"); err != nil {
		t.Skip("tmux is not installed")
	}
	sock := fmt.Sprintf("oma-resize-%d", os.Getpid())
	tm := func(args ...string) string {
		c := exec.Command("tmux", append([]string{"-f", "/dev/null", "-L", sock}, args...)...)
		c.Env = append(os.Environ(), "DISPLAY=", "WAYLAND_DISPLAY=", "XAUTHORITY=")
		out, err := c.CombinedOutput()
		if err != nil {
			t.Fatalf("tmux %s: %v\n%s", strings.Join(args, " "), err, out)
		}
		return string(out)
	}
	t.Cleanup(func() {
		exec.Command("tmux", "-f", "/dev/null", "-L", sock, "kill-server").Run()
	})
	bin, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	script := t.TempDir() + "/run.sh"
	body := "#!/bin/sh\n" +
		"i=1\nwhile [ \"$i\" -le 8 ]; do echo \"history line $i of the conversation\"; i=$((i+1)); done\n" +
		"export OMABRAIN_BOX_CHILD=1\nexec " + bin + "\n"
	if err := os.WriteFile(script, []byte(body), 0o755); err != nil {
		t.Fatal(err)
	}
	tm("new-session", "-d", "-s", "box", "-x", "80", "-y", "24", script)
	deadline := time.Now().Add(3 * time.Second)
	for {
		if strings.Contains(tm("capture-pane", "-p", "-t", "box"), "╭") {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the box did not appear")
		}
		time.Sleep(30 * time.Millisecond)
	}
	// whole is the width of the one complete top border, or 0 when the box is
	// missing or a border is split across rows.
	whole := func(screen string) int {
		n, width := 0, 0
		for _, line := range strings.Split(screen, "\n") {
			if strings.Contains(line, "╭") && strings.Contains(line, "╮") {
				n++
				width = len([]rune(line))
			}
			if strings.Contains(line, "╭") && !strings.Contains(line, "╮") ||
				strings.Contains(line, "╰") && !strings.Contains(line, "╯") {
				return 0
			}
		}
		if n != 1 {
			return 0
		}
		return width
	}
	await := func(width int) {
		t.Helper()
		tm("resize-window", "-t", "box", "-x", fmt.Sprint(width), "-y", "24")
		deadline := time.Now().Add(time.Second)
		var screen string
		for {
			screen = tm("capture-pane", "-p", "-t", "box")
			if whole(screen) == width-driftCols {
				return
			}
			if time.Now().After(deadline) {
				t.Fatalf("at %d columns the box did not settle:\n%s", width, screen)
			}
			time.Sleep(20 * time.Millisecond)
		}
	}
	await(60)
	for w := 59; w >= 40; w-- {
		tm("resize-window", "-t", "box", "-x", fmt.Sprint(w), "-y", "24")
		time.Sleep(15 * time.Millisecond)
	}
	deadline = time.Now().Add(time.Second)
	var screen string
	for {
		screen = tm("capture-pane", "-p", "-t", "box")
		if whole(screen) == 40-driftCols {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("after a drag to 40 columns the box did not settle:\n%s", screen)
		}
		time.Sleep(20 * time.Millisecond)
	}
	scroll := tm("capture-pane", "-p", "-S", "-", "-t", "box")
	for i := 1; i <= 8; i++ {
		if want := fmt.Sprintf("history line %d of the conversation", i); !strings.Contains(scroll, want) {
			t.Errorf("the drag erased %q:\n%s", want, scroll)
		}
	}
	scraps := 0
	for _, line := range strings.Split(scroll, "\n") {
		if strings.Contains(line, "─") && !strings.Contains(line, "╭") && !strings.Contains(line, "╰") && !strings.Contains(line, "│") {
			scraps++
		}
	}
	if scraps > 0 {
		t.Errorf("the scrollback holds %d border scraps:\n%s", scraps, scroll)
	}
}
