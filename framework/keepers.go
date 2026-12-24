package binnenkern

import (
	"fmt"
	"slices"
)

// Keeper names who may change the records of a list that others only use, such
// as an open channel or a shared folder. Whoever may edit the list still needs
// to be one of them. Administrators change everything.
type Keeper struct {
	// Person is a link to the user who looks after the record.
	Person string `json:"Person,omitempty"`
	// Members lets everybody in the group of the record change it. See Circles.
	Members bool `json:"Members,omitempty"`
	// Roles change every record of the list.
	Roles []string `json:"Roles,omitempty"`
	// Explanation says it in the words of the screen.
	Explanation string
}

func (a *Engine) checkKeepers() error {
	for route, k := range a.config.Keepers {
		r := a.resource(route)
		if r == nil || a.isLine(route) || k.Explanation == "" || k.Person == "" && !k.Members {
			return fmt.Errorf("invalid keeper of %s", route)
		}
		if f := r.field(k.Person); k.Person != "" && (f == nil || f.Ref != a.config.IdentityResource || f.Ref == "" || f.protected()) {
			return fmt.Errorf("the keeper of %s needs a link to a user", route)
		}
		if home, _ := a.circleOf(route); k.Members && home == "" {
			return fmt.Errorf("the keepers of %s need a circle", route)
		}
		for _, role := range k.Roles {
			if _, ok := a.config.Policies[role]; !ok {
				return fmt.Errorf("unknown role %s keeps %s", role, route)
			}
		}
	}
	return nil
}

// mayKeep tells whether the caller is one of those who may change a record.
func (a *Engine) mayKeep(s *State, route string, x Row) bool {
	k, ok := a.config.Keepers[route]
	if _, bound := a.config.Policies[a.actor.Role]; !ok || !bound || slices.Contains(k.Roles, a.actor.Role) {
		return true
	}
	r := a.main().resource(route)
	if f := r.field(k.Person); f != nil && a.actor.User > 0 && num(x[f.Key]) == a.actor.User {
		return true
	}
	if !k.Members {
		return false
	}
	home, link := a.circleOf(route)
	at := x["id"]
	if home != route {
		at = x[r.field(link).Key]
	}
	return a.member(s, home, num(at), a.actor.User)
}

// byKeeper refuses a change by somebody who only uses the record. Nobody puts one
// into a group of others either.
func (a *Engine) byKeeper(s *State, r Resource, before, x Row, create bool) error {
	k, ok := a.config.Keepers[r.Route]
	if !ok {
		return nil
	}
	home, _ := a.circleOf(r.Route)
	inGroup := k.Members && home != r.Route
	if !create && !a.mayKeep(s, r.Route, before) || inGroup && !a.mayKeep(s, r.Route, x) {
		return refused{forbidden, k.Explanation}
	}
	return nil
}
