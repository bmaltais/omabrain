package term

// The saved task records (docs/terminal.md, "Session resume"): one private file
// for each task, in the state folder, named after the working folder. The
// terminal writes the task's file at the end of each turn; --continue and
// /resume read it back.

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"time"

	"github.com/bmaltais/omabrain/internal/act"
	"github.com/bmaltais/omabrain/internal/blend"
)

const (
	taskDir       = "tasks" // under the state folder
	maxSavedTasks = 20      // the newest tasks kept for each working folder
	taskFormat    = 1
)

// Saved is a task as it was saved.
type Saved struct {
	ID           string    // names the file; a task keeps it for as long as it is saved again
	Dir          string    // the working folder it belongs to
	Updated      time.Time // the last save
	FirstRequest string    // the oldest request the record keeps
	Requests     int       // the requests it covers, those left out of the record too
	Task         act.Task  // the record a brain is sent
	Watch        blend.WatchState
}

// taskFile is the file's own text.
type taskFile struct {
	Format  int              `json:"format"`
	ID      string           `json:"id"`
	Dir     string           `json:"dir"`
	Updated int64            `json:"updated"` // Unix nanoseconds
	Task    act.TaskRecord   `json:"task"`
	Watch   blend.WatchState `json:"watch"`
}

func (f taskFile) saved() Saved {
	s := Saved{ID: f.ID, Dir: f.Dir, Updated: time.Unix(0, f.Updated), FirstRequest: f.Task.First(), Requests: f.Task.Requests(), Watch: f.Watch}
	s.Task.Restore(f.Task)
	return s
}

// stamp makes the times of the saves rise within a process, whatever the
// clock does, so that the newest save is always the last one made.
var stamp atomic.Int64

func nextStamp() int64 {
	for {
		now, last := time.Now().UnixNano(), stamp.Load()
		if now <= last {
			now = last + 1
		}
		if stamp.CompareAndSwap(last, now) {
			return now
		}
	}
}

func absDir(dir string) string {
	if abs, err := filepath.Abs(dir); err == nil {
		return abs
	}
	return filepath.Clean(dir)
}

// taskFilename is the name of the file of the task id in dir: a hash of the
// folder's absolute path, then the id.
func taskFilename(dir, id string) string {
	return folderKey(dir) + "-" + id + ".json"
}

func folderKey(dir string) string {
	sum := sha256.Sum256([]byte(absDir(dir)))
	return hex.EncodeToString(sum[:6])
}

// SaveTask writes the task of the working folder dir to the state folder: the
// file of id, or a new one when id is "". The file is private (mode 0600), and
// the oldest tasks of the folder beyond maxSavedTasks are removed. w may be nil.
func SaveTask(state, dir, id string, t *act.Task, w *blend.Watch) (Saved, error) {
	return SaveTaskState(state, dir, id, t, w.State())
}

// SaveTaskState is SaveTask with the watch already as data.
func SaveTaskState(state, dir, id string, t *act.Task, ws blend.WatchState) (Saved, error) {
	if state == "" {
		return Saved{}, errors.New("no state folder")
	}
	now := nextStamp()
	if id == "" {
		id = fmt.Sprintf("%019d", now)
	}
	f := taskFile{Format: taskFormat, ID: id, Dir: absDir(dir), Updated: now, Task: t.Record(), Watch: ws}
	data, err := json.Marshal(f)
	if err != nil {
		return Saved{}, err
	}
	folder := filepath.Join(state, taskDir)
	if err := os.MkdirAll(folder, 0o700); err != nil {
		return Saved{}, err
	}
	// Written beside the file and renamed, so that a crash leaves the old file whole.
	tmp, err := os.CreateTemp(folder, ".task-*")
	if err != nil {
		return Saved{}, err
	}
	_, werr := tmp.Write(data)
	if cerr := tmp.Close(); werr == nil {
		werr = cerr
	}
	if werr == nil {
		werr = os.Rename(tmp.Name(), filepath.Join(folder, taskFilename(dir, id)))
	}
	if werr != nil {
		_ = os.Remove(tmp.Name())
		return Saved{}, werr
	}
	if all, err := ListTasks(state, dir); err == nil && len(all) > maxSavedTasks {
		for _, old := range all[maxSavedTasks:] {
			_ = os.Remove(filepath.Join(folder, taskFilename(dir, old.ID)))
		}
	}
	return f.saved(), nil
}

// ListTasks is the saved tasks of the working folder dir, the last saved first.
// A file that cannot be read, or is of another format, is left out.
func ListTasks(state, dir string) ([]Saved, error) {
	if state == "" {
		return nil, nil
	}
	folder := filepath.Join(state, taskDir)
	entries, err := os.ReadDir(folder)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	prefix, abs := folderKey(dir)+"-", absDir(dir)
	var out []Saved
	for _, e := range entries {
		if e.IsDir() || !strings.HasPrefix(e.Name(), prefix) || !strings.HasSuffix(e.Name(), ".json") {
			continue
		}
		data, err := os.ReadFile(filepath.Join(folder, e.Name()))
		if err != nil {
			continue
		}
		var f taskFile
		if json.Unmarshal(data, &f) != nil || f.Format != taskFormat || f.ID == "" || f.Dir != abs {
			continue
		}
		out = append(out, f.saved())
	}
	slices.SortFunc(out, func(a, b Saved) int {
		if c := b.Updated.Compare(a.Updated); c != 0 {
			return c
		}
		return strings.Compare(b.ID, a.ID)
	})
	return out, nil
}

// LoadTask is the task of dir that was saved last; ok is false when there is none.
func LoadTask(state, dir string) (s Saved, ok bool, err error) {
	all, err := ListTasks(state, dir)
	if err != nil || len(all) == 0 {
		return Saved{}, false, err
	}
	return all[0], true, nil
}
