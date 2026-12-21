package retro

import (
	"cmp"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
)

// Prompt is the system text of the retro call.
//
//go:embed prompt.md
var Prompt string

const (
	mostProposals = 5   // kept, as the prompt asks
	fieldRunes    = 600 // of one field of a proposal
)

var (
	proposalKinds = []string{"tool", "skill", "rule", "fix"}
	turnName      = regexp.MustCompile(`\bt[0-9]+\b`)
)

// Proposal is one change the brain proposes. Turns are transcript names.
type Proposal struct {
	Kind, Title, Cue, Lesson, Cut string
	Turns                         []string
	Sequence, RoundsSaved         string
}

// Dropped counts the proposals that were left out, by why.
type Dropped struct{ NoEvidence, UnknownTurn, Incomplete, NoCut, Extra int }

// Checked is the answer after the check.
type Checked struct {
	Proposals []Proposal
	Dropped   Dropped
	Note      string
	Named     []string // "t1 = TURN" for each name of the digest the kept text uses
}

// answerObject is the last JSON object of text that holds "proposals", "" when
// there is none. Words, fences and braces around it are passed over: nothing of
// an answer is ever run, so it can be read more freely than an action answer
// (brain.AnswerJSON).
func answerObject(text string) string {
	found := ""
	for i := 0; i < len(text); {
		at := strings.IndexByte(text[i:], '{')
		if at < 0 {
			break
		}
		i += at
		dec := json.NewDecoder(strings.NewReader(text[i:]))
		var fields map[string]json.RawMessage
		if dec.Decode(&fields) != nil {
			i++
			continue
		}
		end := i + int(dec.InputOffset())
		if _, ok := fields["proposals"]; ok {
			found = text[i:end]
		}
		i = end
	}
	return found
}

// Check reads the answer of the brain and keeps the first proposals that hold:
// a known kind, a cue and a lesson, evidence that names only turns of the
// digest (ids, as Digest gives them), and for a rule what it cuts. Every field is made plain text on one
// line, since the answer is written after untrusted text. What a proposal says
// of files or facts is not checked.
func Check(answer string, ids map[string]string) (Checked, error) {
	obj := answerObject(answer)
	if obj == "" {
		return Checked{}, errors.New(`the answer holds no JSON object with "proposals"`)
	}
	var got struct {
		Proposals *[]json.RawMessage
		Note      string
	}
	if err := json.Unmarshal([]byte(obj), &got); err != nil {
		return Checked{}, fmt.Errorf("the answer is not the JSON asked for: %w", err)
	}
	if got.Proposals == nil {
		return Checked{}, errors.New(`the answer has no "proposals" list`)
	}
	field := func(s string) string { return cut(oneLine(s), fieldRunes) }
	out := Checked{Note: field(got.Note)}
	for _, raw := range *got.Proposals {
		var p struct {
			Kind, Title, Cue, Lesson, Cut string
			Evidence                      struct {
				Turns       []any
				Sequence    string
				RoundsSaved any `json:"rounds_saved"`
			}
		}
		if json.Unmarshal(raw, &p) != nil { // one of a wrong shape does not lose the others
			out.Dropped.Incomplete++
			continue
		}
		keep := Proposal{Kind: field(p.Kind), Title: field(p.Title), Cue: field(p.Cue), Lesson: field(p.Lesson), Cut: field(p.Cut),
			Sequence: field(p.Evidence.Sequence)}
		if p.Evidence.RoundsSaved != nil {
			keep.RoundsSaved = field(fmt.Sprint(p.Evidence.RoundsSaved))
		}
		unknown := false
		for _, v := range p.Evidence.Turns {
			name, _ := v.(string) // a number names no turn
			id, ok := ids[strings.TrimSpace(name)]
			unknown = unknown || !ok
			if ok && !slices.Contains(keep.Turns, id) {
				keep.Turns = append(keep.Turns, id)
			}
		}
		switch {
		case !slices.Contains(proposalKinds, keep.Kind) || keep.Cue == "" || keep.Lesson == "":
			out.Dropped.Incomplete++
		case unknown:
			out.Dropped.UnknownTurn++
		case len(keep.Turns) == 0:
			out.Dropped.NoEvidence++
		case keep.Kind == "rule" && keep.Cut == "":
			out.Dropped.NoCut++
		case len(out.Proposals) == mostProposals:
			out.Dropped.Extra++
		default:
			out.Proposals = append(out.Proposals, keep)
		}
	}
	text := out.Note
	for _, p := range out.Proposals {
		text += " " + strings.Join([]string{p.Title, p.Cue, p.Lesson, p.Cut, p.Sequence, p.RoundsSaved}, " ")
	}
	used := turnName.FindAllString(text, -1)
	slices.SortFunc(used, func(a, b string) int { return cmp.Or(cmp.Compare(len(a), len(b)), strings.Compare(a, b)) })
	for _, name := range slices.Compact(used) {
		if id, ok := ids[name]; ok {
			out.Named = append(out.Named, name+" = "+id)
		}
	}
	return out, nil
}
