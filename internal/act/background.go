package act

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"time"
)

// A subagent action does not hold the loop: it starts the child and returns at
// once, and the child's summary comes back with the results of a later round
// (record.note). The turn does not end while a child runs: a round with no
// action waits for a child to finish or for a line the person typed.

// jobPoll is how often a waiting loop looks for a typed line.
const jobPoll = 250 * time.Millisecond

type job struct {
	n   int
	act Subagent
	res Result
}

// jobs are the children a turn started and has not yet been told of.
type jobs struct {
	ctx     context.Context
	cancel  context.CancelFunc
	wg      sync.WaitGroup
	mu      sync.Mutex
	started int
	pending int
	done    []job
	ready   chan struct{} // a child finished: cap 1
}

func newJobs(ctx context.Context) *jobs {
	ctx, cancel := context.WithCancel(ctx)
	return &jobs{ctx: ctx, cancel: cancel, ready: make(chan struct{}, 1)}
}

// stop ends the children that still run and waits for them.
func (j *jobs) stop() {
	j.cancel()
	j.wg.Wait()
}

func (j *jobs) waiting() int {
	j.mu.Lock()
	defer j.mu.Unlock()
	return j.pending + len(j.done) // a child that ended and is not yet told of counts
}

// start runs a subagent action in the background. An action that cannot start
// (no prompt, no child runner) fails at once, as it did inline.
func (j *jobs) start(l *Loop, a Subagent) Result {
	if strings.TrimSpace(a.Prompt) == "" || l.OnSubagent == nil || l.InlineSubagents {
		return l.execute(j.ctx, a)
	}
	j.mu.Lock()
	j.started++
	j.pending++
	n := j.started
	j.mu.Unlock()
	j.wg.Add(1)
	go func() {
		defer j.wg.Done()
		res := l.execute(j.ctx, a)
		j.mu.Lock()
		j.pending--
		j.done = append(j.done, job{n, a, res})
		j.mu.Unlock()
		select {
		case j.ready <- struct{}{}:
		default:
		}
	}()
	return Result{Action: a, Output: fmt.Sprintf("subagent %d started in the background: its summary arrives in a later round. Go on with other work; when you have none, answer and it is waited for.", n)}
}

// finished takes the children that ended since the last call.
func (j *jobs) finished() []job {
	j.mu.Lock()
	defer j.mu.Unlock()
	out := j.done
	j.done = nil
	return out
}

// text is what the brain is told of a finished child.
func (b job) text() string {
	head := fmt.Sprintf("Subagent %d", b.n)
	if b.act.Description != "" {
		head += " (" + b.act.Description + ")"
	}
	if b.res.Subagent != nil {
		return childFeed(head, b.res.Subagent)
	}
	return head + " failed: " + b.res.Err
}

// wait blocks until a child ends, the poll time passes, or ctx is done.
func (j *jobs) wait(ctx context.Context) {
	t := time.NewTimer(jobPoll)
	defer t.Stop()
	select {
	case <-j.ready:
	case <-t.C:
	case <-ctx.Done():
	}
}
