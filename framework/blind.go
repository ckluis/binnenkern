package binnenkern

import (
	"fmt"
	"maps"
	"regexp"
	"slices"
)

// Blind keeps the judgement of others from somebody who still owes their own.
// Several people talk to an applicant, and each of them writes down a score
// before reading the other ones. Whoever owes none reads them all, and so does
// an administrator.
type Blind struct {
	// Person links to the user who judges, and About to what is judged.
	Person, About string
	// While is the view of the records that are still owed.
	While string
	// Fields are kept back on the records of others. Above lists what the
	// record in About makes out of them, such as an average.
	Fields []string
	Above  []string `json:"Above,omitempty"`
	// Drafts keeps the fields of a record back from everybody else for as long as
	// it is owed, so that nobody reads along while somebody still writes.
	Drafts bool `json:"Drafts,omitempty"`
}

func (a *Engine) checkBlind() error {
	for _, route := range slices.Sorted(maps.Keys(a.config.Blind)) {
		b := a.config.Blind[route]
		r := a.resource(route)
		if r == nil || a.isLine(route) || len(b.Fields) == 0 || len(a.config.Views[route][b.While]) == 0 {
			return fmt.Errorf("%s needs fields to keep back and a view of what is owed", route)
		}
		person, about := r.field(b.Person), r.field(b.About)
		if person == nil || a.config.IdentityResource == "" || person.Ref != a.config.IdentityResource {
			return fmt.Errorf("%s does not link %s to a user", b.Person, route)
		}
		if about == nil || about.Ref == "" || about.Ref == route {
			return fmt.Errorf("%s does not link %s to what is judged", b.About, route)
		}
		kept := func(r *Resource, names []string) error {
			for _, name := range names {
				f := r.field(name)
				if f == nil || f.Key == "id" || f.Key == "version" || f.Key == "name" || f.Ref != "" || !f.Optional && f.Formula == "" {
					return fmt.Errorf("%s cannot keep back %s", route, name)
				}
			}
			return nil
		}
		above := a.resource(about.Ref)
		if e := kept(r, b.Fields); e != nil {
			return e
		}
		if e := kept(above, b.Above); e != nil {
			return e
		}
		for _, rule := range a.config.Views[route][b.While] {
			if slices.Contains(b.Fields, rule.Field) {
				return fmt.Errorf("%s decides what is owed, so %s cannot keep it back", rule.Field, route)
			}
		}
		// A sum of what is kept back would tell it.
		hidden := slices.Concat(b.Fields, b.Above)
		for _, x := range []*Resource{r, above} {
			for _, f := range x.Fields {
				for _, word := range formulaWord.FindAllString(f.Formula, -1) {
					if slices.Contains(hidden, word) && !slices.Contains(hidden, f.Name) {
						return fmt.Errorf("%s is made of %s, so %s has to keep it back as well", f.Name, word, route)
					}
				}
			}
		}
		for name, report := range a.config.Reports {
			for _, c := range report.Collections {
				if (c.Resource == route || c.Resource == above.Route) && slices.ContainsFunc(append(slices.Clone(c.Groups), c.Sum, c.Weight, c.PeriodKey), func(k string) bool { return slices.Contains(hidden, k) }) {
					return fmt.Errorf("the report %s shows what %s keeps back", name, route)
				}
			}
		}
	}
	return nil
}

var formulaWord = regexp.MustCompile(`[a-zA-Z_][a-zA-Z0-9_]*`)

// owes lists what the caller still has to judge.
func (a *Engine) owes(route string) map[int]bool {
	if out, ok := a.owing[route]; ok {
		return out
	}
	b, out := a.config.Blind[route], map[int]bool{}
	main := a.main()
	r := main.resource(route)
	open := main.inView(r, b.While)
	for _, x := range main.state.where(route, r.field(b.Person).Key, float64(a.actor.User)) {
		if open(x) {
			out[num(x[r.field(b.About).Key])] = true
		}
	}
	if a.owing == nil {
		a.owing = map[string]map[int]bool{}
	}
	a.owing[route] = out
	return out
}

// keptBack lists the fields of a record that the caller reads later.
func (a *Engine) keptBack(route string, id int) (out []string) {
	if a.policy == nil || a.actor.User == 0 {
		return nil
	}
	main := a.main()
	for from, b := range a.config.Blind {
		r := main.resource(from)
		if from != route && r.field(b.About).Ref != route {
			continue
		}
		if b.Drafts && from == route {
			if x := main.state.find(route, id); x != nil && num(x[r.field(b.Person).Key]) != a.actor.User && main.inView(r, b.While)(x) {
				out = append(out, b.Fields...)
				continue
			}
		}
		owed := a.owes(from)
		if len(owed) == 0 {
			continue
		}
		if from != route {
			if owed[id] {
				out = append(out, b.Above...)
			}
		} else if x := main.state.find(route, id); x != nil && num(x[r.field(b.Person).Key]) != a.actor.User && owed[num(x[r.field(b.About).Key])] {
			out = append(out, b.Fields...)
		}
	}
	return out
}

// partly tells whether the caller reads a field on some records and not yet on
// others. PostgreSQL must not sort, search or add up by it then.
func (a *Engine) partly(f Field) bool {
	if a.policy == nil || a.actor.User == 0 {
		return false
	}
	for from, b := range a.config.Blind {
		mine := slices.Contains(b.Fields, f.Name)
		if (mine || slices.Contains(b.Above, f.Name)) && len(a.owes(from)) > 0 {
			return true
		}
		if mine && b.Drafts {
			main := a.main()
			r := main.resource(from)
			person := r.field(b.Person).Key
			if slices.ContainsFunc(main.state.all(from), func(x Row) bool { return num(x[person]) != a.actor.User && main.inView(r, b.While)(x) }) {
				return true
			}
		}
	}
	return false
}
