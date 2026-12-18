package act

import (
	"encoding/json"
	"fmt"
	"regexp"
	"strings"

	"github.com/bmaltais/omabrain/internal/brain"
)

// repeats counts the rounds in a row that sent the same actions.
type repeats struct {
	last string
	n    int
}

// add notes the actions of a round and returns how many rounds in a row, this
// one included, sent exactly these: the same kinds with the same arguments, in
// the same order. A round with no actions is a set like any other, so a brain
// that keeps asking for another round and does nothing is caught too.
func (r *repeats) add(actions []Action) int {
	sig := signature(actions)
	if r.n > 0 && sig == r.last {
		r.n++
	} else {
		r.last, r.n = sig, 1
	}
	return r.n
}

// signature is the kinds and arguments of a set of actions, as one string.
func signature(actions []Action) string {
	var b strings.Builder
	for _, a := range actions {
		data, _ := json.Marshal(a) // an action is plain data: it always marshals
		if n, ok := a.(Native); ok {
			data = []byte(n.Call.Input) // not its id, which is new each time
		}
		b.WriteString(a.Kind())
		b.Write(data)
		b.WriteByte('\n')
	}
	return b.String()
}

// describe names a set of actions in a few words, for the loop error.
func describe(actions []Action) string {
	switch len(actions) {
	case 0:
		return "no action"
	case 1:
		return actions[0].Kind() + " " + Target(actions[0])
	}
	return fmt.Sprintf("%s %s and %d more", actions[0].Kind(), Target(actions[0]), len(actions)-1)
}

// refusalRE is the start of a refusal: an optional apology, then "I can't",
// "I won't", "I'm unable to" and so on, then a verb that means the request
// itself is declined. It is narrow on purpose: "I can't find the file" and
// "I cannot read that path" are answers about the task, not refusals.
var refusalRE = regexp.MustCompile(`(?i)^\W*(?:(?:i(?:'m| am) (?:very |really )?sorry|sorry|i apologi[sz]e|unfortunately)\W*)?(?:but )?` +
	`(?:i(?:'m| am) (?:unable|not able) to|i (?:can'?t|cannot|can not|won'?t|will not|must decline to|have to decline to)) ` +
	`(?:help|assist|comply|fulfil+|do that|do this|do so|proceed|continue with|engage)\b`)

// maxRefusalBytes is the longest text that counts as a refusal. A long answer
// that happens to begin with an apology is an explanation of the task.
const maxRefusalBytes = 600

// IsRefusalText reports whether text is a refusal: short, and it begins with
// the words of refusalRE.
func IsRefusalText(text string) bool {
	text = strings.TrimSpace(text)
	return text != "" && len(text) <= maxRefusalBytes && refusalRE.MatchString(text)
}

// refusal reports whether a reply refuses the request, in one of three narrow
// ways (docs/tool-loop.md, "Guards"):
//   - the transport says so: the claude result event's stop_reason is "refusal";
//   - the answer is valid JSON with no action, no further round, and a say that
//     IsRefusalText;
//   - the answer is not JSON at all, and its whole text IsRefusalText (a brain
//     that refuses usually forgets the protocol).
func refusal(reply brain.Reply, ans Answer, perr error) bool {
	switch {
	case reply.Format == brain.FormatNative: // plain words, and the CLI says itself when the model refused
		return reply.Refused
	case reply.Refused:
		return true
	case perr != nil:
		return IsRefusalText(reply.Text)
	}
	return len(ans.Actions) == 0 && !ans.More && IsRefusalText(ans.Say)
}
