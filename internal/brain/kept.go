package brain

import (
	"crypto/rand"
	"fmt"
	"os"
)

// keptDir is the call folder of a CLI that ends after each answer but keeps its
// conversation in a saved session (Profile.ResumeArgv): the folder holds the
// CLI's private home with the session, so it outlives each round's process and
// goes at the end of the turn (Release), on a failure, or when the record no
// longer extends what the session saw. Like a live process, it is a cache of
// the task record and never the truth.
type keptDir struct {
	dir  string
	id   string    // the session id omabrain gave the CLI
	key  string    // the command line it started with, less the session words
	seen []Message // the messages it has taken, and its own answers
}

// remove deletes the folder. It is safe on nil.
func (k *keptDir) remove() {
	if k != nil {
		_ = os.RemoveAll(k.dir)
	}
}

func (b *AgentCLI) takeKept(session string) *keptDir {
	b.mu.Lock()
	defer b.mu.Unlock()
	k := b.kept[session]
	delete(b.kept, session)
	return k
}

func (b *AgentCLI) putKept(session string, k *keptDir) {
	b.mu.Lock()
	if b.kept == nil {
		b.kept = map[string]*keptDir{}
	}
	old := b.kept[session]
	b.kept[session] = k
	b.mu.Unlock()
	if old != nil && old != k {
		old.remove()
	}
}

// newSessionID is a random version 4 UUID, the form the CLI takes for a session.
func newSessionID() string {
	var b [16]byte
	_, _ = rand.Read(b[:])
	b[6], b[8] = b[6]&0x0f|0x40, b[8]&0x3f|0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:])
}
