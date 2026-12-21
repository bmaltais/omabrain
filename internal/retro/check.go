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
	mostProposals = 20  // more than the 5 asked for is not read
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
type Dropped struct{ NoEvidence, UnknownTurn, Incomplete int }

// Checked is the answer after the check.
type Checked struct {
	Proposals []Proposal
	Dropped   Dropped
	Note      string
	Named     []string // "t1 = TURN" for each name of the digest the kept text uses
}

// Check reads the answer of the brain and keeps the proposals that hold: a
// known kind, a cue and a lesson, and evidence that names only turns of the
// digest (ids, as Digest gives them). Every field is made plain text on one
// line, since the answer is written after untrusted text. What a proposal says
// of files or facts is not checked.
func Check(answer string, ids map[string]string) (Checked, error) {
	from, to := strings.IndexByte(answer, '{'), strings.LastIndexByte(answer, '}')
	if from < 0 || to < from {
		return Checked{}, errors.New("the answer holds no JSON object")
	}
	var got struct {
		Proposals *[]struct {
			Kind, Title, Cue, Lesson, Cut string
			Evidence                      struct {
				Turns       []string
				Sequence    string
				RoundsSaved any `json:"rounds_saved"`
			}
		}
		Note string
	}
	if err := json.Unmarshal([]byte(answer[from:to+1]), &got); err != nil {
		return Checked{}, fmt.Errorf("the answer is not the JSON asked for: %w", err)
	}
	if got.Proposals == nil {
		return Checked{}, errors.New(`the answer has no "proposals" list`)
	}
	field := func(s string) string { return cut(oneLine(s), fieldRunes) }
	out := Checked{Note: field(got.Note)}
	for _, p := range (*got.Proposals)[:min(len(*got.Proposals), mostProposals)] {
		keep := Proposal{Kind: field(p.Kind), Title: field(p.Title), Cue: field(p.Cue), Lesson: field(p.Lesson), Cut: field(p.Cut),
			Sequence: field(p.Evidence.Sequence)}
		if p.Evidence.RoundsSaved != nil {
			keep.RoundsSaved = field(fmt.Sprint(p.Evidence.RoundsSaved))
		}
		unknown := false
		for _, name := range p.Evidence.Turns {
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
