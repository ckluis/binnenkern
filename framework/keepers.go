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
	// Inside keeps the person one of the group: they have to be in it, and as
	// long as they are, nobody else passes the record on. Not an administrator
	// either, who can take them out first, for everybody to see.
	Inside bool `json:"Inside,omitempty"`
	// Before is an optional link to a user for Inside. The framework keeps there
	// from whom somebody else took the record. Once that person is back in the
	// group, they change it as before and can take it back.
	Before string `json:"Before,omitempty"`
	// Adds holds them to new records as well, such as the shifts of a team.
	Adds bool `json:"Adds,omitempty"`
	// Actions are open to whoever has them, such as taking a free shift. Their
	// own scope and gates decide about them.
	Actions []string `json:"Actions,omitempty"`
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
		if _, circle := a.config.Circles[route]; k.Inside && (!circle || k.Person == "") {
			return fmt.Errorf("the keeper of %s can only be inside a circle", route)
		}
		if f := r.field(k.Before); k.Before != "" && (!k.Inside || f == nil || k.Before == k.Person || f.Ref != a.config.IdentityResource || !f.Optional || f.protected() || f.Default != nil || f.Formula != "" || f.From != "") {
			return fmt.Errorf("the keepers of %s need another optional link to a user for who kept it before", route)
		}
		for _, role := range k.Roles {
			if _, ok := a.config.Policies[role]; !ok {
				return fmt.Errorf("unknown role %s keeps %s", role, route)
			}
		}
		for _, name := range k.Actions {
			if d, ok := a.config.Actions[name]; !ok || d.Resource != route {
				return fmt.Errorf("unknown action %s on %s", name, route)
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
	for _, name := range []string{k.Person, k.Before} {
		if f := r.field(name); f != nil && a.actor.User > 0 && num(x[f.Key]) == a.actor.User && (!k.Inside || a.member(s, route, num(x["id"]), a.actor.User)) {
			return true
		}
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

// addsAsKeeper refuses a record in a place that somebody else looks after. It
// runs once the record knows who that is.
func (a *Engine) addsAsKeeper(s *State, r Resource, before, x Row, create bool, action string) error {
	k, ok := a.config.Keepers[r.Route]
	if !ok || !k.Adds || slices.Contains(k.Actions, action) || action == swapAction {
		return nil
	}
	// A record that moves to another place needs its keeper there too.
	moved := k.Person != "" && before[r.field(k.Person).Key] != x[r.field(k.Person).Key]
	if (create || moved) && !a.mayKeep(s, r.Route, x) {
		return refused{forbidden, k.Explanation}
	}
	return nil
}

// byKeeper refuses a change by somebody who only uses the record. Nobody puts one
// into a group of others either.
func (a *Engine) byKeeper(s *State, r Resource, before, x Row, create bool, action string) error {
	k, ok := a.config.Keepers[r.Route]
	if !ok || slices.Contains(k.Actions, action) || action == swapAction {
		return nil
	}
	taken := ""
	if k.Before != "" {
		if taken = r.field(k.Before).Key; before[taken] != x[taken] {
			return refused{forbidden, "Nobody writes down who looked after this before. It follows by itself"}
		}
	}
	home, _ := a.circleOf(r.Route)
	inGroup := k.Members && home != r.Route
	if !create && !a.mayKeep(s, r.Route, before) || inGroup && !a.mayKeep(s, r.Route, x) {
		return refused{forbidden, k.Explanation}
	}
	if !k.Inside || create {
		return nil // whoever is named comes in, see joins
	}
	key := r.field(k.Person).Key
	was, now := num(before[key]), num(x[key])
	if was == now {
		return nil
	}
	back := taken != "" && a.actor.User > 0 && num(before[taken]) == a.actor.User
	if was > 0 && was != a.actor.User && !back && a.member(s, r.Route, num(x["id"]), was) {
		return refused{forbidden, "Whoever looks after this passes it on. An administrator can do so once they are no longer in it."}
	}
	if now > 0 && !a.member(s, r.Route, num(x["id"]), now) {
		return refused{forbidden, "Whoever looks after this has to be in it. Let them in first."}
	}
	if taken != "" {
		if now > 0 && now == num(before[taken]) {
			x[taken] = nil
		} else if was > 0 && was != a.actor.User && num(before[taken]) == 0 {
			x[taken] = float64(was)
		}
	}
	return nil
}
