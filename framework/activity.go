package binnenkern

import (
	"cmp"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

// An entry in the activity of a record says who changed what, from which value
// to which. Personal, restricted and free text that the history leaves out is
// named there without its value.

const (
	mostChanges = 60  // in one entry
	mostEntries = 200 // on one page
	longestSeen = 300 // characters of a value

	// Both take the values of the entry along.
	removedText = "[removed]"
	expiredText = "[expired]"
)

// happened adds an entry with the person who did it.
func (a *Engine) happened(s *State, r Resource, id int, text string, changes []any) {
	if r.Route == a.copiesRoute() {
		return // What somebody does with their emails is nobody else's business.
	}
	s.event(r, id, text, "change")
	if a.signs(s); len(changes) > 0 {
		s.Events[len(s.Events)-1]["changes"] = changes[:min(len(changes), mostChanges)]
	}
}

// ran adds an entry for an action.
func (a *Engine) ran(s *State, r Resource, id int, name string) {
	s.event(r, id, name, "action")
	a.signs(s)
}

// signs puts the person under the last entry.
func (a *Engine) signs(s *State) {
	e := s.Events[len(s.Events)-1]
	e["actor"] = a.actor.User
	// Entries of one save belong together.
	e["save"] = float64(s.Revision)
	if a.actor.User < 1 && a.actor.Login != "" {
		e["login"] = a.actor.Login
	}
}

// remembered is a value the way an entry keeps it.
func remembered(v any) any {
	if t, ok := v.(string); ok && utf8.RuneCountInString(t) > longestSeen {
		return string([]rune(t)[:longestSeen]) + "…"
	}
	return v
}

// differences lists what a person or an action changed. Calculated values
// follow from the others.
func differences(r Resource, before, x Row, skip ...string) []any {
	var out []any
	for _, f := range r.Fields {
		if f.Formula != "" || f.Derived || f.Key == "id" || f.Key == "version" || slices.Contains(skip, f.Name) || sameSeen(before[f.Key], x[f.Key]) {
			continue
		}
		c := Row{"field": f.Name}
		if !f.Private && !f.historyExcluded() {
			c["from"], c["to"] = remembered(before[f.Key]), remembered(x[f.Key])
		}
		out = append(out, map[string]any(c))
	}
	return out
}

// sameSeen tells whether two values read alike. Nothing and zero do.
func sameSeen(x, y any) bool {
	nothing := func(v any) bool { return v == nil || v == 0.0 || v == false || v == "" }
	return x == y || nothing(x) && nothing(y)
}

// lineDifferences compares the lines of a document with the ones it had.
func (a *Engine) lineDifferences(route string, before, now []Row) []any {
	r, l := a.resource(route), a.config.Lines[route]
	was := map[int]Row{}
	for _, x := range before {
		was[num(x["id"])] = x
	}
	terms := ""
	if p := a.config.Promotions; p != nil {
		terms = p.Lines[route].Terms
	}
	whole := func(x Row) map[string]any {
		out := map[string]any{}
		for _, f := range r.Fields {
			if v := x[f.Key]; v != nil && f.Formula == "" && !f.Private && !f.historyExcluded() && f.Name != l.Link && f.Name != l.Position && f.Name != terms && f.Key != "version" {
				out[f.Name] = remembered(v)
			}
		}
		return out
	}
	var out []any
	for _, x := range now {
		id := num(x["id"])
		old := was[id]
		delete(was, id)
		if old == nil {
			out = append(out, map[string]any{"line": route, "id": float64(id), "added": whole(x)})
			continue
		}
		for _, c := range differences(*r, old, x, l.Link, l.Position) {
			c := c.(map[string]any)
			c["line"], c["id"] = route, float64(id)
			out = append(out, c)
		}
	}
	for _, x := range before {
		if was[num(x["id"])] != nil {
			out = append(out, map[string]any{"line": route, "id": x["id"], "removed": whole(x)})
		}
	}
	return out
}

// cleanChanges cleans the texts in the changes of an entry. It answers with
// nothing when they are clean already.
func (a *Engine) cleanChanges(x Row, clean func(string) string) []any {
	list, _ := x["changes"].([]any)
	var out []any
	texts := func(m, to map[string]any) bool {
		moved := false
		for k, v := range m {
			t, ok := v.(string)
			if !ok || t == "" || k == "field" || k == "line" {
				continue
			}
			if c := clean(t); c != t {
				to[k], moved = c, true
			}
		}
		return moved
	}
	for i, one := range list {
		c, _ := one.(map[string]any)
		next := maps.Clone(c)
		moved := false
		// The words of a choice and the days are no free text.
		if f := a.namedField(argString(c, "field")); f == nil || len(f.Enum) == 0 && f.kind() != "date" {
			moved = texts(c, next)
		}
		for _, key := range []string{"added", "removed"} {
			if m, ok := c[key].(map[string]any); ok {
				free := maps.Clone(m)
				maps.DeleteFunc(free, func(name string, _ any) bool {
					f := a.namedField(name)
					return f != nil && (len(f.Enum) > 0 || f.kind() == "date")
				})
				to := maps.Clone(m)
				if texts(free, to) {
					next[key], moved = to, true
				}
			}
		}
		if moved {
			if out == nil {
				out = slices.Clone(list)
			}
			out[i] = next
		}
	}
	return out
}

// namedField finds a field by its name, which no other record has.
func (a *Engine) namedField(name string) *Field {
	if len(name) < 4 {
		return nil
	}
	for i := range a.model {
		if a.model[i].prefix() == name[:3] {
			return a.model[i].field(name)
		}
	}
	return nil
}

// activity lists what happened to a record and to the ones that point at it,
// the newest first. Notes and calls are for administrators and for the roles
// that write them. Everybody sees the changes of the fields they see.
func (v *view) activity(route string, id any) []Row {
	r := v.a.resource(route)
	about := idIn(id)
	if r == nil || v.a.policy != nil && !v.a.reads(route, about) {
		return nil
	}
	main := v.a.main()
	var subjects []subject
	seen := map[subject]bool{}
	include := func(alias string, id int) {
		if k := (subject{alias, id}); !seen[k] {
			seen[k] = true
			subjects = append(subjects, k)
		}
	}
	include(r.Alias, about)
	for _, id := range main.state.absorbed(route, about) {
		include(r.Alias, id)
	}
	for i := range v.a.model {
		other := &v.a.model[i]
		if v.a.policy != nil && (v.a.isLine(other.Route) || slices.Contains(v.a.internal(), other.Route)) {
			continue
		}
		for j := range other.Fields {
			if f := &other.Fields[j]; !f.Managed && f.Ref == route {
				for _, x := range v.a.newestOf(other, *f, float64(about)) {
					include(other.Alias, num(x["id"]))
				}
			}
		}
	}
	events := main.eventsOf(subjects)
	slices.SortStableFunc(events, func(x, y Row) int { return moment(x).Compare(moment(y)) })
	var out []Row
	// Saving a document and running an action can leave several entries. They
	// are one thing to whoever reads them.
	open := map[subject]Row{}
	for _, e := range events {
		at := subject{argString(e, "kind"), num(e["id"])}
		kind := argString(e, "type")
		if kind != "change" && kind != "action" {
			x := v.entry(e)
			if v.a.policy == nil {
				out = append(out, x)
			} else if route, _ := x["route"].(string); v.a.notes(route) && (kind == "Note" || kind == "Call") {
				x["raw"] = []any{}
				out = append(out, x)
			}
			continue
		}
		if last := open[at]; last != nil && last["action"] == nil && fmt.Sprint(last["actor"]) == fmt.Sprint(e["actor"]) && argString(last, "login") == argString(e, "login") && last["save"] != nil && plain(last["save"]) == plain(e["save"]) {
			last["at"] = e["at"]
			if kind == "action" {
				last["type"], last["text"], last["action"] = "action", e["text"], e["text"]
			}
			list, _ := e["changes"].([]any)
			last["raw"] = joinChanges(last["raw"].([]any), list)
			continue
		}
		x := v.entry(e)
		x["raw"], _ = e["changes"].([]any)
		if x["raw"] == nil {
			x["raw"] = []any{}
		}
		if kind == "action" {
			x["action"] = e["text"]
		}
		open[at] = x
		out = append(out, x)
	}
	for _, x := range out {
		if raw, ok := x["raw"].([]any); ok {
			x["changes"] = v.readable(x, raw)
			delete(x, "raw")
			if v.a.policy != nil {
				v.discreet(x, len(raw))
			}
		}
	}
	out = slices.DeleteFunc(out, func(x Row) bool { return x["hidden"] == true })
	slices.SortStableFunc(out, func(x, y Row) int { return moment(y).Compare(moment(x)) })
	return out[:min(len(out), mostEntries)]
}

// moment is when something happened. The text drops zeros at its end, so it
// does not sort by itself.
func moment(x Row) time.Time {
	at := argString(x, "at")
	t, e := pointInTime(at)
	if e != nil {
		t, _ = time.Parse(time.DateOnly, at)
	}
	return t
}

// pointInTime reads a point in time. One that came with the data of an application
// can lack its zone, and counts as UTC.
func pointInTime(at string) (time.Time, error) {
	t, e := time.Parse(time.RFC3339Nano, at)
	if e != nil {
		t, e = time.Parse("2006-01-02T15:04:05", at)
	}
	return t, e
}

// joinChanges keeps the first value of a field that changed twice.
func joinChanges(list, more []any) []any {
	list = slices.Clone(list)
	for _, one := range more {
		c, _ := one.(map[string]any)
		i := slices.IndexFunc(list, func(x any) bool {
			o, _ := x.(map[string]any)
			return c["field"] != nil && o["field"] == c["field"] && o["line"] == c["line"] && num(o["id"]) == num(c["id"])
		})
		if i < 0 {
			list = append(list, one)
			continue
		}
		next := maps.Clone(list[i].(map[string]any))
		if next["to"] = c["to"]; next["from"] == next["to"] && next["to"] != nil {
			list = slices.Delete(list, i, i+1)
		} else {
			list[i] = next
		}
	}
	return list
}

// entry is an event with the name of the person and of the record it is about.
func (v *view) entry(e Row) Row {
	x := maps.Clone(e)
	main := v.a.main()
	person, _ := strconv.Atoi(plain(e["actor"]))
	// A template stops at a name that is not there.
	x["who"], x["route"], x["record"], x["number"], x["changes"], x["merged"] = "", "", 0, "", []Row{}, false
	switch {
	case person > 0:
		x["who"] = cmp.Or(main.userName(person), v.a.say("Somebody who left"))
	case e["login"] != nil:
		x["who"] = v.outsideName(argString(e, "login"))
	case e["workflow"] != nil:
		x["who"] = "Automatic"
	}
	x["automatic"] = e["workflow"] != nil && !main.clicked(e, person)
	for i := range v.a.model {
		if r := &v.a.model[i]; r.Alias == e["kind"] {
			x["route"], x["record"] = r.Route, num(e["id"])
			x["number"] = numberOf(r, num(e["id"]))
			x["merged"] = strings.HasPrefix(argString(e, "text"), "Merged "+numberOf(r, num(e["id"]))+" into ")
		}
	}
	return x
}

// clicked tells whether a step of a sequence happened because somebody did
// something at that moment, and not later by the clock.
func (a *Engine) clicked(e Row, person int) bool {
	if person < 1 {
		return false
	}
	id := num(e["run"])
	if id < 1 || id > len(a.state.Runs) {
		return true
	}
	run := a.state.Runs[id-1]
	return run.Actor != person || moment(e).Sub(run.Started) < time.Minute
}

// discreet leaves out what a role does not see.
func (v *view) discreet(x Row, changed int) {
	route, _ := x["route"].(string)
	id, _ := x["record"].(int)
	list, _ := x["changes"].([]Row)
	text := argString(x, "text")
	delete(x, "workflow")
	delete(x, "run")
	delete(x, "step")
	delete(x, "save")
	switch {
	case route == "" || !v.a.reads(route, cmp.Or(v.a.main().state.into(route, id), id)):
		x["hidden"] = true
	case changed > 0 && len(list) == 0:
		// Only fields changed that this role does not see.
		x["hidden"] = true
	case x["type"] == "change" && strings.HasPrefix(text, "Updated"):
		// The text names every field, also the ones for others.
		x["text"] = "Updated"
	}
}

// readable gives the changes the way the viewer reads values.
func (v *view) readable(x Row, raw []any) []Row {
	out := []Row{}
	route, _ := x["route"].(string)
	about, _ := x["record"].(int)
	home := v.a.resource(route)
	if home == nil {
		return out
	}
	change := func() Row {
		return Row{"field": "", "label": "", "line": "", "about": "", "added": false, "removed": false, "private": false, "from": "", "to": ""}
	}
	later := v.a.keptBack(route, about)
	for _, one := range raw {
		c, _ := one.(map[string]any)
		r, id := home, about
		line := argString(c, "line")
		if line != "" {
			if r, id = v.a.resource(line), num(c["id"]); r == nil {
				continue
			}
		}
		for _, key := range []string{"added", "removed"} {
			if m, ok := c[key].(map[string]any); ok {
				c := change()
				c[key], c["line"], c["about"] = true, v.lineTitle(r, m), v.lineFigures(r, m)
				out = append(out, c)
			}
		}
		f := r.field(argString(c, "field"))
		if f == nil || line == "" && slices.Contains(later, f.Name) {
			continue
		}
		change := change()
		change["field"], change["label"] = f.Name, f.Label
		if line != "" {
			change["line"] = v.lineTitle(r, r.project(v.a.state.find(r.Route, id), true))
		}
		_, from := c["from"]
		_, to := c["to"]
		if !from && !to || f.Private || f.historyExcluded() || v.unseen(*f, c["from"]) || v.unseen(*f, c["to"]) {
			change["private"] = true
		} else {
			change["from"], change["to"] = v.told(r, *f, id, c["from"]), v.told(r, *f, id, c["to"])
		}
		out = append(out, change)
	}
	return out
}

// unseen tells whether a value is a record that this role cannot read.
func (v *view) unseen(f Field, value any) bool {
	if v.a.policy == nil || value == nil {
		return false
	}
	if f.Any {
		route, id := splitRecord(value)
		return !v.a.reads(route, id)
	}
	return f.Ref != "" && (v.a.resource(f.Ref) == nil || v.a.state.find(f.Ref, num(value)) == nil)
}

// told is a value of a record from another moment, in the words of today.
func (v *view) told(r *Resource, f Field, id int, value any) string {
	if value == nil {
		return ""
	}
	x := Row{}
	if now := v.a.main().state.find(r.Route, id); now != nil {
		x = r.project(now, true)
	}
	x[f.Name] = value
	return v.cell(f, x)
}

// lineTitle names a line by the first record it is about, or by its text.
func (v *view) lineTitle(r *Resource, x Row) string {
	for _, link := range []bool{true, false} {
		for _, f := range r.Fields {
			if x[f.Name] == nil || f.Private || f.historyExcluded() || v.unseen(f, x[f.Name]) || f.Name == v.a.config.Lines[r.Route].Link || (f.Ref != "") != link || !link && (f.Type != "string" || len(f.Enum) > 0) {
				continue
			}
			if text := v.cell(f, x); text != "" {
				return text
			}
		}
	}
	return r.noun()
}

// lineFigures tells the numbers of a line, such as its quantity and price.
func (v *view) lineFigures(r *Resource, x Row) string {
	var out []string
	for _, f := range r.Fields {
		if n, ok := x[f.Name].(float64); ok && n != 0 && f.kind() == "number" && f.Key != "id" && !f.Managed && f.Rate == "" && len(out) < 3 {
			out = append(out, fmt.Sprintf("%s %s", f.Label, v.cell(f, x)))
		}
	}
	return strings.Join(out, ", ")
}
