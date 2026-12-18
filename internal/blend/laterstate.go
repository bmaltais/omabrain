package blend

// The part of a Watch that a saved task keeps (docs/terminal.md, "Session
// resume"): the turn that still waits for its evidence, so that a build or a
// revert after the person comes back is still told to the outcome log.

// maxStateFiles is the most files a turn may have changed for it to be saved:
// a larger one is dropped, because the saved task stays small. Its later
// evidence is then not written, which is what it would be without the resume.
const maxStateFiles = 64

// WatchState is the saved form of a Watch.
type WatchState struct {
	Pending []FollowedState `json:"pending,omitempty"`
}

// FollowedState is a turn that waits for its evidence, as it is saved.
type FollowedState struct {
	ID      string            `json:"id"`
	Dir     string            `json:"dir"`
	Before  map[string]string `json:"before"` // each file it changed (absolute path): its hash before the turn
	Checked bool              `json:"checked,omitempty"`
	Built   bool              `json:"built,omitempty"`
}

// State is the watch as it can be saved. A nil Watch has none.
func (w *Watch) State() WatchState {
	if w == nil {
		return WatchState{}
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	var s WatchState
	for _, f := range w.pending {
		if len(f.before) == 0 || len(f.before) > maxStateFiles {
			continue
		}
		before := make(map[string]string, len(f.before))
		for p, h := range f.before {
			before[p] = h
		}
		s.Pending = append(s.Pending, FollowedState{ID: f.id, Dir: f.dir, Before: before, Checked: f.checked, Built: f.built})
	}
	return s
}

// Restore makes the watch follow what s says, in place of what it followed
// (a resumed task). The brain that answered last is forgotten: its prompt
// cache is cold by now, and it may be gone.
func (w *Watch) Restore(s WatchState) {
	if w == nil {
		return
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	w.pending, w.last = nil, ""
	for _, f := range s.Pending {
		if f.ID == "" || len(f.Before) == 0 || len(f.Before) > maxStateFiles {
			continue
		}
		before := make(map[string]string, len(f.Before))
		for p, h := range f.Before {
			before[p] = h
		}
		w.pending = append(w.pending, &followed{id: f.ID, dir: f.Dir, before: before, checked: f.Checked, built: f.Built})
	}
}
