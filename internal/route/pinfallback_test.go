package route

import "testing"

// A blocked pin with no fallback list is not a draw: the router takes the turn,
// and the pick says so as "fallback".
func TestAPinTheRouterCannotHonourIsAFallback(t *testing.T) {
	i := in([]Candidate{{Name: "pinned", Blocked: true}, {Name: "best"}})
	i.Role = "chat"
	i.Roles = map[string]Pin{"chat": {Brain: "pinned"}}
	got, err := Pick(i)
	if err != nil || got.Brain != "best" || got.Why != "fallback" {
		t.Fatalf("got %+v, %v: a blocked pin with no list is a fallback the router took", got, err)
	}
}
