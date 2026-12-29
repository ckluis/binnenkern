package binnenkern

import (
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"
)

// Forgets makes an action erase what a record says about a person, such as an
// applicant who was not hired. The record itself stays, so that counts and
// links still fit. Its files, its emails, its documents and canvases, what
// people said about it and the texts of its history go as well. Other texts
// lose the name.
type Forgets struct {
	// Fields lose their value. A text that has to be there says "Removed" and
	// the number of the record. Protected fields are always among them.
	Fields []string
	// With names lists that refer to the record, such as the interviews of an
	// applicant.
	With map[string]Forgotten `json:"With,omitempty"`
	// Unless names lists of other people. Texts keep a name that somebody there
	// has as well, such as an applicant who works here now.
	Unless []string `json:"Unless,omitempty"`
}
type Forgotten struct {
	Link   string
	Fields []string
}

// erased is one record that lost values, with the columns they were in. Without
// a record, the older versions of all records of the list lost them.
type erased struct {
	resource string
	id       int
	fields   []string
	// said lists the messages about it that quoted a text.
	said []int
}

func (a *Engine) checkForgets(name string, d Action) error {
	g := d.Forgets
	if g == nil {
		return nil
	}
	r := a.resource(d.Resource)
	if r == nil || d.Creates != nil || d.Attach != nil || d.Event != "" || d.Extension != nil {
		return fmt.Errorf("the action %s cannot forget and do something else", name)
	}
	if a.isShared(d.Resource) || a.isLine(d.Resource) || slices.Contains(a.internal(), d.Resource) {
		return fmt.Errorf("the action %s cannot forget a record of %s", name, d.Resource)
	}
	for other, x := range a.config.Actions {
		if other != name && x.Forgets != nil && x.Resource == d.Resource {
			return fmt.Errorf("%s and %s both forget records of %s", name, other, d.Resource)
		}
	}
	if e := a.checkUnless(name, g); e != nil {
		return e
	}
	lose := map[string][]string{d.Resource: g.Fields}
	for route, w := range g.With {
		to := a.resource(route)
		if to == nil || route == d.Resource || slices.Contains(a.internal(), route) || a.isShared(route) {
			return fmt.Errorf("the action %s cannot forget records of %q", name, route)
		}
		if f := to.fieldOrNil(w.Link); f == nil || f.Ref != d.Resource {
			return fmt.Errorf("%s does not link %s to %s", w.Link, route, d.Resource)
		}
		lose[route] = w.Fields
	}
	for route, fields := range lose {
		of := a.resource(route)
		for _, k := range fields {
			f := of.fieldOrNil(k)
			if f == nil || f.Managed || f.Formula != "" || f.Key == "id" || f.Key == "version" || !f.Optional && (f.Type != "string" || len(f.Enum) > 0) {
				return fmt.Errorf("the action %s cannot forget %s", name, k)
			}
			if d.Set[k] != nil {
				return fmt.Errorf("the action %s sets %s and forgets it", name, k)
			}
			for _, by := range a.takers(route, k) {
				if !slices.Contains(lose[by[0]], by[1]) {
					return fmt.Errorf("%s of %s copies %s, so the action %s has to forget it as well", by[1], by[0], k, name)
				}
			}
		}
	}
	return nil
}

// takers lists the fields that take their value from a field of another record.
func (a *Engine) takers(route, name string) (out [][2]string) {
	for i := range a.model {
		r := &a.model[i]
		for _, f := range r.Fields {
			for _, from := range strings.Split(f.From+","+f.Follows, ",") {
				link, key, ok := strings.Cut(strings.TrimSpace(from), ".")
				if l := r.fieldOrNil(link); ok && key == name && l != nil && l.Ref == route {
					out = append(out, [2]string{r.Route, f.Name})
				}
			}
		}
	}
	return
}

// forgetter is the rule of the one action that forgets records of a list.
func (a *Engine) forgetter(route string) *Forgets {
	for _, d := range a.config.Actions {
		if d.Forgets != nil && d.Resource == route {
			return d.Forgets
		}
	}
	return nil
}

// erase takes out the values of a record and of those that go along. The
// caller commits it with the cleanup, which also reaches the stored history.
func (a *Engine) erase(s *State, route string, id int, g *Forgets) (*cleanup, error) {
	if s.find(route, id) == nil {
		return nil, missing
	}
	c := &cleanup{operation: "forget", resource: route, id: id, also: s.absorbed(route, id)}
	names := a.aliases(s, route, append([]int{id}, c.also...), g)
	c.erased = append(c.erased, a.eraseOne(s, route, id, g.Fields))
	for _, other := range c.also {
		c.erased = append(c.erased, erased{resource: route, id: other, fields: c.erased[0].fields})
		a.hush(s, route, other)
	}
	for _, from := range slices.Sorted(maps.Keys(g.With)) {
		w := g.With[from]
		for _, x := range slices.Clone(s.where(from, a.resource(from).field(w.Link).Key, float64(id))) {
			c.erased = append(c.erased, a.eraseOne(s, from, num(x["id"]), w.Fields))
		}
	}
	for _, x := range slices.Clone(c.erased) {
		c.erased = append(c.erased, a.erasePapers(s, joinRecord(x.resource, x.id))...)
		c.erased = append(c.erased, a.eraseAsked(s, joinRecord(x.resource, x.id))...)
	}
	for _, x := range slices.Clone(c.erased) {
		c.erased = append(c.erased, a.eraseMeetings(s, joinRecord(x.resource, x.id))...)
	}
	c.erased = append(c.erased, a.eraseNames(s, names)...)
	s.event(*a.resource(route), id, "Personal data removed", "privacy")
	return c, nil
}

// eraseMeetings takes the meetings about a record off the calendar. What they
// were called, where they were and who came from outside goes. The empty
// meeting stays, because emails and the history still refer to it.
func (a *Engine) eraseMeetings(s *State, about string) (out []erased) {
	p := a.planner()
	if p == nil {
		return nil
	}
	names := func(r *Resource, keys ...string) (names []string) {
		for _, f := range a.physical(*r).Fields {
			if slices.Contains(keys, f.Key) {
				names = append(names, f.Name)
			}
		}
		return
	}
	for _, x := range slices.Clone(s.where(p.meetings.Route, p.about, about)) {
		id := num(x["id"])
		for _, y := range slices.Clone(s.where(p.people.Route, p.of, float64(id))) {
			if num(y[p.user]) > 0 {
				continue
			}
			at := num(y["id"])
			out = append(out, erased{resource: p.people.Route, id: at, fields: names(p.people, p.contact, p.address, p.name)})
			for _, z := range slices.Clone(s.where(p.c.Route, p.cperson, float64(at))) {
				s.remove(p.c.Route, num(z["id"]))
			}
			a.hush(s, p.people.Route, at)
			s.remove(p.people.Route, at)
		}
		a.forgetRecordings(s, joinRecord(p.meetings.Route, id))
		said := a.forget(s, p.meetings.Route, id)
		a.hush(s, p.meetings.Route, id)
		y := s.edit(p.meetings.Route, id)
		y[p.title], y[p.canceled], y["version"] = fmt.Sprintf("Removed %d", id), true, float64(num(y["version"])+1)
		delete(y, p.place)
		delete(y, p.text)
		out = append(out, erased{p.meetings.Route, id, names(p.meetings, p.title, p.place, p.text), said})
	}
	return out
}

// removedValue stands where something about a person was and a field needs a
// value.
func removedValue(id int) string { return fmt.Sprintf("Removed %d", id) }

func (a *Engine) eraseOne(s *State, route string, id int, names []string) erased {
	x, out := s.edit(route, id), erased{resource: route, id: id}
	for _, f := range a.physical(*a.resource(route)).Fields {
		if !slices.Contains(names, f.Name) && !f.protected() && !f.historyExcluded() && (f.Own == nil || !f.Own.Personal) {
			continue
		}
		out.fields = append(out.fields, f.Name)
		if f.Optional {
			delete(x, f.Key)
		} else {
			x[f.Key] = removedValue(id)
		}
	}
	x["version"] = float64(num(x["version"]) + 1)
	a.hush(s, route, id)
	out.said = a.forget(s, route, id)
	return out
}

// hush takes the texts and the changes out of the history of a record.
func (a *Engine) hush(s *State, route string, ids ...int) {
	if len(ids) == 0 {
		return
	}
	// An administrator does not see every list, and what is erased is in them too.
	alias, these, names := a.main().resource(route).Alias, map[int]bool{}, []string{}
	for _, id := range ids {
		these[id], names = true, append(names, strconv.Itoa(id))
	}
	for i, event := range s.Events {
		if event["kind"] == alias && these[num(event["id"])] {
			s.retext(i, removedText)
		}
	}
	for _, x := range a.main().pastEvents(s, "body->>'kind'=$1 AND body->>'id'=ANY($2::text[])", alias, names) {
		s.retell(x, removedText)
	}
}
