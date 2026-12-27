package binnenkern

import (
	"fmt"
	"maps"
	"slices"
	"strings"
)

// People ties the users of an application to records about them, such as
// employees, and says who manages whom. Policies and actions can build on it.
type People struct {
	Resource, User, Manager string
}

// Near lets a role see records because of who they are about. Field links to a
// person or a user. Reach is self for records about the caller, and team for
// those and everyone below the caller, at any distance. Scope limits it to the
// records in a view, such as payslips that are final.
type Near struct {
	Field, Reach string
	Scope        string `json:"Scope,omitempty"`
	// Others is a view for the records of the people below the caller. Their
	// own records do not have to be in it.
	Others string `json:"Others,omitempty"`
}

const (
	reachSelf = "self"
	reachTeam = "team"
)

// Above keeps an action for whoever manages the person a record is about, or
// stands higher still. Nobody decides on a record about themselves. Also names
// roles that can stand in, such as personnel.
type Above struct {
	Person string
	Also   []string `json:"Also,omitempty"`
}

// sees tells whether a role reads any record of a resource.
func (p Policy) sees(route string) bool {
	return slices.Contains(p.Shared, route) || p.Owner[route] != "" || p.Near[route].Field != "" || slices.Contains(p.Inside, route)
}

func (a *Engine) checkPeople() error {
	p := a.config.People
	if p != nil {
		r := a.resource(p.Resource)
		if r == nil || a.isLine(p.Resource) || a.config.IdentityResource == "" || p.Resource == a.config.IdentityResource {
			return fmt.Errorf("people need a resource of their own")
		}
		if f := r.field(p.User); f == nil || f.Ref != a.config.IdentityResource || !f.Unique || !f.Optional || f.protected() {
			return fmt.Errorf("people need an optional, unique link to a user")
		}
		if f := r.field(p.Manager); f == nil || f.Ref != p.Resource || !f.Optional || f.protected() {
			return fmt.Errorf("people need an optional link to their manager")
		}
	}
	for role, policy := range a.config.Policies {
		for route, n := range policy.Near {
			r := a.resource(route)
			if p == nil || r == nil || a.isLine(route) || !a.aboutPerson(r.field(n.Field)) || n.Reach != reachSelf && n.Reach != reachTeam || n.Scope != "" && !a.steady(route, n.Scope) || n.Others != "" && (n.Reach != reachTeam || !a.steady(route, n.Others)) || slices.Contains(policy.Shared, route) {
				return fmt.Errorf("role %s cannot see %s through %s", role, route, n.Field)
			}
		}
	}
	for name, d := range a.config.Actions {
		if d.Above == nil {
			continue
		}
		if r := a.resource(d.Resource); p == nil || r == nil || !a.aboutPerson(r.field(d.Above.Person)) || d.After != "" {
			return fmt.Errorf("action %s needs the person it decides about", name)
		}
		for _, role := range d.Above.Also {
			if _, ok := a.config.Policies[role]; !ok {
				return fmt.Errorf("action %s names unknown role %s", name, role)
			}
		}
	}
	return nil
}

// steady tells whether a view exists and does not change with the day. A day
// would open or close a record without a change to it.
func (a *Engine) steady(route, view string) bool {
	rules := a.config.Views[route][view]
	return len(rules) > 0 && !slices.ContainsFunc(rules, func(rule Condition) bool {
		return slices.ContainsFunc(rule.Values, func(v string) bool { return a.resolveDay(v) != v })
	})
}

// aboutPerson accepts a link to a person or a user, and the id of a person.
func (a *Engine) aboutPerson(f *Field) bool {
	p := a.config.People
	if p == nil || f == nil || f.protected() {
		return false
	}
	return f.Ref != "" && (f.Ref == p.Resource || f.Ref == a.config.IdentityResource) || f.Key == "id" && f.Name == a.resource(p.Resource).prefix()+"_id"
}

// below gives the people records of a user, and of everyone under them.
func (a *Engine) below(user int, reach string) []Row {
	p := a.config.People
	if p == nil || user < 1 {
		return nil
	}
	main := a.main()
	r := main.resource(p.Resource)
	out := slices.Clone(main.state.where(p.Resource, r.field(p.User).Key, float64(user)))
	if reach != reachTeam {
		return out
	}
	seen := map[any]bool{}
	for _, x := range out {
		seen[x["id"]] = true
	}
	for i := 0; i < len(out); i++ {
		for _, x := range main.state.where(p.Resource, r.field(p.Manager).Key, out[i]["id"]) {
			if !seen[x["id"]] {
				seen[x["id"]] = true
				out = append(out, x)
			}
		}
	}
	return out
}

// nearby gives the test for the records a role sees through people.
func (a *Engine) nearby(user int, n Near, route *Resource, field *Field) func(Row) bool {
	about := map[int]bool{}
	users := field.Ref == a.config.IdentityResource
	if users && user > 0 {
		about[user] = true
	}
	key := a.main().resource(a.config.People.Resource).field(a.config.People.User).Key
	for _, x := range a.below(user, n.Reach) {
		if !users {
			about[num(x["id"])] = true
		} else if x[key] != nil {
			about[num(x[key])] = true
		}
	}
	in := a.inView(route, n.Scope)
	if n.Others != "" {
		own := a.nearby(user, Near{Field: n.Field, Reach: reachSelf}, route, field)
		others, all := a.inView(route, n.Others), in
		in = func(x Row) bool { return (all == nil || all(x)) && (own(x) || others(x)) }
	}
	return func(x Row) bool { return x[field.Key] != nil && about[num(x[field.Key])] && (in == nil || in(x)) }
}

// inSome tests whether a record is in one of several views.
func (a *Engine) inSome(r *Resource, views string) func(Row) bool {
	var tests []func(Row) bool
	for _, view := range strings.Fields(views) {
		tests = append(tests, a.inView(r, view))
	}
	if len(tests) == 0 {
		return nil
	}
	return func(x Row) bool { return slices.ContainsFunc(tests, func(in func(Row) bool) bool { return in(x) }) }
}

// nearSQL is the same test for PostgreSQL.
func (a *Engine) nearSQL(n Near, field *Field, column string, bind func(any) string) string {
	p := a.config.People
	r := a.main().resource(p.Resource)
	table, id := a.db.schema+q(r.Table), q(r.prefix()+"_id")
	me := bind(a.actor.User)
	pick, extra := "n."+id, ""
	if field.Ref == a.config.IdentityResource {
		pick, extra = "n."+q(p.User), " OR "+column+"="+me
	}
	below := ""
	if n.Reach == reachTeam {
		below = " UNION SELECT u.* FROM " + table + " u JOIN near ON u." + q(p.Manager) + "=near." + id
	}
	return "(" + column + " IN (WITH RECURSIVE near AS (SELECT * FROM " + table + " WHERE " + q(p.User) + "=" + me + below + ") SELECT " + pick + " FROM near n)" + extra + ")"
}

// notAbove explains why the caller cannot decide on a record about a person.
func (a *Engine) notAbove(d Action, x Row) string {
	p, main := a.config.People, a.main()
	r, people := main.resource(d.Resource), main.resource(p.Resource)
	x = main.state.find(d.Resource, num(x["id"]))
	if x == nil {
		return "This record is gone."
	}
	f := r.field(d.Above.Person)
	user, boss := people.field(p.User).Key, people.field(p.Manager).Key
	var person Row
	mine := false
	if f.Ref == a.config.IdentityResource {
		mine = a.actor.User > 0 && num(x[f.Key]) == a.actor.User
		if found := main.state.where(p.Resource, user, x[f.Key]); len(found) > 0 && x[f.Key] != nil {
			person = found[0]
		}
	} else {
		person = main.state.find(p.Resource, num(x[f.Key]))
	}
	if person != nil && person[user] != nil && num(person[user]) == a.actor.User && a.actor.User > 0 {
		mine = true
	}
	if mine {
		if a.policy == nil && (person == nil || person[boss] == nil) {
			return ""
		}
		return "Somebody else has to decide this, because it is about you."
	}
	if a.policy == nil || slices.Contains(d.Above.Also, a.actor.Role) {
		return ""
	}
	seen := map[int]bool{}
	for at := person; at != nil && at[boss] != nil && !seen[num(at[boss])]; {
		seen[num(at[boss])] = true
		at = main.state.find(p.Resource, num(at[boss]))
		if at != nil && at[user] != nil && num(at[user]) == a.actor.User {
			return ""
		}
	}
	who := "this person"
	if person != nil {
		who = main.recordTitle(*people, person)
	}
	return "This is for the manager of " + who + "."
}

// unruled refuses a manager who is below the person, at any distance.
func (a *Engine) unruled(s *State, r Resource, x Row) error {
	p := a.config.People
	if p == nil || p.Resource != r.Route {
		return nil
	}
	boss, seen := r.field(p.Manager), map[int]bool{}
	for at := num(x[boss.Key]); at > 0 && !seen[at]; {
		if at == num(x["id"]) {
			return fmt.Errorf("%s cannot be someone who reports to this person", boss.Label)
		}
		seen[at] = true
		at = num(s.find(r.Route, at)[boss.Key])
	}
	return nil
}

// everyone gives each role what the application grants to all of them. What a
// role sees on its own terms stays that way.
func (c *Config) everyone() {
	e := c.Everyone
	if e == nil {
		return
	}
	for role, p := range c.Policies {
		add := func(to *[]string, names []string) {
			*to = slices.Clone(*to)
			for _, name := range names {
				if !slices.Contains(*to, name) {
					*to = append(*to, name)
				}
			}
		}
		own := map[string]bool{}
		for _, route := range slices.Concat(e.Shared, e.Inside, slices.Collect(maps.Keys(e.Owner)), slices.Collect(maps.Keys(e.Near))) {
			own[route] = p.sees(route)
		}
		for _, route := range e.Shared {
			if !own[route] {
				add(&p.Shared, []string{route})
			}
		}
		grant(&p.Owner, e.Owner, own)
		grant(&p.Near, e.Near, own)
		grant(&p.Hidden, e.Hidden, own)
		grant(&p.Only, e.Only, own)
		able := map[string]bool{}
		for _, name := range p.Actions {
			able[name] = true
		}
		grant(&p.Gates, e.Gates, able)
		grant(&p.Figures, e.Figures, nil)
		add(&p.Actions, e.Actions)
		add(&p.Reports, e.Reports)
		if len(p.Pages) > 0 {
			// A role without pages works in the plain workspace, and still does.
			add(&p.Pages, e.Pages)
		}
		add(&p.Create, e.Create)
		add(&p.Edit, e.Edit)
		add(&p.Email, e.Email)
		for _, route := range e.Inside {
			if !slices.Contains(p.Shared, route) {
				add(&p.Inside, []string{route})
			}
		}
		c.Policies[role] = p
	}
}
func grant[V any](to *map[string]V, from map[string]V, skip map[string]bool) {
	if len(from) == 0 {
		return
	}
	out := maps.Clone(*to)
	if out == nil {
		out = map[string]V{}
	}
	for k, v := range from {
		if _, taken := out[k]; !taken && !skip[k] {
			out[k] = v
		}
	}
	*to = out
}
