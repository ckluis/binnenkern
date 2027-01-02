package binnenkern

import (
	_ "embed"
	"fmt"
	"maps"
	"math/big"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

// Lines declares a resource that only exists inside a parent document. The
// document and its lines are read, saved, versioned and authorized as one.
type Lines struct {
	Parent   string   `json:"Parent"`
	Link     string   `json:"Link"`
	Position string   `json:"Position,omitempty"`
	Minimum  int      `json:"Minimum,omitempty"`
	Maximum  int      `json:"Maximum,omitempty"`
	Balance  []string `json:"Balance,omitempty"`
	// Fill copies the lines of a template when a document names one.
	Fill *Fill `json:"Fill,omitempty"`
}

// Fill takes the lines of the record that From links to. Each names those
// lines and Values what goes where. Lines that come with a new document are
// used instead. When From changes later, the lines are replaced.
type Fill struct {
	From   string `json:"From"`
	Each   string `json:"Each"`
	Values Row    `json:"Values"`
	// Unless names a field of the document. Nothing is copied while it has a
	// value, such as the operations of work that a supplier does.
	Unless string `json:"Unless,omitempty"`
}

const maximumLines = 200

// mostLines is what a document can have when it says so itself, such as one that
// lists every serial number of a large delivery.
const mostLines = 5000

//go:embed lines.js
var linesJS string

func (l Lines) limit() int {
	if l.Maximum > 0 {
		return l.Maximum
	}
	return maximumLines
}
func (a *Engine) isLine(route string) bool { return a.config.Lines[route].Parent != "" }

// linesOf names the line resources of a document, in a stable order.
func (a *Engine) linesOf(route string) []string {
	var out []string
	for _, r := range a.model {
		if a.config.Lines[r.Route].Parent == route {
			out = append(out, r.Route)
		}
	}
	return out
}
func (a *Engine) checkLines() error {
	for route, l := range a.config.Lines {
		r, parent := a.resource(route), a.resource(l.Parent)
		if r == nil || parent == nil || a.isLine(l.Parent) || l.Minimum < 0 || l.Maximum < 0 || l.limit() > mostLines || l.Minimum > l.limit() {
			return fmt.Errorf("invalid lines %s", route)
		}
		if link := r.field(l.Link); link == nil || link.Ref != l.Parent || link.Optional || link.Managed {
			return fmt.Errorf("lines %s require a reference to %s", route, l.Parent)
		}
		if f := r.field(l.Position); l.Position != "" && (f == nil || f.Type != "integer" || f.Ref != "" || f.Managed) {
			return fmt.Errorf("invalid line position on %s", route)
		}
		if parent.field(route) != nil {
			return fmt.Errorf("line name %s is also a field", route)
		}
		if f := l.Fill; f != nil {
			from, each := parent.field(f.From), a.resource(f.Each)
			if from == nil || each == nil || a.config.Lines[f.Each].Parent != from.Ref || len(f.Values) == 0 || f.Unless != "" && (parent.field(f.Unless) == nil || parent.field(f.Unless).Formula != "") {
				return fmt.Errorf("%s needs a link to a record with lines to copy", route)
			}
			for name, value := range f.Values {
				if name == l.Link || name == l.Position || !a.checkValue(r.field(name), value, nil, each, parent) {
					return fmt.Errorf("%s cannot copy %s", route, name)
				}
			}
		}
		if len(l.Balance) != 0 {
			if len(l.Balance) != 2 || l.Balance[0] == l.Balance[1] {
				return fmt.Errorf("balance on %s requires two amounts", route)
			}
			x, y := r.field(l.Balance[0]), r.field(l.Balance[1])
			if !numeric(x) || !numeric(y) || !isMoney(x.Unit) || x.Unit != y.Unit {
				return fmt.Errorf("balance on %s requires two amounts in one currency", route)
			}
		}
	}
	return nil
}

func (a *Engine) lineRows(s State, route string, id int) []Row {
	l := a.config.Lines[route]
	r := a.resource(route)
	if r == nil {
		return nil
	}
	link := r.field(l.Link).Key
	var out []Row
	out = s.where(route, link, float64(id))
	if l.Position != "" {
		key := r.field(l.Position).Key
		slices.SortStableFunc(out, func(x, y Row) int { return num(x[key]) - num(y[key]) })
	}
	return out
}

// embed adds a document's lines to its projected record.
func (a *Engine) embed(r Resource, id int, out Row, editor bool) Row {
	for _, route := range a.linesOf(r.Route) {
		child := *a.resource(route)
		list := []Row{}
		for _, x := range a.lineRows(a.state, route, id) {
			list = append(list, a.projection(child, child.project(x, editor), editor, false))
		}
		out[route] = list
	}
	return out
}

// editable reports whether a record accepts direct edits. A lifecycle that
// limits changes to actions can name the states in which drafting continues.
func (a *Engine) editable(r Resource, x Row) bool {
	if _, ok := a.config.Keepers[r.Route]; ok {
		main := a.main()
		full := main.state.find(r.Route, num(x["id"]))
		if full == nil || !a.mayKeep(&main.state, r.Route, full) {
			return false
		}
	}
	for name, l := range a.config.Lifecycles {
		if l.Resource != r.Route || !l.ActionOnly && len(l.Frozen) == 0 {
			continue
		}
		if r.field(name) == nil {
			// The role does not see this state. It still decides.
			main := a.main()
			full := main.state.find(r.Route, num(x["id"]))
			if full == nil {
				return false
			}
			r, x = *main.resource(r.Route), full
		}
		state := argString(x, r.field(name).Key)
		if state == "" && r.field(name).Follows != "" {
			continue
		}
		if !slices.Contains(l.Editable, state) && !slices.Contains(l.Partly, state) {
			return false
		}
		if l.Creator != "" && num(x[r.field(l.Creator).Key]) != a.actor.User {
			return false
		}
	}
	return true
}

// splitLines separates line collections from the document's own fields.
func (a *Engine) splitLines(r Resource, in Row) (Row, map[string][]Row, error) {
	out := maps.Clone(in)
	var lines map[string][]Row
	for _, route := range a.linesOf(r.Route) {
		raw, ok := in[route]
		if !ok {
			continue
		}
		delete(out, route)
		items := []Row{}
		switch list := raw.(type) {
		case []Row:
			items = list
		case []any:
			for _, v := range list {
				item, ok := v.(map[string]any)
				if !ok {
					return nil, nil, fmt.Errorf("invalid %s", route)
				}
				items = append(items, item)
			}
		default:
			return nil, nil, fmt.Errorf("invalid %s", route)
		}
		if limit := a.config.Lines[route].limit(); len(items) > limit {
			return nil, nil, fmt.Errorf("%s holds at most %d lines", route, limit)
		}
		if lines == nil {
			lines = map[string][]Row{}
		}
		lines[route] = items
	}
	return out, lines, nil
}

// applyDocument saves a record and any lines sent with it. The given lines
// replace the current ones: a line with an identifier is updated, a line
// without one is added, and a line left out is removed.
func (a *Engine) applyDocument(s *State, r Resource, id int, input Row, runRule bool, action string) (Row, error) {
	before := maps.Clone(s.find(r.Route, id))
	x, e := a.saveDocument(s, r, id, input, runRule, action)
	if e == nil && (action == "" || action == lateAction) {
		e = a.needsOwn(s, r, before, x, input)
	}
	if e != nil {
		return nil, e
	}
	return x, nil
}
func (a *Engine) saveDocument(s *State, r Resource, id int, input Row, runRule bool, action string) (Row, error) {
	input, lines, e := a.splitLines(r, input)
	if e != nil {
		return nil, e
	}
	if len(a.linesOf(r.Route)) == 0 {
		return a.applyOperation(s, r, id, input, runRule, action)
	}
	if action == "" {
		for route, list := range lines {
			if list, e = a.unpacked(s, route, id, list); e != nil {
				return nil, e
			}
			lines[route] = list
			child := *a.resource(route)
			for _, line := range list {
				if e = a.guardAttached(s, child, num(line[child.prefix()+"_id"]), line); e != nil {
					return nil, e
				}
				if e = givenByRules(child, line); e != nil {
					return nil, e
				}
			}
		}
	}
	create := id == 0
	var before Row
	if !create {
		if x := s.find(r.Route, id); x != nil {
			before = maps.Clone(x)
		}
	}
	had := map[string][]Row{}
	if !create {
		for _, route := range a.linesOf(r.Route) {
			for _, x := range a.lineRows(*s, route, id) {
				had[route] = append(had[route], maps.Clone(x))
			}
		}
	}
	x, e := a.applyOperation(s, r, id, input, false, action)
	if e != nil {
		return nil, e
	}
	if e = a.allowsCoupon(s, r, before, x, action); e != nil {
		return nil, e
	}
	if len(lines) > 0 && !create && !a.editable(r, before) {
		return nil, fmt.Errorf("the lines of %s #%d can no longer change", r.Route, id)
	}
	if len(lines) > 0 && !create {
		if e = a.lockedRecord(s, r, before, nil); e != nil {
			return nil, e
		}
	}
	if filled := a.filled(s, r, before, x, lines); len(filled) > 0 {
		if lines == nil {
			lines = map[string][]Row{}
		}
		maps.Copy(lines, filled)
	}
	changed := false
	for _, route := range a.linesOf(r.Route) {
		if list, ok := lines[route]; ok {
			moved, e := a.applyLines(s, route, x, list, action)
			if e != nil {
				return nil, e
			}
			changed = changed || moved
		}
	}
	if changed {
		if e = a.typedAgain(s, r, x, input); e != nil {
			return nil, e
		}
	}
	if !create {
		moved, e := a.passOn(s, r, before, s.find(r.Route, id))
		if e != nil {
			return nil, e
		}
		changed = changed || moved
	}
	if action == "" && (changed || create || a.asksPromotion(r, before, s.find(r.Route, id))) {
		moved, e := a.promote(s, r, x, lines)
		if e != nil {
			return nil, e
		}
		changed = changed || moved
	}
	if changed || create {
		if e = a.unlooped(s, r, x); e != nil {
			return nil, e
		}
	}
	if e = a.sound(s, r, num(x["id"])); e != nil {
		return nil, e
	}
	a.reset(s, r, num(x["id"]))
	if changed && !create {
		a.touch(r, x)
		var lines []any
		for _, route := range a.linesOf(r.Route) {
			lines = append(lines, a.lineDifferences(route, had[route], a.lineRows(*s, route, id))...)
		}
		a.happened(s, r, id, "Updated lines", lines)
	}
	if runRule {
		if before == nil {
			before = Row{"id": x["id"]}
		}
		if e = a.trigger(s, r, before, x, ""); e != nil {
			return nil, e
		}
	}
	return x, nil
}

// typedAgain keeps what somebody typed in a field that yields, when the same save
// takes away the lines it yielded to.
func (a *Engine) typedAgain(s *State, r Resource, x, input Row) error {
	for _, f := range r.Fields {
		v, given := input[f.Name]
		if now := s.find(r.Route, num(x["id"])); f.Yields == "" || !given || now[f.Key] == v || decimal(now[r.field(f.Yields).Key]).Sign() != 0 {
			continue
		}
		before, after := maps.Clone(x), s.edit(r.Route, num(x["id"]))
		after[f.Key] = v
		if _, e := a.calculate(s, r, after); e != nil {
			return e
		}
		if e := a.carry(s, r, before, after); e != nil {
			return e
		}
		if e := a.keepUp(s, r, before, after); e != nil {
			return e
		}
	}
	return nil
}

// filled copies lines from the template a document has just been given.
func (a *Engine) filled(s *State, r Resource, before, x Row, given map[string][]Row) map[string][]Row {
	out := map[string][]Row{}
	for _, route := range a.linesOf(r.Route) {
		f := a.config.Lines[route].Fill
		if f == nil || before == nil && given[route] != nil {
			continue
		}
		key := r.field(f.From).Key
		skip := f.Unless != "" && present(x[r.field(f.Unless).Key])
		same := f.Unless == "" || skip == (before != nil && present(before[r.field(f.Unless).Key]))
		if x[key] == nil || x[key] == before[key] && same {
			continue
		}
		out[route] = []Row{}
		if skip {
			continue
		}
		for _, line := range a.lineRows(*s, f.Each, num(x[key])) {
			item := Row{}
			for name, value := range f.Values {
				if v := a.valueOf(s, value, nil, record{a.resource(f.Each), line}, record{&r, x}); v != nil {
					item[name] = v
				}
			}
			out[route] = append(out[route], item)
		}
	}
	return out
}

// madeLines is the action of lines that a workflow makes with their document.
const madeLines = "@made lines"

func (a *Engine) applyLines(s *State, route string, parent Row, list []Row, by string) (bool, error) {
	byPerson, action := by == "", "@lines"
	if by == "@workflow" {
		action = madeLines
	}
	l := a.config.Lines[route]
	r := *a.resource(route)
	pk, rev := r.prefix()+"_id", r.prefix()+"_version"
	current := map[int]Row{}
	for _, x := range a.lineRows(*s, route, num(parent["id"])) {
		current[num(x["id"])] = maps.Clone(x)
	}
	keep := map[int]bool{}
	for i, item := range list {
		if v, ok := item[pk]; ok && v != nil {
			id := num(v)
			if current[id] == nil || keep[id] || v != float64(id) {
				return false, fmt.Errorf("line %d does not belong to this document", i+1)
			}
			keep[id] = true
		}
	}
	changed := false
	// Totals settle once, after the last line. A half-replaced document could
	// otherwise break a rule that the finished one satisfies.
	s.held = []change{}
	defer func() { s.held = nil }()
	for id, x := range current {
		if keep[id] {
			continue
		}
		changed = true
		if s.Sequences == nil {
			s.Sequences = map[string]int{}
		}
		s.Sequences[route] = max(s.Sequences[route], id)
		a.filesUp(s, route, id)
		s.remove(route, id)
		if e := a.carry(s, r, x, nil); e != nil {
			return false, e
		}
		if e := a.letGo(s, route, id); e != nil {
			return false, e
		}
	}
	for i, item := range list {
		values := maps.Clone(item)
		id := num(values[pk])
		delete(values, pk)
		if v, ok := values[l.Link]; ok && v != parent["id"] {
			return false, fmt.Errorf("line %d belongs to another document", i+1)
		}
		values[l.Link] = parent["id"]
		if l.Position != "" {
			values[l.Position] = float64(i + 1)
		}
		delete(values, rev)
		version := any(nil)
		if id > 0 {
			version = current[id]["version"]
			values[rev] = version
		}
		for k, v := range values {
			// Name the line in a refusal. A form can then mark the exact cell.
			if _, home := v.(homeAmount); home {
				continue
			}
			if f := r.field(k); f != nil && k != rev && v != nil && !f.check(v) {
				return false, fmt.Errorf("invalid %s on line %d%s", k, i+1, f.because(v))
			}
		}
		x, e := a.applyOperation(s, r, id, values, false, action)
		if e != nil {
			return false, fmt.Errorf("line %d: %w", i+1, e)
		}
		if byPerson {
			if e = a.refuseOwn(r, current[id], x, values); e == nil {
				e = a.needsOwn(s, r, current[id], x, values)
			}
			if e != nil {
				return false, fmt.Errorf("line %d: %w", i+1, e)
			}
		}
		for _, f := range r.Fields {
			if s.draft == "" && !f.check(x[f.Key]) {
				if f.Refusal != "" {
					return false, fmt.Errorf("line %d: %s", i+1, f.Refusal)
				}
				return false, fmt.Errorf("line %d requires %s", i+1, f.Name)
			}
		}
		changed = changed || x["version"] != version
	}
	held := s.held
	s.held = nil
	for _, c := range held {
		if e := a.carry(s, c.resource, c.before, c.after); e != nil {
			return false, e
		}
	}
	return changed, nil
}

// letGo empties the links to a removed line that are declared as cleared.
func (a *Engine) letGo(s *State, route string, id int) error {
	for _, r := range a.model {
		for _, f := range r.Fields {
			if f.Ref == route && f.Infer != nil && f.Infer.Live {
				ids := map[int]bool{}
				for _, x := range s.where(r.Route, f.Key, float64(id)) {
					ids[num(x["id"])] = true
				}
				if e := a.linkAgain(s, r, f, ids); e != nil {
					return e
				}
			}
			if f.Ref != route || !f.Cleared {
				continue
			}
			for _, x := range slices.Clone(s.where(r.Route, f.Key, float64(id))) {
				before, after := maps.Clone(x), s.edit(r.Route, num(x["id"]))
				after[f.Key] = nil
				a.touch(r, after)
				if e := a.carry(s, r, before, after); e != nil {
					return e
				}
			}
		}
	}
	return nil
}

// checkDocuments holds at every commit, whichever path wrote the lines. A
// transaction checks the documents it changed. Nil means all of them.
func (a *Engine) checkDocuments(s State) error {
	if e := a.inCommon(&s); e != nil {
		return e
	}
	partial := s.touched != nil && s.index != nil
	changed := map[string]bool{}
	for route, ids := range s.touched {
		if len(ids) > 0 {
			changed[route] = true
			if l := a.config.Lines[route]; l.Parent != "" {
				changed[l.Parent] = true
			}
		}
	}
	for _, r := range a.model {
		if len(a.linesOf(r.Route)) == 0 {
			continue
		}
		// A change of the definitions looks at all documents it is about.
		whole := s.idle != nil && slices.ContainsFunc(append(a.linesOf(r.Route), r.Route), func(route string) bool { return !s.idle[route] })
		if (partial || s.idle != nil) && !whole && !changed[r.Route] {
			continue
		}
		var ids map[int]bool
		if partial && !whole {
			ids = maps.Clone(s.touched[r.Route])
			if ids == nil {
				ids = map[int]bool{}
			}
			for _, route := range a.linesOf(r.Route) {
				link := a.resource(route).field(a.config.Lines[route].Link).Key
				for id := range s.touched[route] {
					ids[num(s.before(route, id)[link])] = true
					ids[num(s.find(route, id)[link])] = true
				}
			}
		}
		if e := a.checkDocument(s, r, ids); e != nil {
			return e
		}
	}
	return nil
}
func (a *Engine) checkDocument(s State, parent Resource, ids map[int]bool) error {
	var documents []Row
	if ids == nil && s.long() {
		var below []column
		for _, route := range a.linesOf(parent.Route) {
			below = append(below, column{route, a.resource(route).field(a.config.Lines[route].Link).Key})
		}
		var page []int
		turn := func() error {
			var documents []Row
			for id := range a.near(&s, parent.Route, page, below...) {
				documents = append(documents, s.find(parent.Route, id))
			}
			page = page[:0]
			return a.checkThese(s, parent, documents)
		}
		// Here a page of an idle list counts too, because its lines changed.
		pages := s
		pages.idle = nil
		for x := range a.each(&pages, parent.Route) {
			if page = append(page, num(x["id"])); len(page) == pageRows {
				if e := turn(); e != nil {
					return e
				}
			}
		}
		return turn()
	}
	if ids == nil {
		documents = s.all(parent.Route)
	} else {
		for _, id := range slices.Sorted(maps.Keys(ids)) {
			if x := s.find(parent.Route, id); x != nil {
				documents = append(documents, x)
			}
		}
	}
	return a.checkThese(s, parent, documents)
}
func (a *Engine) checkThese(s State, parent Resource, documents []Row) error {
	for _, f := range parent.Fields {
		for _, x := range documents {
			if n, ok := x[f.Key].(float64); ok && f.Formula != "" && f.settles(n) {
				if e := f.bounds(n); e != nil {
					return e
				}
			}
		}
	}
	for _, route := range a.linesOf(parent.Route) {
		l := a.config.Lines[route]
		r := a.resource(route)
		link := r.field(l.Link).Key
		for _, x := range documents {
			lines := s.where(route, link, x["id"])
			if len(lines) < l.Minimum {
				return fmt.Errorf("%s needs at least %d %s", parent.noun(), l.Minimum, plural(l.Minimum, "line"))
			}
			if len(lines) > l.limit() {
				return fmt.Errorf("%s holds at most %d lines", parent.noun(), l.limit())
			}
			if len(l.Balance) != 2 {
				continue
			}
			x, y := r.field(l.Balance[0]), r.field(l.Balance[1])
			left, right := new(big.Rat), new(big.Rat)
			for _, line := range lines {
				left.Add(left, decimal(line[x.Key]))
				right.Add(right, decimal(line[y.Key]))
			}
			if left.Cmp(right) != 0 {
				places := moneyScale(x.Unit)
				return fmt.Errorf("%s %s and %s %s must be equal", x.Label, left.FloatString(places), y.Label, right.FloatString(places))
			}
		}
	}
	return nil
}
func plural(n int, noun string) string {
	if n == 1 {
		return noun
	}
	return noun + "s"
}

// shape describes a record together with the lines saved inside it.
func (a *Engine) shape(r Resource, op string) Row {
	out := r.shape(op)
	props := out["properties"].(Row)
	a.markRetiredFields(props)
	for _, route := range a.linesOf(r.Route) {
		l := a.config.Lines[route]
		child := a.public(*a.resource(route), a.policy == nil)
		item := child.shape(map[string]string{"read": "read"}[op])
		fields := item["properties"].(Row)
		text := "The lines of this record in order."
		if op != "read" {
			item = child.shape("create")
			fields = item["properties"].(Row)
			delete(fields, l.Link)
			delete(fields, l.Position)
			fields[child.prefix()+"_id"] = Row{"type": "integer", "minimum": 1, "description": "Identifies a line to keep. Leave it out to add a line."}
			required := []string{}
			for _, k := range item["required"].([]string) {
				if k != l.Link && k != l.Position {
					required = append(required, k)
				}
			}
			item["required"] = required
			if op != "create" {
				delete(item, "required")
			}
			text = "The complete lines in order. On an update a line left out is removed. Leave the property out to keep the current lines."
		}
		a.markRetiredFields(fields)
		props[route] = Row{"type": "array", "description": text, "items": item, "minItems": l.Minimum, "maxItems": l.limit()}
		if op == "create" && l.Minimum > 0 || op == "read" {
			req, _ := out["required"].([]string)
			out["required"] = append(req, route)
		}
	}
	return out
}

var lineInput = regexp.MustCompile(`^([a-z][a-zA-Z0-9_]*)\[([0-9]{1,6})\]\[([a-z][a-zA-Z0-9_]*)\]$`)

// lineValues reads repeated form rows named lines[0][field]. An empty input
// named after the collection marks it as present, so a form can clear it.
// A new row that holds nothing beyond its defaults, with a cell still empty, is
// ignored. When the defaults fill every cell, the row is what somebody sees and
// means, such as all of an amount within 30 days.
func (a *Engine) lineValues(res *Resource, form url.Values) (Row, map[string][]int, error) {
	out, places := Row{}, map[string][]int{}
	for _, route := range a.linesOf(res.Route) {
		if !form.Has(route) {
			continue
		}
		form.Del(route)
		child := a.withEntered(a.resource(route))
		rows := map[int]url.Values{}
		for name, v := range form {
			if m := lineInput.FindStringSubmatch(name); m != nil && m[1] == route {
				i, _ := strconv.Atoi(m[2])
				if rows[i] == nil {
					rows[i] = url.Values{}
				}
				rows[i][m[3]] = v
				delete(form, name)
			}
		}
		list := []Row{}
		for _, i := range slices.Sorted(maps.Keys(rows)) {
			row := rows[i]
			blank, open, emptied := true, false, false
			bundle, item := "", ""
			if p := a.config.Promotions; p != nil {
				bundle, item = p.Lines[route].Bundle, p.Lines[route].Item
			}
			for k := range row {
				f := child.field(k)
				if f == nil {
					return nil, nil, fmt.Errorf("unknown field %s", k)
				}
				v := strings.TrimSpace(row.Get(k))
				if f.Key != "id" && (v == "" || f.None != "" && v == "0") {
					open = true
				}
				if v == "" {
					emptied = emptied || k == item
					if !f.Optional {
						delete(row, k)
					}
				} else if k != bundle && f.Key != "id" && (f.Default == nil || v != plain(f.Default)) && !(f.None != "" && v == "0") {
					blank = false
				}
			}
			if blank && open && !row.Has(child.prefix()+"_id") {
				continue
			}
			values, e := valuesFor(child, row)
			if e != nil {
				return nil, nil, fmt.Errorf("%w on line %d", e, i+1)
			}
			if bundle != "" && emptied {
				// Somebody took the product out, so this is no bundle to unpack.
				values[item] = nil
			}
			list = append(list, values)
			places[route] = append(places[route], i)
		}
		out[route] = list
	}
	return out, places, nil
}

// calculateHTTP previews a form with the server's own rules. Nothing is
// stored, and the browser never needs a second copy of the arithmetic.
func (a *Engine) calculateHTTP(w http.ResponseWriter, req *http.Request) {
	if req.ParseForm() != nil {
		http.Error(w, "Invalid form", 400)
		return
	}
	form := req.PostForm
	r := a.resource(form.Get("_resource"))
	id := parseID(form.Get("_id"))
	if r == nil || a.isLine(r.Route) || form.Get("_id") != "" && a.state.find(r.Route, id) == nil {
		http.NotFound(w, req)
		return
	}
	if !a.mayWrite(r.Route, id > 0, a.policy == nil) {
		result(w, nil, forbidden)
		return
	}
	follows := form["_follows"]
	for name := range form {
		if strings.HasPrefix(name, "_") {
			form.Del(name)
		}
	}
	lines, places, e := a.lineValues(r, form)
	for name := range form {
		if strings.TrimSpace(form.Get(name)) == "" {
			form.Del(name)
		}
	}
	var in Row
	if e == nil {
		in, e = valuesFor(a.withEntered(r), form)
	}
	if e != nil {
		reply(w, Row{"problem": e.Error()})
		return
	}
	maps.Copy(in, lines)
	full := a
	if a.policy != nil {
		if e = a.checkRoleInput(*r, id, in); e != nil {
			reply(w, Row{"problem": e.Error()})
			return
		}
		in, full = a.keepEntered(*r, in), a.writer()
	}
	s := full.state.clone()
	s.draft = r.Route
	// The browser names the inputs that still have what the server suggested.
	s.follows = map[string]map[int]bool{}
	for _, name := range follows {
		if m := lineInput.FindStringSubmatch(name); m != nil && full.isDeal(m[1], m[3]) {
			n, _ := strconv.Atoi(m[2])
			if i := slices.Index(places[m[1]], n); i >= 0 {
				if s.follows[m[1]] == nil {
					s.follows[m[1]] = map[int]bool{}
				}
				s.follows[m[1]][i] = true
			}
		}
	}
	x, e := full.applyDocument(&s, *full.resource(r.Route), id, in, false, "")
	if e == nil {
		id = num(x["id"])
		e = full.settle(&s, false, false)
		x = s.find(r.Route, id)
	}
	if e != nil {
		reply(w, Row{"problem": e.Error()})
		return
	}
	out := Row{"record": a.written(*r, x), "problem": ""}
	sets := Row{}
	for _, route := range a.linesOf(r.Route) {
		list := []Row{}
		for i, line := range full.lineRows(s, route, num(x["id"])) {
			shown := a.written(*a.resource(route), line)
			full.offer(s, *full.resource(route), line, shown)
			for _, f := range a.resource(route).Fields {
				if f.None == "" || a.resource(f.Ref) == nil {
					continue
				}
				given, _ := shown[f.Name].(Row)
				if given == nil {
					given = Row{"input": "0", "text": ""}
				}
				given["options"] = full.offered(&s, *full.resource(route), f, line, a)
				shown[f.Name] = given
			}
			if a.config.Lines[route].Position != "" && i < len(places[route]) {
				shown["_row"] = places[route][i]
			}
			list = append(list, shown)
		}
		sets[route] = list
	}
	out["lines"] = sets
	if e := full.checkDocument(s, *full.resource(r.Route), map[int]bool{num(x["id"]): true}); e != nil {
		out["problem"] = e.Error()
	}
	reply(w, out)
}

// offered lists what a short choice can be on this line, such as the units of
// its product. The empty choice comes first and has its own words, in the
// language of the reader.
func (a *Engine) offered(s *State, r Resource, f Field, x Row, reader *Engine) []Row {
	link, key, _ := strings.Cut(f.None, ".")
	name := argString(x, r.field(link).Key)
	if key != "" {
		name = ""
		if to := s.find(r.field(link).Ref, num(x[r.field(link).Key])); to != nil {
			said := a.resource(r.field(link).Ref).field(key)
			if name = argString(to, said.Key); said.kind() == "choice" {
				name = reader.say(name)
			}
		}
	}
	out := []Row{{"id": 0, "name": name, "chosen": x[f.Key] == nil}}
	to, want := a.resource(f.Ref), Row{}
	for own, theirs := range f.Agrees {
		if want[theirs] = x[r.field(own).Key]; want[theirs] == nil {
			return out
		}
	}
	for _, y := range a.sameValues(s, to, want) {
		if chosen := y["id"] == x[f.Key]; len(out) < 50 && (chosen || f.Fits == "" || a.eligible(Action{Resource: f.Ref, Scope: f.Fits}, y)) {
			out = append(out, Row{"id": y["id"], "name": a.recordTitle(*to, y), "chosen": chosen})
		}
	}
	return out
}

// offers is that list for a template. A line that is not there yet has one
// choice.
func (v *view) offers(route, field string, x Row) []Row {
	r := v.a.resource(route)
	f := r.fieldOrNil(field)
	if f == nil || f.None == "" || v.a.resource(f.Ref) == nil {
		return nil
	}
	full := v.a.main()
	row := Row{}
	if x != nil {
		if row = full.state.find(route, num(x[r.prefix()+"_id"])); row == nil {
			row = Row{}
		}
	}
	return full.offered(&full.state, *full.resource(route), *f, row, v.a)
}

// offer adds what a value would be without somebody entering it, where that
// can change while a line is written.
func (a *Engine) offer(s State, r Resource, x, shown Row) {
	for _, f := range r.Fields {
		given, visible := shown[f.Name].(Row)
		if !visible || !slices.ContainsFunc(f.sources(), func(from string) bool {
			link, _, _ := strings.Cut(from, ".")
			return r.field(link).Infer != nil && r.field(link).Infer.Look
		}) {
			continue
		}
		if usual := a.written(Resource{Fields: []Field{a.in(r, f, x)}}, Row{f.Key: a.usual(s, r, f, x)})[f.Name]; usual != nil {
			given["usual"] = usual
		}
	}
	if p := a.config.Promotions; p != nil && p.Lines[r.Route].Link != "" {
		link := r.field(p.Lines[r.Route].Link)
		if to := s.find(p.Resource, num(x[link.Key])); to != nil {
			shown[link.Name] = Row{"input": plain(x[link.Key]), "text": a.recordTitle(*a.resource(p.Resource), to)}
		}
	}
}

// written gives the values of a record as an input and a reader expect them.
func (a *Engine) written(r Resource, x Row) Row {
	out := Row{}
	for _, f := range r.Fields {
		v := x[f.Key]
		if f.protected() || f.Key == "id" || f.Key == "version" {
			continue
		}
		f = a.in(r, f, x)
		if n, ok := v.(float64); ok && f.Unit != "" && f.Ref == "" {
			out[f.Name] = Row{"input": inputAmount(f, v), "text": a.exact(f.Unit, n)}
		} else if v != nil {
			text := plain(v)
			if f.Type == "date" && text != "" {
				text = a.fullDate(text)
			}
			out[f.Name] = Row{"input": plain(v), "text": text}
		}
	}
	return out
}

// lines gives a template the ordered lines of one document.
func (v *view) lines(route string, id any) ([]Row, error) {
	if !v.a.isLine(route) {
		return nil, fmt.Errorf("%s are not document lines", route)
	}
	out := []Row{}
	if v.a.resource(route) == nil {
		return out, nil
	}
	r := *v.a.resource(route)
	for _, x := range v.a.lineRows(v.a.state, route, num(id)) {
		out = append(out, v.a.context(r, x, 0))
	}
	return out, nil
}
func (v *view) editable(route string, id any) bool {
	r := v.a.resource(route)
	if r == nil || !v.a.mayWrite(route, true, v.a.policy == nil) {
		return false
	}
	x := v.a.state.find(route, idIn(id))
	return x != nil && v.a.editable(*r, x)
}

// fixed reports that only an action changes this field of a record that people
// can still edit otherwise. A form leaves it out.
func (v *view) fixed(route string, id any, field string) bool {
	main := v.a.main()
	r := main.resource(route)
	if r == nil {
		return false
	}
	x := main.state.find(route, num(id))
	for name, l := range v.a.config.Lifecycles {
		if x != nil && l.Resource == route && slices.Contains(l.Partly, argString(x, r.field(name).Key)) && slices.Contains(l.Frozen, field) {
			return true
		}
	}
	return false
}

// sheets lays out a document's lines for the workspace of a role.
func (a *Engine) sheets(r Resource, id int) []Row {
	var out []Row
	for _, route := range a.linesOf(r.Route) {
		child := a.resource(route)
		if child == nil {
			continue
		}
		l := a.config.Lines[route]
		var fields []Field
		var columns []string
		listed := child.Fields
		if names := a.presented(route).Columns; len(names) > 0 {
			listed = nil
			for _, k := range names {
				if f := child.field(k); f != nil {
					listed = append(listed, *f)
				}
			}
		}
		for _, f := range listed {
			if f.Key != "id" && f.Key != "version" && f.Name != l.Link && f.Name != l.Position && !f.protected() {
				fields = append(fields, f)
				columns = append(columns, f.Label)
			}
		}
		rows := [][]string{}
		for _, x := range a.lineRows(a.state, route, id) {
			cells := []string{}
			for _, f := range fields {
				v := x[f.Key]
				text := plain(v)
				if n, ok := v.(float64); ok && (f.Unit != "" || f.CurrencyField != "") {
					text = a.exact(a.in(r, f, x).Unit, n)
				} else if f.Ref != "" && v != nil {
					if target := a.resource(f.Ref); target != nil {
						if row := a.state.find(f.Ref, num(v)); row != nil {
							text = a.recordTitle(*target, row)
						}
					}
				}
				cells = append(cells, text)
			}
			rows = append(rows, cells)
		}
		out = append(out, Row{"title": a.labelOf(route), "columns": columns, "rows": rows})
	}
	return out
}

// lineName is the form name of one cell. Index and field come from templates.
func lineName(route string, i int, key string) string {
	return fmt.Sprintf("%s[%d][%s]", route, i, key)
}

// lineReference is a picker for one cell. It is never marked as required,
// because an untouched blank row is not an error.
func (v *view) lineReference(route string, i int, key string, value any) (Row, error) {
	r := v.a.resource(route)
	f := r.fieldOrNil(key)
	if f == nil || f.Ref == "" {
		return nil, fmt.Errorf("%s is not a reference on %s", key, route)
	}
	p := v.reference(route, *f, value, false)
	p["name"] = lineName(route, i, key)
	p["from"] = v.sourceLinks(*f)
	return p, nil
}

// sourceLinks names the links a copied value depends on. For a value that a
// line takes from its document, that is the field of the document.
// With a question mark, the value can change with that field, such as a price
// with the quantity. A page then keeps what somebody entered.
func (v *view) sourceLinks(f Field) string {
	var out []string
	add := func(text string) {
		if !slices.Contains(out, text) {
			out = append(out, text)
		}
	}
	var look func(r *Resource, j *Infer)
	look = func(r *Resource, j *Infer) {
		for _, pairs := range []map[string]string{j.Match, j.Latest, j.Until, j.Upto} {
			for _, k := range slices.Sorted(maps.Keys(pairs)) {
				what, _, _ := scaling(pairs[k])
				own := r.field(what)
				if own == nil {
					continue
				}
				if !own.Derived {
					add("?" + own.Name)
				}
				for _, from := range own.sources() {
					link, key, _ := strings.Cut(from, ".")
					add("?" + link)
					add("?." + key)
				}
			}
		}
	}
	r := v.a.owner(f)
	for _, from := range f.sources() {
		link, key, _ := strings.Cut(from, ".")
		if via := r.fieldOrNil(link); via != nil && via.Infer != nil && via.Infer.Look {
			look(r, via.Infer)
			continue
		}
		add(link)
		add("." + key)
	}
	// Another unit has another price, and another product has other units.
	for _, name := range f.scales() {
		for _, from := range r.field(name).sources() {
			if link, _, _ := strings.Cut(from, "."); r.field(link) != nil && !r.field(link).Derived {
				add(link)
			}
		}
	}
	if f.None != "" {
		for _, own := range slices.Sorted(maps.Keys(f.Agrees)) {
			add(own)
		}
	}
	return strings.Join(out, " ")
}

// owner finds the resource of a field by its name, which starts with the
// prefix of that resource.
func (a *Engine) owner(f Field) *Resource {
	for i := range a.model {
		if a.model[i].field(f.Name) != nil {
			return &a.model[i]
		}
	}
	return nil
}

// running adds the balance after each row, such as an account statement.
// latest gives the newest records that link to one record, with the balance
// after each. It reads every record for the balance and prepares only those it
// shows, so a product with a long history opens as fast as a new one.
func (v *view) latest(n int, key string, id any, date, plus, minus string) (Row, error) {
	for i := range v.a.model {
		r := &v.a.model[i]
		f, day, in, out := r.field(key), r.field(date), r.field(plus), r.field(minus)
		if f == nil || f.Ref == "" || f.protected() {
			continue
		}
		for _, x := range []*Field{day, in, out} {
			if x == nil || x.protected() {
				return nil, fmt.Errorf("expected visible fields of %s", r.Route)
			}
		}
		if h := v.a.state.distant(r.Route); h != nil && !h.few(f.Key, float64(num(id))) {
			if l := v.lazily(r.Route); l != nil {
				if l = l.filter(f.Name, "eq", num(id)); l != nil {
					if out, ok := l.latest(n, *day, *in, *out); ok {
						return out, nil
					}
				}
			}
		}
		rows := slices.Clone(v.a.state.where(r.Route, f.Key, float64(num(id))))
		slices.SortStableFunc(rows, func(x, y Row) int { return strings.Compare(plain(x[day.Key]), plain(y[day.Key])) })
		balance := new(big.Rat)
		for _, x := range rows {
			balance.Add(balance, decimal(x[in.Key]))
			balance.Sub(balance, decimal(x[out.Key]))
		}
		var shown []Row
		for i := len(rows) - 1; i >= 0 && len(shown) < n; i-- {
			row := v.a.context(*r, rows[i], 0)
			row["balance"], _ = balance.Float64()
			balance.Sub(balance, decimal(rows[i][in.Key]))
			balance.Add(balance, decimal(rows[i][out.Key]))
			shown = append(shown, row)
		}
		return Row{"rows": shown, "count": len(rows)}, nil
	}
	return Row{"rows": []Row(nil), "count": 0}, nil
}
func running(rows []Row, plus, minus string) []Row {
	total := new(big.Rat)
	out := make([]Row, len(rows))
	for i, x := range rows {
		total.Add(total, decimal(x[plus]))
		total.Sub(total, decimal(x[minus]))
		out[i] = maps.Clone(x)
		out[i]["balance"], _ = total.Float64()
	}
	return out
}

// mayChange is mayWrite, and tells of a line whether the caller may change it
// by itself. That goes for lines that name fields under Inline or Quick, for
// everyone who may change their document.
func (a *Engine) mayChange(route string, update, editor bool) bool {
	if !a.isLine(route) {
		return a.mayWrite(route, update, editor)
	}
	p := a.config.Presentation[route]
	return a.resource(route) != nil && len(p.Inline)+len(p.Quick) > 0 && a.mayWrite(a.config.Lines[route].Parent, true, editor)
}

// takesChange is editable, and asks the document of a line.
func (a *Engine) takesChange(r Resource, x Row) bool {
	if l := a.config.Lines[r.Route]; l.Parent != "" {
		parent := a.resource(l.Parent)
		if parent == nil {
			return false
		}
		r, x = *parent, a.state.find(l.Parent, num(x[r.field(l.Link).Key]))
	}
	return x != nil && a.editable(r, x)
}

// writeLine changes, adds or removes one line of a document. The others stay
// as they are now, so two people can work on two lines of one document. All
// of the document is checked and saved, as if its form was sent.
func (a *Engine) writeLine(r Resource, id int, in Row, remove bool) (Row, error) {
	if !a.mayChange(r.Route, id > 0, a.policy == nil) {
		return nil, forbidden
	}
	l, pk, rev := a.config.Lines[r.Route], r.prefix()+"_id", r.prefix()+"_version"
	parent, link := *a.resource(l.Parent), r.field(l.Link)
	in = maps.Clone(in)
	document := num(in[link.Name])
	if id > 0 {
		x := a.state.find(r.Route, id)
		if x == nil {
			return nil, missing
		}
		if in[rev] != x["version"] {
			return nil, conflict
		}
		if to, given := in[link.Name]; given && num(to) != num(x[link.Key]) {
			return nil, fmt.Errorf("a line stays with its document")
		}
		document = num(x[link.Key])
	}
	delete(in, rev)
	delete(in, link.Name)
	y := a.state.find(l.Parent, document)
	if y == nil {
		return nil, missing
	}
	if remove && len(in) > 0 {
		return nil, fmt.Errorf("a line that goes takes no other values")
	}
	if _, given := in[l.Position]; given && l.Position != "" {
		return nil, fmt.Errorf("the form of the document sets the order of its lines")
	}
	// Somebody may see fewer lines than there are. All of them stay.
	main := a.main()
	list, had := []Row{}, map[int]bool{}
	for _, x := range main.lineRows(main.state, r.Route, document) {
		n := num(x["id"])
		had[n] = true
		item := Row{pk: x["id"]}
		if n == id {
			if remove {
				continue
			}
			maps.Copy(item, in)
		}
		list = append(list, item)
	}
	if id == 0 {
		list = append(list, in)
	}
	if _, e := a.write(parent, document, Row{parent.prefix() + "_version": y["version"], r.Route: list}, ""); e != nil {
		return nil, e
	}
	b := a.anew()
	for _, x := range b.lineRows(b.state, r.Route, document) {
		if n := num(x["id"]); n == id && !remove || id == 0 && !had[n] {
			return b.projection(*b.resource(r.Route), b.resource(r.Route).project(x, b.policy == nil), b.policy == nil, false), nil
		}
	}
	return Row{pk: float64(id)}, nil
}

// adds names the link of a line to its document, where the viewer can add a
// line to this document by itself with the small form. Otherwise it is empty.
func (v *view) adds(route string, id any) string {
	r, link := v.a.resource(route), v.a.config.Lines[route].Link
	if r == nil || link == "" || len(v.a.quickFields(route)) == 0 || !v.a.takesChange(*r, Row{r.field(link).Key: float64(idIn(id))}) {
		return ""
	}
	return link
}
