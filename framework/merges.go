package binnenkern

import (
	"cmp"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
)

// Merge lets somebody make one record of two that stand for the same thing,
// such as a customer who was added twice. Everything that points at the second
// one points at the first one afterwards.
type Merge struct {
	// Alike lists the fields that give two of them away. The fields of one set
	// have to agree together, such as the name and the customer of a contact.
	Alike [][]string
	// Typos names texts of those sets in which one letter can differ.
	Typos []string `json:"Typos,omitempty"`
	// Same names fields that hold two records apart when they differ, such as
	// the currency of a customer.
	Same []string `json:"Same,omitempty"`
	// Undo is for how many days somebody can take a merge back. It is 90 when
	// it is left out.
	Undo int `json:"Undo,omitempty"`
	// Loose names lists of records that may be about both after a merge is taken
	// back, such as letters that were sent. They stay with the one that stayed.
	// The view says for which records it holds, and is empty for all.
	Loose map[string]string `json:"Loose,omitempty"`
	// Booked names lists of records that nobody can move to somebody else any
	// more, such as invoices that were sent and payments, with a view that is
	// empty for all. One from after the merge keeps the two together.
	Booked map[string]string `json:"Booked,omitempty"`
	// Along lists what each record can have only one of, such as the loyalty card
	// of a customer. When both have one, those become one as well, as long as the
	// fields named here are the same.
	Along map[string][]string `json:"Along,omitempty"`
}

const (
	mergeAction = "@merge"
	mostTwins   = 50 // records with one value that are compared with each other
	mostPairs   = 200
)

func (a *Engine) checkMerges() error {
	for route, m := range a.config.Merges {
		r := a.resource(route)
		_, parts := a.config.Instalments[route]
		if r == nil || a.isLine(route) || parts || len(a.linesOf(route)) > 0 || slices.Contains(a.internal(), route) || slices.Contains(a.config.Singles, route) || route == a.config.IdentityResource || len(m.Alike) == 0 {
			return fmt.Errorf("records of %s cannot be merged", route)
		}
		if c := a.config.Discussions; c != nil && slices.Contains(c.resources(), route) {
			return fmt.Errorf("records of %s cannot be merged", route)
		}
		for _, set := range m.Alike {
			if len(set) == 0 {
				return fmt.Errorf("merging %s needs fields that are alike", route)
			}
			for _, name := range set {
				if f := r.field(name); f == nil || f.Private || f.Many != "" || f.Formula != "" {
					return fmt.Errorf("merging %s cannot compare %s", route, name)
				}
			}
		}
		for _, name := range m.Typos {
			if f := r.field(name); f == nil || f.kind() != "text" || !slices.ContainsFunc(m.Alike, func(set []string) bool { return slices.Contains(set, name) }) {
				return fmt.Errorf("merging %s cannot allow for typing errors in %s", route, name)
			}
		}
		if m.Undo < 0 || m.Undo > 3660 {
			return fmt.Errorf("merging %s can be taken back for 1 to 3660 days", route)
		}
		for name, view := range m.Loose {
			if c := a.resource(name); c == nil || c.Route == route || a.isLine(name) || view != "" && a.config.Views[name][view] == nil {
				return fmt.Errorf("merging %s cannot leave %s with both", route, name)
			}
		}
		for name, view := range m.Booked {
			if c := a.resource(name); c == nil || c.Route == route || a.isLine(name) || view != "" && a.config.Views[name][view] == nil || a.linkTo(name, route) == nil {
				return fmt.Errorf("merging %s cannot look at what is booked in %s", route, name)
			}
		}
		for _, name := range m.Same {
			if f := r.field(name); f == nil || f.Managed || f.Formula != "" {
				return fmt.Errorf("merging %s needs a field instead of %s", route, name)
			}
		}
		for with, same := range m.Along {
			to := a.resource(with)
			if to == nil || a.isLine(with) || len(a.linesOf(with)) > 0 || to.only(route) == nil || slices.ContainsFunc(same, func(name string) bool { return to.field(name) == nil }) {
				return fmt.Errorf("%s cannot be merged along with %s", with, route)
			}
		}
	}
	for role, p := range a.config.Policies {
		for _, route := range p.Merge {
			if _, ok := a.config.Merges[route]; !ok || !slices.Contains(p.Edit, route) {
				return fmt.Errorf("role %s cannot merge %s", role, route)
			}
		}
	}
	return nil
}

// mayMerge tells whether the caller can make one record of two.
func (a *Engine) mayMerge(route string, editor bool) bool {
	if _, ok := a.config.Merges[route]; !ok || !a.mayWrite(route, true, editor) {
		return false
	}
	return a.policy == nil || slices.Contains(a.policy.Merge, route)
}

func pairKey(route string, one, two int) string {
	return joinRecord(route, min(one, two)) + "-" + strconv.Itoa(max(one, two))
}

func pairOf(key string) (route string, one, two int) {
	at := strings.LastIndex(key, "-")
	if at < 0 {
		return
	}
	route, one = splitRecord(key[:at])
	two, _ = strconv.Atoi(key[at+1:])
	return
}

// into says where a merged record went, or 0.
func (s State) into(route string, id int) int { return s.Merged[joinRecord(route, id)] }

// absorbed lists the records that became this one, in order.
func (s State) absorbed(route string, id int) []int {
	var out []int
	for key, to := range s.Merged {
		if from, n := splitRecord(key); to == id && from == route {
			out = append(out, n)
		}
	}
	slices.Sort(out)
	return out
}

// gone notes that a record became another one, also for the ones that became
// this one before.
func (s *State) gone(route string, id, to int) {
	next := maps.Clone(s.Merged)
	if next == nil {
		next = map[string]int{}
	}
	for _, earlier := range s.absorbed(route, id) {
		next[joinRecord(route, earlier)] = to
	}
	next[joinRecord(route, id)] = to
	s.Merged = next
	apart := maps.Clone(s.Apart)
	for key := range apart {
		if from, two, _ := strings.Cut(key, "-"); two != "" {
			if r, one := splitRecord(from); r == route && (one == id || parseID(two) == id) {
				delete(apart, key)
			}
		}
	}
	s.Apart = apart
	if s.Sequences == nil {
		s.Sequences = map[string]int{}
	}
	s.Sequences[route] = max(s.Sequences[route], id)
}

// movesOver tells whether merging can take the value of a field from the other
// record. What the application keeps itself stays with the first one.
func (a *Engine) movesOver(f Field) bool {
	_, state := a.config.Lifecycles[f.Name]
	return !f.Managed && !f.Derived && f.Formula == "" && f.Key != "id" && f.Key != "version" && !state
}

// merge makes one record of two. Take names the fields whose value comes from
// the other one. What is empty in the first one is taken over as well.
func (a *Engine) merge(s *State, r Resource, keep, other int, take []string) (map[string]int, error) {
	x, y := s.find(r.Route, keep), s.find(r.Route, other)
	if x == nil || y == nil {
		return nil, missing
	}
	if keep == other {
		return nil, errors.New("choose two different records")
	}
	if !a.editable(r, x) || !a.editable(r, y) {
		return nil, fmt.Errorf("%s cannot be changed any more", numberOf(&r, keep))
	}
	for _, name := range a.config.Merges[r.Route].Same {
		f := r.field(name)
		one, two := x[f.Key], y[f.Key]
		if f.isCode() {
			one, two = a.currencyOf(r, name, x), a.currencyOf(r, name, y)
		}
		if one != two && present(one) && present(two) {
			return nil, fmt.Errorf("these two have a different %s, so they stay apart", strings.ToLower(f.Label))
		}
	}
	input := Row{r.prefix() + "_version": nil}
	for _, name := range take {
		if f := r.field(name); f == nil || !a.movesOver(*f) {
			return nil, fmt.Errorf("unknown or reserved field %s", name)
		}
	}
	for _, f := range r.Fields {
		v := y[f.Key]
		if !a.movesOver(f) || f.Ref == r.Route && num(v) == keep {
			continue
		}
		if slices.Contains(take, f.Name) || !present(x[f.Key]) && present(v) {
			input[f.Name] = v
		}
	}
	was, mine := maps.Clone(y), maps.Clone(x)
	j := &joining{Into: keep, At: a.now().UTC().Format(joiningTime), Turn: s.Revision, Row: r.project(was, true)}
	along, e := a.mergeAlong(s, r, keep, other, j)
	if e != nil {
		return nil, e
	}
	moved, e := a.repoint(s, r, other, keep, j)
	if e != nil {
		return nil, e
	}
	for route, n := range along {
		moved[route] += n
	}
	input[r.prefix()+"_version"] = s.find(r.Route, keep)["version"]
	x, e = a.applyOperation(s, r, keep, input, false, mergeAction)
	if e != nil {
		return nil, e
	}
	// The second record tells what it said, so nothing gets lost unseen.
	a.happened(s, r, other, "Merged "+numberOf(&r, other)+" into "+numberOf(&r, keep), differences(r, was, x))
	j.Given = map[string]given{}
	for _, f := range r.Fields {
		if a.movesOver(f) && !alike(mine[f.Key], x[f.Key]) {
			j.Given[f.Name] = given{mine[f.Key], x[f.Key]}
		}
	}
	return moved, a.noteJoining(s, r, j)
}

// only is the link of which a record can have no more than one, or nothing.
func (r *Resource) only(route string) *Field {
	for i, f := range r.Fields {
		if f.Ref == route && f.Unique {
			return &r.Fields[i]
		}
	}
	return nil
}

// bothHave names what two records both have and that becomes one with them, or
// nothing. Such a merge cannot be taken back.
func (a *Engine) bothHave(s *State, r Resource, one, two int) string {
	for _, route := range sortedKeys(a.config.Merges[r.Route].Along) {
		link := a.resource(route).only(r.Route).Key
		if len(s.where(route, link, float64(one))) > 0 && len(s.where(route, link, float64(two))) > 0 {
			return strings.ToLower(label(route))
		}
	}
	return ""
}

// mergeAlong makes one of what both records have, and can have only one of.
func (a *Engine) mergeAlong(s *State, r Resource, keep, other int, j *joining) (map[string]int, error) {
	out := map[string]int{}
	along := a.config.Merges[r.Route].Along
	for _, route := range sortedKeys(along) {
		child := *a.resource(route)
		link := child.only(r.Route)
		ours, theirs := s.where(route, link.Key, float64(keep)), s.where(route, link.Key, float64(other))
		if len(ours) == 0 || len(theirs) == 0 {
			continue
		}
		x, y := num(ours[0]["id"]), maps.Clone(theirs[0])
		for _, name := range along[route] {
			if f := child.field(name); ours[0][f.Key] != y[f.Key] {
				return nil, fmt.Errorf("both are in the %s, and the %s differs. As long as it does, these two stay apart", strings.ToLower(label(route)), strings.ToLower(f.Label))
			}
		}
		moved, e := a.repoint(s, child, num(y["id"]), x, nil)
		if e != nil {
			return nil, e
		}
		for k, n := range moved {
			out[k] += n
		}
		out[route]++
		j.Along = append(j.Along, route)
		a.happened(s, child, num(y["id"]), "Merged "+numberOf(&child, num(y["id"]))+" into "+numberOf(&child, x), differences(child, y, s.find(route, x)))
	}
	return out, nil
}

// relinking changes links of many records, and then lets everything follow
// that depends on them.
type relinking struct {
	a      *Engine
	before map[string]map[int]Row
}

func (a *Engine) relinking() *relinking { return &relinking{a, map[string]map[int]Row{}} }
func (c *relinking) change(s *State, route string, id int) Row {
	x := s.edit(route, id)
	if c.before[route] == nil {
		c.before[route] = map[int]Row{}
	}
	if c.before[route][id] == nil {
		c.before[route][id] = maps.Clone(x)
	}
	return x
}

// follow counts the changed records, by kind.
func (c *relinking) follow(s *State) (map[string]int, error) {
	a, moved := c.a, map[string]int{}
	for i := range a.model {
		child := a.model[i]
		for _, id := range slices.Sorted(maps.Keys(c.before[child.Route])) {
			was, x := c.before[child.Route][id], s.edit(child.Route, id)
			moved[child.Route]++
			for _, f := range child.Fields {
				if link, _, _ := strings.Cut(f.Follows, "."); f.Follows != "" && was[child.field(link).Key] != x[child.field(link).Key] {
					if v := a.trailing(s, child, f, x); v != nil {
						x[f.Key] = v
					} else {
						delete(x, f.Key)
					}
				}
			}
			if _, e := a.calculate(s, child, x); e != nil {
				return nil, a.refusing(child, x, e)
			}
			a.touch(child, x)
			if e := a.carry(s, child, was, x); e != nil {
				return nil, e
			}
			if e := a.keepUp(s, child, was, x); e != nil {
				return nil, e
			}
		}
	}
	return moved, nil
}

// repoint lets everything that belongs to one record belong to another, and
// removes the first. It counts what moved, by kind, and notes what it did.
func (a *Engine) repoint(s *State, r Resource, from, to int, j *joining) (map[string]int, error) {
	unread := a.unreadIn(s, r.Route, from, to)
	c := a.relinking()
	old, now := joinRecord(r.Route, from), joinRecord(r.Route, to)
	if j != nil {
		j.Last = map[string]int{}
	}
	for i := range a.model {
		child := &a.model[i]
		if j != nil {
			j.Last[child.Route] = max(s.last(child.Route), s.Sequences[child.Route])
		}
		for _, f := range child.Fields {
			switch {
			case f.Ref == r.Route && f.Key != "id":
				for _, row := range slices.Clone(s.where(child.Route, f.Key, float64(from))) {
					id := num(row["id"])
					if child.Route == r.Route && id == from {
						continue
					}
					x := c.change(s, child.Route, id)
					if x[f.Key] = float64(to); child.Route == r.Route && id == to {
						if !f.Optional {
							return nil, fmt.Errorf("%s of %s is the other one", f.Label, numberOf(&r, to))
						}
						delete(x, f.Key)
						if j != nil {
							j.Cut = append(j.Cut, f.Name)
						}
						continue
					}
					j.link(child.Route, f.Name, id, false)
				}
			case f.Any:
				for _, row := range slices.Clone(s.where(child.Route, f.Key, old)) {
					c.change(s, child.Route, num(row["id"]))[f.Key] = now
					j.link(child.Route, f.Name, num(row["id"]), false)
				}
			case f.Many == r.Route:
				for _, row := range slices.Clone(s.all(child.Route)) {
					list := several(row[f.Key])
					if n := slices.Index(list, from); n >= 0 {
						j.link(child.Route, f.Name, num(row["id"]), false)
						if slices.Contains(list, to) {
							j.link(child.Route, f.Name, num(row["id"]), true)
						}
						list[n] = to
						c.change(s, child.Route, num(row["id"]))[f.Key] = joinSeveral(list)
					}
				}
			}
		}
	}
	moved, e := c.follow(s)
	if e != nil {
		return nil, e
	}
	for i := range s.Runs {
		if x := &s.Runs[i]; x.Resource == r.Route && x.Record == from {
			x.Record = to
			if j != nil {
				j.Runs = append(j.Runs, i+1)
			}
		}
	}
	both := a.followOnce(s, now, unread)
	if j != nil {
		j.Followers, j.Earlier = both, s.absorbed(r.Route, from)
		for key := range s.Apart {
			if at, two, _ := strings.Cut(key, "-"); two != "" {
				if route, one := splitRecord(at); route == r.Route && (one == from || parseID(two) == from) {
					j.Apart = append(j.Apart, key)
				}
			}
		}
		slices.Sort(j.Apart)
	}
	gone := maps.Clone(s.find(r.Route, from))
	s.gone(r.Route, from, to)
	s.remove(r.Route, from)
	return moved, a.carry(s, r, gone, nil)
}

// unreadIn finds who has not read all of either conversation.
func (a *Engine) unreadIn(s *State, route string, ids ...int) map[int]int {
	t := a.talk()
	if t == nil {
		return nil
	}
	out := map[int]int{}
	for _, id := range ids {
		about, last := joinRecord(route, id), 0
		for _, m := range t.said(s, about) {
			last = max(last, num(m["id"]))
		}
		for _, f := range s.where(t.follows.Route, t.followed, about) {
			person, seen := num(f[t.person]), num(f[t.seen])
			if first, ok := out[person]; seen < last && (!ok || seen < first) {
				out[person] = seen
			}
		}
	}
	return out
}

// followOnce leaves one entry for everybody who followed both records, and
// lists the entries that went.
func (a *Engine) followOnce(s *State, about string, unread map[int]int) (both []Row) {
	t := a.talk()
	if t == nil {
		return nil
	}
	first := map[int]Row{}
	for _, f := range slices.Clone(s.where(t.follows.Route, t.followed, about)) {
		person := num(f[t.person])
		x := first[person]
		if x == nil {
			first[person] = s.edit(t.follows.Route, num(f["id"]))
			continue
		}
		both = append(both, Row{"person": f[t.person], "seen": f[t.seen], "silence": f[t.silence]})
		x[t.seen] = float64(max(num(x[t.seen]), num(f[t.seen])))
		x[t.silence] = x[t.silence] == true && f[t.silence] == true
		if n, ok := unread[person]; ok {
			x[t.seen] = float64(n)
		}
		a.touch(*t.follows, x)
		s.remove(t.follows.Route, num(f["id"]))
	}
	return both
}

// masks tells whether the caller must not see a value. An administrator sees
// everything.
func (a *Engine) masks(f Field) bool { return a.policy != nil && a.conceals(f) }

// likeness gives the values by which a record looks like another one. Texts
// that may hold a typing error give every text with one letter less as well.
func (a *Engine) likeness(r Resource, x Row) []string {
	m := a.lookalike(r.Route)
	var out []string
	for i, set := range m.Alike {
		keys := []string{strconv.Itoa(i)}
		for _, name := range set {
			f := r.field(name)
			if f == nil || !present(x[f.Key]) || a.masks(*f) {
				keys = nil
				break
			}
			text := plain(x[f.Key])
			if f.kind() == "text" {
				if text = core(text); len([]rune(text)) < 3 {
					keys = nil
					break
				}
			}
			next := make([]string, 0, len(keys))
			for _, k := range keys {
				next = append(next, k+"|"+text)
			}
			if letters := []rune(text); slices.Contains(m.Typos, name) && len(letters) >= 7 {
				for n := range letters {
					less := string(letters[:n]) + string(letters[n+1:])
					for _, k := range keys {
						next = append(next, k+"|"+less)
					}
				}
			}
			keys = next
		}
		out = append(out, keys...)
	}
	slices.Sort(out)
	return slices.Compact(out)
}

// twins lists the visible records that are probably the same as this one.
func (v *view) twins(route string, id any) []Row {
	r, at := v.a.resource(route), idIn(id)
	if r == nil || !v.a.mayMerge(route, v.a.policy == nil) {
		return nil
	}
	x := v.a.state.find(route, at)
	if x == nil {
		return nil
	}
	apart := v.a.main().state.Apart
	mine := v.a.likeness(*r, x)
	var out []Row
	for _, y := range v.a.maybeTwins(r, x, false) {
		if n := num(y["id"]); n == at || apart[pairKey(route, at, n)] {
			continue
		}
		if slices.ContainsFunc(v.a.likeness(*r, y), func(k string) bool { _, ok := slices.BinarySearch(mine, k); return ok }) {
			out = append(out, v.a.context(*r, y, 0))
		}
	}
	return out
}

// maybeTwins are the records worth comparing with one. A list that stays in
// PostgreSQL is not read whole for one page, so there only the ones with a
// value that is exactly the same count. PostgreSQL cannot search what is sealed
// there, so quick leaves those fields out.
func (a *Engine) maybeTwins(r *Resource, x Row, quick bool) []Row {
	far := a.main().state.distant(r.Route)
	if far == nil {
		return a.state.all(r.Route)
	}
	found := map[int]Row{}
	for _, set := range a.lookalike(r.Route).Alike {
		f := r.field(set[0])
		if f == nil || !present(x[f.Key]) || a.masks(*f) || quick && far.sealed(*f) {
			continue
		}
		for _, y := range a.state.where(r.Route, f.Key, x[f.Key]) {
			found[num(y["id"])] = y
		}
	}
	out := slices.Collect(maps.Values(found))
	inOrder(out)
	return out
}

// duplicates lists pairs of visible records that are probably the same, the
// newest first. The one with the most work on it comes first in a pair.
func (v *view) duplicates(route string) (Row, error) {
	r := v.a.resource(route)
	if r == nil || !v.a.mayMerge(route, v.a.policy == nil) {
		return nil, forbidden
	}
	apart := v.a.main().state.Apart
	with := map[string][]int{}
	for _, x := range v.a.state.all(route) {
		for _, k := range v.a.likeness(*r, x) {
			with[k] = append(with[k], num(x["id"]))
		}
	}
	seen := map[[2]int]bool{}
	for _, ids := range with {
		ids = ids[max(0, len(ids)-mostTwins):]
		for i, one := range ids {
			for _, two := range ids[i+1:] {
				if !apart[pairKey(route, one, two)] {
					seen[[2]int{one, two}] = true
				}
			}
		}
	}
	pairs := slices.SortedFunc(maps.Keys(seen), func(x, y [2]int) int { return cmp.Or(y[1]-x[1], y[0]-x[0]) })
	out := []Row{}
	for _, p := range pairs[:min(len(pairs), mostPairs)] {
		one, two := p[0], p[1]
		if v.a.linksTo(route, two) > v.a.linksTo(route, one) {
			one, two = two, one
		}
		side := func(id int) Row {
			return Row{"id": id, "number": numberOf(r, id), "record": v.a.context(*r, v.a.state.find(route, id), 0), "links": v.a.linksTo(route, id)}
		}
		out = append(out, Row{"keep": side(one), "other": side(two)})
	}
	return Row{"route": route, "count": len(pairs), "pairs": out}, nil
}

// linksTo counts the records that point at one, as far as the caller sees them.
func (a *Engine) linksTo(route string, id int) int {
	n := 0
	for i := range a.model {
		r := &a.model[i]
		if a.isLine(r.Route) || slices.Contains(a.internal(), r.Route) {
			continue
		}
		for _, f := range r.Fields {
			if f.Ref == route && !f.Managed && f.Key != "id" {
				n += len(a.state.where(r.Route, f.Key, float64(id)))
			}
		}
	}
	return n
}

// merging puts two records next to each other, and tries what merging does.
func (v *view) merging(route string, keep, other any) (Row, error) {
	r, one, two := v.a.resource(route), idIn(keep), idIn(other)
	if r == nil || !v.a.mayMerge(route, v.a.policy == nil) {
		return nil, forbidden
	}
	x, y := v.a.state.find(route, one), v.a.state.find(route, two)
	if x == nil || y == nil {
		return nil, missing
	}
	fields := []Row{}
	for _, f := range r.Fields {
		if f.Managed || f.Formula != "" || f.Key == "id" || f.Key == "version" || v.a.masks(f) || sameSeen(x[f.Key], y[f.Key]) {
			continue
		}
		choice := v.a.movesOver(f)
		fields = append(fields, Row{"name": f.Name, "label": f.Label, "keep": v.told(r, f, one, x[f.Key]), "other": v.told(r, f, two, y[f.Key]),
			"choice": choice && present(x[f.Key]) && present(y[f.Key]), "taken": choice && !present(x[f.Key]), "stays": !choice})
	}
	full := v.a.writer()
	s := full.state.clone()
	lasting := full.bothHave(&s, *r, one, two)
	moved, e := full.merge(&s, *full.resource(route), one, two, nil)
	if e == nil {
		if e = full.settle(&s, false, false); e == nil {
			e = full.validate(s)
		}
	}
	out := Row{"route": route, "keep": v.a.context(*r, x, 0), "other": v.a.context(*r, y, 0), "keepNumber": numberOf(r, one), "otherNumber": numberOf(r, two), "fields": fields, "problem": "", "moves": []Row{}, "rest": 0, "lasting": lasting}
	if e != nil {
		out["problem"] = v.a.words().message(e.Error())
		return out, nil
	}
	out["moves"], out["rest"] = v.movesOf(full, moved)
	return out, nil
}

// movesOf tells the caller how many records of each kind move, and how many
// more that they do not see.
func (v *view) movesOf(full *Engine, moved map[string]int) ([]Row, int) {
	moves, rest := []Row{}, 0
	for i := range full.model {
		c := &full.model[i]
		n := moved[c.Route]
		if d := full.config.Discussions; n == 0 || full.isLine(c.Route) || d != nil && (c.Route == d.Follows.Resource || c.Route == d.Mentions.Resource) {
			continue
		}
		if v.a.resource(c.Route) == nil || slices.Contains(v.a.internal(), c.Route) {
			rest += n
			continue
		}
		moves = append(moves, Row{"route": c.Route, "name": c.plural(), "count": n})
	}
	slices.SortStableFunc(moves, func(x, y Row) int { return y["count"].(int) - x["count"].(int) })
	return moves, rest
}

// mergesHTTP answers GET /api/merges/accounts with probable duplicates, or with
// two records side by side. POST makes one of them, or notes that they are
// different.
func (a *Engine) mergesHTTP(w http.ResponseWriter, r *http.Request, editor bool) bool {
	route, ok := strings.CutPrefix(r.URL.Path, "/api/merges/")
	if _, known := a.config.Merges[route]; !ok || !known || !editor && a.policy == nil {
		return false
	}
	if r.Method == "GET" {
		if a.joinedHTTP(w, r, route, editor) {
			return true
		}
		v, ask := &view{a: a}, r.URL.Query()
		var out Row
		var e error
		if ask.Get("keep") != "" {
			out, e = v.merging(route, parseID(ask.Get("keep")), parseID(ask.Get("other")))
		} else {
			out, e = v.duplicates(route)
		}
		result(w, out, e)
		return true
	}
	if r.Method != "POST" {
		w.Header().Set("Allow", "GET, POST")
		w.WriteHeader(405)
		return true
	}
	var in Row
	form := strings.HasPrefix(r.Header.Get("Content-Type"), "application/x-www-form-urlencoded")
	if form {
		if r.ParseForm() != nil {
			http.Error(w, "Invalid form", 400)
			return true
		}
		in = Row{"apart": r.PostForm.Get("apart") == "yes"}
		for _, k := range []string{"keep", "other", "keep_version", "other_version", "undo"} {
			in[k] = float64(parseID(r.PostForm.Get(k)))
		}
		take := []any{}
		for k, v := range r.PostForm {
			if name, ok := strings.CutPrefix(k, "take."); ok && slices.Contains(v, "other") {
				take = append(take, name)
			}
		}
		in["take"] = take
		if in["undo"] == 0.0 {
			delete(in, "undo")
		}
		along := []any{}
		for _, x := range r.PostForm["along"] {
			along = append(along, x)
		}
		in["along"] = along
	} else {
		var e error
		if in, e = parse(r); e != nil {
			result(w, nil, e)
			return true
		}
	}
	take := a.mergeRequest
	if in["undo"] != nil {
		take = a.unmergeRequest
	}
	out, e := take(route, in, editor)
	if e == nil && form && r.Header.Get("Accept") != "application/json" {
		to := "/" + route + "/" + plain(cmp.Or(in["undo"], in["keep"]))
		if in["apart"] == true {
			to = "/merge?" + url.Values{"resource": {route}}.Encode()
		}
		http.Redirect(w, r, to, 303)
		return true
	}
	result(w, out, e)
	return true
}

func (a *Engine) mergeRequest(route string, in Row, editor bool) (Row, error) {
	if !a.mayMerge(route, editor) {
		return nil, forbidden
	}
	keep, other := num(in["keep"]), num(in["other"])
	if !a.reads(route, keep) || !a.reads(route, other) {
		return nil, missing
	}
	full := a.writer()
	s := full.state.clone()
	if in["apart"] == true {
		if keep == other {
			return nil, errors.New("choose two different records")
		}
		if s.Apart = maps.Clone(s.Apart); s.Apart == nil {
			s.Apart = map[string]bool{}
		}
		s.Apart[pairKey(route, keep, other)] = true
		return Row{"apart": true}, a.main().commit(s)
	}
	for k, id := range map[string]int{"keep_version": keep, "other_version": other} {
		if in[k] != a.state.find(route, id)["version"] {
			return nil, conflict
		}
	}
	take := []string{}
	list, ok := in["take"].([]any)
	if !ok && in["take"] != nil {
		return nil, errors.New("take is a list of fields")
	}
	r := a.resource(route)
	for _, v := range list {
		name, _ := v.(string)
		if f := r.field(name); f == nil || a.masks(*f) || f.Own != nil && !f.Own.changes(a.actor.Role) {
			return nil, fmt.Errorf("unknown or reserved field %s", name)
		}
		take = append(take, name)
	}
	moved, e := full.merge(&s, *full.resource(route), keep, other, take)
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
	return Row{"route": route, "id": keep, "merged": other, "moved": n}, nil
}

// movedOn sends an address of a merged record to the one it became.
func (a *Engine) movedOn(w http.ResponseWriter, r *http.Request) bool {
	merged := a.main().state.Merged
	if len(merged) == 0 || r.Method != "GET" {
		return false
	}
	path, api := strings.CutPrefix(r.URL.Path, "/api/")
	route, id := splitRecord(strings.Trim(path, "/"))
	to := merged[joinRecord(route, id)]
	if to == 0 || !a.reads(route, to) {
		return false
	}
	u := url.URL{Path: "/" + joinRecord(route, to), RawQuery: r.URL.RawQuery}
	if api {
		u.Path = "/api" + u.Path
	}
	http.Redirect(w, r, u.String(), 302)
	return true
}
