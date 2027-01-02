package binnenkern

import (
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
)

// PlanFirst names the fields that remember the first plan: the days a record
// had when somebody kept them. Only the framework writes them.
type PlanFirst struct{ Start, End string }

// FirstPlan is where a bar was in the first plan. Days is how many days it ends
// later now, and negative when it ends earlier.
type FirstPlan struct {
	X, Y, Width, Days int
	From, Until       string
}

// PlanPath is a line from one bar to the one that waits for it.
type PlanPath struct {
	D string
	// Critical lines tie two bars of the critical path. Tight ones are not
	// kept: the second one begins too early.
	Critical, Tight bool
	// Gap is how many days have to pass between the two.
	Gap int
}

// planWait is a record that another one waits for, and whether a relation says
// so instead of the field After. Gap is how many days pass in between.
type planWait struct {
	id  int
	tie bool
	gap int
}

func (a *Engine) checkPlanOrder(route string, r *Resource, p Plan) error {
	if p.Ties {
		c, ok := a.config.Relations[route]
		if !ok || !slices.ContainsFunc(c.Kinds, func(k RelationKind) bool { return k.Holds }) {
			return fmt.Errorf("plan %s has no relations that hold up a record", route)
		}
	}
	if f := r.field(p.Whole); p.Whole != "" && (f == nil || f.Ref == "" || f.Ref == route || f.protected()) {
		return fmt.Errorf("plan %s needs a link to what its records make together", route)
	}
	if b := p.First; b != nil {
		for _, name := range []string{b.Start, b.End} {
			if f := r.field(name); f == nil || f.Type != "date" || !f.Derived || !f.Optional || f.Formula != "" || f.Follows != "" || b.Start == b.End {
				return fmt.Errorf("plan %s needs two derived dates for its first plan", route)
			}
		}
		if p.Whole == "" {
			return fmt.Errorf("plan %s keeps a first plan for its whole", route)
		}
	}
	return nil
}

// heldUp gives the other side of the relations that hold a record up, or with
// behind the records that it holds up itself.
func (a *Engine) heldUp(s *State, route string, id int, behind bool) []planWait {
	main := a.main()
	c := main.config.Relations[route]
	list := main.resource(c.List)
	own, other := list.field(c.To).Key, list.field(c.From).Key
	if behind {
		own, other = other, own
	}
	gap := list.field(c.Gap)
	var out []planWait
	for _, z := range s.where(c.List, own, float64(id)) {
		if k, _, _ := c.worded(argString(z, list.field(c.Kind).Key)); k.Holds {
			w := planWait{id: num(z[other]), tie: true}
			if gap != nil {
				w.gap = num(z[gap.Key])
			}
			out = append(out, w)
		}
	}
	return out
}

// awaits lists what a record waits for.
func (a *Engine) awaits(s *State, r *Resource, p Plan, x Row) []planWait {
	var out []planWait
	if x == nil {
		return nil
	}
	if f := r.field(p.After); f != nil && num(x[f.Key]) > 0 {
		out = append(out, planWait{id: num(x[f.Key]), gap: p.between(r, x)})
	}
	if p.Ties {
		for _, tie := range a.heldUp(s, r.Route, num(x["id"]), false) {
			if i := slices.IndexFunc(out, func(w planWait) bool { return w.id == tie.id }); i < 0 {
				out = append(out, tie)
			} else if p.bound(r, x, tie) {
				// Both say it, and the longer wait counts.
				out[i].gap = max(out[i].gap, tie.gap)
			}
		}
	}
	return out
}

// waitsFor tells whether a record has to wait for another one, also through
// others between them.
func (a *Engine) waitsFor(s *State, r *Resource, p Plan, id, other int) bool {
	seen, next := map[int]bool{}, []int{id}
	for len(next) > 0 {
		at := next[0]
		next = next[1:]
		if at == other {
			return true
		}
		if seen[at] {
			continue
		}
		seen[at] = true
		for _, w := range a.awaits(s, r, p, s.find(r.Route, at)) {
			next = append(next, w.id)
		}
	}
	return false
}

// bound tells whether the dates of x follow what it waits for. A relation does
// not move a record with only a last day, as that is a promise and not a plan.
func (p Plan) bound(r *Resource, x Row, w planWait) bool {
	return !w.tie || x[r.field(p.Start).Key] != nil && x[r.field(p.Start).Key] != ""
}

// workdays counts the days that count from one day to a later one.
func (p Plan) workdays(from, until string) int {
	sign := 1
	if from > until {
		from, until, sign = until, from, -1
	}
	d, ok := dated(from)
	e, too := dated(until)
	if !ok || !too {
		return 0
	}
	days := int(e.Sub(d).Hours()/24 + .5)
	n := days
	if p.Weekdays {
		n = days / 7 * 5
		for i := range days % 7 {
			if t := d.AddDate(0, 0, i+1).Weekday(); t != 0 && t != 6 {
				n++
			}
		}
	}
	return sign * n
}

// mostCritical is how many records the longest chain is looked for in.
// It is less for a list that stays in the database, which answers one question
// at a time.
const mostCritical, mostCriticalFar = 5000, 500

type planNode struct {
	from, until  string
	whole, spare int
	open, known  bool
	waits        []planWait
	behind       []planWait
	now          bool
	// Promise marks one with only a last day, which no relation moves.
	promise bool
	// Overlap is how many days it moves at once as soon as it has to move,
	// because it begins before something that it waits for has ended.
	overlap int
	// Driver is what this one waits for the longest, and critical the chain of
	// those up to the record that ends last.
	driver   int
	held     string
	critical bool
}

// critical works out how many days each open record can end later before all of
// its whole ends later. It looks at everything in that whole that the caller
// may read, also when the page shows less of it.
func (a *Engine) critical(r *Resource, p Plan, bars []Bar) map[int]*planNode {
	if p.After == "" && !p.Ties {
		return nil
	}
	nodes, main := map[int]*planNode{}, a.main()
	var list []int
	add := func(id int) {
		if nodes[id] == nil && a.reads(r.Route, id) {
			nodes[id] = &planNode{}
			list = append(list, id)
		}
	}
	for _, b := range bars {
		add(b.ID)
	}
	whole, after := r.field(p.Whole), r.field(p.After)
	wholes, most := map[int]bool{}, mostCritical
	if a.state.far(r.Route) != nil || p.Ties && main.state.far(main.config.Relations[r.Route].List) != nil {
		most = mostCriticalFar
	}
	for i := 0; i < len(list); i++ {
		if len(list) > most {
			return nil
		}
		id := list[i]
		x, n := a.state.find(r.Route, id), nodes[list[i]]
		n.from, n.until = p.spanOf(r, x)
		n.open = n.from != "" && !a.finished(p, r, x)
		if whole != nil {
			n.whole = num(x[whole.Key])
		}
		if n.whole > 0 && !wholes[n.whole] {
			wholes[n.whole] = true
			for _, y := range a.state.where(r.Route, whole.Key, float64(n.whole)) {
				add(num(y["id"]))
			}
		}
		n.waits = a.awaits(&main.state, r, p, x)
		n.promise = !p.bound(r, x, planWait{tie: true})
		for _, w := range n.waits {
			add(w.id)
		}
		if after != nil {
			for _, y := range a.state.where(r.Route, after.Key, float64(id)) {
				add(num(y["id"]))
			}
		}
		if p.Ties {
			for _, next := range a.heldUp(&main.state, r.Route, id, true) {
				add(next.id)
			}
		}
	}
	// Records without a whole end together when they wait for each other.
	parent := map[int]int{}
	var root func(int) int
	root = func(id int) int {
		if up, ok := parent[id]; ok && up != id {
			parent[id] = root(up)
			return parent[id]
		}
		return id
	}
	linked := map[int]bool{}
	key := func(id int) int {
		if w := nodes[id].whole; w > 0 {
			return -w
		}
		return root(id)
	}
	for _, loose := range []bool{true, false} {
		for _, id := range list {
			n := nodes[id]
			for _, w := range n.waits {
				before := nodes[w.id]
				if before == nil || !before.open || !n.open {
					continue
				}
				if !loose {
					linked[key(id)], linked[key(w.id)] = true, true
					if w.tie && n.promise {
						continue
					}
					until := p.rests(before.until, w.gap)
					if n.driver == 0 || until > n.held {
						n.driver, n.held = w.id, until
					}
					before.behind = append(before.behind, planWait{id: id, gap: w.gap})
					n.overlap = max(n.overlap, 1-p.workdays(until, n.from))
				} else if n.whole == 0 && before.whole == 0 {
					parent[root(id)] = root(w.id)
				}
			}
		}
	}
	ends := map[int]string{}
	for _, id := range list {
		if n := nodes[id]; n.open {
			ends[key(id)] = max(ends[key(id)], n.until)
		}
	}
	var spare func(int) int
	spare = func(id int) int {
		n := nodes[id]
		if n.known {
			return n.spare
		}
		if n.now {
			return 0 // Old data could hold a circle.
		}
		n.now = true
		least := p.workdays(n.until, ends[key(id)])
		for _, next := range n.behind {
			// Until the next one begins nothing moves. Then it may move further
			// than that, when it did not fit already.
			room, after := p.workdays(p.rests(n.until, next.gap), nodes[next.id].from)-1, spare(next.id)
			if nodes[next.id].overlap > after {
				after = 0
			}
			least = min(least, room+after)
		}
		n.spare, n.known, n.now = max(0, least), true, false
		return n.spare
	}
	for _, id := range list {
		// A whole in which nothing waits for anything has no chain.
		if n := nodes[id]; n.open && linked[key(id)] {
			spare(id)
		}
	}
	for _, id := range list {
		if n := nodes[id]; n.known && n.spare == 0 {
			for ; n != nil && !n.critical; n = nodes[n.driver] {
				n.critical = true
			}
		}
	}
	return nodes
}

// timelinesHTTP keeps the dates of everything in a whole as its first plan, or
// forgets them: POST /api/timelines/tasks with of and do.
func (a *Engine) timelinesHTTP(w http.ResponseWriter, r *http.Request, editor bool) bool {
	route, ok := strings.CutPrefix(r.URL.Path, "/api/timelines/")
	p := a.config.Plans[route]
	if !ok || p.First == nil || a.resource(route) == nil || !editor && a.policy == nil {
		return false
	}
	if r.Method != "POST" {
		w.Header().Set("Allow", "POST")
		w.WriteHeader(405)
		return true
	}
	var in Row
	var e error
	if strings.HasPrefix(r.Header.Get("Content-Type"), "application/x-www-form-urlencoded") {
		if r.ParseForm() != nil {
			http.Error(w, "Invalid form", 400)
			return true
		}
		in = Row{"of": r.PostForm.Get("of"), "do": r.PostForm.Get("do")}
	} else {
		in, e = parse(r)
	}
	if e == nil {
		e = a.keepFirst(route, p, parseID(plain(in["of"])), argString(in, "do"), editor)
	}
	if e == nil && strings.HasPrefix(r.Header.Get("Content-Type"), "application/x-www-form-urlencoded") && r.Header.Get("Accept") != "application/json" {
		http.Redirect(w, r, a.formReturn(r), 303)
		return true
	}
	result(w, Row{"saved": true}, e)
	return true
}

func (a *Engine) keepFirst(route string, p Plan, of int, do string, editor bool) error {
	whole := a.main().resource(a.main().resource(route).field(p.Whole).Ref)
	if do != "keep" && do != "forget" {
		return errors.New("expected keep or forget")
	}
	if !a.reads(whole.Route, of) {
		return missing
	}
	if !a.mayWrite(whole.Route, true, editor) || !a.mayWrite(route, true, editor) {
		return forbidden
	}
	if !a.editable(*whole, a.state.find(whole.Route, of)) {
		return conflict
	}
	full := a.writer()
	s := full.state.clone()
	res := full.resource(route)
	start, end, n := res.field(p.First.Start).Key, res.field(p.First.End).Key, 0
	for _, x := range slices.Clone(s.where(route, res.field(p.Whole).Key, float64(of))) {
		from, until := p.spanOf(res, x)
		if do == "forget" {
			from, until = "", ""
		}
		if argString(x, start) == from && argString(x, end) == until {
			continue
		}
		y := s.edit(route, num(x["id"]))
		if from == "" {
			delete(y, start)
			delete(y, end)
		} else {
			y[start], y[end] = from, until
		}
		y["version"] = float64(num(y["version"]) + 1)
		n++
	}
	if n == 0 {
		if do == "keep" {
			return errors.New("these dates are the first plan already, or nothing has a date")
		}
		return errors.New("there is no first plan")
	}
	text := "Kept the dates as the first plan"
	if do == "forget" {
		text = "Removed the first plan"
	}
	full.happened(&s, *whole, of, text, nil)
	return a.main().commit(s)
}

// firstOf gives the days that a record had in the first plan.
func (p Plan) firstOf(r *Resource, x Row) *FirstPlan {
	if p.First == nil || r.field(p.First.Start) == nil || r.field(p.First.End) == nil {
		return nil
	}
	from, until := argString(x, r.field(p.First.Start).Key), argString(x, r.field(p.First.End).Key)
	if from == "" || until == "" {
		return nil
	}
	return &FirstPlan{From: from, Until: until}
}
