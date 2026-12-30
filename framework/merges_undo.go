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
	// Along are the lists of which both had one, and those became one as well.
	Along []string `json:"along,omitempty"`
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

// noteOf finds the note about a record that went away as it is kept. The second
// result keeps another one instead, or none.
func (a *Engine) noteOf(s *State, r Resource, id int) (found map[string]any, keep func(map[string]any)) {
	for _, x := range a.main().pastEvents(s, "body->>'kind'=$1 AND body->>'id'=$2 AND body->'merge' IS NOT NULL", r.Alias, fmt.Sprint(id)) {
		if m, ok := x.body["merge"].(map[string]any); ok {
			found, keep = m, func(next map[string]any) {
				s.retell(x, argString(x.body, "text"))
				if s.recast[x.at]["merge"] = next; next == nil {
					delete(s.recast[x.at], "merge")
				}
			}
		}
	}
	for _, i := range s.about(r.Alias, id) {
		if m, ok := s.Events[i]["merge"].(map[string]any); ok {
			found, keep = m, func(next map[string]any) {
				if s.forgetJoining(i); next != nil {
					s.Events[i]["merge"] = next
				}
			}
		}
	}
	return
}

// alsoLinked adds a record to those that pointed at one that went away. It
// came back itself after that one had gone.
func (a *Engine) alsoLinked(s *State, gone Resource, id int, route, field string, from int) {
	for steps := 0; steps < 100 && id > 0 && s.find(gone.Route, id) == nil; steps++ {
		m, keep := a.noteOf(s, gone, id)
		if m == nil {
			return
		}
		j := &joining{}
		if json.Unmarshal(encode(m), j) != nil {
			return
		}
		j.link(route, field, from, false)
		next := map[string]any{}
		if json.Unmarshal(encode(j), &next) != nil {
			return
		}
		keep(next)
		id = j.Into
	}
}

// joiningOf reads the note about a record that went away, and forgets it when
// the caller is about to take the merge back.
func (a *Engine) joiningOf(s *State, r Resource, id int, forget bool) (*joining, error) {
	main := a.main()
	found, keep := a.noteOf(s, r, id)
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
		keep(nil)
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
	loose  bool // may be about both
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
	// What the history says about older records that changed since the merge.
	changed map[movable]*earlierLinks
	order   []movable
	gained  map[movable]bool // they were of somebody else, or of nobody
	had     map[string][]any // values the two had together, by field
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

// loose tells whether a record may be about both.
func (p *parting) loose(x movable) bool {
	return p.among(p.a.config.Merges[p.r.Route].Loose, x)
}

// among tells whether a record, or the one it is a line of, is in one of some
// lists with a view.
func (p *parting) among(list map[string]string, x movable) bool {
	if len(list) == 0 {
		return false
	}
	y := p.s.find(x.Route, x.ID)
	if l, ok := p.a.config.Lines[x.Route]; ok && y != nil {
		x = movable{l.Parent, num(y[p.a.resource(x.Route).field(l.Link).Key])}
		y = p.s.find(x.Route, x.ID)
	}
	view, ok := list[x.Route]
	if !ok || y == nil {
		return false
	}
	fits := p.a.inView(p.a.resource(x.Route), view)
	return fits == nil || fits(y)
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
	if c == nil || depth > 4 {
		return sideNone, 0
	}
	if y == nil {
		if to := p.s.into(x.Route, x.ID); to > 0 {
			return p.side(movable{x.Route, to}, depth+1)
		}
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

// ends tells whose a record is once every newcomer has its place.
func (p *parting) ends(x movable) int {
	side, at := p.side(x, 0)
	if side != sideNew {
		return side
	}
	if p.since[at].goes {
		return sideBack
	}
	return sideStays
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

// movedThen finds what the merge moved and still belongs to the one that stayed.
func (p *parting) movedThen() {
	for route, fields := range p.j.Links {
		c := p.a.resource(route)
		if c == nil {
			continue
		}
		for name, ids := range fields {
			f := c.field(name)
			if f == nil || f.Ref != p.r.Route {
				continue
			}
			for _, id := range ids {
				if y := p.s.find(route, id); y != nil && num(y[f.Key]) == p.keep {
					p.goes[movable{route, id}] = true
				}
			}
		}
	}
}

// sides finds the records that go back and what came since. Picked are the
// newcomers that a person wants to go along.
func (a *Engine) sides(s *State, r Resource, keep int, j *joining, picked []movable) (*parting, error) {
	p := &parting{a: a, s: s, r: r, keep: keep, j: j, goes: map[movable]bool{}, at: map[movable]int{}}
	if len(j.Along) > 0 {
		return p, fmt.Errorf("their %s became one as well, and nobody can tell what is left of whom, so the two stay together", strings.ToLower(label(j.Along[0])))
	}
	p.movedThen()
	p.readHistory()
	gained := map[string]bool{}
	for x := range p.gained {
		gained[x.Route] = true
	}
	for i := range a.model {
		c := &a.model[i]
		if slices.Contains(a.internal(), c.Route) || s.last(c.Route) <= j.Last[c.Route] && !gained[c.Route] {
			continue
		}
		for _, f := range p.belongs(c) {
			if f.Follows != "" {
				continue
			}
			for _, y := range s.where(c.Route, f.Key, float64(keep)) {
				x := movable{c.Route, num(y["id"])}
				if x.ID <= j.Last[c.Route] && !p.gained[x] || c.Route == r.Route && x.ID == keep {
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
	if e := p.mergedSince(); e != nil {
		return p, e
	}
	for _, x := range picked {
		if _, ok := p.at[x]; !ok {
			return nil, errors.New("what goes along has changed. Look at it again")
		}
	}
	for i, n := range p.since {
		n.loose = p.loose(n.movable)
		names := p.named(n.movable)
		tied := slices.Concat(names, p.naming(n.movable))
		for i, x := range tied[:len(tied):len(tied)] {
			// What belongs to nobody itself can tie two others, such as the use of a
			// credit for an invoice. An older one that names a newcomer got that link
			// since the merge, such as hours that are on an invoice now.
			if side, _ := p.side(x, 0); side == sideNone && (x.ID > j.Last[x.Route] || i >= len(names)) && !p.a.isLine(x.Route) && !p.loose(x) {
				tied = append(tied, p.named(x)...)
			}
		}
		for _, x := range tied {
			switch side, at := p.side(x, 0); side {
			case sideBack:
				n.back = p.title(x)
			case sideStays:
				n.stays = p.title(x)
			case sideNew:
				if at != i && !n.loose && !p.loose(x) {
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
		if len(group) == 1 && p.since[i].loose && stays != nil {
			back, picked = nil, false
		}
		if back != nil && stays != nil {
			if back == stays {
				return p, fmt.Errorf("%s was added since the merge and belongs to both: %s goes back and %s stays. The merge stays as long as that is so", p.title(back.movable), back.back, stays.stays)
			}
			return p, fmt.Errorf("%s and %s were added since the merge and belong together, but %s goes back and %s stays. The merge stays as long as that is so", p.title(back.movable), p.title(stays.movable), back.back, stays.stays)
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
	return p, p.bookedSince()
}

// bookedSince refuses when anything was booked after the merge. Money cannot be
// handed to somebody else afterwards, and what a document is tied to does not
// prove whose it is.
func (p *parting) bookedSince() error {
	list := p.a.config.Merges[p.r.Route].Booked
	refuse := func(x movable) error {
		return fmt.Errorf("%s was booked since the merge, so the two stay together", p.title(x))
	}
	for _, n := range p.since {
		if p.among(list, n.movable) {
			return refuse(n.movable)
		}
	}
	for _, x := range p.repicked(false) {
		if p.among(list, x) {
			return refuse(x)
		}
	}
	return nil
}

// repicked lists older records of which somebody chose the customer again since
// the merge, and those of which nobody can tell. With copied it also lists those
// in which a value changed that comes from the customer.
func (p *parting) repicked(copied bool) (out []movable) {
	for _, x := range p.order {
		if _, ok := p.at[x]; ok || x.ID > p.j.Last[x.Route] || p.s.find(x.Route, x.ID) == nil {
			continue
		}
		links, r := p.changed[x], p.a.resource(x.Route)
		own := p.belongs(r)
		if copied {
			for _, f := range r.Fields {
				if slices.ContainsFunc(f.sources(), func(from string) bool {
					link, _, _ := strings.Cut(from, ".")
					return r.field(link).Ref == p.r.Route
				}) {
					own = append(own, f)
				}
			}
		}
		if slices.ContainsFunc(own, func(f Field) bool {
			_, ok := links.was[f.Name]
			return ok || links.unclear
		}) {
			out = append(out, x)
		}
	}
	return
}

// recopy looks at what documents copied from the two while they were one, now
// that each is itself again. A text such as an address becomes that of the one
// it belongs to. Taxes, terms and prices have to be those of its owner, because
// others would make a wrong document.
func (p *parting) recopy(merged Row, other int) error {
	c, s := p.a.relinking(), p.s
	look := func(at movable, id int) error {
		r, x, owner := p.a.resource(at.Route), s.find(at.Route, at.ID), s.find(p.r.Route, id)
		// What was booked can still lead to an invoice, such as the last days of
		// a subscription that ended.
		if x == nil || owner == nil || p.a.over(*r, x) && !p.among(p.a.config.Merges[p.r.Route].Booked, at) {
			return nil
		}
		money := slices.ContainsFunc(r.Fields, func(f Field) bool { return f.CurrencyField != "" })
		for _, f := range r.Fields {
			if f.From == "" {
				continue
			}
			fields := []*Field{}
			for _, from := range strings.Split(f.From, ",") {
				link, name, _ := strings.Cut(strings.TrimSpace(from), ".")
				if l := r.field(link); l == nil || l.Ref != p.r.Route || num(x[l.Key]) != id {
					continue
				}
				if g := p.r.field(name); g != nil {
					fields = append(fields, g)
				}
			}
			of := func(row Row) any {
				for _, g := range fields {
					if present(row[g.Key]) {
						return row[g.Key]
					}
				}
				return nil
			}
			if f.Ref != "" {
				if len(fields) == 0 || !money {
					continue
				}
				// Whatever it copied and when, it has to be what its owner gives.
				theirs := p.a.inherited(*s, *r, f, x)
				if theirs == nil {
					theirs = f.Default
				}
				if (present(x[f.Key]) || present(theirs)) && !alike(x[f.Key], theirs) {
					return fmt.Errorf("%s belongs to %s and has another %s. Change that first, or cancel it", p.title(at), numberOf(&p.r, id), strings.ToLower(f.Label))
				}
				continue
			}
			now := of(owner)
			copied := present(x[f.Key]) && slices.ContainsFunc(fields, func(g *Field) bool {
				return alike(x[f.Key], merged[g.Key]) || slices.ContainsFunc(p.had[g.Name], func(v any) bool { return present(v) && alike(x[f.Key], v) })
			})
			if !copied || alike(x[f.Key], now) {
				continue
			}
			if f.kind() == "text" && p.a.editable(*r, x) {
				if y := c.change(s, at.Route, at.ID); now == nil {
					delete(y, f.Key)
				} else {
					y[f.Key] = now
				}
			}
		}
		return nil
	}
	side := func(goes bool) int {
		if goes {
			return other
		}
		return p.keep
	}
	for _, n := range p.since {
		if e := look(n.movable, side(n.goes)); e != nil {
			return e
		}
	}
	for _, x := range p.repicked(true) {
		if e := look(x, side(p.goes[x])); e != nil {
			return e
		}
	}
	_, e := c.follow(s)
	return e
}

// over tells whether nothing can happen to a record any more.
func (a *Engine) over(r Resource, x Row) bool {
	for name, l := range a.config.Lifecycles {
		if l.Resource == r.Route && r.field(name) != nil {
			return len(l.Allowed[argString(x, r.field(name).Key)]) == 0
		}
	}
	return false
}

// crossed finds what ties a record that goes back to one that stays, such as a
// payment that covers invoices of both, or the use of a credit.
func (p *parting) crossed() error {
	routes := map[string][]int{}
	for x := range p.goes {
		routes[x.Route] = append(routes[x.Route], x.ID)
	}
	for _, n := range p.since {
		if n.goes {
			routes[n.Route] = append(routes[n.Route], n.ID)
		}
	}
	// The lines of those, for the few lists that refer to a line.
	idsOf := func(route string) []int {
		if l, ok := p.a.config.Lines[route]; ok && routes[route] == nil {
			routes[route] = []int{}
			for _, id := range routes[l.Parent] {
				for _, y := range p.a.lineRows(*p.s, route, id) {
					routes[route] = append(routes[route], num(y["id"]))
				}
			}
		}
		return routes[route]
	}
	for i := range p.a.model {
		c := &p.a.model[i]
		first, last := p.j.Last[c.Route], p.s.last(c.Route)
		refs := p.refs(c)
		if last <= first || len(refs) == 0 || slices.Contains(p.a.internal(), c.Route) {
			continue
		}
		look := func(y Row) error {
			if num(y["id"]) <= first {
				return nil
			}
			return p.torn(c, y, refs)
		}
		// Whichever is shorter: the new records, or what goes back.
		n := 0
		for _, f := range refs {
			n += len(idsOf(f.Ref))
		}
		if last-first <= n {
			for id := first + 1; id <= last; id++ {
				if y := p.s.find(c.Route, id); y != nil {
					if e := look(y); e != nil {
						return e
					}
				}
			}
			continue
		}
		for _, f := range refs {
			for _, id := range idsOf(f.Ref) {
				for _, y := range p.s.where(c.Route, f.Key, float64(id)) {
					if e := look(y); e != nil {
						return e
					}
				}
			}
		}
	}
	return p.tiedSince()
}

// refs are the fields that can tie a record to a record of either.
func (p *parting) refs(c *Resource) (out []Field) {
	for _, f := range c.Fields {
		if f.Ref != "" && f.Key != "id" && f.Ref != p.r.Route && !p.a.isShared(f.Ref) {
			out = append(out, f)
		}
	}
	return
}

// torn refuses a record that is about both.
func (p *parting) torn(c *Resource, y Row, refs []Field) error {
	x := movable{c.Route, num(y["id"])}
	var back, stays string
	put := func(side int, name string) {
		if side == sideBack && back == "" {
			back = name
		} else if side == sideStays && stays == "" {
			stays = name
		}
	}
	put(p.ends(x), p.title(x))
	for _, f := range refs {
		if y[f.Key] != nil {
			to := movable{f.Ref, num(y[f.Key])}
			put(p.ends(to), p.title(to))
		}
	}
	if back == "" || stays == "" || p.loose(x) {
		return nil
	}
	if one := p.title(x); one != back && one != stays {
		return fmt.Errorf("%s ties %s to %s since the merge, and they belong to different records. The merge stays as long as that is so", one, back, stays)
	}
	return fmt.Errorf("%s and %s were tied together since the merge, and they belong to different records. The merge stays as long as that is so", back, stays)
}

// earlierLinks are the links of an older record as they were at the merge, as
// far as somebody changed them since. Unclear says that the history lost it.
type earlierLinks struct {
	was     map[string]any
	unclear bool
}

// readHistory collects the links of older records that changed since the merge.
func (p *parting) readHistory() {
	p.changed, p.gained, p.had = map[movable]*earlierLinks{}, map[movable]bool{}, map[string][]any{}
	at := func(x movable) *earlierLinks {
		if p.changed[x] == nil {
			p.changed[x], p.order = &earlierLinks{was: map[string]any{}}, append(p.order, x)
		}
		return p.changed[x]
	}
	look := func(x Row) {
		save, ok := x["save"].(float64)
		i := slices.IndexFunc(p.a.model, func(c Resource) bool { return c.Alias == x["kind"] })
		if !ok || int(save) <= p.j.Turn || i < 0 {
			return
		}
		c := &p.a.model[i]
		if c.Route == p.r.Route && num(x["id"]) == p.keep {
			list, _ := x["changes"].([]any)
			for _, one := range list {
				if m, _ := one.(map[string]any); argString(m, "line") == "" {
					name := argString(m, "field")
					p.had[name] = append(p.had[name], m["from"], m["to"])
				}
			}
		}
		if c.Route == p.r.Route || slices.Contains(p.a.internal(), c.Route) {
			return
		}
		own := movable{c.Route, num(x["id"])}
		list, _ := x["changes"].([]any)
		if text := argString(x, "text"); text == removedText || text == expiredText || len(list) >= mostChanges {
			at(own).unclear = true
			for _, route := range p.a.linesOf(c.Route) {
				for _, y := range p.a.lineRows(*p.s, route, own.ID) {
					at(movable{route, num(y["id"])}).unclear = true
				}
			}
		}
		for _, one := range list {
			m, _ := one.(map[string]any)
			to, of := own, c
			if route := argString(m, "line"); route != "" {
				if of = p.a.resource(route); of == nil {
					continue
				}
				to = movable{route, num(m["id"])}
			}
			name := argString(m, "field")
			if f := of.field(name); f == nil || f.Ref == "" {
				continue
			}
			links := at(to)
			if _, ok := links.was[name]; ok {
				continue // the first change says what it was
			}
			from, told := m["from"]
			if links.was[name] = from; !told {
				links.unclear = true
			}
		}
	}
	for _, x := range p.a.main().pastEvents(p.s, "(body->>'save')::numeric>$1", p.j.Turn) {
		look(x.body)
	}
	for _, x := range p.s.Events {
		look(x)
	}
	for _, x := range p.order {
		y, links := p.s.find(x.Route, x.ID), p.changed[x]
		if y == nil || x.ID > p.j.Last[x.Route] || p.goes[x] {
			continue
		}
		for _, f := range p.belongs(p.a.resource(x.Route)) {
			if was, ok := links.was[f.Name]; num(y[f.Key]) == p.keep && (ok && num(was) != p.keep || links.unclear) {
				p.gained[x] = true
			}
		}
	}
}

// tiedSince looks at older records that changed since the merge. One of them,
// or one of its lines, can have got a link to a record of the other. A link
// that was there before is nobody's concern.
func (p *parting) tiedSince() error {
	for _, x := range p.order {
		y := p.s.find(x.Route, x.ID)
		if y == nil || x.ID > p.j.Last[x.Route] {
			continue
		}
		c, links := p.a.resource(x.Route), p.changed[x]
		refs := p.refs(c)
		e := p.torn(c, y, refs)
		if e == nil {
			continue
		}
		if !links.unclear {
			before, moved := maps.Clone(y), false
			for _, f := range refs {
				if from, ok := links.was[f.Name]; ok {
					now := p.ends(movable{f.Ref, num(y[f.Key])})
					moved = moved || y[f.Key] != nil && now != sideNone && now != p.ends(movable{f.Ref, num(from)})
					before[f.Key] = from
				}
			}
			if !moved && p.torn(c, before, refs) != nil {
				continue
			}
		}
		return e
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
			if note == nil && mine[id] {
				return fmt.Errorf("%s became part of %s after this merge, and that can no longer be taken back", numberOf(c, id), numberOf(c, to))
			}
			if note != nil && note.Turn > p.j.Turn {
				return fmt.Errorf("%s became part of %s after this merge. Take that back first", numberOf(c, id), numberOf(c, to))
			}
		}
	}
	return nil
}

// mergedLater corrects the notes of records that became another one after this
// merge. They would come back with a link to the one that stayed, while they
// were of the one that returns.
func (p *parting) mergedLater(other int) {
	a, s := p.a, p.s
	was, now := joinRecord(p.r.Route, p.keep), joinRecord(p.r.Route, other)
	for _, key := range slices.Sorted(maps.Keys(s.Merged)) {
		route, id := splitRecord(key)
		c := a.resource(route)
		if c == nil {
			continue
		}
		var fields []Field
		for _, f := range c.Fields {
			if f.Key != "id" && (f.Ref == p.r.Route || f.Any || f.Many == p.r.Route) {
				fields = append(fields, f)
			}
		}
		moved := func(f Field) bool {
			if id > p.j.Last[route] {
				return p.ends(movable{route, s.Merged[key]}) == sideBack
			}
			return slices.Contains(p.j.Links[route][f.Name], id)
		}
		if !slices.ContainsFunc(fields, moved) {
			continue
		}
		m, keep := a.noteOf(s, *c, id)
		row, _ := m["row"].(map[string]any)
		if row == nil {
			continue
		}
		row = maps.Clone(row)
		changed := false
		for _, f := range fields {
			if !moved(f) {
				continue
			}
			v := row[f.Name]
			switch {
			case f.Ref == p.r.Route && num(v) == p.keep:
				v = float64(other)
			case f.Any && v == was:
				v = now
			case f.Many == p.r.Route && slices.Contains(several(v), p.keep):
				list := several(v)
				if slices.Contains(p.j.Both[route][f.Name], id) {
					list = append(list, other)
				} else {
					list[slices.Index(list, p.keep)] = other
				}
				v = joinSeveral(list)
			default:
				continue
			}
			row[f.Name], changed = v, true
		}
		if changed {
			m = maps.Clone(m)
			m["row"] = row
			keep(m)
		}
	}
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
	merged := maps.Clone(x)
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
			was, to := num(v), s.into(f.Ref, num(v))
			if to > 0 {
				a.alsoLinked(s, *a.resource(f.Ref), was, r.Route, f.Name, other)
			}
			if to == 0 && !f.Optional {
				return p, nil, nil, fmt.Errorf("%s of %s is gone", f.Label, numberOf(&r, other))
			}
			if v = float64(to); to == 0 {
				continue
			}
		}
		if f.Any && f.Optional {
			if at, id := splitRecord(plain(v)); s.find(at, id) == nil {
				to := s.into(at, id)
				if to == 0 {
					continue
				}
				a.alsoLinked(s, *a.resource(at), id, r.Route, f.Name, other)
				v = joinRecord(at, to)
			}
		}
		if _, ok := a.config.Merges[f.Many]; ok && f.Many != "" {
			var list []int
			for _, id := range several(v) {
				if s.find(f.Many, id) == nil {
					to := s.into(f.Many, id)
					if to == 0 {
						continue
					}
					a.alsoLinked(s, *a.resource(f.Many), id, r.Route, f.Name, other)
					id = to
				}
				if !slices.Contains(list, id) {
					list = append(list, id)
				}
			}
			v = joinSeveral(list)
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
		if _, ok := j.Given[name]; ok {
			continue
		}
		if f := r.field(name); f != nil && f.Ref == r.Route && !present(s.find(r.Route, keep)[f.Key]) {
			c.change(s, r.Route, keep)[f.Key] = float64(other)
		}
	}
	p.mergedLater(other)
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
		if !alike(x[f.Key], g.To) && !(f.Ref != "" && f.Ref != r.Route && present(x[f.Key]) && s.into(f.Ref, num(g.To)) == num(x[f.Key])) {
			kept = append(kept, Row{"field": f, "was": g.From, "now": x[f.Key]})
			continue
		}
		if f.Ref != "" && present(g.From) && s.find(f.Ref, num(g.From)) == nil {
			if to := s.into(f.Ref, num(g.From)); to > 0 && !(f.Ref == r.Route && to == keep) {
				input[f.Name] = float64(to)
				continue
			}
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
	if e = p.recopy(merged, other); e != nil {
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
		if m == nil || m["along"] != nil || to == 0 || e != nil || at > 0 && to != at || !v.a.reads(route, to) {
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
		out["problem"] = v.a.words().message(e.Error())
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
	s.unruled = true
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
