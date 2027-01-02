package binnenkern

import (
	"errors"
	"fmt"
	"math"
	"net/http"
	"slices"
	"strconv"
	"strings"
)

// Relations tie records of one kind to each other, such as a task that blocks
// another one. Every tie is a record of its own in a list that only the
// framework writes, and both sides show it, each in its own words.
type Relations struct {
	// List keeps the ties: the links From and To, and the Kind.
	List, From, To, Kind string
	Kinds                []RelationKind
	// Blocked is a yes or no on the record, kept by the framework: something that
	// blocks it is not done yet. Done names the field that tells.
	Blocked string `json:"Blocked,omitempty"`
	Done    string `json:"Done,omitempty"`
	// Gap is a number in List: the days that pass between the two when the first
	// holds up the second. See Plan.
	Gap string `json:"Gap,omitempty"`
}

// RelationKind is one way two records belong together. Inverse says it from the
// other side, and is empty when both sides say the same. Straight kinds never
// go around in a circle. Holds means the first record has to be done before the
// second one. Stage closes the first record, such as a duplicate.
type RelationKind struct {
	Name     string
	Inverse  string `json:"Inverse,omitempty"`
	Straight bool   `json:"Straight,omitempty"`
	Holds    bool   `json:"Holds,omitempty"`
	Stage    string `json:"Stage,omitempty"`
}

const relationAction = "@relation"

func (a *Engine) checkRelations() error {
	seen := map[string]bool{}
	for route, c := range a.config.Relations {
		r, list := a.resource(route), a.resource(c.List)
		if r == nil || list == nil || a.isLine(route) || a.isLine(c.List) || seen[c.List] || len(c.Kinds) == 0 {
			return fmt.Errorf("invalid relations of %s", route)
		}
		seen[c.List] = true
		for _, name := range []string{c.From, c.To} {
			if f := list.field(name); f == nil || f.Ref != route || f.Optional || f.protected() {
				return fmt.Errorf("the relations of %s need a link %q to both sides", route, name)
			}
		}
		kind := list.field(c.Kind)
		if kind == nil || c.From == c.To {
			return fmt.Errorf("the relations of %s need a kind", route)
		}
		if f := list.field(c.Gap); c.Gap != "" && (f == nil || f.Type != "integer" || f.Ref != "" || !f.Optional || f.protected() || !a.config.Plans[route].Ties) {
			return fmt.Errorf("the days between %s need an optional number and a plan with Ties", route)
		}
		words := map[string]bool{}
		for _, k := range c.Kinds {
			if !slices.Contains(kind.Enum, k.Name) || words[k.Name] || k.Inverse != "" && words[k.Inverse] || k.Inverse == k.Name || k.Inverse == "" && (k.Straight || k.Holds || k.Stage != "") {
				return fmt.Errorf("invalid relation %q of %s", k.Name, route)
			}
			words[k.Name], words[k.Inverse] = true, true
			if k.Stage != "" && !slices.Contains(a.config.Stages[route].Finished, k.Stage) {
				return fmt.Errorf("relation %q of %s ends in an unknown stage", k.Name, route)
			}
		}
		if (c.Blocked == "") != (c.Done == "") || c.Blocked == "" && slices.ContainsFunc(c.Kinds, func(k RelationKind) bool { return k.Holds }) {
			return fmt.Errorf("relations of %s need Blocked and Done", route)
		}
		if c.Blocked != "" {
			if f := r.field(c.Blocked); f == nil || f.Type != "boolean" || !f.Derived {
				return fmt.Errorf("%s has no derived yes or no %q", route, c.Blocked)
			}
			if f := r.field(c.Done); f == nil || f.Type != "boolean" || f.protected() {
				return fmt.Errorf("%s has no yes or no %q", route, c.Done)
			}
		}
		for role, p := range a.config.Policies {
			if p.sees(c.List) {
				return fmt.Errorf("role %s sees relations through their records only", role)
			}
		}
	}
	return nil
}

// relationLists are the lists that only this file writes.
func (a *Engine) relationLists() []string {
	var out []string
	for _, route := range sortedKeys(a.config.Relations) {
		out = append(out, a.config.Relations[route].List)
	}
	return out
}

// worded finds the kind that a word stands for, and whether the word is the one
// of the other side.
func (c Relations) worded(word string) (k RelationKind, turned, ok bool) {
	for _, k := range c.Kinds {
		if strings.EqualFold(k.Name, word) {
			return k, false, true
		}
		if k.Inverse != "" && strings.EqualFold(k.Inverse, word) {
			return k, true, true
		}
	}
	return k, false, false
}

// relate adds or takes away a tie between two records. With a gap that many days
// pass between them, also when they are tied already.
func (a *Engine) relate(s *State, route string, id, other int, word string, remove bool, gap ...int) error {
	c := a.config.Relations[route]
	r, list := *a.resource(route), *a.resource(c.List)
	k, turned, ok := c.worded(word)
	if !ok {
		return fmt.Errorf("there is no relation %q", word)
	}
	if len(gap) > 0 && (remove || c.Gap == "" || !k.Holds) {
		return errors.New("this relation has no days in between")
	}
	if len(gap) > 0 && (gap[0] < 0 || gap[0] > mostBetween) {
		return fmt.Errorf("enter 0 to %d days", mostBetween)
	}
	from, to := id, other
	if turned {
		from, to = other, id
	}
	x, y := s.find(route, from), s.find(route, to)
	if x == nil || y == nil {
		return missing
	}
	if from == to {
		return errors.New("a record cannot be related to itself")
	}
	fromKey, toKey, kindKey := list.field(c.From).Key, list.field(c.To).Key, list.field(c.Kind).Key
	var had Row
	look := func(from, to int) {
		for _, z := range s.where(c.List, fromKey, float64(from)) {
			if num(z[toKey]) == to && z[kindKey] == k.Name {
				had = z
			}
		}
	}
	if look(from, to); had == nil && k.Inverse == "" {
		look(to, from)
	}
	if had != nil && len(gap) > 0 {
		if num(had[list.field(c.Gap).Key]) == gap[0] {
			return nil
		}
		if _, e := a.applyOperation(s, list, num(had["id"]), Row{list.prefix() + "_version": had["version"], c.Gap: float64(gap[0])}, false, relationAction); e != nil {
			return e
		}
		for _, x := range [][2]int{{from, to}, {to, from}} {
			a.happened(s, r, x[0], fmt.Sprintf("Changed the days between this and %s to %d", numberOf(&r, x[1]), gap[0]), nil)
		}
		return a.pushBehind(s, r, a.config.Plans[route], from, to)
	}
	if remove {
		if had == nil {
			return missing
		}
		if s.Sequences == nil {
			s.Sequences = map[string]int{}
		}
		s.Sequences[c.List] = max(s.Sequences[c.List], num(had["id"]), s.last(c.List))
		s.remove(c.List, num(had["id"]))
	} else {
		if had != nil {
			return errors.New("these two are related like that already")
		}
		if p := a.config.Plans[route]; k.Holds && p.Ties && a.waitsFor(s, &r, p, from, to) {
			return fmt.Errorf("%s already comes before %s", a.recordTitle(r, y), a.recordTitle(r, x))
		}
		if k.Straight {
			// Whoever comes back to the first one went around.
			next, seen := []int{to}, map[int]bool{}
			for len(next) > 0 {
				at := next[0]
				next = next[1:]
				if at == from {
					return fmt.Errorf("%s already comes before %s", a.recordTitle(r, y), a.recordTitle(r, x))
				}
				if seen[at] {
					continue
				}
				seen[at] = true
				for _, z := range s.where(c.List, fromKey, float64(at)) {
					if z[kindKey] == k.Name {
						next = append(next, num(z[toKey]))
					}
				}
			}
		}
		tie := Row{c.From: float64(from), c.To: float64(to), c.Kind: k.Name}
		if len(gap) > 0 {
			tie[c.Gap] = float64(gap[0])
		}
		if _, e := a.applyOperation(s, list, 0, tie, false, relationAction); e != nil {
			return e
		}
	}
	// Both sides tell it in their own words.
	verb := "Added "
	if remove {
		verb = "Removed "
	}
	a.happened(s, r, from, verb+strings.ToLower(k.Name)+" "+numberOf(&r, to), nil)
	a.happened(s, r, to, verb+strings.ToLower(cmpText(k.Inverse, k.Name))+" "+numberOf(&r, from), nil)
	if k.Holds {
		a.holdBack(s, route, to)
		if p := a.config.Plans[route]; p.Ties && !remove {
			if e := a.pushBehind(s, r, p, from, to); e != nil {
				return e
			}
		}
	}
	if k.Stage != "" && !remove && !a.config.Stages[route].finished(x[r.field(a.config.Stages[route].Stage).Key]) {
		x = s.find(route, from)
		if _, e := a.applyOperation(s, r, from, Row{r.prefix() + "_version": x["version"], a.config.Stages[route].Stage: k.Stage}, true, relationAction); e != nil {
			return e
		}
	}
	return nil
}

func cmpText(first, second string) string {
	if first != "" {
		return first
	}
	return second
}

// holdBack works out whether something open still blocks a record.
func (a *Engine) holdBack(s *State, route string, id int) {
	c := a.config.Relations[route]
	r, list := a.resource(route), a.resource(c.List)
	x := s.find(route, id)
	if x == nil {
		return
	}
	blocked := false
	for _, z := range s.where(c.List, list.field(c.To).Key, float64(id)) {
		k, _, _ := c.worded(argString(z, list.field(c.Kind).Key))
		first := s.find(route, num(z[list.field(c.From).Key]))
		blocked = blocked || k.Holds && first != nil && first[r.field(c.Done).Key] != true
	}
	if key := r.field(c.Blocked).Key; (x[key] == true) != blocked {
		x = s.edit(route, id)
		x[key] = blocked
		x["version"] = float64(num(x["version"]) + 1)
	}
}

// frees looks again at what a record blocked, once it is done or open again.
func (a *Engine) frees(s *State, r Resource, before, x Row) {
	c, ok := a.config.Relations[r.Route]
	if !ok || c.Blocked == "" {
		return
	}
	done := r.field(c.Done).Key
	if (before[done] == true) == (x[done] == true) {
		return
	}
	list := a.resource(c.List)
	for _, z := range slices.Clone(s.where(c.List, list.field(c.From).Key, x["id"])) {
		if k, _, _ := c.worded(argString(z, list.field(c.Kind).Key)); k.Holds {
			a.holdBack(s, r.Route, num(z[list.field(c.To).Key]))
		}
	}
}

// relations lists what a record is tied to, in the words of its side and in the
// order of the kinds. What the caller cannot read is left out.
func (v *view) relations(route string, id any) ([]Row, error) {
	c, ok := v.a.config.Relations[route]
	r, at := v.a.resource(route), idIn(id)
	if !ok {
		return nil, fmt.Errorf("%s has no relations", route)
	}
	if r == nil || !v.a.reads(route, at) {
		return nil, nil
	}
	main := v.a.main()
	list := main.resource(c.List)
	from, to, kind := list.field(c.From).Key, list.field(c.To).Key, list.field(c.Kind).Key
	var out []Row
	side := func(k RelationKind, word, own, theirs string) {
		var rows []Row
		for _, z := range main.state.where(c.List, own, float64(at)) {
			other := num(z[theirs])
			if z[kind] == k.Name && v.a.reads(route, other) {
				row := v.a.context(*r, v.a.state.find(route, other), 0)
				if k.Holds && c.Gap != "" {
					row["gap"] = num(z[list.field(c.Gap).Key])
				}
				rows = append(rows, row)
			}
		}
		if len(rows) > 0 {
			i := slices.IndexFunc(out, func(x Row) bool { return x["word"] == word })
			if i < 0 {
				out = append(out, Row{"word": word, "rows": rows})
			} else {
				out[i]["rows"] = append(out[i]["rows"].([]Row), rows...)
			}
		}
	}
	for _, k := range c.Kinds {
		if k.Inverse == "" {
			side(k, k.Name, from, to)
			side(k, k.Name, to, from)
			continue
		}
		side(k, k.Inverse, to, from)
		side(k, k.Name, from, to)
	}
	return out, nil
}

// relationWords are the ways a person can tie two records.
func (v *view) relationWords(route string) []string {
	var out []string
	for _, k := range v.a.config.Relations[route].Kinds {
		if k.Inverse != "" {
			out = append(out, k.Inverse)
		}
		out = append(out, k.Name)
	}
	return out
}

// mostRelatable is how many records a choice offers at once.
const mostRelatable = 25

// relatable draws the choice of the other record of a tie: type a part of its
// title or its number. Without scripts it takes the number.
func (v *view) relatable(route string, id any) (Row, error) {
	r := v.a.resource(route)
	if _, ok := v.a.config.Relations[route]; !ok || r == nil {
		return nil, fmt.Errorf("%s has no relations", route)
	}
	noun := strings.ToLower(r.noun())
	return Row{"large": true, "relates": idIn(id), "route": route, "field": Field{Label: v.a.sayWith("Other {1}", noun)}, "name": "other", "value": "", "current": "", "blank": "",
		"none": v.a.sayWith("Find a {1}", noun), "example": numberOf(r, 12), "required": true, "from": "", "parent": nil, "add": nil}, nil
}

// relatable answers a search for the other record of a tie. It has what the
// caller may read, without the record itself and what is tied to it like that
// already. What is not done yet comes first, and the newest before the older.
func (a *Engine) relatable(w http.ResponseWriter, r *http.Request, route string, id int) {
	c, known := a.config.Relations[route]
	if !known || !a.reads(route, id) {
		http.NotFound(w, r)
		return
	}
	res, text := a.resource(route), strings.ToLower(strings.TrimSpace(r.PostForm.Get("q")))
	if len(text) > 256 {
		http.Error(w, "Search too long", 400)
		return
	}
	left := map[int]bool{id: true}
	rows, e := (&view{a: a}).relations(route, id)
	if e != nil {
		result(w, nil, e)
		return
	}
	for _, x := range rows {
		if strings.EqualFold(x["word"].(string), r.PostForm.Get("kind")) {
			for _, y := range x["rows"].([]Row) {
				left[num(y[res.prefix()+"_id"])] = true
			}
		}
	}
	var open, done []Row
	add := func(x Row) {
		at := num(x["id"])
		if left[at] || !a.reads(route, at) {
			return
		}
		left[at] = true
		item := Row{"id": at, "name": a.readTitle(*res, x), "number": numberOf(res, at)}
		if f := res.field(c.Done); f != nil && x[f.Key] == true {
			item["done"] = true
			done = append(done, item)
		} else {
			open = append(open, item)
		}
	}
	var out []Row
	if m := recordNumber.FindStringSubmatch(text); m != nil && (m[1] == "" || res.answersTo(m[1])) {
		// Whoever types a number means that one.
		if x := a.state.find(route, parseID(m[2])); x != nil {
			add(x)
			out, open, done = slices.Concat(open, done), nil, nil
		}
	}
	title := res.field(cmpText(a.config.Presentation[route].Title, res.prefix()+"_name"))
	if title != nil && title.Type == "string" && !title.protected() {
		words, longest := strings.Fields(text), ""
		for _, word := range words {
			if len(word) > len(longest) {
				longest = word
			}
		}
		for _, x := range slices.Backward(a.titled(*res, *title, longest, 4*mostRelatable)) {
			name := strings.ToLower(argString(x, title.Key))
			if !slices.ContainsFunc(words, func(word string) bool { return !strings.Contains(name, word) }) {
				add(x)
			}
		}
	}
	out = slices.Concat(out, open, done)
	w.Header().Set("Cache-Control", "no-store")
	reply(w, append([]Row{}, out[:min(len(out), mostRelatable)]...))
}

// relationsHTTP adds and takes away ties: POST /api/relations/tasks with id,
// kind, other and remove.
func (a *Engine) relationsHTTP(w http.ResponseWriter, r *http.Request, editor bool) bool {
	route, ok := strings.CutPrefix(r.URL.Path, "/api/relations/")
	if !ok || !editor && a.policy == nil {
		return false
	}
	c, known := a.config.Relations[route]
	if !known || a.resource(route) == nil {
		return false
	}
	if r.Method == "GET" {
		rows, e := (&view{a: a}).relations(route, parseID(r.URL.Query().Get("id")))
		if rows == nil {
			rows = []Row{}
		}
		result(w, rows, e)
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
		in = Row{"id": float64(parseID(r.PostForm.Get("id"))), "kind": r.PostForm.Get("kind"), "other": r.PostForm.Get("other"), "remove": r.PostForm.Get("remove") == "yes"}
		if text := strings.TrimSpace(r.PostForm.Get("gap")); text != "" {
			in["gap"] = text
			if n, e := strconv.Atoi(text); e == nil {
				in["gap"] = float64(n)
			}
		}
	} else {
		var e error
		if in, e = parse(r); e != nil {
			result(w, nil, e)
			return true
		}
	}
	e := func() error {
		if !a.mayWrite(route, true, editor) {
			return forbidden
		}
		id, other := num(in["id"]), num(in["other"])
		if text, ok := in["other"].(string); ok {
			// People know the number on the screen, such as TSK-12.
			if other = parseID(strings.TrimSpace(text)); other == 0 {
				var to string
				if to, other = splitRecord(a.recordLink(text)); to != route {
					return fmt.Errorf("there is no %s %s", strings.ToLower(a.resource(route).noun()), strings.TrimSpace(text))
				}
			}
		}
		if !a.reads(route, id) || !a.reads(route, other) {
			return missing
		}
		if x := a.state.find(route, id); !a.editable(*a.resource(route), x) {
			return conflict
		}
		full := a.writer()
		s := full.state.clone()
		remove, known := in["remove"].(bool)
		if !known && in["remove"] != nil {
			return errors.New("remove is true or false")
		}
		var gap []int
		if in["gap"] != nil {
			n, ok := in["gap"].(float64)
			if !ok || n != math.Trunc(n) || math.Abs(n) > 1e6 {
				return fmt.Errorf("enter 0 to %d days", mostBetween)
			}
			gap = []int{int(n)}
		}
		if e := full.relate(&s, route, id, other, argString(in, "kind"), remove, gap...); e != nil {
			return e
		}
		return a.main().commit(s)
	}()
	if e == nil && form && r.Header.Get("Accept") != "application/json" {
		http.Redirect(w, r, a.formReturn(r), 303)
		return true
	}
	if e != nil {
		result(w, nil, e)
		return true
	}
	rows, e := (&view{a: a.main().as(a.actor)}).relations(route, num(in["id"]))
	result(w, Row{"list": c.List, "relations": rows}, e)
	return true
}
