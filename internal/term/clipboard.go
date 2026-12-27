package term

// Ctrl+V with a picture on the clipboard: the picture is written to a file in
// the state folder and its path goes into the input, so that a brain opens it
// with its own read tool (docs/terminal.md, "Pasting a picture").

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode"

	tea "charm.land/bubbletea/v2"

	"github.com/bmaltais/omabrain/internal/look"
)

const (
	clipWait  = 2 * time.Second
	clipMax   = 20 << 20 // the largest picture read, in bytes
	imageKeep = 7 * 24 * time.Hour
)

var (
	errNoImage  = errors.New("no image on the clipboard")
	errClipSlow = fmt.Errorf("the clipboard did not answer in %s", clipWait)
	errClipBig  = fmt.Errorf("it is larger than %d MB", clipMax>>20)
)

// imageTypes are the pictures taken from the clipboard, the preferred first.
var imageTypes = []struct{ mime, ext string }{
	{"image/png", "png"}, {"image/jpeg", "jpg"}, {"image/webp", "webp"}, {"image/gif", "gif"},
}

// savedImage matches the names saveImage gives, and no other file is removed.
var savedImage = regexp.MustCompile(`^omabrain-\d{8}-\d{6}-\d+\.(png|jpg|webp|gif)$`)

// clipMsg is what a look at the clipboard found: the picture saved at path, or
// why there is none.
type clipMsg struct {
	path string
	err  error
	key  bool // Ctrl+V asked, so with no picture the text is pasted
}

// pasteImage looks at the clipboard off the UI's goroutine, and saves the
// picture that is there.
func (m *model) pasteImage(key bool) tea.Cmd {
	read, parent, state, now := m.clip, m.cfg.Ctx, m.cfg.StateDir, m.cfg.Now
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(parent, clipWait)
		defer cancel()
		data, ext, err := read(ctx)
		if err != nil {
			return clipMsg{err: err, key: key}
		}
		path, err := saveImage(state, data, ext, now())
		return clipMsg{path: path, err: err, key: key}
	}
}

// pasted takes the answer of pasteImage. The person may have typed more since,
// or gone to where a paste is ignored.
func (m *model) pasted(msg clipMsg) tea.Cmd {
	switch {
	case m.quitting || m.ignoresPaste():
		return nil
	case errors.Is(msg.err, errNoImage):
		if msg.key {
			return m.textPaste
		}
		return nil
	case msg.err != nil:
		return m.notice(look.Warn, "omabrain: the image on the clipboard is not pasted: "+msg.err.Error())
	}
	m.offer = ""
	return m.edit(tea.PasteMsg{Content: m.spaced(quotePath(msg.path))})
}

// quotePath puts a path that holds a space in quotes, as blend.NamedImage reads
// it: the folder may have one, the file's name has none.
func quotePath(path string) string {
	switch {
	case !strings.ContainsFunc(path, unicode.IsSpace):
		return path
	case strings.Contains(path, "'"):
		return `"` + path + `"`
	}
	return "'" + path + "'"
}

// spaced is word with the spaces that keep it apart from the text around the
// cursor, and one after it at the end of a line, to type the question at.
func (m *model) spaced(word string) string {
	line := []rune(strings.Split(m.ta.Value(), "\n")[m.ta.Line()])
	col := min(m.ta.Column(), len(line))
	if col > 0 && !unicode.IsSpace(line[col-1]) {
		word = " " + word
	}
	if col == len(line) || !unicode.IsSpace(line[col]) {
		word += " "
	}
	return word
}

// saveImage writes data to a new file of state's images folder, readable by the
// person alone, and removes the old ones.
func saveImage(state string, data []byte, ext string, now time.Time) (string, error) {
	if state == "" {
		return "", errors.New("there is no state folder to save it in")
	}
	dir := filepath.Join(state, "images")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", err
	}
	pruneImages(dir, now)
	f, err := os.CreateTemp(dir, "omabrain-"+now.Format("20060102-150405")+"-*."+ext) // mode 0600
	if err != nil {
		return "", err
	}
	_, err = f.Write(data)
	if err = errors.Join(err, f.Close()); err != nil {
		os.Remove(f.Name())
		return "", err
	}
	return f.Name(), nil
}

// pruneImages removes the pictures of dir saved longer than imageKeep ago: only
// plain files with a name that saveImage gives, and nothing when dir is a link.
func pruneImages(dir string, now time.Time) {
	if info, err := os.Lstat(dir); err != nil || !info.IsDir() {
		return
	}
	entries, _ := os.ReadDir(dir)
	for _, e := range entries {
		if !e.Type().IsRegular() || !savedImage.MatchString(e.Name()) {
			continue
		}
		if info, err := e.Info(); err == nil && now.Sub(info.ModTime()) > imageKeep {
			os.Remove(filepath.Join(dir, e.Name())) // a file that stays is tried again next time
		}
	}
}

// wlImage reads the picture on the clipboard with wl-paste, and its file
// ending. errNoImage also when there is no wl-paste or nothing to ask.
func wlImage(ctx context.Context) ([]byte, string, error) {
	types, err := wlPaste(ctx, 64<<10, "--list-types")
	switch {
	case errors.Is(err, errClipSlow):
		return nil, "", err
	case err != nil:
		return nil, "", errNoImage
	}
	offered := strings.Fields(string(types))
	for _, t := range imageTypes {
		if !slices.Contains(offered, t.mime) {
			continue
		}
		data, err := wlPaste(ctx, clipMax, "--type", t.mime)
		if err == nil && len(data) == 0 {
			err = errors.New("wl-paste gave no data")
		}
		return data, t.ext, err
	}
	return nil, "", errNoImage
}

// wlPaste runs wl-paste until ctx ends and returns what it prints, at most
// limit bytes.
func wlPaste(ctx context.Context, limit int, args ...string) ([]byte, error) {
	out := &capped{limit: limit}
	cmd := exec.CommandContext(ctx, "wl-paste", args...)
	cmd.Stdout = out
	cmd.WaitDelay = 100 * time.Millisecond // a child of its that keeps the pipe open is not waited for
	err := cmd.Run()
	switch {
	case out.over:
		return nil, errClipBig
	case err != nil && ctx.Err() != nil:
		return nil, errClipSlow
	case err != nil:
		return nil, fmt.Errorf("wl-paste: %w", err)
	}
	return out.buf.Bytes(), nil
}

// capped keeps what is written to it up to limit bytes, and refuses more.
type capped struct {
	buf   bytes.Buffer // not embedded: its ReadFrom would pass Write by
	limit int
	over  bool
}

func (c *capped) Write(p []byte) (int, error) {
	if c.buf.Len()+len(p) > c.limit {
		c.over = true
		return 0, errClipBig
	}
	return c.buf.Write(p)
}
