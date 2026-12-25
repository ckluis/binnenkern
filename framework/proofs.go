package binnenkern

import (
	"fmt"
	"slices"
	"strings"
)

// A Proof is a record that shows for some time that somebody may do something,
// such as a certificate for a machine. Other records can ask for one, and are
// refused for a person who has none on that day.
type Proof struct {
	Label string
	// Holder links to whom it belongs, and Person to the user of that one.
	Holder, Person string
	// Kind links to the list of what can be proven.
	Kind string
	// From and Until are the first and the last day. One without a last day
	// does not end.
	From, Until string
	// Months names a number on the kind. A proof without a last day of its own
	// lasts that long.
	Months string `json:"Months,omitempty"`
	// Remind is the day to do something about it, so many days before the end
	// as Days on the kind says.
	Remind string `json:"Remind,omitempty"`
	Days   string `json:"Days,omitempty"`
	// Open is the view of those that count.
	Open string
	// Newest is a yes or no. Only the one that lasts longest has a yes, for each
	// holder and kind, so nobody hears about one that was renewed.
	Newest string `json:"Newest,omitempty"`
	// Asks names the records that need one.
	Asks map[string]ProofAsk `json:"Asks,omitempty"`
}

// A ProofAsk says who needs a proof of what kind on which day. Without a kind
// or a person, nothing is needed.
type ProofAsk struct {
	Person, Day, Kind string
	// Open is the view of the records that count.
	Open string `json:"Open,omitempty"`
}

func (a *Engine) checkProofs() error {
	asked := map[string]bool{}
	for _, route := range sortedKeys(a.config.Proofs) {
		p, r := a.config.Proofs[route], a.resource(route)
		bad := func(what string) error { return fmt.Errorf("the proofs of %s need %s", route, what) }
		if r == nil || a.isLine(route) || p.Label == "" {
			return bad("a label")
		}
		user := func(f *Field) bool {
			return f != nil && f.Ref != "" && f.Ref == a.config.IdentityResource && !f.protected()
		}
		holder, kind := r.field(p.Holder), r.field(p.Kind)
		if holder == nil || holder.Ref == "" || holder.Optional || holder.protected() || !user(r.field(p.Person)) {
			return bad("a holder and a user")
		}
		if kind == nil || kind.Ref == "" || kind.Optional || kind.protected() {
			return bad("a kind")
		}
		day := func(name string) bool {
			f := r.field(name)
			return f != nil && f.Type == "date" && f.Formula == "" && !f.protected()
		}
		if !day(p.From) || r.field(p.From).Optional || !day(p.Until) || !r.field(p.Until).Optional || r.field(p.Until).Derived {
			return bad("a first day, and a last day that can be left open")
		}
		number := func(name string) bool {
			f := a.resource(kind.Ref).fieldOrNil(name)
			return f != nil && f.Type == "integer" && f.Ref == "" && !f.protected()
		}
		if p.Months != "" && !number(p.Months) {
			return bad("a number of months on the kind")
		}
		if (p.Remind == "") != (p.Days == "") || p.Remind != "" && (!day(p.Remind) || !r.field(p.Remind).Derived || !r.field(p.Remind).Optional || !number(p.Days)) {
			return bad("a derived day to remind, and a number of days on the kind")
		}
		if f := r.field(p.Newest); p.Newest != "" && (f == nil || f.Type != "boolean" || !f.Derived || f.protected()) {
			return bad("a derived yes or no for the newest")
		}
		if !a.steady(route, p.Open) {
			return bad("a view of what counts that does not change with the day")
		}
		for _, name := range sortedKeys(p.Asks) {
			q, t := p.Asks[name], a.resource(name)
			if t == nil || asked[name] || name == route {
				return bad("records that ask for one proof each")
			}
			asked[name] = true
			on, what := t.field(q.Day), t.field(q.Kind)
			if !user(t.field(q.Person)) || on == nil || on.Type != "date" || on.protected() || what == nil || what.Ref != kind.Ref || !what.Optional || what.protected() {
				return fmt.Errorf("%s needs a user, a day and an optional kind to ask for a proof", name)
			}
			if q.Open != "" && !a.steady(name, q.Open) {
				return fmt.Errorf("%s needs a view that does not change with the day to ask for a proof", name)
			}
		}
	}
	return nil
}

// asksProof finds what a record has to show, and in which list.
func (a *Engine) asksProof(route string) (string, ProofAsk, bool) {
	for _, list := range sortedKeys(a.config.Proofs) {
		if q, ok := a.config.Proofs[list].Asks[route]; ok {
			return list, q, true
		}
	}
	return "", ProofAsk{}, false
}

// proofDays fills in the last day of a proof and the day to speak about it.
func (a *Engine) proofDays(s *State, r Resource, before, x Row, create bool) error {
	p, ok := a.config.Proofs[r.Route]
	if !ok || s.trial {
		return nil
	}
	key := func(name string) string { return r.field(name).Key }
	kinds := a.resource(r.field(p.Kind).Ref)
	from, until := key(p.From), key(p.Until)
	ends := func(x Row) any {
		kind := s.find(kinds.Route, num(x[key(p.Kind)]))
		if day, ok := dated(x[from]); ok && kind != nil && p.Months != "" {
			if months := num(kind[kinds.field(p.Months).Key]); months > 0 {
				return (&Span{Months: p.Months}).of(day, months)
			}
		}
		return nil
	}
	// A last day that somebody chose stays when the first one moves.
	counted := x[until] == before[until] && before[until] == ends(before) && (before[from] != x[from] || before[key(p.Kind)] != x[key(p.Kind)])
	if create && x[until] == nil || !create && counted {
		if x[until] = ends(x); x[until] == nil {
			delete(x, until)
		}
	}
	if last := argString(x, until); last != "" && last < argString(x, from) {
		return fmt.Errorf("%s is before %s", r.field(p.Until).Label, strings.ToLower(r.field(p.From).Label))
	}
	if p.Remind != "" {
		delete(x, key(p.Remind))
		if last, ok := dated(x[until]); ok {
			days := 0
			if kind := s.find(kinds.Route, num(x[key(p.Kind)])); kind != nil {
				days = num(kind[kinds.field(p.Days).Key])
			}
			x[key(p.Remind)] = dayText(last.AddDate(0, 0, -days))
		}
	}
	if p.Newest != "" {
		x[key(p.Newest)] = a.lastsLongest(s, r, p, x)
	}
	return nil
}

// lastsLongest tells whether no other proof of the same holder and kind lasts
// longer.
func (a *Engine) lastsLongest(s *State, r Resource, p Proof, x Row) bool {
	open := a.inView(&r, p.Open)
	if !open(x) {
		return false
	}
	holder, kind, until := r.field(p.Holder).Key, r.field(p.Kind).Key, r.field(p.Until).Key
	last := func(x Row) string {
		if day := argString(x, until); day != "" {
			return day
		}
		return "9999"
	}
	return !slices.ContainsFunc(s.where(r.Route, holder, x[holder]), func(y Row) bool {
		if y["id"] == x["id"] || y[kind] != x[kind] || !open(y) {
			return false
		}
		return last(y) > last(x) || last(y) == last(x) && num(y["id"]) > num(x["id"])
	})
}

// renewed looks again at the other proofs of a holder after one was saved.
func (a *Engine) renewed(s *State, r Resource, before, x Row) {
	p, ok := a.config.Proofs[r.Route]
	if !ok || p.Newest == "" {
		return
	}
	holder, kind, newest := r.field(p.Holder).Key, r.field(p.Kind).Key, r.field(p.Newest).Key
	for _, one := range []Row{before, x} {
		if one[holder] == nil {
			continue
		}
		for _, y := range slices.Clone(s.where(r.Route, holder, one[holder])) {
			if y["id"] == x["id"] || y[kind] != one[kind] {
				continue
			}
			if yes := a.lastsLongest(s, r, p, y); (y[newest] == true) != yes {
				y = s.edit(r.Route, num(y["id"]))
				y[newest] = yes
				y["version"] = float64(num(y["version"]) + 1)
			}
		}
	}
}

// lacksProof names the kind that somebody should be able to show for a record
// and cannot, or nothing.
func (a *Engine) lacksProof(s *State, r Resource, x Row) string {
	list, q, ok := a.asksProof(r.Route)
	if !ok {
		return ""
	}
	key := func(name string) string { return r.field(name).Key }
	person, kind, day := x[key(q.Person)], x[key(q.Kind)], argString(x, key(q.Day))
	if person == nil || kind == nil {
		return ""
	}
	p, t := a.config.Proofs[list], *a.resource(list)
	open := a.inView(&t, p.Open)
	for _, y := range s.where(list, t.field(p.Person).Key, person) {
		until := argString(y, t.field(p.Until).Key)
		if y[t.field(p.Kind).Key] == kind && open(y) && argString(y, t.field(p.From).Key) <= day && (until == "" || until >= day) {
			return ""
		}
	}
	kinds := a.resource(t.field(p.Kind).Ref)
	return a.recordTitle(*kinds, s.find(kinds.Route, num(kind)))
}

// proves refuses a record for a person who cannot show what it asks for. What
// was saved before stays as it is until the person, the day or the kind change.
func (a *Engine) proves(s *State, r Resource, before, x Row, create bool) error {
	list, q, ok := a.asksProof(r.Route)
	if !ok || s.trial {
		return nil
	}
	same := !slices.ContainsFunc([]string{q.Person, q.Day, q.Kind}, func(name string) bool {
		key := r.field(name).Key
		return before[key] != x[key]
	})
	counts := func(x Row) bool { return q.Open == "" || a.inView(&r, q.Open)(x) }
	if !counts(x) || !create && same && counts(before) {
		return nil
	}
	what := a.lacksProof(s, r, x)
	if what == "" {
		return nil
	}
	user, day := num(x[r.field(q.Person).Key]), readableDay(argString(x, r.field(q.Day).Key))
	word := strings.ToLower(a.config.Proofs[list].Label)
	if user == a.actor.User {
		return fmt.Errorf("you have no valid %s for %s on %s", word, what, day)
	}
	return fmt.Errorf("%s has no valid %s for %s on %s", a.userTitle(s, user), word, what, day)
}

func (a *Engine) userTitle(s *State, user int) string {
	users := a.resource(a.config.IdentityResource)
	return a.recordTitle(*users, s.find(users.Route, user))
}

// proofMissing tells a page which proof is missing for a record that was saved
// before, for example because it ended. Only the person and whoever plans the
// record hear it.
func (v *view) proofMissing(route string, id any) string {
	at, main := idIn(id), v.a.main()
	_, q, ok := main.asksProof(route)
	if !ok || !v.a.reads(route, at) {
		return ""
	}
	r, x := main.resource(route), main.state.find(route, at)
	if x == nil || q.Open != "" && !main.inView(r, q.Open)(x) {
		return ""
	}
	if g := v.a.config.Stretches[route]; num(x[r.field(q.Person).Key]) != v.a.actor.User {
		if g.Roster == nil || !v.a.plansFor(route, num(x[r.field(g.Roster.Team).Key])) {
			return ""
		}
	}
	return main.lacksProof(&main.state, *r, x)
}
