package blend

import (
	"errors"
	"fmt"
	"slices"

	"github.com/bmaltais/omabrain/internal/brain"
	"github.com/bmaltais/omabrain/internal/route"
)

// The tools-off check of an arm (docs/brains.md, "Why the tools stay off")
// asks the model, so it takes seconds to a minute. A turn never waits on it
// when another arm is checked: an arm with no verdict is left out of the pick,
// its check runs in the background, and the arm is a candidate from the next
// turn. Checks run one at a time, in the order they were asked, and a turn
// that has nothing else to use moves its arm to the front.

// probeJob is one queued or running check.
type probeJob struct {
	a    arm
	done chan struct{} // closed when the check has ended
}

// prober is the queue of the checks of a Set. The zero value is ready.
type prober struct {
	queue   []*probeJob
	flight  map[gateKey]*probeJob // queued or running
	running bool
	notes   struct{ info, warn func(string) }
}

// Notes sets where the checks tell what a person should know: info for what is
// going on, warn for what is wrong. A nil function is silent.
func (s *Set) Notes(info, warn func(string)) {
	s.pm.Lock()
	defer s.pm.Unlock()
	s.probes.notes.info, s.probes.notes.warn = info, warn
}

// Close stops the checks and waits for the processes they started to end. A
// Set that is closed starts no more.
func (s *Set) Close() {
	s.stop()
	s.wg.Wait()
}

// enqueue asks for the check of a, behind the ones already asked for, or in
// front of them. A check that is already asked for is not asked again; it is
// moved to the front when front is set.
func (s *Set) enqueue(a arm, front bool) <-chan struct{} {
	if s.life.Err() != nil { // closed: nothing will run it
		done := make(chan struct{})
		close(done)
		return done
	}
	s.pm.Lock()
	defer s.pm.Unlock()
	p := &s.probes
	if p.flight == nil {
		p.flight = map[gateKey]*probeJob{}
	}
	if j, ok := p.flight[a.key()]; ok {
		if i := slices.Index(p.queue, j); front && i > 0 {
			p.queue = slices.Insert(slices.Delete(p.queue, i, i+1), 0, j)
		}
		return j.done
	}
	j := &probeJob{a: a, done: make(chan struct{})}
	p.flight[a.key()] = j
	if front {
		p.queue = slices.Insert(p.queue, 0, j)
	} else {
		p.queue = append(p.queue, j)
	}
	if !p.running {
		p.running = true
		s.wg.Add(1)
		go s.work()
	}
	return j.done
}

// work runs the queued checks one at a time until none is left.
func (s *Set) work() {
	defer s.wg.Done()
	for {
		s.pm.Lock()
		p := &s.probes
		if len(p.queue) == 0 || s.life.Err() != nil {
			for _, j := range p.queue {
				s.finishLocked(j)
			}
			p.queue, p.running = nil, false
			s.pm.Unlock()
			return
		}
		j := p.queue[0]
		p.queue = p.queue[1:]
		s.pm.Unlock()
		s.run(j)
		s.finish(j)
	}
}

func (s *Set) finish(j *probeJob) {
	s.pm.Lock()
	defer s.pm.Unlock()
	s.finishLocked(j)
}

func (s *Set) finishLocked(j *probeJob) {
	delete(s.probes.flight, j.a.key())
	close(j.done)
}

func (s *Set) tell(warn bool, text string) {
	s.pm.Lock()
	f := s.probes.notes.info
	if warn {
		f = s.probes.notes.warn
	}
	s.pm.Unlock()
	if f != nil {
		f(text)
	}
}

// run asks the model the questions of one arm and keeps the verdict in the
// gate and in the cache. A check that cannot run is no verdict (the arm stays
// in); one that ran out of time is held out of the session and not cached.
func (s *Set) run(j *probeJob) {
	a, g := j.a, j.a.snap.tools
	g.mu.Lock()
	_, known := g.verdicts[a.key()]
	g.mu.Unlock()
	if known { // an earlier job of the arm ended between its lookup and its queueing
		return
	}
	name := armName(a.name, a.model)
	s.tell(false, fmt.Sprintf("checking %s in the background (first use with CLI %s)", name, brain.VersionNumber(a.version)))
	v, err := a.tc.ProbeTools(s.life, a.model)
	switch {
	case err == nil:
		if cerr := s.cache().Store(a.exe, g.cacheModel(a.name, a.model), a.version, a.tc.Lock(), v, s.opt.Now()); cerr != nil {
			s.tell(true, "tool check cache: "+cerr.Error())
		}
		g.set(a.key(), gateEntry{armChecked, v})
		if !v.OK {
			s.tell(true, fmt.Sprintf("%s left out: its tools are not off (%s)", name, v.Reason))
		}
	case s.life.Err() != nil: // the session ended
	case errors.Is(err, brain.ErrProbeTimeout):
		g.set(a.key(), gateEntry{state: armHeld})
		s.tell(true, name+" left out: its tools-off check ran out of time (it is tried again in the next session)")
	default:
		g.set(a.key(), gateEntry{state: armUnverified})
	}
}

// Warmup checks the arms that have no verdict yet, one after another in the
// background, after the first discovery. It is for the terminal: a request
// that is run once (-p) never calls it. Close stops it.
func (s *Set) Warmup() {
	s.wg.Add(1)
	go func() {
		defer s.wg.Done()
		if s.Wait(s.life) != nil {
			return
		}
		snap := s.current()
		for _, spec := range snap.specs {
			for _, m := range armModels(snap.candidate(spec)) {
				a, ok := s.lookup(s.life, snap, spec.Name, m)
				if !ok || a.state != armUnknown {
					continue
				}
				select {
				case <-s.enqueue(a, false):
				case <-s.life.Done():
					return
				}
			}
		}
	}()
}

// armModels are the models a candidate's arms run on: its list, else its
// default model alone.
func armModels(c route.Candidate) []string {
	if len(c.Models) > 0 {
		return c.Models
	}
	return []string{c.Model}
}
