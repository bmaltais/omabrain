package act

import (
	"context"

	"github.com/bmaltais/omabrain/internal/brain"
)

// ChildKind says what a ChildEvent tells of a routed child turn (a subagent).
type ChildKind int

const (
	ChildStart  ChildKind = iota // the child began: Name, Desc, Task, Cancel
	ChildPick                    // the child's chooser gave a brain: Pick
	ChildRound                   // a round of the child finished: Round
	ChildSay                     // the words the child's brain has said so far: Text
	ChildThink                   // a piece of the child's thinking: Text
	ChildAction                  // an action of the child is about to run: Action
	ChildTool                    // a call the child's native brain runs: Tool
	ChildDone                    // the child ended: Result
)

// ChildEvent is what Loop.OnChild hears of a child turn, so that a terminal can
// show the child as it runs. ID names the child within its parent's turn.
type ChildEvent struct {
	ID   int
	Kind ChildKind
	// ChildStart: the agent's name ("" for none), its description and the task
	// it was given. Cancel stops the child alone.
	Name, Desc, Task string
	Cancel           context.CancelFunc
	Pick             Pick
	Round            Round
	Text             string
	Action           Action
	Tool             Result
	Result           *brain.SubagentResult
}
