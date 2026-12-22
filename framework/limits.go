package binnenkern

import (
	"cmp"
	"fmt"
	"slices"
)

// Limit keeps an action for the people who may decide on its amount. The
// limits are records, so whoever runs the application sets them: this role up
// to 1,000, that person up to 25,000, and an empty amount for no limit. While
// there is no record for the action, everybody with the right can use it.
type Limit struct {
	// Resource holds the limits. Match picks the ones for this action.
	Resource string
	Match    Row `json:"Match,omitempty"`
	// Role is a text field with the name of a role, and Person a link to a
	// user. A limit for the person counts instead of the one for the role. One
	// that names neither is for everybody else.
	Role   string `json:"Role,omitempty"`
	Person string `json:"Person,omitempty"`
	// Most is the highest amount, and Amount the field of the record that it
	// is compared with.
	Most   string
	Amount string
}

func (a *Engine) checkLimits() error {
	for name, d := range a.config.Actions {
		l := d.Limit
		if l == nil {
			continue
		}
		bad := func(what string) error { return fmt.Errorf("the limit of action %s needs %s", name, what) }
		r, to := a.resource(d.Resource), a.resource(l.Resource)
		if r == nil || to == nil || a.isLine(l.Resource) || d.After != "" {
			return bad("a resource with limits")
		}
		if f := r.field(l.Amount); !countable(f) || f.Ref != "" {
			return bad("an amount on " + d.Resource)
		}
		if f := to.field(l.Most); !countable(f) || f.Ref != "" || !f.Optional || f.Formula != "" {
			return bad("an optional number for the highest amount")
		}
		if l.Role+l.Person == "" {
			return bad("a role or a person")
		}
		if f := to.field(l.Role); l.Role != "" && (f == nil || len(f.Enum) == 0 || f.protected() || slices.ContainsFunc(f.Enum, func(role string) bool { return a.roleNamed(role) == "" })) {
			return bad("a field that lists roles")
		}
		if f := to.field(l.Person); l.Person != "" && (f == nil || a.config.IdentityResource == "" || f.Ref != a.config.IdentityResource || f.protected()) {
			return bad("a link to a user")
		}
		for k, v := range l.Match {
			if f := to.field(k); f == nil || !f.check(v) || f.protected() {
				return bad("a value for " + k)
			}
		}
	}
	return nil
}

// roleNamed finds a role by its name or by the way people read it.
func (a *Engine) roleNamed(text any) string {
	for role := range a.config.Policies {
		if text == role || text == label(role) {
			return role
		}
	}
	return ""
}

// Approver is a role or a person that may decide, up to an amount.
type Approver struct {
	Role   string
	Person int
	// Most is nil when there is no limit.
	Most any
}

func (p Approver) covers(amount any) bool {
	return p.Most == nil || decimal(amount).Cmp(decimal(p.Most)) <= 0
}

// limits lists who may use an action, from the lowest amount to no limit.
func (a *Engine) limits(d Action) []Approver {
	main := a.main()
	l, r := d.Limit, main.resource(d.Limit.Resource)
	key := func(name string) string {
		if name == "" {
			return ""
		}
		return r.field(name).Key
	}
	var out []Approver
	for _, x := range main.state.all(l.Resource) {
		if slices.ContainsFunc(sortedKeys(l.Match), func(k string) bool { return x[r.field(k).Key] != l.Match[k] }) {
			continue
		}
		p := Approver{Most: x[key(l.Most)]}
		if l.Person != "" && x[key(l.Person)] != nil {
			p.Person = num(x[key(l.Person)])
		} else if l.Role != "" {
			// A role that is gone is no limit for everybody else.
			if p.Role = main.roleNamed(x[key(l.Role)]); p.Role == "" && x[key(l.Role)] != nil {
				continue
			}
		}
		out = append(out, p)
	}
	slices.SortStableFunc(out, func(x, y Approver) int {
		switch {
		case x.Most == nil || y.Most == nil:
			return cmp.Compare(btoi(x.Most == nil), btoi(y.Most == nil))
		default:
			return decimal(x.Most).Cmp(decimal(y.Most))
		}
	})
	return out
}

func btoi(yes bool) int {
	if yes {
		return 1
	}
	return 0
}

// approvers lists who may use the action on a record, the lowest limit that is
// enough first. The person that the action has to differ from is left out.
func (a *Engine) approvers(d Action, x Row) []Approver {
	main := a.main()
	r := main.resource(d.Resource)
	x = main.state.find(d.Resource, num(x["id"]))
	if d.Limit == nil || x == nil {
		return nil
	}
	own := 0
	if d.DifferentFrom != "" {
		own = num(x[r.field(d.DifferentFrom).Key])
	}
	return slices.DeleteFunc(a.limits(d), func(p Approver) bool {
		return !p.covers(x[r.field(d.Limit.Amount).Key]) || p.Person > 0 && p.Person == own
	})
}

// approver gives an approver the name that people know.
func (a *Engine) approver(p Approver) string {
	if p.Person > 0 {
		main := a.main()
		if x := main.state.find(main.config.IdentityResource, p.Person); x != nil {
			return main.recordTitle(*main.resource(main.config.IdentityResource), x)
		}
		return "Somebody else"
	}
	if p.Role == "" {
		return "Everybody else"
	}
	return label(p.Role)
}

// own finds the limit of the caller: a personal one first, then the one of the
// role, then the one for everybody else. The highest of a kind counts.
func (a *Engine) own(all []Approver) *Approver {
	var mine *Approver
	best := 0
	for i, p := range all {
		kind := 0
		switch {
		case p.Person > 0 && p.Person == a.actor.User:
			kind = 3
		case p.Person == 0 && p.Role != "" && p.Role == a.actor.Role:
			kind = 2
		case p.Person == 0 && p.Role == "":
			kind = 1
		}
		if kind > 0 && kind >= best {
			mine, best = &all[i], kind
		}
	}
	return mine
}

// aboveLimit explains why the amount is not for the caller to decide.
func (a *Engine) aboveLimit(d Action, x Row) string {
	if a.policy == nil {
		return ""
	}
	all := a.limits(d)
	if len(all) == 0 {
		return ""
	}
	main := a.main()
	r := main.resource(d.Resource)
	x = main.state.find(d.Resource, num(x["id"]))
	if x == nil {
		return "This record is gone."
	}
	f := r.field(d.Limit.Amount)
	mine := a.own(all)
	if mine != nil && mine.covers(x[f.Key]) {
		return ""
	}
	why := "You have no limit to approve this."
	if mine != nil {
		why = "You can approve up to " + a.exact(f.Unit, asFloat(mine.Most)) + "."
	}
	if next := a.approvers(d, x); len(next) > 0 {
		return why + " This one is for " + a.approver(next[0]) + "."
	}
	return why + " Nobody has a limit that is high enough."
}

// deciders gives a page the approvers of a record: Name, Most and whether it is
// a person. The first one is next.
func (v *view) deciders(name string, id any) ([]Row, error) {
	d, ok := v.a.config.Actions[name]
	if !ok || d.Limit == nil {
		return nil, fmt.Errorf("%s has no limit", name)
	}
	x := v.a.state.find(d.Resource, num(id))
	out, seen := []Row{}, map[string]bool{}
	if x == nil {
		return out, nil
	}
	mine := v.a.own(v.a.limits(d))
	for _, p := range v.a.approvers(d, x) {
		who := v.a.approver(p)
		if !seen[who] {
			seen[who] = true
			out = append(out, Row{"Name": who, "Most": p.Most, "Person": p.Person > 0, "Mine": mine != nil && *mine == p})
		}
	}
	return out, nil
}

func asFloat(v any) float64 {
	n, _ := v.(float64)
	return n
}
