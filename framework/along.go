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
