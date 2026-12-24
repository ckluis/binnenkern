package binnenkern

import (
	"slices"
	"testing"
)

// Hiding a field from everybody leaves alone a role that reads the list on its
// own terms, also where the others read only what they belong to.
func TestEveryoneInsideKeepsOwnTerms(t *testing.T) {
	c := Config{
		Policies: map[string]Policy{"staff": {Shared: []string{"jobs"}}, "guest": {Shared: []string{"users"}}},
		Everyone: &Policy{Inside: []string{"jobs"}, Hidden: map[string][]string{"jobs": {"job_pay"}}},
	}
	c.everyone()
	if p := c.Policies["staff"]; len(p.Hidden["jobs"]) != 0 || len(p.Inside) != 0 {
		t.Error("staff", p.Hidden, p.Inside)
	}
	if p := c.Policies["guest"]; !slices.Equal(p.Hidden["jobs"], []string{"job_pay"}) || !slices.Equal(p.Inside, []string{"jobs"}) {
		t.Error("guest", p.Hidden, p.Inside)
	}
}
