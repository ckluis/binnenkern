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
	v, since := line.row[f.Key], a.madeAt(doc, num(x["id"]))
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
				return a.everHeld(s, doc, num(x["id"]), via, num(x[via.Key]), key, v, since)
			})
		}
		if via := line.resource.field(link); line.row[via.Key] != nil {
			return a.everHeld(s, *line.resource, num(line.row["id"]), via, num(line.row[via.Key]), key, v, since)
		}
	}
	return alike(v, f.Default)
}

// everHeld tells whether a field of what a link names had a value at some moment
// since a document was made. When that record took over another one, the note of
// the merge says which of the two the link named before. A code of the other
// one proves nothing. Without the note nobody can tell.
func (a *Engine) everHeld(s *State, child Resource, id int, link *Field, to int, name string, v any, since float64) bool {
	r, x := a.resource(link.Ref), s.find(link.Ref, to)
	if x == nil {
		return false
	}
	changed := func(id int, until float64) bool {
		return slices.ContainsFunc(a.main().eventsOf([]subject{{r.Alias, id}}), func(e Row) bool {
			if save, ok := e["save"].(float64); ok && (save <= since || until > 0 && save > until) {
				return false
			}
			list, _ := e["changes"].([]any)
			return slices.ContainsFunc(list, func(one any) bool {
				m, _ := one.(map[string]any)
				return argString(m, "field") == name && argString(m, "line") == "" && alike(m["from"], v)
			})
		})
	}
	var first *joining
	owner, lost := 0, false
	for _, other := range s.absorbed(link.Ref, to) {
		j, e := a.joiningOf(s, *r, other, false)
		if e != nil || j == nil {
			continue
		}
		if slices.Contains(j.Links[child.Route][link.Name], id) && (first == nil || j.Turn < first.Turn) {
			first, owner = j, other
		}
		// What the one that stayed had until the merge gave it another value.
		if g, ok := j.Given[name]; ok && j.Into == to && float64(j.Turn) >= since {
			lost = lost || alike(g.From, v)
		}
	}
	if first != nil {
		return alike(first.Row[name], v) || changed(owner, float64(first.Turn))
	}
	return lost || alike(x[r.field(name).Key], v) || changed(to, 0)
}

// madeAt is the save in which a record was made, or 0 when that is not known.
func (a *Engine) madeAt(r Resource, id int) float64 {
	for _, e := range a.main().eventsOf([]subject{{r.Alias, id}}) {
		if save, ok := e["save"].(float64); ok && strings.HasPrefix(argString(e, "text"), "Created ") {
			return save
		}
	}
	return 0
}
