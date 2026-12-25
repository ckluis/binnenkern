package binnenkern

import (
	"cmp"
	"fmt"
	"slices"
	"strings"
)

// Circle is a group of people whose records can be private, such as a team or a
// project of a few. In a private one only its members see the group and what
// belongs to it, whatever their role shows them otherwise. Administrators see
// everything.
type Circle struct {
	// Private is the yes or no on the group.
	Private string `json:"Private,omitempty"`
	// Members is a list with a link to the group in Of and to a user in Who.
	// With Active, a yes or no, somebody who left stays in that list with a no.
	Members, Of, Who string
	Active           string `json:"Active,omitempty"`
	// Records link to the group with the field named here.
	Records map[string]string `json:"Records,omitempty"`
	// Shown names a view for some of those records. Members see one once it is in
	// that view, such as a shift that is published.
	Shown map[string]string `json:"Shown,omitempty"`
	// Creator adds whoever makes the group as its first member.
	Creator bool `json:"Creator,omitempty"`
}

func (a *Engine) checkCircles() error {
	for route, c := range a.config.Circles {
		r, m := a.resource(route), a.resource(c.Members)
		if r == nil || m == nil || a.isLine(route) || a.isLine(c.Members) || a.config.IdentityResource == "" {
			return fmt.Errorf("invalid circle %s", route)
		}
		if f := r.field(c.Private); c.Private != "" && (f == nil || f.Type != "boolean" || f.protected()) {
			return fmt.Errorf("circle %s needs a yes or no for private", route)
		}
		if f := m.field(c.Of); f == nil || f.Ref != route || f.Optional || f.protected() {
			return fmt.Errorf("the members of %s need a link to it", route)
		}
		if f := m.field(c.Who); f == nil || f.Ref != a.config.IdentityResource || f.Optional || f.protected() || !slices.Equal(f.Within, []string{c.Of}) {
			return fmt.Errorf("the members of %s need a link to a user, once in each", route)
		}
		if f := m.field(c.Active); c.Active != "" && (f == nil || f.Type != "boolean" || f.protected()) {
			return fmt.Errorf("the members of %s need a yes or no for active", route)
		}
		for name, link := range c.Records {
			t := a.resource(name)
			if t == nil || a.isLine(name) || name == route || name == c.Members {
				return fmt.Errorf("invalid records %s in circle %s", name, route)
			}
			if f := t.field(link); f == nil || f.Ref != route || f.protected() {
				return fmt.Errorf("%s has no link to %s", name, route)
			}
			for other, d := range a.config.Circles {
				if d.Records[name] != "" && other != route {
					return fmt.Errorf("%s belongs to two circles", name)
				}
			}
		}
	}
	for home, c := range a.config.Circles {
		for route, view := range c.Shown {
			if c.Records[route] == "" || !a.steady(route, view) {
				return fmt.Errorf("the members of %s need a view of %s that does not change with the day", home, route)
			}
		}
	}
	for role, p := range a.config.Policies {
		for _, route := range p.Inside {
			if home, _ := a.circleOf(route); home == "" {
				return fmt.Errorf("role %s is inside %s, which has no circle", role, route)
			}
			if slices.Contains(p.Shared, route) {
				return fmt.Errorf("role %s sees all %s already", role, route)
			}
		}
	}
	return nil
}

// circleOf names the group that decides about a list, and the field that links
// a record to it. The group itself has its own number.
func (a *Engine) circleOf(route string) (home, link string) {
	for name, c := range a.config.Circles {
		switch {
		case name == route:
			return name, a.main().resource(name).prefix() + "_id"
		case c.Members == route:
			return name, c.Of
		case c.Records[route] != "":
			return name, c.Records[route]
		}
	}
	return "", ""
}

// belongs tells whether a line of the members counts.
func (c Circle) belongs(m *Resource, x Row) bool {
	return c.Active == "" || x[m.field(c.Active).Key] == true
}

func (a *Engine) member(s *State, home string, group, user int) bool {
	c := a.config.Circles[home]
	m := a.main().resource(c.Members)
	who := m.field(c.Who).Key
	return user > 0 && slices.ContainsFunc(s.where(c.Members, m.field(c.Of).Key, float64(group)), func(x Row) bool { return num(x[who]) == user && c.belongs(m, x) })
}

// belongsTo tells whether the caller is a member of the group a record belongs to.
func (a *Engine) belongsTo(route string, x Row) bool {
	home, link := a.circleOf(route)
	if home == "" || x == nil {
		return false
	}
	main := a.main()
	return a.member(&main.state, home, num(x[main.resource(route).field(link).Key]), a.actor.User)
}

// encircled gives two tests for the records of a list: whether a private group
// shuts the user out, and whether being a member lets them in.
func (a *Engine) encircled(route string, user int) (shut, inside func(Row) bool) {
	home, link := a.circleOf(route)
	if home == "" {
		return nil, nil
	}
	c, main := a.config.Circles[home], a.main()
	m, group := main.resource(c.Members), main.resource(home)
	of, who, key := m.field(c.Of).Key, m.field(c.Who).Key, main.resource(route).field(link).Key
	mine := map[int]bool{}
	for _, x := range main.state.where(c.Members, who, float64(user)) {
		if c.belongs(m, x) {
			mine[num(x[of])] = true
		}
	}
	private := map[int]bool{}
	if c.Private != "" {
		for _, x := range main.state.where(home, group.field(c.Private).Key, true) {
			private[num(x["id"])] = true
		}
	}
	return func(x Row) bool { at := num(x[key]); return private[at] && !mine[at] }, func(x Row) bool { return mine[num(x[key])] }
}

// withinSQL is the same for PostgreSQL.
func (a *Engine) withinSQL(route, alias string, bind func(any) string) (open, inside string) {
	home, link := a.circleOf(route)
	if home == "" {
		return "", ""
	}
	c, main := a.config.Circles[home], a.main()
	m, group := main.resource(c.Members), main.resource(home)
	at := alias + "." + q(link)
	inside = at + " IN (SELECT m." + q(c.Of) + " FROM " + a.db.schema + q(m.Table) + " m WHERE m." + q(c.Who) + "=" + bind(a.actor.User)
	if c.Active != "" {
		inside += " AND m." + q(c.Active)
	}
	inside += ")"
	if c.Private == "" {
		return "", inside
	}
	return "(" + at + " IS NULL OR " + at + " NOT IN (SELECT g." + q(group.prefix()+"_id") + " FROM " + a.db.schema + q(group.Table) + " g WHERE g." + q(c.Private) + ") OR " + inside + ")", inside
}

// withCircle narrows what a role sees by its rules to what private groups leave
// open, and adds what it sees as a member.
func (a *Engine) withCircle(route, alias, rules string, bind func(any) string) string {
	joined := slices.Contains(a.policy.Inside, route)
	if home, _ := a.circleOf(route); home == "" || a.config.Circles[home].Private == "" && !joined {
		return rules // a value that is bound has to be used
	}
	open, inside := a.withinSQL(route, alias, bind)
	if home, _ := a.circleOf(route); joined && a.config.Circles[home].Shown[route] != "" {
		inside = "(" + inside + " AND " + strings.Join(a.conditionsSQL(route, a.config.Circles[home].Shown[route], func(k string) string { return alias + "." + q(k) }, bind), " AND ") + ")"
	}
	if joined {
		return "((" + cmp.Or(rules, "true") + ") AND " + cmp.Or(open, "true") + " OR " + inside + ")"
	}
	if rules == "" {
		return open
	}
	return "((" + rules + ") AND " + open + ")"
}

// joins makes whoever opens a group its first member, or whoever looks after it.
func (a *Engine) joins(s *State, r Resource, x Row) error {
	c, ok := a.config.Circles[r.Route]
	if !ok {
		return nil
	}
	var first []int
	if c.Creator {
		first = append(first, a.actor.User)
	}
	if k := a.config.Keepers[r.Route]; k.Inside {
		if user := num(x[r.field(k.Person).Key]); !slices.Contains(first, user) {
			first = append(first, user)
		}
	}
	for _, user := range first {
		if user < 1 || s.find(a.config.IdentityResource, user) == nil {
			continue
		}
		if _, e := a.applyOperation(s, *a.resource(c.Members), 0, Row{c.Of: x["id"], c.Who: float64(user)}, false, keptAction); e != nil {
			return e
		}
	}
	return nil
}

// setApart tells every role which lists a private group can keep from it.
func (c *Config) setApart() {
	var lists []string
	for route, x := range c.Circles {
		if x.Private != "" {
			lists = append(lists, route, x.Members)
			lists = append(lists, sortedKeys(x.Records)...)
		}
	}
	lists = append(lists, sortedKeys(c.Tied)...)
	lists = append(lists, c.Calendar.resources()...)
	if len(lists) == 0 {
		return
	}
	slices.Sort(lists)
	for role, p := range c.Policies {
		p.apart = lists
		c.Policies[role] = p
	}
}
