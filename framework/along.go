package binnenkern

import (
	"fmt"
	"maps"
	"slices"
	"strings"
)

// moveAlong passes a changed value on to records that copied it, as long as they
// are in the view of the field, such as subscriptions that still run. One that
// was given another value keeps that.
func (a *Engine) moveAlong(s *State, r Resource, before, x Row) error {
	for i := range a.model {
		child := a.model[i]
		for _, f := range child.Fields {
			if f.While == "" || f.From == "" {
				continue
			}
			vias := map[string]bool{}
			for _, from := range f.sources() {
				link, key, _ := strings.Cut(from, ".")
				if via := child.field(link); via.Ref == r.Route && a.config.Lines[child.Route].Parent != r.Route {
					if k := r.field(key).Key; !alike(before[k], x[k]) {
						vias[via.Key] = true
					}
				}
			}
			doc := child
			if l, ok := a.config.Lines[child.Route]; ok {
				doc = *a.resource(l.Parent)
			}
			in := a.inView(&doc, f.While)
			for _, via := range slices.Sorted(maps.Keys(vias)) {
				for _, row := range slices.Clone(s.where(child.Route, via, x["id"])) {
					of := row
					if doc.Route != child.Route {
						of = s.find(doc.Route, num(row[child.field(a.config.Lines[child.Route].Link).Key]))
					}
					if of == nil || !in(of) {
						continue
					}
					value := func(source Row) any {
						for _, from := range f.sources() {
							link, key, _ := strings.Cut(from, ".")
							v := any(nil)
							if to := child.field(link); to.Key == via {
								v = source[r.field(key).Key]
							} else {
								v = a.copied(*s, child, from, row)
							}
							if v != nil {
								return v
							}
						}
						return f.Default
					}
					old, next := value(before), value(x)
					if !alike(row[f.Key], old) || alike(old, next) || next == nil && !f.Optional {
						continue
					}
					was, by := maps.Clone(row), "@follow"
					if doc.Route != child.Route {
						by = "@lines"
					}
					y, e := a.applyOperation(s, child, num(row["id"]), Row{f.Name: next, child.prefix() + "_version": row["version"]}, false, by)
					if e != nil {
						return fmt.Errorf("%s: %w", a.recordTitle(doc, of), e)
					}
					list := differences(child, was, y)
					if doc.Route != child.Route {
						for _, one := range list {
							m := one.(map[string]any)
							m["line"], m["id"] = child.Route, row["id"]
						}
					}
					a.happened(s, doc, num(of["id"]), fmt.Sprintf("Moved along with %s", numberOf(&r, num(x["id"]))), list)
				}
			}
		}
	}
	return nil
}

// copiedThen tells whether a value on a line of an older document came from the
// records it copies from, and not from a person. The document itself, those
// records and their history show it. When they do not, somebody chose it.
func (a *Engine) copiedThen(s *State, doc Resource, x Row, line record, name string) bool {
	f := line.resource.fieldOrNil(name)
	if f == nil {
		return false
	}
	v := line.row[f.Key]
	for _, from := range f.sources() {
		link, key, _ := strings.Cut(from, ".")
		if l, ok := a.config.Lines[line.resource.Route]; ok && l.Parent == doc.Route && link == l.Link {
			g := doc.field(key)
			if head := x[g.Key]; head == nil {
				continue
			} else if !alike(head, v) {
				return false
			}
			return g.From == "" || slices.ContainsFunc(g.sources(), func(from string) bool {
				link, key, _ := strings.Cut(from, ".")
				via := doc.field(link)
				return a.gaveThen(s, doc, num(x["id"]), 0, doc, g, via, x, key, v)
			})
		}
		if via := line.resource.field(link); line.row[via.Key] != nil {
			return a.gaveThen(s, doc, num(x["id"]), num(line.row["id"]), *line.resource, f, via, line.row, key, v)
		}
	}
	return alike(v, f.Default)
}

// gaveThen tells whether the record that a link names had a value at the moment
// a document or a line last took it: when it was made, or when somebody picked
// another record or another value. When that record took over the one that the
// link named then, the note of the merge says so, and the other one decides.
// Without the note nobody can tell.
func (a *Engine) gaveThen(s *State, doc Resource, id, line int, child Resource, own, link *Field, row Row, name string, v any) bool {
	r, to := a.resource(link.Ref), num(row[link.Key])
	x := s.find(link.Ref, to)
	if x == nil {
		return false
	}
	now, moment := x[r.field(name).Key], 0.0
	for _, e := range a.main().eventsOf([]subject{{doc.Alias, id}}) {
		save, _ := e["save"].(float64)
		list, _ := e["changes"].([]any)
		if strings.HasPrefix(argString(e, "text"), "Created ") || slices.ContainsFunc(list, func(one any) bool {
			m, _ := one.(map[string]any)
			if line == 0 {
				return argString(m, "line") == "" && (argString(m, "field") == link.Name || argString(m, "field") == own.Name)
			}
			return argString(m, "line") == child.Route && num(m["id"]) == line && (m["added"] != nil || argString(m, "field") == link.Name || argString(m, "field") == own.Name)
		}) {
			moment = max(moment, save)
		}
	}
	first := 0
	for _, other := range s.absorbed(link.Ref, to) {
		j, e := a.joiningOf(s, *r, other, false)
		if e == nil && j != nil && float64(j.Turn) >= moment && slices.Contains(j.Links[child.Route][link.Name], num(row["id"])) && (first == 0 || j.Turn < first) {
			first, to, now = j.Turn, other, j.Row[name]
		}
	}
	// The first change after that moment tells what it was then.
	for _, e := range a.main().eventsOf([]subject{{r.Alias, to}}) {
		if save, _ := e["save"].(float64); save <= moment {
			continue
		}
		list, _ := e["changes"].([]any)
		for _, one := range list {
			if m, _ := one.(map[string]any); argString(m, "field") == name && argString(m, "line") == "" {
				return alike(m["from"], v)
			}
		}
	}
	return alike(now, v)
}

// gaveBefore tells whether a record got a value from what it linked to until
// now, and not from a person.
func (a *Engine) gaveBefore(s *State, r Resource, f Field, before Row, v any) bool {
	if alike(v, a.inherited(*s, r, f, before)) {
		return true
	}
	doc, id, line := r, num(before["id"]), 0
	if l, ok := a.config.Lines[r.Route]; ok {
		doc, id, line = *a.resource(l.Parent), num(before[r.field(l.Link).Key]), id
	}
	// The other record can have changed since.
	return slices.ContainsFunc(f.sources(), func(from string) bool {
		link, key, _ := strings.Cut(from, ".")
		via := r.field(link)
		return f.Join == "" && !strings.Contains(key, " ") && before[via.Key] != nil && a.gaveThen(s, doc, id, line, r, &f, via, before, key, v)
	})
}
