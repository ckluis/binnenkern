package binnenkern

import (
	"errors"
	"fmt"
	"maps"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
)

// Move lets a record go to another parent together with the work around it,
// such as a contact who changes to another customer and takes open deals along.
// What stays behind keeps its link, because it says who it was at the time.
type Move struct {
	// Link is the link to the parent, such as the customer of a contact.
	Link string
	// Along names the lists of which records can go along, each with the view
	// that they have to be in. Those that are over stay where they are.
	Along map[string]string
}

const (
	moveAction = "@move"
	mostAlong  = 200
)

// movedParent is the link of a record along to the same parent as the record
// that moves.
func (a *Engine) movedParent(m Move, r, child *Resource) *Field {
	to := a.resource(r.field(m.Link).Ref)
	f := child.field(child.prefix() + "_" + to.prefix() + "_fk")
	if f == nil || f.Ref != to.Route || f.Derived || f.Managed {
		return nil
	}
	return f
}

// movedLinks are the links of a record along to the record that moves.
func movedLinks(child *Resource, route string) []*Field {
	var out []*Field
	for i := range child.Fields {
		if f := &child.Fields[i]; f.Ref == route && !f.Derived && !f.Managed && f.Key != "id" {
			out = append(out, f)
		}
	}
	return out
}

func (a *Engine) checkMoves() error {
	for route, m := range a.config.Moves {
		r := a.resource(route)
		if r == nil || a.isLine(route) || slices.Contains(a.internal(), route) {
			return fmt.Errorf("records of %s cannot move", route)
		}
		f := r.field(m.Link)
		if f == nil || f.Ref == "" || f.Ref == route || f.Derived || f.Managed || f.Optional || f.Name != r.prefix()+"_"+a.resource(f.Ref).prefix()+"_fk" {
			return fmt.Errorf("moving %s needs a link to what they belong to instead of %q", route, m.Link)
		}
		for name, view := range m.Along {
			child := a.resource(name)
			if child == nil || a.isLine(name) || slices.Contains(a.internal(), name) || len(movedLinks(child, route)) == 0 || a.movedParent(m, r, child) == nil {
				return fmt.Errorf("%s cannot move along with %s", name, route)
			}
			if _, ok := a.config.Views[name][view]; !ok {
				return fmt.Errorf("moving %s needs a view of %s instead of %q", route, name, view)
			}
		}
	}
	return nil
}

// mayMove tells whether the caller can move records of a list.
func (a *Engine) mayMove(route string, editor bool) bool {
	m, ok := a.config.Moves[route]
	if !ok || !a.mayWrite(route, true, editor) {
		return false
	}
	r := a.resource(route)
	return r != nil && r.field(m.Link) != nil
}

// stayedBehind tells whether two records differ in their parent because one of
// them moved. It is only refused when somebody ties them together like that.
func (a *Engine) stayedBehind(s State, r *Resource, f, parent, own *Field, x Row, all bool) bool {
	m, ok := a.config.Moves[f.Ref]
	if !ok || m.Link != parent.Name {
		return false
	}
	if all {
		return true
	}
	was := s.before(r.Route, num(x["id"]))
	if was == nil {
		return false
	}
	// A record that became part of another one changes the link as well.
	kept := func(f *Field) bool {
		return was[f.Key] == x[f.Key] || was[f.Key] != nil && s.find(f.Ref, num(was[f.Key])) == nil
	}
	return kept(f) && kept(own)
}

// along lists what still runs around a record with its parent of now.
func (a *Engine) along(s State, route string, x Row) []movable {
	m, r := a.config.Moves[route], a.resource(route)
	from := x[r.field(m.Link).Key]
	out := []movable{}
	for _, name := range slices.Sorted(maps.Keys(m.Along)) {
		child := a.resource(name)
		own := a.movedParent(m, r, child).Key
		seen := map[int]bool{}
		for _, f := range movedLinks(child, route) {
			for _, y := range s.where(name, f.Key, x["id"]) {
				if id := num(y["id"]); y[own] == from && !seen[id] && a.eligible(Action{Resource: name, Scope: m.Along[name]}, y) {
					seen[id] = true
					out = append(out, movable{name, id})
				}
			}
		}
	}
	slices.SortStableFunc(out, func(x, y movable) int { return strings.Compare(x.Route, y.Route) })
	return out
}

// movable names one record of a list.
type movable struct {
	Route string
	ID    int
}

// guardMove refuses to change the parent on its own while work around the
// record still runs. Moving shows that work first.
func (a *Engine) guardMove(s *State, r Resource, x, input Row) error {
	m, ok := a.config.Moves[r.Route]
	if !ok {
		return nil
	}
	f := r.field(m.Link)
	to, given := input[f.Name]
	if !given || to == nil || to == x[f.Key] {
		return nil
	}
	list := a.along(*s, r.Route, x)
	if len(list) == 0 {
		return nil
	}
	parent := strings.ToLower(f.Label)
	what := numberOf(a.resource(list[0].Route), list[0].ID)
	if n := len(list) - 1; n > 0 {
		what += a.sayWith(" and {1} more", strconv.Itoa(n))
	}
	return fmt.Errorf("%s still runs with this %s. Choose “Move” to see what goes along to another %s", what, parent, parent)
}

// move gives a record another parent, and the chosen records with it.
func (a *Engine) move(s *State, route string, id, to int, with []movable) error {
	m, r := a.config.Moves[route], a.resource(route)
	x := s.find(route, id)
	if x == nil {
		return missing
	}
	f := r.field(m.Link)
	if num(x[f.Key]) == to {
		return fmt.Errorf("it belongs to this %s already", strings.ToLower(f.Label))
	}
	if !a.editable(*r, x) {
		return fmt.Errorf("%s cannot be changed any more", numberOf(r, id))
	}
	open := a.along(*s, route, x)
	for _, w := range with {
		if !slices.Contains(open, w) {
			return errors.New("what goes along has changed. Look at it again")
		}
	}
	if _, e := a.applyDocument(s, *r, id, Row{r.prefix() + "_version": x["version"], f.Name: float64(to)}, true, moveAction); e != nil {
		return e
	}
	for _, w := range with {
		child := a.resource(w.Route)
		y := s.find(w.Route, w.ID)
		if !a.editable(*child, y) {
			return fmt.Errorf("%s cannot be changed any more", numberOf(child, w.ID))
		}
		if _, e := a.applyDocument(s, *child, w.ID, Row{child.prefix() + "_version": y["version"], a.movedParent(m, r, child).Name: float64(to)}, true, moveAction); e != nil {
			return fmt.Errorf("%s: %w", numberOf(child, w.ID), e)
		}
	}
	return nil
}

// tryMove says why a move would be refused, without doing it.
func (a *Engine) tryMove(route string, id, to int, with []movable) error {
	s := a.state.clone()
	if e := a.move(&s, route, id, to, with); e != nil {
		return e
	}
	if e := a.settle(&s, false, false); e != nil {
		return e
	}
	return a.validate(s)
}

// movesIt tells whether the caller may take a record along.
func (a *Engine) movesIt(route string, x movable, editor bool) bool {
	if a.resource(x.Route) == nil || !a.mayWrite(x.Route, true, editor) || !a.reads(x.Route, x.ID) {
		return false
	}
	f := a.movedParent(a.config.Moves[route], a.main().resource(route), a.resource(x.Route))
	return f != nil && !slices.Contains(a.keptBack(x.Route, x.ID), f.Name)
}

// moving shows what goes along before a record moves. Without a new parent it
// only tells where the record is now.
func (v *view) moving(route string, id, to any) (Row, error) {
	editor := v.a.policy == nil
	one, two := idIn(id), idIn(to)
	if !v.a.mayMove(route, editor) {
		return nil, forbidden
	}
	if !v.a.reads(route, one) {
		return nil, missing
	}
	full := v.a.writer()
	m, r := full.config.Moves[route], full.resource(route)
	f := r.field(m.Link)
	x, parent := full.state.find(route, one), full.resource(f.Ref)
	out := Row{"route": route, "id": one, "number": numberOf(r, one), "version": x["version"], "link": f.Name, "label": f.Label, "parent": f.Ref, "from": num(x[f.Key]), "to": 0, "along": []Row{}, "hidden": 0, "free": 0, "problem": "", "outside": false}
	if p := full.config.Portal; p != nil && p.People == route && p.Party == m.Link {
		if o := v.a.outsider(float64(one)); o != nil {
			out["outside"] = o["state"] != "none"
		}
	}
	open := full.along(full.state, route, x)
	rows, hidden, free := []Row{}, 0, 0
	moves := two > 0 && two != num(x[f.Key])
	if two > 0 {
		if !v.a.reads(parent.Route, two) {
			return nil, missing
		}
		out["to"] = two
		if !moves {
			out["problem"] = fmt.Sprintf("it belongs to this %s already", strings.ToLower(f.Label))
		} else if e := full.tryMove(route, one, two, nil); e != nil {
			out["problem"] = e.Error()
			moves = false
		}
	}
	var fit []movable
	for _, w := range open {
		if v.a.movesIt(route, w, editor) {
			fit = append(fit, w)
		} else {
			hidden++
		}
	}
	// Most of the time everything can go. Only when it cannot, each record is
	// tried on its own to say why.
	whole := moves && len(fit) > 0 && len(fit) <= mostAlong && full.tryMove(route, one, two, fit) == nil
	for i, w := range fit {
		child, reason := full.resource(w.Route), ""
		if moves && !whole {
			if i >= mostAlong {
				reason = "too many at once"
			} else if e := full.tryMove(route, one, two, []movable{w}); e != nil {
				reason = e.Error()
			}
		}
		if reason == "" {
			free++
		}
		rows = append(rows, Row{"route": w.Route, "id": w.ID, "number": numberOf(child, w.ID), "title": v.a.recordTitle(*child, full.state.find(w.Route, w.ID)), "key": joinRecord(w.Route, w.ID), "reason": v.a.words().message(reason)})
	}
	out["along"], out["hidden"], out["free"] = rows, hidden, free
	return out, nil
}

// movesHTTP answers GET /api/moves/contacts?id=7&to=3 with what would go along.
// POST moves the record and the ones in along.
func (a *Engine) movesHTTP(w http.ResponseWriter, r *http.Request, editor bool) bool {
	route, ok := strings.CutPrefix(r.URL.Path, "/api/moves/")
	if _, known := a.config.Moves[route]; !ok || !known || !editor && a.policy == nil {
		return false
	}
	switch r.Method {
	case "GET":
		q := r.URL.Query()
		out, e := (&view{a: a}).moving(route, parseID(q.Get("id")), parseID(q.Get("to")))
		result(w, out, e)
	case "POST":
		var in Row
		form := strings.HasPrefix(r.Header.Get("Content-Type"), "application/x-www-form-urlencoded")
		if form {
			if r.ParseForm() != nil {
				http.Error(w, "Invalid form", 400)
				return true
			}
			list := []any{}
			for _, x := range r.PostForm["along"] {
				list = append(list, x)
			}
			in = Row{"along": list}
			for _, k := range []string{"id", "to", "version"} {
				in[k] = float64(parseID(r.PostForm.Get(k)))
			}
		} else {
			var e error
			if in, e = parse(r); e != nil {
				result(w, nil, e)
				return true
			}
		}
		out, e := a.moveRequest(route, in, editor)
		if e == nil && form && r.Header.Get("Accept") != "application/json" {
			http.Redirect(w, r, (&url.URL{Path: "/" + route + "/" + plain(in["id"])}).String(), 303)
			return true
		}
		result(w, out, e)
	default:
		w.Header().Set("Allow", "GET, POST")
		w.WriteHeader(405)
	}
	return true
}

func (a *Engine) moveRequest(route string, in Row, editor bool) (Row, error) {
	id, to := num(in["id"]), num(in["to"])
	if !a.mayMove(route, editor) {
		return nil, forbidden
	}
	full := a.writer()
	r := full.resource(route)
	f := r.field(full.config.Moves[route].Link)
	if !a.reads(route, id) {
		return nil, missing
	}
	if to < 1 {
		return nil, fmt.Errorf("choose another %s", strings.ToLower(f.Label))
	}
	if !a.reads(f.Ref, to) {
		return nil, missing
	}
	if in["version"] != a.state.find(route, id)["version"] {
		return nil, conflict
	}
	if a.policy != nil {
		if e := a.checkRoleInput(*a.resource(route), id, Row{f.Name: float64(to)}); e != nil {
			return nil, e
		}
	}
	list, ok := in["along"].([]any)
	if !ok && in["along"] != nil || len(list) > mostAlong {
		return nil, fmt.Errorf("along is a list of up to %d records", mostAlong)
	}
	var with []movable
	for _, v := range list {
		name, n := splitRecord(v)
		w := movable{name, n}
		if _, known := full.config.Moves[route].Along[name]; !known || !a.movesIt(route, w, editor) {
			return nil, missing
		}
		if !slices.Contains(with, w) {
			with = append(with, w)
		}
	}
	s := full.state.clone()
	if e := full.move(&s, route, id, to, with); e != nil {
		return nil, e
	}
	// Nobody gives a record away that they cannot see afterwards.
	if a.policy != nil {
		for _, w := range append(with, movable{route, id}) {
			if a.state.scope.show(w.Route, s.find(w.Route, w.ID)) == nil {
				return nil, forbidden
			}
		}
	}
	if e := a.main().commit(s); e != nil {
		return nil, e
	}
	return Row{"route": route, "id": id, "to": to, "moved": len(with)}, nil
}
