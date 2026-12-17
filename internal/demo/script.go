package demo

import (
	"context"
	"encoding/json"
	"sync"
	"time"

	"github.com/bmaltais/omabrain/internal/brain"
)

// action is one action of the protocol (docs/tool-loop.md).
type action map[string]any

// step is one answer of the script, with what it pretends to have cost.
type step struct {
	say     string
	actions []action
	in, out int
	cost    float64
}

const done = "## Fixed\n\n" +
	"The default name in `greet.sh` was **`word`**, not `world`.\n\n" +
	"1. `greet` with no name now says hello to the world.\n" +
	"2. All 13 cases of `./test.sh` pass, and the fix is committed.\n\n" +
	"```sh\n" +
	"for name in Ada Grace; do\n" +
	"\tgreet \"$name\"\t# one line each\n" +
	"done\n" +
	"```\n\n" +
	"| Call | Before | After |\n" +
	"|---|---|---|\n" +
	"| `greet` | Hello, word | Hello, world |\n" +
	"| `greet Ada` | Hello, Ada | Hello, Ada |\n\n" +
	"`NOTES.md` is new and left for you to commit."

// steps is the one turn of the script.
func steps() []step {
	return []step{
		{say: "I'll read the code first.", in: 3120, out: 96, cost: 0.0042, actions: []action{
			{"kind": "read", "path": "greet.sh"},
			{"kind": "search", "pattern": "greet"},
		}},
		{say: "Now the test, to see it fail.", in: 3560, out: 58, cost: 0.0047, actions: []action{
			{"kind": "run", "cmd": "./test.sh"},
		}},
		{say: "The default name is `word`. I'll fix it, run the test again and commit.", in: 4210, out: 231, cost: 0.0061, actions: []action{
			{"kind": "edit", "path": "greet.sh", "old": "${1:-word}", "new": "${1:-world}"},
			{"kind": "run", "cmd": "./test.sh"},
			{"kind": "run", "cmd": "git commit -q -a -m 'Fix the default greeting' && git log --oneline | wc -l"},
			{"kind": "write", "path": "NOTES.md", "text": "# Notes\n\n`greet` with no name says hello to the world.\n"},
		}},
		{say: done, in: 4890, out: 204, cost: 0.0068},
	}
}

// script is what both brains answer from. It plays one turn: claude's first
// call fails on a rate limit, so the turn falls back, and the answers follow.
// A later turn, or a call past the last answer, gets "end of demo".
type script struct {
	mu      sync.Mutex
	session string // the turn the script plays
	limited bool   // the rate limit was given
	left    []step
}

func newScript() *script { return &script{left: steps()} }

func (s *script) next(name, session string) (step, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.session == "" {
		s.session = session
	}
	if session != s.session || len(s.left) == 0 {
		return step{say: "end of demo"}, nil
	}
	if name == "claude" && !s.limited {
		s.limited = true
		return step{}, &brain.DownError{Brain: name, Reason: "rate limited"}
	}
	next := s.left[0]
	s.left = s.left[1:]
	return next, nil
}

// fake is a brain that answers from the script.
type fake struct {
	name, model string
	think       time.Duration
	script      *script
}

func (f *fake) Ask(ctx context.Context, req brain.Request) (brain.Reply, error) {
	select {
	case <-ctx.Done():
		return brain.Reply{}, ctx.Err()
	case <-time.After(f.think):
	}
	s, err := f.script.next(f.name, req.Session)
	if err != nil {
		return brain.Reply{}, err
	}
	answer := map[string]any{"say": s.say}
	if len(s.actions) > 0 {
		answer["actions"], answer["more"] = s.actions, true
	}
	text, err := json.Marshal(answer)
	if err != nil {
		return brain.Reply{}, err
	}
	return brain.Reply{Text: string(text), Model: f.model, TokensIn: s.in, TokensOut: s.out, CostUSD: s.cost}, nil
}
