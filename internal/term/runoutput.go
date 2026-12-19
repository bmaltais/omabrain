package term

import "sync"

const maxLiveRunBytes = 8 << 10

// runTail keeps a small, concurrency-safe preview while a command runs.
type runTail struct {
	mu sync.Mutex
	b  []byte
}

func (t *runTail) append(p []byte) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.b = append(t.b, p...)
	if over := len(t.b) - maxLiveRunBytes; over > 0 {
		t.b = append(t.b[:0], t.b[over:]...)
	}
}

func (t *runTail) reset() {
	t.mu.Lock()
	t.b = nil
	t.mu.Unlock()
}

func (t *runTail) text() string {
	t.mu.Lock()
	defer t.mu.Unlock()
	return string(t.b)
}
