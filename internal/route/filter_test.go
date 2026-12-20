package route

import "testing"

// A candidate whose arms are a filter (Candidate.Only, set for a turn with a
// class or "local") is never run on a model outside them: not by a role's pin
// of brain and model, and not by a fallback brain's default model.
func TestAFilteredCandidateKeepsTheTurnInsideItsArms(t *testing.T) {
	arms := []string{"haiku", "sonnet"}
	t.Run("a role's pinned model outside the arms is left to the router", func(t *testing.T) {
		i := in([]Candidate{{Name: "multi", Model: "sonnet", Models: arms, Only: true}})
		i.Roles = map[string]Pin{"chat": {Brain: "multi", Model: "opus"}}
		got, err := Pick(i)
		if err != nil || got.Brain != "multi" || got.Why != "pinned" || (got.Model != "haiku" && got.Model != "sonnet") {
			t.Errorf("got %+v, %v: want multi on one of its arms", got, err)
		}
	})
	t.Run("a pinned model inside the arms is kept", func(t *testing.T) {
		i := in([]Candidate{{Name: "multi", Model: "sonnet", Models: arms, Only: true}})
		i.Roles = map[string]Pin{"chat": {Brain: "multi", Model: "haiku"}}
		if got, err := Pick(i); err != nil || got.Model != "haiku" {
			t.Errorf("got %+v, %v: want haiku", got, err)
		}
	})
	t.Run("an unfiltered candidate keeps a pinned model off its arms", func(t *testing.T) {
		i := in([]Candidate{{Name: "multi", Model: "sonnet", Models: arms}})
		i.Roles = map[string]Pin{"chat": {Brain: "multi", Model: "opus"}}
		if got, err := Pick(i); err != nil || got.Model != "opus" {
			t.Errorf("got %+v, %v: want opus, as before", got, err)
		}
	})
	t.Run("a fallback brain whose default is outside the arms draws among them", func(t *testing.T) {
		i := in([]Candidate{{Name: "pinned", Blocked: true}, {Name: "fb", Model: "auto", Models: arms, Only: true}})
		i.Roles = map[string]Pin{"chat": {Brain: "pinned", Fallback: []string{"fb"}}}
		got, err := Pick(i)
		if err != nil || got.Brain != "fb" || got.Why != "fallback" || (got.Model != "haiku" && got.Model != "sonnet") {
			t.Errorf("got %+v, %v: want fb on one of its arms, not its default", got, err)
		}
	})
	t.Run("a fallback brain whose default is an arm keeps it", func(t *testing.T) {
		i := in([]Candidate{{Name: "pinned", Blocked: true}, {Name: "fb", Model: "sonnet", Models: arms, Only: true}})
		i.Roles = map[string]Pin{"chat": {Brain: "pinned", Fallback: []string{"fb"}}}
		if got, err := Pick(i); err != nil || got.Brain != "fb" || got.Model != "" {
			t.Errorf("got %+v, %v: want fb on its default", got, err)
		}
	})
	t.Run("an unfiltered fallback brain runs on its default model", func(t *testing.T) {
		i := in([]Candidate{{Name: "pinned", Blocked: true}, {Name: "fb", Model: "auto", Models: arms}})
		i.Roles = map[string]Pin{"chat": {Brain: "pinned", Fallback: []string{"fb"}}}
		if got, err := Pick(i); err != nil || got.Brain != "fb" || got.Model != "" {
			t.Errorf("got %+v, %v: want fb on its default, as before", got, err)
		}
	})
}
