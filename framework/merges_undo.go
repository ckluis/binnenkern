package binnenkern

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"slices"
	"strings"
	"time"
)

// A merge notes what it did in the history of the record that went away. That
// is enough to take it back later: the record returns, and so does everything
// that was its own. What happened since then stays where it belongs.

// undoDays is how long a merge can be taken back when Undo does not say.
const undoDays = 90

// joining is what one merge did. Records are named by their number, and fields
// by their name.
type joining struct {
	Into int    `json:"into"`
	At   string `json:"at"`
	// Turn is the revision it was based on, which says what came first.
	Turn int `json:"turn"`
	// Row is the record that went away. Protected values are sealed.
	Row Row `json:"row"`
	// Given are the fields of the other one that changed.
	Given map[string]given `json:"given,omitempty"`
	// Links are the records that pointed at the one that went away, by list and
	// field. Both are those that already pointed at the other one as well.
	Links map[string]map[string][]int `json:"links,omitempty"`
	Both  map[string]map[string][]int `json:"both,omitempty"`
	// Cut are the fields in which the one that stayed named the other.
	Cut []string `json:"cut,omitempty"`
	// Last is the highest number in each list at that moment.
	Last map[string]int `json:"last"`
	// Earlier are records that had become the one that went away.
	Earlier []int    `json:"earlier,omitempty"`
	Apart   []string `json:"apart,omitempty"`
	Runs    []int    `json:"runs,omitempty"`
	// Followers followed both.
	Followers []Row `json:"followers,omitempty"`
}
type given struct {
	From any `json:"from"`
	To   any `json:"to"`
}

func (j *joining) link(route, field string, id int, both bool) {
	if j == nil {
		return
	}
	at := &j.Links
	if both {
		at = &j.Both
	}
	if *at == nil {
		*at = map[string]map[string][]int{}
	}
	if (*at)[route] == nil {
		(*at)[route] = map[string][]int{}
	}
	(*at)[route][field] = append((*at)[route][field], id)
}

func (m Merge) days() int {
	if m.Undo == 0 {
		return undoDays
	}
	return m.Undo
}

// sealedValue keeps a protected value readable only with the key.
func (a *Engine) sealedValue(r Resource, f Field, v any, seal bool) (any, error) {
	text, ok := v.(string)
	if !ok || !f.protected() || len(a.opt.PrivacyKey) == 0 {
		return v, nil
	}
	return a.crypt(text, "merge/"+r.Table+"/"+f.Name, seal)
}

// sealJoining turns the protected values of a note into sealed ones, or back.
func (a *Engine) sealJoining(r Resource, j *joining, seal bool) error {
	j.Row, j.Given = maps.Clone(j.Row), maps.Clone(j.Given)
	for _, f := range r.Fields {
		if v, ok := j.Row[f.Name]; ok {
			next, e := a.sealedValue(r, f, v, seal)
			if e != nil {
				return e
			}
			j.Row[f.Name] = next
		}
		if g, ok := j.Given[f.Name]; ok {
			var e, o error
			g.From, e = a.sealedValue(r, f, g.From, seal)
			g.To, o = a.sealedValue(r, f, g.To, seal)
			if e = errors.Join(e, o); e != nil {
				return e
			}
			j.Given[f.Name] = g
		}
	}
	return nil
}

// noteJoining puts the note in the last entry of the history. Older ones of the
// same list that are too old to take back lose theirs.
func (a *Engine) noteJoining(s *State, r Resource, j *joining) error {
	if e := a.main().sealJoining(*a.main().resource(r.Route), j, true); e != nil {
		return e
	}
	x := map[string]any{} // as it comes back from a file
	if e := json.Unmarshal(encode(j), &x); e != nil {
		return e
	}
	s.Events[len(s.Events)-1]["merge"] = x
	return a.dropJoinings(s, r)
}

// dropJoinings removes notes that nobody can use any more, with the personal
// data in them.
func (a *Engine) dropJoinings(s *State, r Resource) error {
	since := a.now().UTC().AddDate(0, 0, -a.config.Merges[r.Route].days()).Format(time.RFC3339)
	old := func(x Row) bool {
		m, ok := x["merge"].(map[string]any)
		return ok && x["kind"] == r.Alias && argString(m, "at") < since
	}
	for i, x := range s.Events {
		if old(x) {
			s.forgetJoining(i)
		}
	}
	for _, x := range a.main().pastEvents(s, "body->>'kind'=$1 AND body->'merge' IS NOT NULL AND body->'merge'->>'at'<$2", r.Alias, since) {
		if old(x.body) {
			s.retell(x, argString(x.body, "text"))
			delete(s.recast[x.at], "merge")
		}
	}
	return nil
}
func (s *State) forgetJoining(i int) {
	s.retext(i, argString(s.Events[i], "text"))
	delete(s.Events[i], "merge")
}

// joiningOf reads the note about a record that went away, and forgets it when
// the caller is about to take the merge back.
func (a *Engine) joiningOf(s *State, r Resource, id int, forget bool) (*joining, error) {
	main := a.main()
	var found Row
	var drop func()
	for _, x := range a.main().pastEvents(s, "body->>'kind'=$1 AND body->>'id'=$2 AND body->'merge' IS NOT NULL", r.Alias, fmt.Sprint(id)) {
		if m, ok := x.body["merge"].(map[string]any); ok {
			found, drop = m, func() { s.retell(x, argString(x.body, "text")); delete(s.recast[x.at], "merge") }
		}
	}
	for _, i := range s.about(r.Alias, id) {
		if m, ok := s.Events[i]["merge"].(map[string]any); ok {
			found, drop = m, func() { s.forgetJoining(i) }
		}
	}
	if found == nil {
		return nil, nil
	}
	if main.db != nil && len(main.opt.PrivacyKey) > 0 && len(s.touched) == 0 {
		// The key can have changed since this process read the entry.
		main.query("SELECT body::text FROM "+main.db.schema+"history WHERE kind='event' AND body->>'kind'=$1 AND body->>'id'=$2 AND body->'merge' IS NOT NULL ORDER BY key::bigint", []any{r.Alias, fmt.Sprint(id)}, func(raw []byte) error {
			var x Row
			e := json.Unmarshal(raw, &x)
			if m, ok := x["merge"].(map[string]any); ok {
				found = m
			}
			return e
		})
	}
	j := &joining{}
	if e := json.Unmarshal(encode(found), j); e != nil {
		return nil, e
	}
	if e := main.sealJoining(*main.resource(r.Route), j, false); e != nil {
		return nil, nil
	}
	if forget {
		drop()
	}
	return j, nil
}

// withoutNote is an entry of the history for everybody else.
func withoutNote(x Row) Row {
	if x["merge"] == nil {
		return x
	}
	x = maps.Clone(x)
	delete(x, "merge")
	return x
}

// newcomer is a record from after the merge that belongs to the one that
// stayed. Goes says that it belongs with the one that comes back, and Free
// that nothing says so and a person may choose.
type newcomer struct {
	movable
	links  []string // its fields that name the record
	near   []int
	back   string // what it is tied to that goes back
	stays  string // and what stays
	picked bool
	goes   bool
	free   bool
}

// parting works out what belongs to which of the two.
type parting struct {
	a     *Engine
	s     *State
	r     Resource
	keep  int
	j     *joining
	goes  map[movable]bool
	since []*newcomer
	at    map[movable]int
}

// belongs lists the fields in which records of a list name whom they belong to.
func (p *parting) belongs(c *Resource) (out []Field) {
	for _, f := range c.Fields {
		if f.Ref == p.r.Route && f.Key != "id" {
			out = append(out, f)
		}
	}
	return
}

func (p *parting) title(x movable) string {
	r := p.a.resource(x.Route)
	if l, ok := p.a.config.Lines[x.Route]; ok {
		if y := p.s.find(x.Route, x.ID); y != nil {
			return p.title(movable{l.Parent, num(y[r.field(l.Link).Key])})
		}
	}
	return numberOf(r, x.ID)
}

const (
	sideNone = iota
	sideBack
	sideStays
	sideNew
)

// side tells whose a record is. A newcomer comes with its place in the list.
func (p *parting) side(x movable, depth int) (int, int) {
	if p.goes[x] {
		return sideBack, 0
	}
	if i, ok := p.at[x]; ok {
		return sideNew, i
	}
	c, y := p.a.resource(x.Route), p.s.find(x.Route, x.ID)
	if y == nil || c == nil || depth > 4 {
		return sideNone, 0
	}
	for _, f := range p.belongs(c) {
		if num(y[f.Key]) != p.keep {
			continue
		}
		if link, _, ok := strings.Cut(f.Follows, "."); ok && x.ID > p.j.Last[x.Route] {
			// It goes wherever the record goes that it follows.
			if via := c.field(link); via != nil && via.Ref != "" {
				return p.side(movable{via.Ref, num(y[via.Key])}, depth+1)
			}
		}
		return sideStays, 0
	}
	if l, ok := p.a.config.Lines[x.Route]; ok {
		return p.side(movable{l.Parent, num(y[c.field(l.Link).Key])}, depth+1)
	}
	return sideNone, 0
}

// named lists what a record and its lines refer to. Of a line that belongs to
// somebody itself, the document counts when the line says nothing.
func (p *parting) named(x movable) (out []movable) {
	add := func(route string, y Row) {
		for _, f := range p.a.resource(route).Fields {
			if f.Ref != "" && f.Ref != p.r.Route && f.Key != "id" && y[f.Key] != nil && !p.a.isShared(f.Ref) {
				if l, ok := p.a.config.Lines[route]; !ok || f.Name != l.Link {
					out = append(out, movable{f.Ref, num(y[f.Key])})
				}
			}
		}
	}
	y := p.s.find(x.Route, x.ID)
	if y == nil {
		return nil
	}
	add(x.Route, y)
	for _, route := range p.a.linesOf(x.Route) {
		for _, z := range p.a.lineRows(*p.s, route, x.ID) {
			add(route, z)
		}
	}
	if l, ok := p.a.config.Lines[x.Route]; ok {
		at := movable{l.Parent, num(y[p.a.resource(x.Route).field(l.Link).Key])}
		out = append(out, at)
		if !slices.ContainsFunc(out, func(m movable) bool { n, _ := p.side(m, 0); return n != sideNone }) {
			if z := p.s.find(at.Route, at.ID); z != nil {
				add(at.Route, z)
			}
		}
	}
	return out
}

// naming lists the records that refer to one, without its own lines.
func (p *parting) naming(x movable) (out []movable) {
	for i := range p.a.model {
		c := &p.a.model[i]
		l, line := p.a.config.Lines[c.Route]
		for _, f := range c.Fields {
			if f.Ref != x.Route || f.Key == "id" || line && l.Link == f.Name {
				continue
			}
			for _, y := range p.s.where(c.Route, f.Key, float64(x.ID)) {
				out = append(out, movable{c.Route, num(y["id"])})
			}
		}
	}
	return
}

// sides finds the records that go back and what came since. Picked are the
// newcomers that a person wants to go along.
func (a *Engine) sides(s *State, r Resource, keep int, j *joining, picked []movable) (*parting, error) {
	p := &parting{a: a, s: s, r: r, keep: keep, j: j, goes: map[movable]bool{}, at: map[movable]int{}}
	for route, fields := range j.Links {
		c := a.resource(route)
		if c == nil {
			continue
		}
		for name, ids := range fields {
			f := c.field(name)
			if f == nil || f.Ref != r.Route {
				continue
			}
			for _, id := range ids {
				if y := s.find(route, id); y != nil && num(y[f.Key]) == keep {
					p.goes[movable{route, id}] = true
				}
			}
		}
	}
	for i := range a.model {
		c := &a.model[i]
		if slices.Contains(a.internal(), c.Route) || s.last(c.Route) <= j.Last[c.Route] {
			continue
		}
		for _, f := range p.belongs(c) {
			if f.Follows != "" {
				continue
			}
			for _, y := range s.where(c.Route, f.Key, float64(keep)) {
				x := movable{c.Route, num(y["id"])}
				if x.ID <= j.Last[c.Route] || c.Route == r.Route && x.ID == keep {
					continue
				}
				if n, ok := p.at[x]; ok {
					p.since[n].links = append(p.since[n].links, f.Name)
					continue
				}
				p.at[x] = len(p.since)
				p.since = append(p.since, &newcomer{movable: x, links: []string{f.Name}, picked: slices.Contains(picked, x)})
			}
		}
	}
	for _, x := range picked {
		if _, ok := p.at[x]; !ok {
			return nil, errors.New("what goes along has changed. Look at it again")
		}
	}
	for i, n := range p.since {
		for _, x := range slices.Concat(p.named(n.movable), p.naming(n.movable)) {
			switch side, at := p.side(x, 0); side {
			case sideBack:
				n.back = p.title(x)
			case sideStays:
				n.stays = p.title(x)
			case sideNew:
				if at != i {
					n.near = append(n.near, at)
					p.since[at].near = append(p.since[at].near, i)
				}
			}
		}
	}
	// What is tied together goes the same way.
	seen := make([]bool, len(p.since))
	for i := range p.since {
		if seen[i] {
			continue
		}
		seen[i] = true
		group := []int{i}
		for k := 0; k < len(group); k++ {
			for _, at := range p.since[group[k]].near {
				if !seen[at] {
					seen[at] = true
					group = append(group, at)
				}
			}
		}
		var back, stays *newcomer
		picked := false
		for _, at := range group {
			n := p.since[at]
			picked = picked || n.picked
			if n.back != "" && back == nil {
				back = n
			}
			if n.stays != "" && stays == nil {
				stays = n
			}
		}
		if back != nil && stays != nil {
			if back == stays {
				return p, fmt.Errorf("%s is newer than the merge and belongs to both: %s goes back and %s stays. Change or cancel %s first", p.title(back.movable), back.back, stays.stays, p.title(back.movable))
			}
			return p, fmt.Errorf("%s and %s are newer than the merge and belong together, but %s goes back and %s stays. Change or cancel one of them first", p.title(back.movable), p.title(stays.movable), back.back, stays.stays)
		}
		if picked && stays != nil {
			return p, fmt.Errorf("%s stays, because %s stays", p.title(stays.movable), stays.stays)
		}
		for _, at := range group {
			n := p.since[at]
			n.goes, n.free = back != nil || picked, back == nil && stays == nil
		}
	}
	if e := p.crossed(); e != nil {
		return p, e
	}
	return p, p.mergedSince()
}

// crossed finds an older document that got a new line about a record of the
// other one, such as a payment that covers invoices of both.
func (p *parting) crossed() error {
	routes := map[string][]int{}
	for x := range p.goes {
		routes[x.Route] = append(routes[x.Route], x.ID)
	}
	mixed := func(line movable, other movable) error {
		return fmt.Errorf("%s covers %s since the merge, and they belong to different records. Take that back first", p.title(line), p.title(other))
	}
	for i := range p.a.model {
		c := &p.a.model[i]
		l, line := p.a.config.Lines[c.Route]
		first, last := p.j.Last[c.Route], p.s.last(c.Route)
		if !line || last <= first {
			continue
		}
		for _, f := range c.Fields {
			if f.Ref == "" || f.Name == l.Link || f.Ref == p.r.Route || p.a.isShared(f.Ref) {
				continue
			}
			look := func(y Row) error {
				if num(y["id"]) <= first || y[f.Key] == nil {
					return nil
				}
				one := movable{c.Route, num(y["id"])}
				two := movable{f.Ref, num(y[f.Key])}
				mine, at := p.side(one, 0)
				theirs, to := p.side(two, 0)
				if mine == sideNew {
					mine = sideStays
					if p.since[at].goes {
						mine = sideBack
					}
				}
				if theirs == sideNew {
					theirs = sideStays
					if p.since[to].goes {
						theirs = sideBack
					}
				}
				if mine != theirs && mine != sideNone && theirs != sideNone {
					return mixed(one, two)
				}
				return nil
			}
			// Whichever is shorter: the new lines, or what goes back.
			if last-first <= len(routes[f.Ref])+len(routes[l.Parent]) {
				for id := first + 1; id <= last; id++ {
					if y := p.s.find(c.Route, id); y != nil {
						if e := look(y); e != nil {
							return e
						}
					}
				}
				continue
			}
			for key, ids := range map[string][]int{f.Key: routes[f.Ref], c.field(l.Link).Key: routes[l.Parent]} {
				for _, id := range ids {
					for _, y := range p.s.where(c.Route, key, float64(id)) {
						if e := look(y); e != nil {
							return e
						}
					}
				}
			}
		}
	}
	return nil
}

// mergedSince refuses when records of both became one after the merge, because
// that one cannot be on both sides.
func (p *parting) mergedSince() error {
	for _, route := range slices.Sorted(maps.Keys(p.j.Links)) {
		c := p.a.resource(route)
		if c == nil {
			continue
		}
		if _, ok := p.a.config.Merges[route]; !ok || route == p.r.Route {
			continue
		}
		mine := map[int]bool{}
		for _, ids := range p.j.Links[route] {
			for _, id := range ids {
				mine[id] = true
			}
		}
		for key, to := range p.s.Merged {
			from, id := splitRecord(key)
			if from != route || id > p.j.Last[route] || mine[id] == mine[to] || !mine[id] && !mine[to] {
				continue
			}
			note, e := p.a.joiningOf(p.s, *c, id, false)
			if e != nil {
				return e
			}
			if note != nil && note.Turn > p.j.Turn || note == nil && mine[id] {
				return fmt.Errorf("%s became part of %s after this merge. Take that back first", numberOf(c, id), numberOf(c, to))
			}
		}
	}
	return nil
}

// unmerge takes a merge back. The record returns with what was its own, as far
// as that still belongs to the one that stayed.
func (a *Engine) unmerge(s *State, r Resource, other int, picked []movable) (*parting, map[string]int, []Row, error) {
	keep := s.into(r.Route, other)
	if keep == 0 {
		return nil, nil, nil, missing
	}
	if a.main().severalCompanies() && a.isShared(r.Route) {
		return nil, nil, nil, errors.New("several companies use this list, so a merge stays")
	}
	j, e := a.joiningOf(s, r, other, true)
	if e != nil {
		return nil, nil, nil, e
	}
	if j == nil {
		return nil, nil, nil, errors.New("this merge is too old to take back")
	}
	if at, e := time.Parse(time.RFC3339Nano, j.At); e != nil || a.now().After(at.AddDate(0, 0, a.config.Merges[r.Route].days())) {
		return nil, nil, nil, errors.New("this merge is too old to take back")
	}
	if j.Into != keep {
		return nil, nil, nil, fmt.Errorf("%s became part of %s later. Take that back first", numberOf(&r, j.Into), numberOf(&r, keep))
	}
	for _, id := range s.absorbed(r.Route, keep) {
		later, e := a.joiningOf(s, r, id, false)
		if e != nil {
			return nil, nil, nil, e
		}
		if later != nil && later.Into == keep && later.Turn > j.Turn {
			return nil, nil, nil, fmt.Errorf("%s became part of %s later. Take that back first", numberOf(&r, id), numberOf(&r, keep))
		}
	}
	x := s.find(r.Route, keep)
	if x == nil {
		return nil, nil, nil, missing
	}
	if !a.editable(r, x) {
		return nil, nil, nil, fmt.Errorf("%s cannot be changed any more", numberOf(&r, keep))
	}
	p, e := a.sides(s, r, keep, j, picked)
	if e != nil {
		return p, nil, nil, e
	}

	// The record comes back first, because the others point at it.
	y := Row{"id": float64(other), "version": float64(1)}
	for _, f := range r.Fields {
		v := j.Row[f.Name]
		if f.Key == "id" || f.Formula != "" || !present(v) {
			continue
		}
		if f.Key == "version" {
			v = float64(num(v) + 1)
		}
		if f.Ref != "" && s.find(f.Ref, num(v)) == nil && !(f.Ref == r.Route && num(v) == other) {
			to := s.into(f.Ref, num(v))
			if to == 0 && !f.Optional {
				return p, nil, nil, fmt.Errorf("%s of %s is gone", f.Label, numberOf(&r, other))
			}
			if v = float64(to); to == 0 {
				continue
			}
		}
		if f.Any && f.Optional {
			if at, id := splitRecord(plain(v)); s.find(at, id) == nil {
				continue
			}
		}
		y[f.Key] = v
	}
	s.returned(r.Route, other, j)
	s.put(r.Route, y)
	for _, f := range r.Fields {
		if f.Follows != "" {
			if v := a.trailing(s, r, f, y); v != nil {
				y[f.Key] = v
			} else {
				delete(y, f.Key)
			}
		}
	}
	if _, e = a.calculate(s, r, y); e != nil {
		return p, nil, nil, e
	}

	// Everything of its own points at it again.
	c := a.relinking()
	from, to := joinRecord(r.Route, keep), joinRecord(r.Route, other)
	for _, route := range slices.Sorted(maps.Keys(j.Links)) {
		child := a.resource(route)
		if child == nil {
			continue
		}
		for _, name := range slices.Sorted(maps.Keys(j.Links[route])) {
			f := child.field(name)
			if f == nil {
				continue
			}
			for _, id := range j.Links[route][name] {
				z := s.find(route, id)
				if z == nil || route == r.Route && id == other {
					continue
				}
				switch {
				case f.Ref == r.Route && num(z[f.Key]) == keep:
					c.change(s, route, id)[f.Key] = float64(other)
				case f.Any && z[f.Key] == from:
					c.change(s, route, id)[f.Key] = to
				case f.Many == r.Route:
					list := several(z[f.Key])
					n := slices.Index(list, keep)
					if n < 0 || slices.Contains(list, other) {
						continue
					}
					if slices.Contains(j.Both[route][name], id) {
						list = append(list, other)
					} else {
						list[n] = other
					}
					c.change(s, route, id)[f.Key] = joinSeveral(list)
				}
			}
		}
	}
	for _, n := range p.since {
		if !n.goes {
			continue
		}
		for _, name := range n.links {
			c.change(s, n.Route, n.ID)[a.resource(n.Route).field(name).Key] = float64(other)
		}
	}
	for _, name := range j.Cut {
		if f := r.field(name); f != nil && f.Ref == r.Route && !present(s.find(r.Route, keep)[f.Key]) {
			c.change(s, r.Route, keep)[f.Key] = float64(other)
		}
	}
	moved, e := c.follow(s)
	if e != nil {
		return p, nil, nil, e
	}
	for _, id := range j.Runs {
		if id > 0 && id <= len(s.Runs) && s.Runs[id-1].Resource == r.Route && s.Runs[id-1].Record == keep {
			s.Runs[id-1].Record = other
		}
	}
	a.followAgain(s, to, j.Followers)

	// The one that stayed gives back what it took. A value that somebody changed
	// since then is theirs.
	x = s.find(r.Route, keep)
	input := Row{r.prefix() + "_version": x["version"]}
	kept := []Row{}
	for _, f := range r.Fields {
		g, ok := j.Given[f.Name]
		if !ok || !a.movesOver(f) {
			continue
		}
		if !alike(x[f.Key], g.To) {
			kept = append(kept, Row{"field": f, "was": g.From, "now": x[f.Key]})
			continue
		}
		if f.Ref != "" && present(g.From) && s.find(f.Ref, num(g.From)) == nil {
			kept = append(kept, Row{"field": f, "was": g.From, "now": x[f.Key]})
			continue
		}
		input[f.Name] = g.From
	}
	if x, e = a.applyOperation(s, r, keep, input, false, mergeAction); e != nil {
		return p, nil, nil, e
	}
	a.touch(r, x)
	y = s.edit(r.Route, other)
	if _, e = a.calculate(s, r, y); e != nil {
		return p, nil, nil, e
	}
	if e = a.carry(s, r, Row{}, y); e != nil {
		return p, nil, nil, e
	}
	if s.Apart = maps.Clone(s.Apart); s.Apart == nil {
		s.Apart = map[string]bool{}
	}
	s.Apart[pairKey(r.Route, keep, other)] = true
	a.happened(s, r, other, "Came back out of "+numberOf(&r, keep), nil)
	a.ran(s, r, keep, "Gave back "+numberOf(&r, other))
	return p, moved, kept, nil
}

// severalCompanies tells whether there is more than the first company.
func (a *Engine) severalCompanies() bool {
	return a.follower() || len(a.state.Companies) > 0
}

// returned undoes what gone noted.
func (s *State) returned(route string, id int, j *joining) {
	s.Merged = maps.Clone(s.Merged)
	delete(s.Merged, joinRecord(route, id))
	for _, earlier := range j.Earlier {
		s.Merged[joinRecord(route, earlier)] = id
	}
	if len(j.Apart) > 0 {
		s.Apart = maps.Clone(s.Apart)
		if s.Apart == nil {
			s.Apart = map[string]bool{}
		}
		for _, key := range j.Apart {
			s.Apart[key] = true
		}
	}
}

// followAgain lets people follow a record who followed both before.
func (a *Engine) followAgain(s *State, about string, rows []Row) {
	t := a.talk()
	if t == nil {
		return
	}
	for _, x := range rows {
		person := num(x["person"])
		if s.find(a.config.IdentityResource, person) == nil || slices.ContainsFunc(s.where(t.follows.Route, t.followed, about), func(y Row) bool { return num(y[t.person]) == person }) {
			continue
		}
		id := max(s.Sequences[t.follows.Route], s.last(t.follows.Route)) + 1
		s.put(t.follows.Route, Row{"id": float64(id), "version": float64(1), t.person: float64(person), t.followed: about, t.seen: x["seen"], t.silence: x["silence"] == true})
	}
}

// joined lists the merges into a record, or into any of a list, that can still
// be taken back. The newest comes first.
func (v *view) joined(route string, id any) []Row {
	out := []Row{}
	r, at := v.a.resource(route), idIn(id)
	if r == nil || !v.a.mayMerge(route, v.a.policy == nil) {
		return out
	}
	main := v.a.main()
	s := main.state
	full := main.resource(route)
	add := func(x Row) {
		m, _ := x["merge"].(map[string]any)
		from := num(x["id"])
		to := s.into(route, from)
		made, e := time.Parse(time.RFC3339Nano, argString(m, "at"))
		if m == nil || to == 0 || e != nil || at > 0 && to != at || !v.a.reads(route, to) {
			return
		}
		until := made.AddDate(0, 0, main.config.Merges[route].days())
		if main.now().After(until) {
			return
		}
		row, _ := m["row"].(map[string]any)
		title := ""
		if f := main.headline(route); f != nil && !f.protected() {
			title = plain(row[f.Name])
		}
		e2 := v.entry(x)
		out = append(out, Row{"id": from, "number": numberOf(r, from), "title": title, "into": to, "intoNumber": numberOf(r, to), "at": argString(m, "at"), "until": main.localDate(until.UTC().Format(time.RFC3339)), "who": e2["who"]})
	}
	for _, x := range main.pastEvents(&s, "body->>'kind'=$1 AND body->'merge' IS NOT NULL", full.Alias) {
		add(x.body)
	}
	for _, x := range s.Events {
		if x["merge"] != nil && x["kind"] == full.Alias {
			add(x)
		}
	}
	// A record that went away twice has one merge that counts.
	seen := map[int]bool{}
	slices.Reverse(out)
	return slices.DeleteFunc(out, func(x Row) bool { n := x["id"].(int); was := seen[n]; seen[n] = true; return was })
}

// unmerging tries what taking a merge back does, and says what would happen.
// Along are the newcomers that go with it.
func (v *view) unmerging(route string, other any, along ...string) (Row, error) {
	r, id := v.a.resource(route), idIn(other)
	if r == nil || !v.a.mayMerge(route, v.a.policy == nil) {
		return nil, forbidden
	}
	keep := v.a.main().state.into(route, id)
	if keep == 0 || !v.a.reads(route, keep) {
		return nil, missing
	}
	x := v.a.state.find(route, keep)
	if x == nil {
		return nil, missing
	}
	out := Row{"route": route, "id": id, "number": numberOf(r, id), "keep": keep, "keepNumber": numberOf(r, keep), "version": x["version"], "problem": "", "fields": []Row{}, "kept": []Row{}, "moves": []Row{}, "rest": 0, "since": []Row{}}
	picked, e := pickedAlong(along)
	if e != nil {
		return nil, e
	}
	full := v.a.writer()
	s := full.state.clone()
	j, e := full.joiningOf(&s, *full.resource(route), id, false)
	if e != nil {
		return nil, e
	}
	p, moved, kept, e := full.unmerge(&s, *full.resource(route), id, picked)
	if e == nil {
		if e = full.settle(&s, false, false); e == nil {
			e = full.validate(s)
		}
	}
	if e != nil {
		out["problem"] = e.Error()
	}
	if j != nil {
		fields := []Row{}
		for _, f := range r.Fields {
			g, ok := j.Given[f.Name]
			if !ok || v.a.masks(f) || e == nil && slices.ContainsFunc(kept, func(k Row) bool { return k["field"].(Field).Name == f.Name }) {
				continue
			}
			fields = append(fields, Row{"name": f.Name, "label": f.Label, "now": v.told(r, f, keep, g.To), "back": v.told(r, f, keep, g.From)})
		}
		out["fields"] = fields
		if f := v.a.headline(route); f != nil && !v.a.masks(*f) {
			out["title"] = plain(j.Row[f.Name])
		}
	}
	list := []Row{}
	for _, k := range kept {
		f := *r.field(k["field"].(Field).Name)
		if r.field(f.Name) != nil && !v.a.masks(f) {
			list = append(list, Row{"name": f.Name, "label": f.Label, "now": v.told(r, f, keep, k["now"])})
		}
	}
	out["kept"] = list
	if p != nil {
		since, hidden := []Row{}, 0
		for _, n := range p.since {
			c := v.a.resource(n.Route)
			if c == nil || !v.a.reads(n.Route, n.ID) || v.a.isLine(n.Route) {
				hidden++
				continue
			}
			since = append(since, Row{"key": joinRecord(n.Route, n.ID), "route": n.Route, "id": n.ID, "number": numberOf(c, n.ID), "title": v.a.recordTitle(*c, v.a.state.find(n.Route, n.ID)), "goes": n.goes, "free": n.free, "with": n.back, "stays": n.stays, "path": v.a.recordPath(n.Route, n.ID)})
		}
		out["since"], out["hidden"] = since, hidden
	}
	if e == nil {
		out["moves"], out["rest"] = v.movesOf(full, moved)
	}
	return out, nil
}

func pickedAlong(list []string) (out []movable, e error) {
	for _, text := range list {
		for _, one := range strings.Fields(strings.ReplaceAll(text, ",", " ")) {
			route, id := splitRecord(one)
			if route == "" || id < 1 {
				return nil, errors.New("along is a list of records, such as orders/12")
			}
			out = append(out, movable{route, id})
		}
	}
	return out, nil
}

// unmergeRequest takes a merge back for the caller.
func (a *Engine) unmergeRequest(route string, in Row, editor bool) (Row, error) {
	if !a.mayMerge(route, editor) {
		return nil, forbidden
	}
	id := num(in["undo"])
	keep := a.main().state.into(route, id)
	if keep == 0 || !a.reads(route, keep) {
		return nil, missing
	}
	if x := a.state.find(route, keep); x == nil || in["keep_version"] != x["version"] {
		return nil, conflict
	}
	var along []string
	list, ok := in["along"].([]any)
	if !ok && in["along"] != nil {
		return nil, errors.New("along is a list of records, such as orders/12")
	}
	for _, x := range list {
		along = append(along, plain(x))
	}
	picked, e := pickedAlong(along)
	if e != nil {
		return nil, e
	}
	for _, x := range picked {
		if a.resource(x.Route) == nil || !a.reads(x.Route, x.ID) {
			return nil, missing
		}
	}
	full := a.writer()
	s := full.state.clone()
	_, moved, _, e := full.unmerge(&s, *full.resource(route), id, picked)
	if e != nil {
		return nil, e
	}
	if e = a.main().commit(s); e != nil {
		return nil, e
	}
	n := 0
	for child, count := range moved {
		if !full.isLine(child) {
			n += count
		}
	}
	return Row{"route": route, "id": id, "keep": keep, "moved": n}, nil
}

// joinedHTTP answers GET /api/merges/accounts?undo=7 and ?recent=1.
func (a *Engine) joinedHTTP(w http.ResponseWriter, r *http.Request, route string, editor bool) bool {
	v, ask := &view{a: a}, r.URL.Query()
	switch {
	case ask.Get("undo") != "":
		out, e := v.unmerging(route, parseID(ask.Get("undo")), ask["along"]...)
		result(w, out, e)
	case ask.Get("recent") != "":
		if !a.mayMerge(route, editor) {
			result(w, nil, forbidden)
			return true
		}
		result(w, Row{"route": route, "merges": v.joined(route, parseID(ask.Get("into")))}, nil)
	default:
		return false
	}
	return true
}

// joiningTime sorts as text, with all of its decimals.
const joiningTime = "2006-01-02T15:04:05.000000000Z07:00"

// rotateJoinings seals the protected values in the notes with the next key.
func (a *Engine) rotateJoinings(ctx context.Context, tx *sql.Tx, next *Engine) error {
	ns := a.db.schema
	rows, e := tx.QueryContext(ctx, "SELECT key,body FROM "+ns+"history WHERE kind='event' AND body->'merge' IS NOT NULL FOR UPDATE")
	if e != nil {
		return e
	}
	bodies := map[string]Row{}
	for rows.Next() {
		var key string
		var raw []byte
		var x Row
		if e = rows.Scan(&key, &raw); e == nil {
			e = json.Unmarshal(raw, &x)
		}
		if e != nil {
			rows.Close()
			return e
		}
		bodies[key] = x
	}
	rows.Close()
	if e = rows.Err(); e != nil {
		return e
	}
	for _, key := range slices.Sorted(maps.Keys(bodies)) {
		x, j := bodies[key], &joining{}
		if e = json.Unmarshal(encode(x["merge"]), j); e != nil {
			return e
		}
		for i := range a.model {
			if r := a.model[i]; r.Alias == x["kind"] {
				if e = a.sealJoining(r, j, false); e == nil {
					e = next.sealJoining(r, j, true)
				}
				if e != nil {
					return e
				}
			}
		}
		x["merge"] = j
		if _, e = tx.ExecContext(ctx, "UPDATE "+ns+"history SET body=$1 WHERE kind='event' AND key=$2", encode(x), key); e != nil {
			return e
		}
	}
	return nil
}

func plainEvents(list []Row) []Row {
	if !slices.ContainsFunc(list, func(x Row) bool { return x["merge"] != nil }) {
		return list
	}
	out := make([]Row, len(list))
	for i, x := range list {
		out[i] = withoutNote(x)
	}
	return out
}
